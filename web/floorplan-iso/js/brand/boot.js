// Runs in <head> as a classic script, before the stylesheet paints the page,
// so a reload in a dark theme never flashes light. It is theme.js's
// resolveTheme and applyTheme cut to what that needs; the keys must match
// CHOICE_KEY and THEMES_KEY there. Anything it can't read leaves Auto.
(function boot(root, win) {
  try {
    var storage = win.localStorage;
    var choice = storage.getItem('spaceweave-theme');
    if (!choice || choice === 'auto') return;
    var themes = [{ id: 'light', mode: 'light' }, { id: 'dark', mode: 'dark' }]
      .concat(JSON.parse(storage.getItem('spaceweave-themes') || '[]'));
    for (var i = 0; i < themes.length; i++) {
      var t = themes[i];
      if (t && t.id === choice && (t.mode === 'light' || t.mode === 'dark')) {
        root.setAttribute('data-theme-name', t.id);
        root.setAttribute('data-theme-mode', t.mode);
        return;
      }
    }
  } catch (e) {
    // Storage blocked or the cache corrupt: Auto.
  }
}(document.documentElement, window));
