/* Theme bootstrap — runs synchronously in <head> before first paint.
 * Applies the persisted theme (localStorage) or the OS preference, before
 * the stylesheet-driven layout settles, to avoid a flash of the wrong theme.
 * Kept as an external file because the CSP forbids inline scripts
 * (script-src 'self'). */
(function () {
  'use strict';
  var t = null;
  try { t = localStorage.getItem('mdk-theme'); } catch (_) {}
  if (!t) t = (window.matchMedia && window.matchMedia('(prefers-color-scheme: light)').matches) ? 'light' : 'dark';
  document.documentElement.dataset.theme = t;
})();
