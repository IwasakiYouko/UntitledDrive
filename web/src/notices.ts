// SPDX-License-Identifier: AGPL-3.0-only
export interface RuntimeLicenseNotice {
  readonly name: string
  readonly version: string
  readonly license: 'MIT'
  readonly copyright: string
  readonly embeddedNote?: string
}

// Verbatim package/LICENSE text verified against locked npm tarballs
// (react@19.3.1, react-dom@19.3.1, scheduler@0.28.0) in web/package-lock.json.
export const mitLicenseText = `MIT License

Copyright (c) Meta Platforms, Inc. and affiliates.

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.`

export const frontendRuntimeNotices: readonly RuntimeLicenseNotice[] = [
  {
    name: 'react',
    version: '19.3.1',
    license: 'MIT',
    copyright: 'Copyright (c) Meta Platforms, Inc. and affiliates.'
  },
  {
    name: 'react-dom',
    version: '19.3.1',
    license: 'MIT',
    copyright: 'Copyright (c) Meta Platforms, Inc. and affiliates.',
    embeddedNote: 'react-dom-client.production.js includes: Modernizr 3.0.0pre (Custom Build) | MIT'
  },
  {
    name: 'scheduler',
    version: '0.28.0',
    license: 'MIT',
    copyright: 'Copyright (c) Meta Platforms, Inc. and affiliates.'
  }
]

export const bundleLicenseBanner = [
  '/*!',
  ' * UntitledDrive Web UI — SPDX-License-Identifier: AGPL-3.0-only',
  ' * Bundled third-party runtime libraries (see web/package-lock.json):',
  ...frontendRuntimeNotices.map(n => ` * - ${n.name}@${n.version} (${n.license}) — ${n.copyright}${n.embeddedNote ? ` [${n.embeddedNote}]` : ''}`),
  ' *',
  ...mitLicenseText.split('\n').map(line => (line ? ` * ${line}` : ' *')),
  ' */'
].join('\n')
