import { useEffect, useLayoutEffect, useRef, useState } from '../../vendor/hooks.module.js';
import { get } from '../api.js';
import { favs, trackMenu } from '../actions.js';
import { tr } from '../i18n.js';
import { fromEntry, fromTrack, intent, playQueue, player, warmStarts } from '../player.js';
import { href, reaching } from '../router.js';
import { useStore } from '../store.js';
import { Cover, Empty, Icon, IconButton, fmtQuality, fmtTime, html, memo } from '../ui.js';

// Lists shared by the library, playlist, favorites and history pages.

// AlbumGrid shows albums as cards; with sel (useSelection), they can be selected (review #83).
export function AlbumGrid({ albums, empty = tr('還沒有專輯。到「任務」上傳音樂或加入下載。'), sel }) {
  const drawn = useParts(albums.length);
  if (!albums.length) return html`<${Empty} icon="album">${empty}<//>`;
  const keys = albums.map((a) => a.id);
  return html`<div class=${'grid' + (sel && sel.on ? ' selecting' : '')}>
    ${albums.slice(0, drawn).map((a, i) => {
      const on = sel && sel.has(a.id);
      return html`<a key=${a.id} class=${'card album-card' + (on ? ' selected' : '')} href=${href('album/' + a.id)}
        onClick=${sel && ((e) => sel.click(e, keys, i))} role=${sel && sel.on ? 'checkbox' : undefined} aria-checked=${sel && sel.on ? !!on : undefined}>
        <${Cover} id=${a.cover_id} alt="" />
        ${sel && sel.on && html`<span class="check" aria-hidden="true">${on ? html`<${Icon} name="check" size=${18} />` : ''}</span>`}
        <div class="card-text">
          <div class="title" title=${a.title}>${a.title}</div>
          <div class="sub" title=${a.album_artist || ''}>${a.album_artist || tr('未知歌手')}</div>
        </div>
      </a>`;
    })}
  </div>`;
}

// scrollParent is the nearest element that scrolls vertically.
function scrollParent(el) {
  for (let p = el.parentElement; p; p = p.parentElement) {
    const o = getComputedStyle(p).overflowY;
    if ((o === 'auto' || o === 'scroll') && p.scrollHeight > p.clientHeight) return p;
  }
  return null;
}

// LoadMore loads the next page when it scrolls into view, or when tapped: only then after one failed,
// not again and again while the button stays in view.
export function LoadMore({ onMore, busy, failed }) {
  const ref = useRef(null);
  useEffect(() => {
    const el = ref.current;
    if (!el || failed || typeof IntersectionObserver === 'undefined') return;
    // The page scrolls inside .content (the queue in its own panel), so that is where to look ahead from.
    const io = new IntersectionObserver((es) => es.some((e) => e.isIntersecting) && onMore(),
      { root: el.closest('.content') || scrollParent(el), rootMargin: '600px' });
    io.observe(el);
    return () => io.disconnect();
  }, [onMore, failed]);
  return html`<div class="actions center" ref=${ref}>
    <button class="btn tonal" disabled=${busy} onClick=${onMore}>${busy ? tr('載入中…') : failed ? tr('沒能載入，再試一次') : tr('載入更多')}</button></div>`;
}

// useDrawn is which rows of a long list are drawn (review #332): the first hundred, a hundred more
// each time the end comes near (the more element, after the list), and as many as it takes when the
// page is put back where it was. A list with a row that matters (at: the song playing in the queue)
// begins a little before it, with a button for those earlier (the before element). A list half as
// long again is drawn whole. What the list does (playing, selecting, moving) is for all its songs.
const STEP = 100;
export function useDrawn(n, at = 0) {
  const [count, setCount] = useState(STEP);
  const from = useRef(n > STEP * 1.5 ? Math.max(0, at - 10) : 0);
  const first = from.current = Math.min(from.current, Math.max(at, 0)); // the row that matters is always drawn
  const to = n - first <= count + STEP / 2 ? n : first + count;
  const left = to < n;
  const more = () => setCount((c) => c + STEP);
  useEffect(() => {
    if (!left || !reaching()) return;
    const frame = requestAnimationFrame(more);
    return () => cancelAnimationFrame(frame);
  });
  // Rows drawn before the first leave it where it is on the screen.
  const held = useRef(null); // { row, top }
  useLayoutEffect(() => {
    const h = held.current;
    held.current = null;
    const box = h && scrollParent(h.row);
    if (box) box.scrollTop += h.row.getBoundingClientRect().top - h.top;
  }, [first]);
  const earlier = (e) => {
    const row = e.currentTarget.parentElement.nextElementSibling.firstElementChild;
    held.current = { row, top: row.getBoundingClientRect().top };
    from.current = Math.max(0, first - STEP);
    setCount((c) => c + Math.min(first, STEP));
  };
  return { first, to, more: left && html`<${LoadMore} onMore=${more} />`,
    before: first > 0 && html`<div class="actions center"><button class="btn text" onClick=${earlier}>${tr('前面還有 {first} 首', { first })}</button></div>` };
}

// useParts is how many of n rows to draw now, of a list drawn whole: one that is long at once (back to
// the library with many pages loaded) is drawn a part each frame, the page answering meanwhile.
export function useParts(n) {
  const drawn = useRef(0), [, next] = useState(0);
  const to = drawn.current = Math.min(n, drawn.current + 2 * STEP);
  useEffect(() => {
    if (to >= n) return;
    const frame = requestAnimationFrame(() => next((x) => x + 1));
    return () => cancelAnimationFrame(frame);
  });
  return to;
}

// keeps is an action on a list's row that moves the row (by rows down) or takes it away (0), and with
// it the button that was pressed, e's: the keyboard then goes on from the same button of the row at
// that place, not from the top of the page.
export function keeps(e, by, act) {
  const button = e.currentTarget, row = button.closest('li'), list = row && row.parentElement;
  return () => {
    if (list) {
      const at = [...list.children].indexOf(row) + by, nth = [...row.querySelectorAll('button')].indexOf(button);
      const seen = new MutationObserver(() => {
        off();
        const on = document.activeElement;
        if (on && on !== document.body && !on.disabled) return; // it is somewhere already
        const to = list.children[Math.min(at, list.children.length - 1)];
        const all = to ? [...to.querySelectorAll('button')] : [];
        const b = all[nth] && !all[nth].disabled ? all[nth] : all.findLast((x) => !x.disabled);
        if (b) b.focus();
      });
      const late = setTimeout(() => off(), 10_000); // it failed, or changed nothing
      const off = () => {
        seen.disconnect();
        clearTimeout(late);
      };
      seen.observe(list, { childList: true });
    }
    return act();
  };
}

// useReorder drags list rows to a new place: by a row's handle with a mouse, a pen or a finger, or
// by the row itself with a mouse or a pen (a finger on a row scrolls the list). The rows stay where
// they are in the page while one is dragged: it follows the pointer and the rows it passes make
// room, so the browser keeps sending the pointer's events to it. The list scrolls while the pointer
// is held near the edge of its scrolling area. keys are the rows' keys; onReorder(from, to) runs on
// release. Escape, a canceled touch, a lost pointer or a change to the list puts the row back.
// start(e, i) goes on a handle's pointerdown, press(e, i) on a row's; lift(i) is a row's look.
// Keyboard users have the rows' move entries. The rows drawn begin at the list's row first; more can
// be drawn after them while one is dragged down to them.
export function useReorder(keys, onReorder, first = 0) {
  const [drag, setDrag] = useState(null); // { from, to, dy, h } while a row is being dragged
  const stop = useRef(null); // ends the drag under way; stop(true) drops the row where it is
  const list = keys.join('\n');
  useEffect(() => () => stop.current && stop.current(false), [list]);

  // begin drags row from, held at y0 and now at y.
  const begin = (el, pointerId, from, y0, y) => {
    const ol = el.closest('ol');
    const scroller = scrollParent(ol);
    const scrolled = () => (scroller ? scroller.scrollTop : 0);
    const top0 = scrolled();
    // Rows by where they are in the list, wherever it is scrolled and whatever room they make now.
    const measure = () => [...ol.children].map((li) => ({ top: li.offsetTop, bottom: li.offsetTop + li.offsetHeight }));
    const at = from - first; // among the rows drawn
    let boxes = measure();
    const h = boxes[at].bottom - boxes[at].top;
    let to = from;
    // A row makes room once the dragged row's middle is past its near edge: dropped over a row, the
    // dragged one takes its place.
    const place = () => {
      if (ol.children.length !== boxes.length) boxes = measure();
      const lo = boxes[0].top - boxes[at].top, hi = boxes[boxes.length - 1].bottom - boxes[at].bottom;
      const dy = Math.min(hi, Math.max(lo, y - y0 + scrolled() - top0));
      const mid = (boxes[at].top + boxes[at].bottom) / 2 + dy;
      to = dy >= 0 ? from + boxes.filter((b, k) => k > at && b.top < mid).length : from - boxes.filter((b, k) => k < at && b.bottom > mid).length;
      setDrag({ from, to, dy, h });
    };
    const edge = setInterval(() => {
      if (!scroller) return;
      const r = scroller.getBoundingClientRect();
      const by = y < r.top + 56 ? -14 : y > r.bottom - 56 ? 14 : 0;
      if (by) {
        scroller.scrollTop += by;
        place();
      }
    }, 16);
    const mine = (f) => (ev) => ev.pointerId === pointerId && f(ev);
    const move = mine((ev) => {
      y = ev.clientY;
      place();
    });
    const up = mine(() => end(true));
    const cancel = mine(() => end(false));
    const key = (ev) => {
      if (ev.key !== 'Escape') return;
      ev.stopPropagation(); // it ends the drag, not what the list is in (the player's page, a dialog)
      end(false);
    };
    const end = (drop) => {
      stop.current = null;
      clearInterval(edge);
      removeEventListener('pointermove', move, true);
      removeEventListener('pointerup', up, true);
      removeEventListener('pointercancel', cancel, true);
      removeEventListener('keydown', key, true);
      el.removeEventListener('lostpointercapture', cancel);
      setDrag(null);
      if (drop && to !== from) onReorder(from, to);
    };
    stop.current = end;
    addEventListener('pointermove', move, true);
    addEventListener('pointerup', up, true);
    addEventListener('pointercancel', cancel, true);
    addEventListener('keydown', key, true);
    try {
      el.setPointerCapture(pointerId);
      el.addEventListener('lostpointercapture', cancel);
    } catch { /* the pointer is already up: the window's listeners still end the drag */ }
    place();
  };

  const start = (e, from) => {
    if ((e.pointerType === 'mouse' && e.button !== 0) || stop.current) return;
    e.preventDefault();
    begin(e.currentTarget, e.pointerId, from, e.clientY, e.clientY);
  };

  // A row held and moved a few pixels starts dragging; the click its release makes does not play it.
  const press = (e, from) => {
    if (e.pointerType === 'touch' || e.button !== 0 || stop.current) return;
    const el = e.currentTarget, x0 = e.clientX, y0 = e.clientY, id = e.pointerId;
    const move = (ev) => {
      if (ev.pointerId !== id || Math.hypot(ev.clientX - x0, ev.clientY - y0) < 6) return;
      off();
      getSelection().removeAllRanges();
      addEventListener('pointerup', released, true);
      begin(el, id, from, y0, ev.clientY);
    };
    const released = (ev) => {
      if (ev.pointerId !== id) return;
      removeEventListener('pointerup', released, true);
      addEventListener('click', swallow, true); // the click comes right after, in the same task
      setTimeout(() => removeEventListener('click', swallow, true), 0);
    };
    const swallow = (ev) => {
      ev.stopPropagation();
      ev.preventDefault();
    };
    const off = () => {
      removeEventListener('pointermove', move, true);
      removeEventListener('pointerup', off, true);
      removeEventListener('pointercancel', off, true);
    };
    addEventListener('pointermove', move, true);
    addEventListener('pointerup', off, true);
    addEventListener('pointercancel', off, true);
  };

  const lift = (i) => {
    if (!drag) return {};
    const { from, to, dy, h } = drag;
    if (i === from) return { class: 'lifted', style: `transform: translateY(${dy}px)` };
    const by = from < to && i > from && i <= to ? -h : to < from && i >= to && i < from ? h : 0;
    return { style: by ? `transform: translateY(${by}px)` : '' };
  };
  return { drag, start, press, lift };
}

// DragHandle is the grip a row is dragged by.
export const DragHandle = ({ onStart, label = tr('拖曳排序') }) => html`<span class="drag-handle" role="button" aria-label=${label}
  title=${label} onPointerDown=${onStart}><${Icon} name="drag" /></span>`;

// TrackList plays the whole list starting from the row that was tapped; with queue (the whole
// album when this list is one disc of it) that list plays instead, from the tapped song. menuExtra(item,
// i) adds entries to a row's menu; onReorder(from, to) turns on drag handles.
// With sel (useSelection), rows can be selected by selKey(item) (the song's ID unless given; the
// entry's on an album page), and a click checks a row instead of playing it (review #83). A right
// click opens a row's menu. hideArtist: the artist whose page this is, not said again on each row
// it is the artist of (review 2.7).
// whole: the page loads the list part by part itself; else a long one is drawn so (useDrawn).
// warm: the songs are likely to be played from here (an album, a playlist): the server reads ahead
// the starts of the first ones (warmStarts).
export function TrackList({ items, queue, showNumber, showAlbum, menuExtra, onReorder, meta, sel, selKey = (it) => it.trackId, hideArtist, warm, whole }) {
  const warmKey = warm ? items.slice(0, 24).map((it) => it.assetId).join(',') : '';
  useEffect(() => { if (warmKey) warmStarts(items.slice(0, 24)); }, [warmKey]);
  const key = (it, i) => it.key || it.assetId + '-' + i;
  const { drag, start, press, lift } = useReorder(items.map(key), onReorder);
  const drawn = useDrawn(whole ? 0 : items.length), parts = useParts(whole ? items.length : 0);
  const keys = sel ? items.map(selKey) : [];
  const selecting = !!(sel && sel.on);
  // What the rows do, by their place in the list: the same object, so a row is drawn again only when
  // what it shows changes.
  const act = useRef({}).current;
  Object.assign(act, {
    start, press, meta,
    select: (e, i) => sel.click(e, keys, i),
    play: (e, i) => {
      if (sel && sel.click(e, keys, i)) return;
      queue ? playQueue(queue, Math.max(queue.indexOf(items[i]), 0)) : playQueue(items, i);
    },
    menu: (e, i) => trackMenu(e, items[i], menuExtra ? menuExtra(items[i], i, e) : []),
  });

  return html`<ol class=${'tracks' + (drag ? ' dragging' : '') + (selecting ? ' selecting' : '')}>
    ${items.slice(0, whole ? parts : drawn.to).map((it, i) => html`<li key=${key(it, i)} ...${lift(i)}>
      <${TrackRow} it=${it} i=${i} act=${act} selecting=${selecting} selected=${!!(sel && sel.has(keys[i]))} drags=${!!onReorder}
        numbered=${!!showNumber} album=${!!showAlbum} hideArtist=${hideArtist} />
    </li>`)}
  </ol>${drawn.more}`;
}

// TrackRow follows by itself whether its song is the one playing and a favourite: another song
// starting draws two rows again, not the list.
const TrackRow = memo(({ it, i, act, selecting, selected, drags, numbered, album, hideArtist }) => {
  const playing = useStore(player, (s) => s.queue[s.index]?.assetId === it.assetId);
  const fav = useStore(favs, (s) => s.tracks.has(it.trackId));
  return html`<div class=${'track' + (playing ? ' current' : '') + (selected ? ' selected' : '')}>
    ${selecting && html`<input type="checkbox" class="row-check" checked=${selected} aria-label=${tr('選取「{title}」', { title: it.title })}
      onClick=${(e) => act.select(e, i)} />`}
    ${drags && !selecting && html`<${DragHandle} onStart=${(e) => act.start(e, i)} />`}
    <button class="track-main" onPointerDown=${drags ? (e) => act.press(e, i) : undefined} onClick=${(e) => act.play(e, i)}
      onContextMenu=${(e) => act.menu(e, i)} aria-pressed=${selecting ? selected : undefined}>
      ${numbered ? html`<span class="num">${it.number || ''}</span>` : html`<${Cover} id=${it.coverId} size=${96} className="thumb" />`}
      <span class="track-text">
        <span class="title">${it.title}</span>
        <span class="sub">${it.tags && it.tags.map((t) => html`<span class="track-tag" title=${t.title}>${t.label}</span>`)}${[hideArtist && it.artist === hideArtist ? '' : it.artist || tr('未知歌手'), album && it.album].filter(Boolean).join(' · ')}</span>
      </span>
      <span class="meta">${act.meta ? act.meta(it) : html`<span class="quality">${fmtQuality(it.asset)}</span><span>${fmtTime(it.durationMs)}</span>`}</span>
    </button>
    ${fav && html`<span class="fav-mark" title=${tr('已收藏')}><${Icon} name="favorite" size=${16} /></span>`}
    <${IconButton} icon="more" label=${tr('更多')} className="row-more" onClick=${(e) => act.menu(e, i)} />
  </div>`;
});

// playInAlbum plays a track inside the album it came from, so the queue continues with the album.
// position_ms resumes a half-heard track; finished moves on to the next one (the album's start
// after its last track). Another queue played while the album is read is left playing; paused
// meanwhile, the album is only queued (intent).
export async function playInAlbum(item) {
  const asked = intent();
  if (item.album_id) {
    try {
      const a = await get('/albums/' + item.album_id);
      if (asked.stale()) return;
      const items = a.entries.map((e) => fromEntry(e, a));
      const i = items.findIndex((q) => q.assetId === item.asset.id);
      if (i >= 0 && item.finished) return playQueue(items, i + 1 < items.length ? i + 1 : 0, !asked.held());
      if (i >= 0) {
        items[i] = { ...items[i], resumeMs: item.position_ms || 0 };
        return playQueue(items, i, !asked.held());
      }
    } catch { /* fall back to the single track */ }
    if (asked.stale()) return;
  }
  playQueue([{ ...fromTrack(item), resumeMs: item.finished ? 0 : item.position_ms || 0 }], 0, !asked.held());
}
