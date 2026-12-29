import { useEffect, useLayoutEffect, useRef, useState } from '../vendor/hooks.module.js';
import { coverURL } from './api.js';
import { player } from './player.js';
import { useStore } from './store.js';
import { followsCover, useFollowsCover } from './theme.js';

// A cover's own colours (D16), as Material's dynamic colour takes them. Read here, in the browser,
// from the smallest picture of it, two of them, each for a use of its own: the hue most of it has,
// pale ones too (h), for what is behind and around; and the hue of its most colourful parts (a), for
// the play button and what has played. So a pale blue cover with a red bar gives a pale blue screen
// with a red button, not a red one. Each comes with how colourful it is (k, ka) and with a hue beside
// it (h2, a2). looks/material.css and looks/neural.css make their colours of them (.tint), each at a
// lightness of its own, so text stays as readable whatever the cover. A cover without colours (black
// and white) has none: the look chosen in the settings stays.

const known = new Map(); // by cover: { h, h2, k, a, a2, ka }, null without colours, or the promise of either
const KEYS = ['h', 'h2', 'k', 'a', 'a2', 'ka'];
const LAST = 'kanade.tint';
try {
  const { id, ...t } = JSON.parse(localStorage.getItem(LAST) || '{}') || {};
  if (id && KEYS.every((n) => Number.isFinite(t[n]))) known.set(id, t);
} catch { /* none kept */ }

const linear = (v) => (v /= 255) <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;

// The hue a little further on, away from olive. For the play button (from: the cover's vivid hues) it
// is on the side the cover has more of: a violet one with pink on it goes to pink, not to blue.
function beside(h, from) {
  const usual = h >= 105 && h < 270 ? 30 : -30;
  if (!from) return h + usual;
  const N = from.length;
  const side = (way) => [2, 3, 4, 5, 6].reduce((sum, n) => sum + from[(Math.floor((h * N) / 360) + Math.sign(way) * n + N) % N][0], 0);
  const other = (h - usual + 360) % 360;
  return h + (side(-usual) > side(usual) && (other < 95 || other > 130) ? -usual : usual);
}

// coloursOf finds the two hues of RGBA pixels, in OKLab.
export function coloursOf(px) {
  const N = 36, bins = () => Array.from({ length: N }, () => [0, 0, 0, 0]); // weight, a, b, chroma by hue
  const wide = bins(), vivid = bins();
  let seen = 0;
  for (let i = 0; i < px.length; i += 4) {
    if (px[i + 3] < 128) continue;
    seen++;
    const r = linear(px[i]), g = linear(px[i + 1]), b = linear(px[i + 2]);
    const l = Math.cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b);
    const m = Math.cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b);
    const s = Math.cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b);
    const L = 0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s;
    const A = 1.9779984951 * l - 2.428592205 * m + 0.4505937099 * s, B = 0.0259040371 * l + 0.7827717662 * m - 0.808675766 * s;
    const c = Math.hypot(A, B);
    if (c < 0.01 || L < 0.18 || L > 0.98) continue; // grays, blacks and whites have no hue to speak of
    const at = Math.floor(((Math.atan2(B, A) / Math.PI / 2 + 1) % 1) * N) % N;
    const add = (bin, w) => [w, (A / c) * w, (B / c) * w, c * w].forEach((v, n) => { bin[n] += v; });
    add(wide[at], Math.min(1, c / 0.05)); // by how much of the cover has it, pale ones for less
    if (c >= 0.05) add(vivid[at], c * c); // by how colourful
  }
  const top = (from) => from.map((_, i) => [0, 1, 2, 3].map((n) => from[(i + N - 1) % N][n] + from[i][n] + from[(i + 1) % N][n]))
    .reduce((x, y) => (y[0] > x[0] ? y : x));
  const hue = (x) => Math.round(((Math.atan2(x[2], x[1]) * 180) / Math.PI + 360) % 360);
  const strength = (x, least) => Math.round(Math.min(1, Math.max(least, x[3] / x[0] / 0.13)) * 100) / 100;
  let main = top(wide), accent = top(vivid);
  const broad = main[0] > seen * 0.1, bright = accent[0] > seen * 0.0001;
  if (!broad && !bright) return null;
  if (!bright) accent = main; // nothing on it is vivid
  if (!broad) main = accent; // a cover all but black, or white
  const h = hue(main), a = hue(accent);
  return { h, h2: beside(h), k: strength(main, 0.4), a, a2: beside(a, bright ? vivid : wide), ka: strength(accent, 0.7) };
}

function read(id) {
  if (!known.has(id)) {
    known.set(id, new Promise((done) => {
      const img = new Image();
      img.onload = () => {
        try {
          const n = 40, c = document.createElement('canvas');
          c.width = c.height = n;
          const g = c.getContext('2d', { willReadFrequently: true });
          g.drawImage(img, 0, 0, n, n);
          done(coloursOf(g.getImageData(0, 0, n, n).data));
        } catch {
          done(null); // a browser that keeps pictures' pixels to itself
        }
      };
      img.onerror = () => done(null);
      img.src = coverURL(id, 96);
    }).then((t) => {
      known.set(id, t);
      return t;
    }));
  }
  return known.get(id);
}

// useTint is the colours of a cover as { class, style } for the element that takes them; until they
// are read, those it had.
export function useTint(id) {
  const [, seen] = useState(0);
  const last = useRef(null);
  useEffect(() => {
    if (!id || !(read(id) instanceof Promise)) return;
    let live = true;
    known.get(id).then(() => live && seen((n) => n + 1));
    return () => { live = false; };
  }, [id]);
  const t = id ? known.get(id) : null;
  if (!(t instanceof Promise) && !(id && t === undefined)) last.current = t;
  return tinted(last.current);
}

const tinted = (t) => (t ? { class: ' tint', style: Object.fromEntries(KEYS.map((n) => ['--' + n, t[n]])) } : { class: '', style: {} });

// The page itself has the colours of the song this tab has, where the look takes them (data-tint);
// under now playing, that screen's, for the menus and dialogs opened from it are drawn outside it.
// Where nothing takes them they are not written: that has the browser style the whole page again.
let app = {}, over = null;
function paint() {
  const d = document.documentElement, t = over || (followsCover() ? app : {});
  d.classList.toggle('tint', '--h' in t);
  for (const n of KEYS) '--h' in t ? d.style.setProperty('--' + n, t['--' + n]) : d.style.removeProperty('--' + n);
  d.toggleAttribute('data-tint', !!over || followsCover());
}
const keyOf = (t) => KEYS.map((n) => t['--' + n]).join();

// useScreenTint gives the page the colours of a screen that covers it, once it does.
export function useScreenTint(t) {
  useEffect(() => {
    if (!('--h' in t)) return;
    const timer = setTimeout(() => { over = t; paint(); }, 450);
    return () => {
      clearTimeout(timer);
      over = null;
      paint();
    };
  }, [keyOf(t)]);
}

// useAppTint follows the song. The last colours are kept in this browser, so a reload has them at once.
export function useAppTint() {
  const id = useStore(player, (s) => (s.queue[s.index] || {}).coverId);
  const t = useTint(id).style, follows = useFollowsCover();
  useLayoutEffect(() => {
    app = id ? t : {};
    paint();
    try {
      const own = id && known.get(id);
      if (own && !(own instanceof Promise)) localStorage.setItem(LAST, JSON.stringify({ id, ...own }));
    } catch { /* not kept */ }
  }, [id, keyOf(t), follows]);
  useLayoutEffect(() => () => { app = {}; paint(); }, []);
}
