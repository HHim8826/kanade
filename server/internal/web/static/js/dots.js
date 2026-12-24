import { useEffect, useRef } from '../vendor/hooks.module.js';
import { html } from './ui.js';
import { useLook } from './theme.js';

// Dots is the veil of dots on the home page's top card in Neural Expressive (D16): a cloth of them
// that waves run through while a song plays. A wave moves the dots it passes, so they crowd and
// spread, and makes them larger and brighter; the rest are faint. It stops where it is when the
// song does, and stands still where less motion is asked for. The colour is the card's (--dots).
const FPS = 40;
const GAP = 7; // px between dots
const LEVELS = 12; // how many brightnesses there are: the dots of one are drawn at once

// drawDots draws one moment (t, seconds) of the cloth, w by h pixels, in the canvas's fill colour.
export function drawDots(g, w, h, t) {
  const levels = Array.from({ length: LEVELS }, () => new Path2D());
  for (let y = -GAP; y < h + GAP; y += GAP) {
    for (let x = w * 0.34; x < w + GAP; x += GAP) {
      // Two waves cross: a long one from the lower right, bent as it goes, and a slower one from above.
      const a = x * 0.0125 + y * 0.019 + 1.5 * Math.sin(y * 0.013 + t * 0.42) + t * 1.15;
      const b = x * 0.0075 - y * 0.021 - t * 0.7;
      const lift = 0.62 * Math.sin(a) + 0.38 * Math.sin(b); // −1 to 1
      const crest = Math.max(0, lift) ** 1.6;
      const px = x + 8 * Math.cos(a) + 3 * Math.cos(b), py = y + 6 * Math.sin(a + 0.8);
      const in01 = Math.min(1, Math.max(0, (px / w - 0.38) / 0.44)); // clear of the words on the left
      const light = in01 * in01 * (3 - 2 * in01) * (0.16 + 0.84 * crest);
      const level = Math.min(LEVELS - 1, Math.floor(light * LEVELS + 0.5) - 1);
      if (level < 0) continue;
      const r = 0.5 + 1.05 * crest;
      levels[level].moveTo(px + r, py);
      levels[level].arc(px, py, r, 0, 7);
    }
  }
  levels.forEach((p, i) => {
    g.globalAlpha = (i + 1) / LEVELS;
    g.fill(p);
  });
  g.globalAlpha = 1;
}

export function Dots({ on }) {
  const neural = useLook() === 'neural';
  const ref = useRef(null), at = useRef(2);
  useEffect(() => {
    const el = ref.current, g = el && el.getContext('2d');
    if (!g) return;
    const calm = matchMedia('(prefers-reduced-motion: reduce)');
    let w = 0, h = 0, frame = 0, last = 0, seen = true;
    const paint = () => {
      g.fillStyle = getComputedStyle(el).color;
      g.clearRect(0, 0, w, h);
      drawDots(g, w, h, at.current);
    };
    const fit = () => {
      const k = Math.min(devicePixelRatio || 1, 2);
      w = el.clientWidth;
      h = el.clientHeight;
      el.width = Math.round(w * k);
      el.height = Math.round(h * k);
      g.setTransform(k, 0, 0, k, 0, 0);
      paint();
    };
    const step = (now) => {
      frame = requestAnimationFrame(step);
      if (now - last < 1000 / FPS) return;
      at.current += Math.min((now - last) / 1000, 0.1); // a page back in view goes on from where it was
      last = now;
      paint();
    };
    const run = () => {
      cancelAnimationFrame(frame);
      last = performance.now();
      if (on && seen && !calm.matches) frame = requestAnimationFrame(step);
    };
    const size = new ResizeObserver(fit), view = new IntersectionObserver(([e]) => { seen = e.isIntersecting; run(); });
    size.observe(el);
    view.observe(el);
    calm.addEventListener('change', run);
    run();
    // Still, it takes a new cover's or light's colours too, once they are there.
    const again = on ? 0 : setInterval(paint, 1000);
    return () => {
      cancelAnimationFrame(frame);
      clearInterval(again);
      size.disconnect();
      view.disconnect();
      calm.removeEventListener('change', run);
    };
  }, [neural, on]);
  return neural ? html`<canvas class="dots" ref=${ref} aria-hidden="true"></canvas>` : null;
}
