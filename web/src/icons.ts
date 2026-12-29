// SPDX-License-Identifier: AGPL-3.0-only
// Original 24 px outline icons.
const paths:Record<string,string>={
 files:'M3 19V5h7l2 3h9v12H3z M3 11h18',
 recent:'M3 12a9 9 0 1 0 2-6L3 8m0-5v5h5m4-1v6l4 2',
 favorites:'M12 2l3 6 7 1-5 5 1 7-6-3-6 3 1-7-5-5 7-1z',
 shared:'M4 20v-2a5 5 0 0 1 5-5h1a5 5 0 0 1 5 5v2M6 7a3.5 3.5 0 1 0 7 0 3.5 3.5 0 1 0-7 0M16 4q6 3 0 7m1 3q4 1 4 6',
 links:'M10 14l4-4M7 11l-3 3a4.3 4.3 0 0 0 6 6l3-3m-2-10 3-3a4.3 4.3 0 0 1 6 6l-3 3',
 images:'M3 4h18v16H3zM3 16l5-5 5 5 3-3 5 5M14 8a1 1 0 1 0 2 0 1 1 0 1 0-2 0',
 videos:'M3 5h13v14H3zM16 10l5-3v10l-5-3',
 audio:'M9 17V6l11-3v12M9 17a3.5 3 0 1 1-7 0 3.5 3 0 1 1 7 0M20 15a3.5 3 0 1 1-7 0 3.5 3 0 1 1 7 0',
 documents:'M5 2h10l4 4v16H5zM14 2v5h5M8 11h8m-8 4h6',
 archives:'M3 4h18v4H3zM5 8v12h14V8m-9 4h4',
 trash:'M3 6h18M6 6l1 15h10l1-15M9 6V3h6v3m-5 4v7m4-7v7',
 space:'M10 3a9 9 0 1 0 11 11H10zM14 3v7h7a9 9 0 0 0-7-7z',
 settings:'M4 5h6m4 0h6M4 12h10m4 0h2M4 19h2m4 0h10M10 3v4h4V3zM14 10v4h4v-4zM6 17v4h4v-4z',
 notifications:'M9 19q3 5 6 0M4 17q2-3 2-8a6 6 0 0 1 12 0q0 5 2 8zM12 2v1',
 uploads:'M4 16v4h16v-4M12 15V3m-5 5 5-5 5 5',
 devices:'M2 4h14v11H2zM9 15v4m-4 0h8M17 9h5v12h-5z',
 connections:'M8 3v6m8-6v6M5 9h14v2a7 7 0 0 1-14 0zM12 18v4',
 dashboard:'M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z',
 key:'M7.5 8a4 4 0 1 0 0 8 4 4 0 1 0 0-8zM11.5 12h9.5M17 12v3M20 12v4',
 alert:'M12 3L2 20h20L12 3zM12 9v5M12 17h.01'
}
const aliases:Record<string,string>={users:'shared',storage:'archives',auth:'connections',audit:'documents',pages:'documents',history:'recent',media:'videos',access:'devices',jobs:'recent',pools:'archives',providers:'shared',site:'dashboard',smtp:'notifications',performance:'space'}
export function glyph(name:string){
 const ns='http://www.w3.org/2000/svg'
 const svg=document.createElementNS(ns,'svg'),path=document.createElementNS(ns,'path')
 svg.setAttribute('viewBox','0 0 24 24');svg.setAttribute('aria-hidden','true')
 svg.setAttribute('width','20');svg.setAttribute('height','20')
 path.setAttribute('d',paths[aliases[name]||name]||paths.settings)
 svg.append(path);return svg
}
