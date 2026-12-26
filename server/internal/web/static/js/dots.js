import { useEffect, useRef } from '../vendor/hooks.module.js';
import { html } from './ui.js';
import { useLook } from './theme.js';

// Dots is the veil of dots on the home page's top card in Neural Expressive (D16): a fine, even cloth
// that drifts over it while a song plays. Long, shallow swells go through it: they bend its rows a
// little and make the dots they pass somewhat brighter, never so much that it looks dented. It ends
// short of the card's edge, so no dot is cut by it. It comes to rest when the song does, and stands
// still where less motion is asked for. The colour is the card's (--dots).
const GAP = 8; // px between dots
const TILT = -0.32; // the rows' slope: level ones look like stripes when they bend
const LEVELS = 24; // how many brightnesses there are: the dots of one are drawn at once

const smooth = (from, to, x) => {
  const t = Math.min(1, Math.max(0, (x - from) / (to - from)));
  return t * t * (3 - 2 * t);
};

// drawDots draws one moment (t, seconds) of the cloth, for a card of w by h pixels with corners of
// round, in the canvas's fill colour.
export function drawDots(g, w, h, t, round = 28) {
  const levels = Array.from({ length: LEVELS }, () => new Path2D());
  const cos = Math.cos(TILT), sin = Math.sin(TILT), row = (GAP * Math.sqrt(3)) / 2, reach = Math.hypot(w, h) / 2 + 2 * GAP;
  const drift = (t * 5) % GAP; // one gap on, the cloth is the same again
  for (let j = -Math.ceil(reach / row); j * row < reach; j++) {
    for (let i = -Math.ceil(reach / GAP); i * GAP < reach; i++) {
      const u = (i + (j & 1) / 2) * GAP + drift, v = j * row;
      const x = w / 2 + u * cos - v * sin, y = h / 2 + u * sin + v * cos;
      if (x < w * 0.36 || x > w + 12 || y < -12 || y > h + 12) continue;
      // Two swells cross, each hundreds of pixels long.
      const a = x * 0.0085 + y * 0.0068 + 0.9 * Math.sin(y * 0.0075 + t * 0.17) - t * 0.5;
      const b = x * 0.0046 - y * 0.0115 + 0.7 * Math.sin(x * 0.0052 - t * 0.13) + t * 0.34;
      const px = x + 8 * Math.sin(a) + 5 * Math.cos(b), py = y + 6 * Math.cos(a + 0.6) + 5 * Math.sin(b);
      const swell = smooth(0, 1, 0.5 + 0.3 * Math.sin(a + 0.4) + 0.2 * Math.sin(b + 1.1));
      // How far inside the card's edge it is, its round corners counted.
      const qx = Math.abs(px - w / 2) - w / 2 + round, qy = Math.abs(py - h / 2) - h / 2 + round;
      const inside = round - Math.hypot(Math.max(qx, 0), Math.max(qy, 0)) - Math.min(Math.max(qx, qy), 0);
      // (Clear of the words on the left.)
      const level = Math.round(LEVELS * smooth(0.4, 0.86, px / w) * smooth(5, 34, inside) * (0.26 + 0.74 * swell)) - 1;
      if (level < 0) continue;
      const r = 0.8 + 0.4 * swell;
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
  const ref = useRef(null), at = useRef(2), pace = useRef(0); // the moment shown, and how fast it goes on (0 to 1)
  useEffect(() => {
    const el = ref.current, g = el && el.getContext('2d');
    if (!g) return;
    const calm = matchMedia('(prefers-reduced-motion: reduce)');
    let w = 0, h = 0, round = 0, frame = 0, last = 0, seen = true;
    const paint = () => {
      g.fillStyle = getComputedStyle(el).color;
      g.clearRect(0, 0, w, h);
      drawDots(g, w, h, at.current, round);
    };
    const fit = () => {
      const k = Math.min(devicePixelRatio || 1, 2);
      w = el.clientWidth;
      h = el.clientHeight;
      round = parseFloat(getComputedStyle(el.parentElement).borderTopRightRadius) || 0;
      el.width = Math.round(w * k);
      el.height = Math.round(h * k);
      g.setTransform(k, 0, 0, k, 0, 0);
      paint();
    };
    const step = (now) => {
      frame = requestAnimationFrame(step);
      if (now - last < 12) return; // each frame of a 60 Hz screen, each second one of a 120 or 144 Hz one: evenly
      const s = Math.min((now - last) / 1000, 0.1); // a page back in view goes on from where it was
      last = now;
      pace.current += ((on ? 1 : 0) - pace.current) * (1 - Math.exp(-s / 0.35)); // it sets off and comes to rest softly
      if (!on && pace.current < 0.02) {
        pace.current = 0;
        cancelAnimationFrame(frame);
        return;
      }
      at.current += s * pace.current;
      paint();
    };
    const run = () => {
      cancelAnimationFrame(frame);
      last = performance.now();
      if (!seen || calm.matches) pace.current = 0;
      else if (on || pace.current) frame = requestAnimationFrame(step);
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
