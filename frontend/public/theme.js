// Applies the theme and palette, and what modules painted the pages with last time, before the first paint; a file, not inline, so the CSP need not allow inline scripts.
{
  const get = (k) => {
    try {
      return localStorage.getItem(k)
    } catch {
      return null
    }
  }
  const remove = (k) => {
    try {
      localStorage.removeItem(k)
    } catch {
      // Storage unavailable (e.g. third-party iframe).
    }
  }
  const html = document.documentElement
  const theme = get('idekube.theme')
  const dark = theme ? theme === 'dark' : matchMedia('(prefers-color-scheme: dark)').matches
  html.classList.toggle('dark', dark)
  const palette = get('idekube.palette')
  if (palette) html.dataset.palette = palette
  let painted
  try {
    painted = JSON.parse(get('idekube.paint') || 'null')
    if (painted) {
      for (const [p, v] of Object.entries((dark ? painted.dark : painted.light) || {}))
        html.style.setProperty(p, v)
    }
  } catch {
    remove('idekube.paint')
    painted = null
  }
  const icon = document.querySelector('link[rel="icon"]')
  if (icon) {
    const setIcon = (href, type) => {
      icon.setAttribute('href', href)
      if (type) icon.setAttribute('type', type)
      else icon.removeAttribute('type')
    }
    const props = (painted && (dark ? painted.dark : painted.light)) || {}
    const primary = props['--primary'] || (dark ? '#4fb3c4' : '#26707f')
    const primaryFg = props['--primary-foreground'] || (dark ? '#111315' : '#ffffff')
    if (painted && painted.favicon) {
      setIcon(painted.favicon, painted.faviconType)
    } else if (painted && painted.logo) {
      const derived = painted.derivedFavicon
      let pick = null
      if (derived && derived.logo === painted.logo) {
        if (derived.shared && derived.shared.href) {
          pick = derived.shared
        } else {
          const entry = dark ? derived.dark : derived.light
          if (entry && entry.href && (!entry.color || entry.color === primary)) pick = entry
        }
      }
      if (pick) setIcon(pick.href, pick.type)
      else setIcon(painted.logo, painted.logoType)
    } else {
      const esc = (s) =>
        String(s)
          .replace(/&/g, '&amp;')
          .replace(/"/g, '&quot;')
          .replace(/'/g, '&#39;')
          .replace(/</g, '&lt;')
          .replace(/>/g, '&gt;')
      const bg = esc(primary)
      const fg = esc(primaryFg)
      const svg =
        `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 48 48">` +
        `<path d="M24 4 41.32 14v20L24 44 6.68 34V14Z" fill="${bg}" stroke="${bg}" stroke-width="6" stroke-linejoin="round"/>` +
        `<path d="M14 17l7 7-7 7M25 31h9" fill="none" stroke="${fg}" stroke-width="4" stroke-linecap="round" stroke-linejoin="round"/>` +
        `</svg>`
      setIcon(`data:image/svg+xml,${encodeURIComponent(svg)}`, 'image/svg+xml')
    }
  }
}
