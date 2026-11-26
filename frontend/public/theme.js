// Applies the theme and palette, and what modules painted the pages with last time, before the first paint; a file, not inline, so the CSP need not allow inline scripts.
{
  const html = document.documentElement
  const theme = localStorage.getItem('idekube.theme')
  const dark = theme ? theme === 'dark' : matchMedia('(prefers-color-scheme: dark)').matches
  html.classList.toggle('dark', dark)
  const palette = localStorage.getItem('idekube.palette')
  if (palette) html.dataset.palette = palette
  try {
    const painted = JSON.parse(localStorage.getItem('idekube.paint') || 'null')
    if (painted) {
      for (const [p, v] of Object.entries(dark ? painted.dark : painted.light))
        html.style.setProperty(p, v)
      if (painted.favicon) {
        const icon = document.querySelector('link[rel="icon"]')
        icon.href = painted.favicon
        if (painted.faviconType) icon.type = painted.faviconType
        else icon.removeAttribute('type')
      }
    }
  } catch {
    localStorage.removeItem('idekube.paint')
  }
}
