// Runs before the first paint so a dark-theme visitor never sees a white flash. Keep the key in step with src/lib/theme.ts.
(function () {
  var saved = null
  try {
    saved = localStorage.getItem('nodos_theme')
  } catch (e) {}
  var dark = saved === 'dark' || (saved !== 'light' && matchMedia('(prefers-color-scheme: dark)').matches)
  document.documentElement.dataset.theme = dark ? 'dark' : 'light'
})()
