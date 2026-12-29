// The look (review #31, D16): the interface style (each a stylesheet of its own in looks/), a color
// theme, light, dark or the system's choice, and whether the whole app takes the playing cover's
// colors (data-tint), kept in the browser. theme-init.js applies it before the first paint; this
// module changes it at once.
import { words } from './i18n.js';
import { createStore, useStore } from './store.js';

export const looks = words([['classic', '經典'], ['material', 'Material 3 Expressive'], ['neural', 'Neural Expressive']]);
export const themes = words([['violet', '藍紫（預設）'], ['teal', '青綠'], ['rose', '玫瑰']]);
export const modes = words([['system', '跟隨系統'], ['light', '淺色'], ['dark', '深色']]);
const KEY = 'kanade.theme';
// The browser's own bars (as in theme-init.js): the page's ground, by look and colours.
const bars = {
  classic: { violet: ['#fbf8ff', '#121318'], teal: ['#f4fbfa', '#0e1515'], rose: ['#fff8f7', '#1a1111'] },
  material: { violet: ['#fefdff', '#131217'], teal: ['#fcfffe', '#101413'], rose: ['#fffdfd', '#171214'] },
  neural: { violet: ['#f8f8fa', '#101116'], teal: ['#f8f8fa', '#101116'], rose: ['#f8f8fa', '#101116'] },
};

// The two new looks need light-dark(); a browser without it has the classic one only.
export const newLooks = !!window.CSS && CSS.supports('color', 'light-dark(#000, #fff)');

export function loadTheme() {
  let p = {};
  try {
    p = JSON.parse(localStorage.getItem(KEY) || '{}') || {};
  } catch { /* no storage: the default look */ }
  return {
    look: newLooks && looks.some(([k]) => k === p.look) ? p.look : 'classic',
    theme: themes.some(([k]) => k === p.theme) ? p.theme : 'violet',
    mode: ['light', 'dark'].includes(p.mode) ? p.mode : 'system',
    tint: typeof p.tint === 'boolean' ? p.tint : undefined,
  };
}

// tinted: Neural Expressive follows the cover unless told not to, Material only when told to.
export const tinted = (t) => t.look !== 'classic' && (t.tint ?? t.look === 'neural');

const now = createStore(loadTheme());
export const useLook = () => useStore(now, (s) => s.look);
export const useFollowsCover = () => useStore(now, tinted);
export const followsCover = () => tinted(now.get());

export function setTheme(t) {
  try {
    localStorage.setItem(KEY, JSON.stringify(t));
  } catch { /* not kept: it lasts for this page */ }
  const d = document.documentElement;
  // Every look's sheets are loaded with the page, so changing goes without a flash.
  for (const l of document.querySelectorAll('link[data-looks]')) l.media = l.dataset.looks.split(' ').includes(t.look) ? 'all' : 'not all';
  d.dataset.look = t.look;
  // Neural Expressive has colors of its own.
  if (t.theme === 'violet' || t.look === 'neural') d.removeAttribute('data-theme');
  else d.setAttribute('data-theme', t.theme);
  if (t.mode === 'system') d.removeAttribute('data-mode');
  else d.setAttribute('data-mode', t.mode);
  d.toggleAttribute('data-tint', tinted(t));
  for (const m of document.querySelectorAll('meta[name="theme-color"]')) {
    const dark = /dark/.test(m.media);
    m.content = bars[t.look][t.theme][t.mode === 'dark' || (t.mode !== 'light' && dark) ? 1 : 0];
  }
  now.set(t);
}
