// Applies the theme and palette before the first paint; a file, not inline, so the CSP need not allow inline scripts.
{
  const theme = localStorage.getItem('idekube.theme')
  const dark = theme ? theme === 'dark' : matchMedia('(prefers-color-scheme: dark)').matches
  document.documentElement.classList.toggle('dark', dark)
  const palette = localStorage.getItem('idekube.palette')
  if (palette) document.documentElement.dataset.palette = palette
}
