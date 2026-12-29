// Applies the saved look before the page is drawn (review #31): a plain script, run in <head>
// after the stylesheets. The settings page changes it through theme.js.
(function () {
  var p = {}, able = window.CSS && CSS.supports('color', 'light-dark(#000, #fff)');
  try {
    // A browser new here starts with Neural Expressive. One used before, with no look ever chosen,
    // keeps the classic one. Said once, for the app's own keys are there from the first visit on.
    if (able && localStorage.getItem('kanade.theme') === null) {
      var used = Object.keys(localStorage).some(function (k) { return k.indexOf('kanade.') === 0; });
      localStorage.setItem('kanade.theme', JSON.stringify({ look: used ? 'classic' : 'neural' }));
    }
    p = JSON.parse(localStorage.getItem('kanade.theme') || '{}') || {};
  } catch (e) { /* no storage: the default look */ }
  var d = document.documentElement;
  var look = able && (p.look === 'material' || p.look === 'neural') ? p.look : 'classic';
  var theme = look !== 'neural' && (p.theme === 'teal' || p.theme === 'rose') ? p.theme : '';
  d.setAttribute('data-look', look);
  var links = document.querySelectorAll('link[data-looks]');
  for (var l = 0; l < links.length; l++) links[l].media = links[l].getAttribute('data-looks').split(' ').indexOf(look) < 0 ? 'not all' : 'all';
  if (theme) d.setAttribute('data-theme', theme);
  if (p.mode === 'light' || p.mode === 'dark') d.setAttribute('data-mode', p.mode);
  if (look !== 'classic') {
    if (typeof p.tint === 'boolean' ? p.tint : look === 'neural') d.setAttribute('data-tint', '');
    // The new looks' font, asked for at once: it is used only if there in time (looks/new.css).
    var f = document.createElement('link');
    f.rel = 'preload';
    f.as = 'font';
    f.type = 'font/woff2';
    f.crossOrigin = '';
    f.href = document.currentScript.src.replace(/js\/theme-init\.js.*$/, 'vendor/google-sans-flex.woff2');
    document.head.appendChild(f);
  }
  // The texts of the language chosen (js/i18n.js), asked for before the modules are.
  try {
    var said = localStorage.getItem('kanade.locale');
    if (said === 'zh-Hans' || said === 'en' || said === 'ja') {
      d.lang = said;
      var t = document.createElement('link');
      t.rel = 'preload';
      t.as = 'fetch';
      t.crossOrigin = '';
      t.href = document.currentScript.src.replace(/js\/theme-init\.js.*$/, 'locales/' + said + '.json');
      document.head.appendChild(t);
    }
  } catch (e) { /* no storage */ }
  var bars = { classic: { violet: ['#fbf8ff', '#121318'], teal: ['#f4fbfa', '#0e1515'], rose: ['#fff8f7', '#1a1111'] },
    material: { violet: ['#fefdff', '#131217'], teal: ['#fcfffe', '#101413'], rose: ['#fffdfd', '#171214'] },
    neural: { violet: ['#f8f8fa', '#101116'] } }[look][theme || 'violet'];
  var metas = document.querySelectorAll('meta[name="theme-color"]');
  for (var i = 0; i < metas.length; i++) {
    var dark = /dark/.test(metas[i].media);
    metas[i].content = bars[p.mode === 'dark' || (p.mode !== 'light' && dark) ? 1 : 0];
  }
})();
