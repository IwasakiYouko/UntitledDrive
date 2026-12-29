(function () {
  var map = { zh: 'zh-CN', ja: 'ja', en: 'en' }
  var lastOpts = null
  function normLang(v) {
    if (typeof v !== 'string') return ''
    return map[v.trim().slice(0, 2).toLowerCase()] || ''
  }
  function driveAutoLang(fallback) {
    var langs = Array.isArray(navigator.languages) && navigator.languages.length
      ? navigator.languages
      : (navigator.language ? [navigator.language] : [])
    for (var i = 0; i < langs.length; i++) {
      var hit = normLang(langs[i])
      if (hit) return hit
    }
    return normLang(fallback) || 'zh-CN'
  }
  function readGuestLangCookie() {
    try {
      var parts = document.cookie ? document.cookie.split(';') : []
      for (var i = 0; i < parts.length; i++) {
        var seg = parts[i].trim()
        if (seg.indexOf('drive_lang=') === 0) {
          return normLang(decodeURIComponent(seg.slice(11)))
        }
      }
    } catch (e) {}
    return ''
  }
  function driveTheme(opts) {
    if (opts !== undefined) lastOpts = opts
    var cur = lastOpts
    var d = document.documentElement
    var lang = '', mode = '', scheme = ''
    if (cur && cur.user) {
      lang = cur.user.language || ''
      mode = cur.user.mode || ''
      scheme = cur.user.scheme || ''
    } else {
      lang = readGuestLangCookie()
      try {
        if (!lang) lang = localStorage.getItem('drive.language') || ''
        mode = localStorage.getItem('drive.mode') || ''
        scheme = localStorage.getItem('drive.scheme') || ''
      } catch (e) {}
    }
    d.lang = normLang(lang) || driveAutoLang(cur && cur.fallbackLanguage)
    d.dataset.scheme = scheme === 'azure' ? 'azure' : 'sakura'
    var effMode = ['light', 'dark', 'black'].includes(mode)
      ? mode
      : (!mode && cur && ['light', 'dark', 'black'].includes(cur.defaultMode) ? cur.defaultMode : '')
    d.dataset.mode = effMode || (matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light')
    dispatchEvent(new Event('themechange'))
  }
  window.driveAutoLang = driveAutoLang
  window.driveTheme = driveTheme
  driveTheme(null)
  matchMedia('(prefers-color-scheme: dark)').addEventListener('change', function () { driveTheme() })
})()
