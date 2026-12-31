// Loaded as a blocking script in <head> so the saved theme applies before first paint.
(function () {
  try {
    var pref = localStorage.getItem('obk_theme');
    var dark =
      pref === 'dark' ||
      (pref !== 'light' && window.matchMedia('(prefers-color-scheme: dark)').matches);
    if (dark) document.documentElement.setAttribute('data-theme', 'dark');
  } catch (e) {}
})();
