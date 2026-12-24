// How things come and go in Material 3 Expressive (D16), beyond what its sheet can do by itself:
// - a page's parts and rows spring into place one after another: up and grown when going on, down
//   when going back. Its title and tabs stay where every page has them.
// - the cover tapped flies to where the next screen has it (an album's page, now playing).
// - a dialog, a menu and now playing go as they came, instead of being gone at once.
// Only transforms and opacity move, so no layout is counted and nothing is pushed; an animation is
// made once per part (never again when a row is moved), and none where less motion is asked for.
const root = document.documentElement;
const calm = matchMedia('(prefers-reduced-motion: reduce)');
const lively = () => root.dataset.look === 'material' && !calm.matches && !document.hidden;

// spring is a duration and curve of the sheet (--move, --slow), for Element.animate.
function spring(name) {
  const [, ms, easing] = getComputedStyle(root).getPropertyValue(name).trim().match(/^([\d.]+)ms\s+(.+)$/s) || [];
  return ms && { duration: Number(ms), easing };
}
function animate(el, frames, name, more) {
  const how = spring(name);
  if (!how) return null;
  try {
    return el.animate(frames, { ...how, ...more });
  } catch {
    return null; // a browser without such curves: it is there at once
  }
}

// ---- a page's parts ----
const STILL = '.page-title, .title-path, .page-head, .library-head, .library-tools, .search-field, .tabs, nav, .spinner, .stats-wait, .select-bar, .flying';
const INTO = 'section, .settings-group, .stats, .search-results, .search-group, .rankings, .trends, .album-head, .page > div';
const ROWS = '.tracks, .list, .grid, .shelf, .rank-list, .stat-tiles, .task-list, .effects, .settings .card.pad:not(.store-row):has(> .toggle-row, > .setting, > .field, > .form-grid)';
// A box around rows, not a card of its own, is gone into too (a disc of an album).
const holdsRows = (c) => !c.matches('.card') && [...c.children].some((k) => k.matches(ROWS));
const MOST = 14; // parts moved one after another; the rest come with the last
const done = new WeakSet();

function* parts(el) {
  for (const c of el.children) {
    if (c.matches(STILL)) continue;
    if (c.matches(INTO) || c.matches(ROWS) || holdsRows(c)) yield* parts(c);
    else if (!c.querySelector('.flying')) yield c; // what holds the cover on its way would take it along
  }
}

let watcher = null, until = 0;
function stop() {
  if (watcher) watcher.disconnect();
  watcher = null;
  clearTimeout(until);
  for (const ev of ['pointerdown', 'keydown', 'wheel', 'touchmove']) removeEventListener(ev, stop, true);
}
function begin(back) {
  stop();
  const content = document.getElementById('content');
  if (!content || !lively()) return;
  const old = content.querySelector('.page > *'); // the page before, not gone yet
  const from = back ? { opacity: 0, transform: 'translateY(-16px)' } : { opacity: 0, transform: 'translateY(32px) scale(.96)' };
  let n = 0, last = 0;
  const come = () => {
    const page = content.querySelector('.page');
    if (!page || (old && old.isConnected)) return;
    land(page);
    const view = content.getBoundingClientRect(), now = performance.now();
    if (now - last > 200) n = 0; // what an answer brought later comes as its own wave
    for (const el of parts(page)) {
      if (done.has(el)) continue;
      done.add(el);
      const r = el.getBoundingClientRect();
      if (!r.height || r.top > view.bottom || r.bottom < view.top) continue;
      animate(el, [from, { opacity: 1, transform: 'none' }], '--move', { delay: Math.min(n++, MOST) * 26, fill: 'backwards' });
      last = now;
    }
  };
  watcher = new MutationObserver(come);
  watcher.observe(content, { childList: true, subtree: true });
  until = setTimeout(stop, 2500);
  // Once the page is used, what comes is an answer to that, not the page arriving.
  for (const ev of ['pointerdown', 'keydown', 'wheel', 'touchmove']) addEventListener(ev, stop, true);
}
const visited = new Set();
const entry = () => (history.state && history.state.kanadeEntry) || '';
addEventListener('hashchange', () => {
  const back = visited.has(entry());
  begin(back);
  setTimeout(() => visited.add(entry()), 0); // its key is given by the router (enter), after this
});
setTimeout(() => visited.add(entry()), 1000);

// ---- a cover that flies ----
const coverOf = (img) => (img && ((img.getAttribute('src') || '').match(/\/covers\/(\d+)/) || [])[1]) || '';
let tapped = null; // the cover last tapped: { id, rect, round, at }
function keep(img) {
  const id = coverOf(img), rect = id && img.getBoundingClientRect();
  tapped = rect && rect.width ? { id, rect, round: getComputedStyle(img).borderRadius, at: performance.now() } : null;
}
addEventListener('click', (e) => {
  const on = e.target instanceof Element && e.target.closest('a[href], button, .track');
  if (on && lively()) keep(on.querySelector('img.cover'));
}, true);
function fly(img) {
  const t = tapped;
  if (!img || !t || done.has(img) || coverOf(img) !== t.id || performance.now() - t.at > 1500) return;
  done.add(img);
  const to = img.getBoundingClientRect();
  if (!to.width) return;
  tapped = null;
  const x = t.rect.left + t.rect.width / 2 - to.left - to.width / 2, y = t.rect.top + t.rect.height / 2 - to.top - to.height / 2;
  const move = animate(img, [{ transform: `translate(${x}px, ${y}px) scale(${t.rect.width / to.width}, ${t.rect.height / to.height})`, borderRadius: t.round }, { transform: 'none' }], '--slow');
  if (!move) return;
  img.classList.add('flying');
  move.onfinish = move.oncancel = () => img.classList.remove('flying');
}
const land = (page) => fly(page.querySelector('.album-head img.cover.big'));

// ---- layers: now playing, dialogs, menus ----
const scrolled = new WeakMap(); // where a layer's parts were scrolled to: gone from the page, they forget
addEventListener('scroll', (e) => {
  if (e.target instanceof Element && e.target.closest('.now-playing, .scrim')) scrolled.set(e.target, e.target.scrollTop);
}, { capture: true, passive: true });

function leave(el) {
  const box = document.createElement('div');
  box.className = 'leaving';
  box.inert = true;
  box.setAttribute('aria-hidden', 'true');
  box.append(el);
  document.body.append(box);
  for (const part of [el, ...el.querySelectorAll('*')]) if (scrolled.has(part)) part.scrollTop = scrolled.get(part);
  const end = () => box.remove();
  const how = { duration: 180, easing: 'cubic-bezier(.3, 0, .8, .15)', fill: 'forwards' };
  const what = el.matches('.now-playing') ? el : el.querySelector('.dialog, .menu');
  if (what) what.animate([{}, { opacity: 0, transform: el.matches('.now-playing') ? 'translateY(64px)' : 'scale(.94)' }], how);
  el.animate([{}, { opacity: 0 }], how).onfinish = end;
  setTimeout(end, 400);
}
const app = document.getElementById('app');
if (app) {
  new MutationObserver((list) => {
    if (!lively()) return;
    for (const m of list) {
      for (const el of m.addedNodes) {
        if (!(el instanceof Element) || !el.matches('.now-playing')) continue;
        if (!tapped) keep(document.querySelector('.player-bar img.cover')); // opened by a key, say
        fly(el.querySelector('img.np-cover'));
      }
      for (const el of m.removedNodes) {
        if (el instanceof Element && !el.isConnected && el.matches('.now-playing, .scrim, .menu-scrim')) leave(el);
      }
    }
  }).observe(app, { childList: true });
}
