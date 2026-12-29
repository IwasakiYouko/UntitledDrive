// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

type rgbColor struct {
	R, G, B uint8
}

func parseHexRGB(hexStr string) (rgbColor, bool) {
	s := strings.TrimSpace(hexStr)
	if !sitePrimaryColorPattern.MatchString(s) {
		return rgbColor{}, false
	}
	rv, err1 := strconv.ParseUint(s[1:3], 16, 8)
	gv, err2 := strconv.ParseUint(s[3:5], 16, 8)
	bv, err3 := strconv.ParseUint(s[5:7], 16, 8)
	if err1 != nil || err2 != nil || err3 != nil {
		return rgbColor{}, false
	}
	return rgbColor{R: uint8(rv), G: uint8(gv), B: uint8(bv)}, true
}

func (c rgbColor) hex() string {
	return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B)
}

func srgbLinear(v uint8) float64 {
	s := float64(v) / 255.0
	if s <= 0.04045 {
		return s / 12.92
	}
	return math.Pow((s+0.055)/1.055, 2.4)
}

func (c rgbColor) luminance() float64 {
	return 0.2126*srgbLinear(c.R) + 0.7152*srgbLinear(c.G) + 0.0722*srgbLinear(c.B)
}

func contrastRatio(a, b rgbColor) float64 {
	la, lb := a.luminance(), b.luminance()
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func rgbToHSL(c rgbColor) (h, s, l float64) {
	r := float64(c.R) / 255.0
	g := float64(c.G) / 255.0
	b := float64(c.B) / 255.0
	mx := math.Max(r, math.Max(g, b))
	mn := math.Min(r, math.Min(g, b))
	l = (mx + mn) / 2.0
	if mx == mn {
		return 0, 0, l
	}
	d := mx - mn
	if l > 0.5 {
		s = d / (2.0 - mx - mn)
	} else {
		s = d / (mx + mn)
	}
	switch mx {
	case r:
		h = (g - b) / d
		if g < b {
			h += 6.0
		}
	case g:
		h = (b-r)/d + 2.0
	default:
		h = (r-g)/d + 4.0
	}
	h *= 60.0
	return h, s, l
}

func hslToRGB(h, s, l float64) rgbColor {
	clamp01 := func(v float64) float64 {
		if v < 0 {
			return 0
		}
		if v > 1 {
			return 1
		}
		return v
	}
	s = clamp01(s)
	l = clamp01(l)
	h = math.Mod(h, 360.0)
	if h < 0 {
		h += 360.0
	}
	if s == 0 {
		v := uint8(math.Round(l * 255.0))
		return rgbColor{R: v, G: v, B: v}
	}
	var q float64
	if l < 0.5 {
		q = l * (1.0 + s)
	} else {
		q = l + s - l*s
	}
	p := 2.0*l - q
	hue2rgb := func(t float64) float64 {
		if t < 0 {
			t += 1.0
		}
		if t > 1 {
			t -= 1.0
		}
		if t < 1.0/6.0 {
			return p + (q-p)*6.0*t
		}
		if t < 0.5 {
			return q
		}
		if t < 2.0/3.0 {
			return p + (q-p)*(2.0/3.0-t)*6.0
		}
		return p
	}
	hk := h / 360.0
	return rgbColor{
		R: uint8(math.Round(clamp01(hue2rgb(hk+1.0/3.0)) * 255.0)),
		G: uint8(math.Round(clamp01(hue2rgb(hk)) * 255.0)),
		B: uint8(math.Round(clamp01(hue2rgb(hk-1.0/3.0)) * 255.0)),
	}
}

func mixRGB(a, b rgbColor, t float64) rgbColor {
	ch := func(x, y uint8) uint8 {
		v := math.Round(float64(x)*(1.0-t) + float64(y)*t)
		if v < 0 {
			return 0
		}
		if v > 255 {
			return 255
		}
		return uint8(v)
	}
	return rgbColor{R: ch(a.R, b.R), G: ch(a.G, b.G), B: ch(a.B, b.B)}
}

// computeCustomPrimaryTheme implements THM-14 server-side WCAG 2.2 AA derivation & verification
// across light, dark, and black modes (text >= 4.5:1, UI focus >= 3:1, black fills <= #161616).
func computeCustomPrimaryTheme(rawHex string) (M, string) {
	chosen, ok := parseHexRGB(rawHex)
	if !ok {
		return nil, "invalid_color"
	}
	h, s, origL := rgbToHSL(chosen)

	// Danger proximity check (red/orange-red danger zone, non-blocking warning per THM-14).
	dangerClose := s >= 0.25 && (h <= 22.0 || h >= 340.0)

	// 1. Light mode: bg #FFF8FB, surface #FFFFFF, surface-sunken #FFF3F8, hover #FFF0F6, onPrimary #FFFFFF, text #3A1F2E.
	lightBg := rgbColor{0xFF, 0xF8, 0xFB}
	lightSurface := rgbColor{0xFF, 0xFF, 0xFF}
	lightSunken := rgbColor{0xFF, 0xF3, 0xF8}
	lightHoverSurf := rgbColor{0xFF, 0xF0, 0xF6}
	lightText := rgbColor{0x3A, 0x1F, 0x2E}
	lightOnPrimary := rgbColor{0xFF, 0xFF, 0xFF}
	lightSelected := mixRGB(lightSurface, hslToRGB(h, math.Min(s, 0.85), 0.50), 0.11)
	lightOK := func(c rgbColor) bool {
		return contrastRatio(c, lightOnPrimary) >= 4.5 &&
			contrastRatio(c, lightBg) >= 4.5 &&
			contrastRatio(c, lightSurface) >= 4.5 &&
			contrastRatio(c, lightSunken) >= 4.5 &&
			contrastRatio(c, lightHoverSurf) >= 4.5 &&
			contrastRatio(c, lightSelected) >= 4.5 &&
			contrastRatio(lightText, lightSelected) >= 4.5
	}
	lightPrimary := chosen
	lightL := origL
	if !lightOK(lightPrimary) {
		lo, hi := 0.0, origL
		if !lightOK(hslToRGB(h, s, lo)) {
			return nil, "light:primary/surface"
		}
		for i := 0; i < 24; i++ {
			mid := (lo + hi) / 2.0
			if lightOK(hslToRGB(h, s, mid)) {
				lo = mid
			} else {
				hi = mid
			}
		}
		lightL = lo
		lightPrimary = hslToRGB(h, s, lightL)
	}
	if !lightOK(lightPrimary) {
		return nil, "light:primary/surface"
	}
	lightHover := hslToRGB(h, s, math.Max(0.0, lightL-0.05))
	lightPress := hslToRGB(h, s, math.Max(0.0, lightL-0.10))
	if !lightOK(lightHover) || !lightOK(lightPress) {
		return nil, "light:primaryHover/onPrimary"
	}

	// 2. Dark mode: bg #1A1218, surface #241A21, overlay #2C2029, hover #2E1F28, selected #3A2230, onPrimary #0B0B0D.
	darkBg := rgbColor{0x1A, 0x12, 0x18}
	darkSurface := rgbColor{0x24, 0x1A, 0x21}
	darkOverlay := rgbColor{0x2C, 0x20, 0x29}
	darkHoverSurf := rgbColor{0x2E, 0x1F, 0x28}
	darkSelected := rgbColor{0x3A, 0x22, 0x30}
	darkOnPrimary := rgbColor{0x0B, 0x0B, 0x0D}
	darkOK := func(c rgbColor) bool {
		return contrastRatio(c, darkOnPrimary) >= 4.5 &&
			contrastRatio(c, darkBg) >= 4.5 &&
			contrastRatio(c, darkSurface) >= 4.5 &&
			contrastRatio(c, darkOverlay) >= 4.5 &&
			contrastRatio(c, darkHoverSurf) >= 4.5 &&
			contrastRatio(c, darkSelected) >= 4.5
	}
	darkPrimary := chosen
	darkL := origL
	if !darkOK(darkPrimary) {
		lo, hi := math.Min(origL, 0.96), 0.96
		if !darkOK(hslToRGB(h, s, hi)) {
			return nil, "dark:primary/surface"
		}
		for i := 0; i < 24; i++ {
			mid := (lo + hi) / 2.0
			if darkOK(hslToRGB(h, s, mid)) {
				hi = mid
			} else {
				lo = mid
			}
		}
		darkL = hi
		darkPrimary = hslToRGB(h, s, darkL)
	}
	if !darkOK(darkPrimary) {
		return nil, "dark:primary/surface"
	}
	darkHover := hslToRGB(h, s, math.Min(0.96, darkL+0.05))
	if !darkOK(darkHover) {
		darkHover = darkPrimary
	}
	darkPress := hslToRGB(h, s, math.Max(darkL-0.04, 0.0))
	if !darkOK(darkPress) {
		darkPress = darkPrimary
	}

	// 3. Black (AMOLED) mode: bg #000000, surface #0D0D0D, hover #141414, overlay #161616, text #EDEDED, onPrimary #000000.
	// THM-14.2: every filled background surface in black mode MUST stay <= #161616 on every RGB channel.
	blackBg := rgbColor{0x00, 0x00, 0x00}
	blackSurface := rgbColor{0x0D, 0x0D, 0x0D}
	blackHoverSurf := rgbColor{0x14, 0x14, 0x14}
	blackOverlay := rgbColor{0x16, 0x16, 0x16}
	blackText := rgbColor{0xED, 0xED, 0xED}
	blackOnPrimary := rgbColor{0x00, 0x00, 0x00}
	hueRef := hslToRGB(h, math.Min(s, 0.85), 0.50)
	clamp16 := func(v uint8) uint8 {
		n := uint8(math.Round(float64(v) * 22.0 / 255.0))
		if n > 0x16 {
			return 0x16
		}
		return n
	}
	blackSelected := rgbColor{R: clamp16(hueRef.R), G: clamp16(hueRef.G), B: clamp16(hueRef.B)}
	if blackSelected.R > 0x16 || blackSelected.G > 0x16 || blackSelected.B > 0x16 {
		return nil, "black:selected_cap_161616"
	}
	blackOK := func(c rgbColor) bool {
		return contrastRatio(c, blackOnPrimary) >= 4.5 &&
			contrastRatio(c, blackBg) >= 4.5 &&
			contrastRatio(c, blackSurface) >= 4.5 &&
			contrastRatio(c, blackHoverSurf) >= 4.5 &&
			contrastRatio(c, blackOverlay) >= 4.5 &&
			contrastRatio(c, blackSelected) >= 4.5 &&
			contrastRatio(blackText, blackSelected) >= 4.5
	}
	blackPrimary := chosen
	blackL := origL
	if !blackOK(blackPrimary) {
		lo, hi := math.Min(origL, 0.96), 0.96
		if !blackOK(hslToRGB(h, s, hi)) {
			return nil, "black:primary/surface"
		}
		for i := 0; i < 24; i++ {
			mid := (lo + hi) / 2.0
			if blackOK(hslToRGB(h, s, mid)) {
				hi = mid
			} else {
				lo = mid
			}
		}
		blackL = hi
		blackPrimary = hslToRGB(h, s, blackL)
	}
	if !blackOK(blackPrimary) {
		return nil, "black:primary/surface"
	}
	blackHover := hslToRGB(h, s, math.Min(0.96, blackL+0.05))
	if !blackOK(blackHover) {
		blackHover = blackPrimary
	}
	blackPress := hslToRGB(h, s, math.Max(blackL-0.04, 0.0))
	if !blackOK(blackPress) {
		blackPress = blackPrimary
	}

	round1 := func(v float64) float64 { return math.Round(v*10.0) / 10.0 }
	chosenHex := chosen.hex()
	adjusted := lightPrimary.hex() != chosenHex || darkPrimary.hex() != chosenHex || blackPrimary.hex() != chosenHex

	return M{
		"chosen":      chosenHex,
		"adjusted":    adjusted,
		"dangerClose": dangerClose,
		"light": M{
			"primary":        lightPrimary.hex(),
			"hover":          lightHover.hex(),
			"press":          lightPress.hex(),
			"onPrimary":      lightOnPrimary.hex(),
			"brand":          lightPrimary.hex(),
			"focus":          lightPrimary.hex(),
			"selected":       lightSelected.hex(),
			"contrastOnSurf": round1(contrastRatio(lightPrimary, lightSurface)),
			"contrastOnBtn":  round1(contrastRatio(lightPrimary, lightOnPrimary)),
		},
		"dark": M{
			"primary":        darkPrimary.hex(),
			"hover":          darkHover.hex(),
			"press":          darkPress.hex(),
			"onPrimary":      darkOnPrimary.hex(),
			"brand":          darkPrimary.hex(),
			"focus":          darkPrimary.hex(),
			"selected":       darkSelected.hex(),
			"contrastOnSurf": round1(contrastRatio(darkPrimary, darkSurface)),
			"contrastOnBtn":  round1(contrastRatio(darkPrimary, darkOnPrimary)),
		},
		"black": M{
			"primary":        blackPrimary.hex(),
			"hover":          blackHover.hex(),
			"press":          blackPress.hex(),
			"onPrimary":      blackOnPrimary.hex(),
			"brand":          blackPrimary.hex(),
			"focus":          blackPrimary.hex(),
			"selected":       blackSelected.hex(),
			"contrastOnSurf": round1(contrastRatio(blackPrimary, blackOverlay)),
			"contrastOnBtn":  round1(contrastRatio(blackPrimary, blackOnPrimary)),
		},
	}, ""
}
