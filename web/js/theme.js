/* Theme toggle — persists to localStorage, applies via data-theme on <html>. */
(function () {
  'use strict';
  var STORAGE_KEY = 'mdk-theme';

  function current() {
    return document.documentElement.dataset.theme === 'light' ? 'light' : 'dark';
  }

  function apply(t) {
    document.documentElement.dataset.theme = t;
    try { localStorage.setItem(STORAGE_KEY, t); } catch (_) {}
    var isLight = t === 'light';
    document.querySelectorAll('.theme-toggle').forEach(function (btn) {
      var icon = btn.querySelector('i');
      if (icon) icon.className = isLight ? 'fa-solid fa-moon' : 'fa-solid fa-sun';
      var label = isLight ? 'Switch to dark mode' : 'Switch to light mode';
      btn.setAttribute('aria-label', label);
      btn.setAttribute('title', label);
      btn.setAttribute('aria-pressed', String(isLight));
    });
  }

  function toggle() {
    apply(current() === 'light' ? 'dark' : 'light');
  }

  function bind() {
    document.querySelectorAll('.theme-toggle').forEach(function (btn) {
      if (btn.dataset.bound === '1') return;
      btn.dataset.bound = '1';
      btn.addEventListener('click', toggle);
    });
    apply(current());
  }

  window.ThemeToggle = { toggle: toggle, apply: apply, current: current };

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', bind);
  } else {
    bind();
  }
})();
