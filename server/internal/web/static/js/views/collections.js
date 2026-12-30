import { useRef, useState } from '../../vendor/hooks.module.js';
import { api, get, inTurn, post } from '../api.js';
import { addToPlaylist } from '../actions.js';
import { fmtClock, fmtDate, tr } from '../i18n.js';
import { enqueue, fromTrack, playNext, playQueue, shuffled } from '../player.js';
import { go, href } from '../router.js';
import { Cover, Dialog, Empty, ErrorBox, Icon, IconButton, Spinner, fmtTime, html, openMenu, showDialog, toast, useLoad } from '../ui.js';
import { AlbumGrid, TrackList, keeps, playInAlbum } from './common.js';
import { AlbumActions, SongActions } from './batch.js';
import { SelectBar, SelectToggle, useSelection } from '../selection.js';
import { CHANGED, GONE, confirmDialog, stale, useLibRev } from './organize.js';
import { SmartActions, describe, editSmart, newSmart, saveAsPlain, useRuleNames } from './smart.js';

// Playlists, favorites and play history (P2-1).

function NameDialog({ title, initial = '', action, onSubmit, close }) {
  const [name, setName] = useState(initial);
  const [busy, setBusy] = useState(false);
  const submit = async (e) => {
    e.preventDefault();
    if (!name.trim()) return;
    setBusy(true);
    try {
      await onSubmit(name.trim());
      close();
    } catch (err) {
      toast(err.message, 'error');
      setBusy(false);
    }
  };
  return html`<${Dialog} title=${title} onClose=${close}>
    <form onSubmit=${submit}>
      <label class="field">${tr('名稱')}<input value=${name} maxlength="200" autofocus onInput=${(e) => setName(e.target.value)} /></label>
      <div class="dialog-actions">
        <button type="button" class="btn text" onClick=${close}>${tr('取消')}</button>
        <button class="btn filled" disabled=${busy || !name.trim()}>${action}</button>
      </div>
    </form>
  <//>`;
}

function newPlaylist() {
  showDialog((close) => html`<${NameDialog} title=${tr('新增歌單')} action=${tr('建立')} close=${close}
    onSubmit=${async (name) => go('playlist/' + (await post('/playlists', { name })).id)} />`);
}

export function PlaylistsTab({ lists }) {
  return html`<div class="actions"><button class="btn tonal" onClick=${newPlaylist}><${Icon} name="add" />${tr('新增歌單')}</button>
      <button class="btn tonal" onClick=${newSmart}><${Icon} name="shuffle" />${tr('新增智慧歌單')}</button></div>
    ${lists.length === 0
      ? html`<${Empty} icon="queue">${tr('還沒有歌單。在歌曲的「更多」選單選「加入歌單」，或按上面的按鈕建立。')}<//>`
      : html`<div class="grid">${lists.map((p) => html`<a key=${p.id} class="card album-card" href=${href('playlist/' + p.id)}>
          <${Cover} id=${p.cover_id} alt="" />
          <div class="card-text"><div class="title" title=${p.name}>${p.name}</div><div class="sub">${p.smart ? tr('智慧歌單 · {n} 首', { n: p.tracks }) : tr('{n} 首', { n: p.tracks })}</div></div>
        </a>`)}</div>`}`;
}

export function FavoritesTab({ data }) {
  const items = data.tracks.map(fromTrack);
  const albums = useSelection('favorite-albums');
  const songs = useSelection('favorite-songs');
  if (!items.length && !data.albums.length) {
    return html`<${Empty} icon="favoriteOff">${tr('還沒有收藏。在歌曲的「更多」選單或專輯頁按愛心收藏。')}<//>`;
  }
  return html`
    ${data.albums.length > 0 && html`<div class="section-head"><h2 class="section-title">${tr('專輯')}</h2>
      <div class="actions tight"><${SelectToggle} sel=${albums} /></div></div>
      <${AlbumGrid} albums=${data.albums} sel=${albums} />`}
    ${items.length > 0 && html`<div class="section-head"><h2 class="section-title">${tr('歌曲')} <span class="sub">${tr('{n} 首', { n: items.length })}</span></h2>
      <div class="actions tight">
        <button class="btn tonal" onClick=${() => playQueue(items, 0)}><${Icon} name="play" />${tr('播放')}</button>
        <${IconButton} icon="shuffle" label=${tr('隨機播放')} onClick=${() => playQueue(shuffled(items), 0)} />
        <${SelectToggle} sel=${songs} />
      </div></div>
      <${TrackList} items=${items} showAlbum sel=${songs} warm />`}
    <${SelectBar} sel=${albums} kind="albums" loaded=${data.albums.map((a) => a.id)} items=${data.albums}><${AlbumActions} sel=${albums} /><//>
    <${SelectBar} sel=${songs} kind="tracks" loaded=${items.map((it) => it.trackId)} items=${items}><${SongActions} sel=${songs} /><//>`;
}

// deletePlaylist asks, and deletes the playlist as it was shown: changed since, on another device say,
// it stays, and is shown as it is now (review #343).
const deletePlaylist = (p, reload, said) => confirmDialog(() => ({
  ...said(), action: tr('刪除'), danger: true,
  onConfirm: async () => {
    const r = await api('DELETE', `/playlists/${p.id}?updated_at=${p.updated_at}`).catch(stale);
    if (r === CHANGED) {
      reload();
      const now = await get('/playlists/' + p.id);
      return toast(tr('歌單剛才有變動，這次沒有刪除。現在是「{name}」，有 {n} 首；確定要刪除請再按一次。', { name: now.name, n: now.tracks }), 'error');
    }
    toast(r === GONE ? tr('「{name}」已經不在了（在別處刪除了）', { name: p.name }) : tr('已刪除「{name}」', { name: p.name }));
    go('me/playlists');
  },
}));

// The order last asked for of each playlist, and the entries taken out of them here: an order not
// sent yet is left out when a later one says it all, and does not name what is gone (review #342).
const lastOrder = new Map();
const takenOut = new Set();

export function Playlist({ id }) {
  const rev = useLibRev();
  const pl = useLoad(() => get('/playlists/' + id), [id], rev, 'playlist/' + id);
  const [order, setOrder] = useState(null); // the order made here ({ ids, until }), shown while it is saved
  const loaded = useRef(null);
  loaded.current = pl.data;
  const names = useRuleNames(pl.data && pl.data.rules);
  if (pl.loading && !pl.data) return html`<${Spinner} />`;
  if (pl.error) return html`<${ErrorBox} error=${pl.error} onRetry=${pl.reload} />`;
  const p = pl.data;
  if (p.smart) return html`<${SmartPlaylist} p=${p} names=${names} reload=${pl.reload} />`;
  const byId = new Map(p.items.map((it) => [it.item_id, it]));
  // An order made here stays in use while it still names exactly the loaded items, so the list does
  // not jump back while it is saved and read again; then the server's is shown (until: what was loaded
  // when it was saved).
  const ours = order && (!order.until || order.until === p) && order.ids.length === byId.size && order.ids.every((i) => byId.has(i));
  const current = ours ? order.ids : p.items.map((it) => it.item_id);
  const rows = current.map((i) => byId.get(i));
  const items = rows.map((it) => ({ ...fromTrack(it), key: 'p' + it.item_id, itemId: it.item_id }));

  const saveOrder = async (ids) => {
    lastOrder.set(id, ids);
    const last = () => lastOrder.get(id) === ids;
    setOrder({ ids });
    try {
      await inTurn('playlist/' + id, () => last() && api('PUT', `/playlists/${id}/order`, { items: ids.filter((i) => !takenOut.has(i)) }, { timeout: 30_000 }));
      if (!last()) return; // the later one goes on
    } catch (e) {
      if (!last()) return;
      toast(e.message, 'error');
      setOrder(null);
    }
    lastOrder.delete(id);
    setOrder((o) => o && { ...o, until: loaded.current });
    pl.reload();
  };
  const reorder = (from, to) => {
    const ids = rows.map((it) => it.item_id);
    ids.splice(to, 0, ...ids.splice(from, 1));
    saveOrder(ids);
  };
  const remove = async (item) => {
    try {
      await inTurn('playlist/' + id, () => api('DELETE', `/playlists/${id}/items/${item.itemId}`, undefined, { timeout: 30_000 }));
      takenOut.add(item.itemId);
      toast(tr('已從歌單移除「{title}」', { title: item.title }));
      pl.reload();
    } catch (e) {
      toast(e.message, 'error');
    }
  };
  const rename = () => showDialog((close) => html`<${NameDialog} title=${tr('重新命名歌單')} action=${tr('儲存')} initial=${p.name} close=${close}
    onSubmit=${async (name) => { await api('PATCH', '/playlists/' + id, { name, description: p.description }); pl.reload(); }} />`);
  const destroy = () => deletePlaylist(p, pl.reload, () => ({ title: tr('刪除歌單'),
    children: html`<p>${tr('要刪除「{name}」嗎？歌單裡的歌曲不會從曲庫刪除。', { name: p.name })}</p>` }));

  return html`<section>
    <header class="album-head">
      <${Cover} id=${p.cover_id} size=${600} alt=${p.name} className="big" />
      <div class="album-info">
        <div class="album-titles">
          <div class="overline">${tr('歌單##one')}</div>
          <h1>${p.name}</h1>
          ${p.description && html`<div class="sub">${p.description}</div>`}
          <div class="sub">${tr('{tracks} 首 · {duration_ms}', { tracks: p.tracks, duration_ms: fmtTime(p.duration_ms) })}</div>
        </div>
        <div class="actions">
          <button class="btn filled" disabled=${!items.length} onClick=${() => playQueue(items, 0)}><${Icon} name="play" />${tr('播放')}</button>
          <button class="btn tonal" disabled=${!items.length} onClick=${() => playQueue(shuffled(items), 0)}><${Icon} name="shuffle" />${tr('隨機播放')}</button>
          <${IconButton} icon="more" label=${tr('更多')} onClick=${(e) => openMenu(e, [
            items.length && { icon: 'playNext', label: tr('下一首播放'), onClick: () => playNext(items) },
            items.length && { icon: 'queue', label: tr('加入佇列'), onClick: () => enqueue(items) },
            items.length && { icon: 'playlistAdd', label: tr('加入其他歌單…'), onClick: () => addToPlaylist(items) },
            { icon: 'edit', label: tr('重新命名'), onClick: rename },
            { icon: 'delete', label: tr('刪除歌單'), onClick: destroy },
          ])} />
        </div>
      </div>
    </header>
    ${items.length === 0
      ? html`<${Empty} icon="queue">${tr('歌單是空的。在歌曲的「更多」選單選「加入歌單」。')}<//>`
      : html`<${TrackList} items=${items} showAlbum warm onReorder=${reorder} menuExtra=${(it, i, e) => [
          i > 0 && { icon: 'up', label: tr('上移'), onClick: keeps(e, -1, () => reorder(i, i - 1)) },
          i < items.length - 1 && { icon: 'down', label: tr('下移'), onClick: keeps(e, 1, () => reorder(i, i + 1)) },
          { icon: 'delete', label: tr('從歌單移除'), onClick: keeps(e, 0, () => remove(it)) },
        ]} />`}
  </section>`;
}

// SmartPlaylist shows what a smart playlist picks now (review #96), to play as it is or on and on.
function SmartPlaylist({ p, names, reload }) {
  const items = p.items.map((it, i) => ({ ...fromTrack(it), key: 's' + it.id + ':' + i }));
  const rename = () => showDialog((close) => html`<${NameDialog} title=${tr('重新命名歌單')} action=${tr('儲存')} initial=${p.name} close=${close}
    onSubmit=${async (name) => { await api('PATCH', '/playlists/' + p.id, { name, description: p.description }); reload(); }} />`);
  const destroy = () => deletePlaylist(p, reload, () => ({ title: tr('刪除智慧歌單'),
    children: html`<p>${tr('只刪除這個智慧歌單的條件；曲庫裡的歌曲都不受影響。')}</p>` }));
  return html`<section>
    <header class="album-head">
      <${Cover} id=${p.cover_id} size=${600} alt=${p.name} className="big" />
      <div class="album-info">
        <div class="album-titles">
          <div class="overline">${tr('智慧歌單')}</div>
          <h1>${p.name}</h1>
          <div class="sub">${describe(p.rules, names)}</div>
          <div class="sub">${tr('{tracks} 首 · {duration_ms}{matches}', { tracks: p.tracks, duration_ms: fmtTime(p.duration_ms), matches: p.matches > p.tracks ? tr('（符合條件的有 {matches} 首）', { matches: p.matches }) : '' })}</div>
        </div>
        <div class="actions">
          <${SmartActions} p=${p} items=${items} />
          <${IconButton} icon="more" label=${tr('更多')} onClick=${(e) => openMenu(e, [
            { icon: 'edit', label: tr('編輯條件…'), onClick: () => editSmart(p) },
            items.length && { icon: 'playlistAdd', label: tr('另存為一般歌單'), onClick: () => saveAsPlain(p, items) },
            items.length && { icon: 'queue', label: tr('加入佇列'), onClick: () => enqueue(items) },
            { icon: 'edit', label: tr('重新命名'), onClick: rename },
            { icon: 'delete', label: tr('刪除智慧歌單'), onClick: destroy },
          ])} />
        </div>
      </div>
    </header>
    <p class="hint">${tr('內容依條件即時挑選：曲庫、分類、收藏或聆聽紀錄改變後，重新開啟就會更新。「依條件一直播」每次接歌都重新挑，不重複最近播過的歌。')}</p>
    ${items.length === 0 ? html`<${Empty} icon="queue">${tr('目前沒有符合條件的歌。')}<//>` : html`<${TrackList} items=${items} showAlbum warm />`}
  </section>`;
}

// ---- history ----

const dayLabel = (ms) => {
  const d = new Date(ms), today = new Date();
  const start = (x) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
  const days = Math.round((start(today) - start(d)) / 86400000);
  if (days === 0) return tr('今天');
  if (days === 1) return tr('昨天');
  return fmtDate(d, { month: 'long', day: 'numeric', weekday: 'short', year: d.getFullYear() === today.getFullYear() ? undefined : 'numeric' });
};
const clock = (ms) => fmtClock(ms, { hour: '2-digit', minute: '2-digit' });

// HistoryTab is the history tab of "my" page (review #190).
export function HistoryTab() {
  const rev = useLibRev();
  const top = useLoad(() => get('/history/top?days=30'), [], rev, 'history:top');
  const [pages, setPages] = useState([]);
  const first = useLoad(() => get('/history?limit=50'), [], rev, 'history');
  const [more, setMore] = useState({ busy: false, done: false });
  const list = [...(first.data || []), ...pages.flat()];

  const loadMore = async () => {
    setMore({ busy: true, done: false });
    try {
      const last = list[list.length - 1];
      const next = await get(`/history?limit=50&before=${last.updated_at}&before_id=${last.play_id}`);
      setPages((p) => [...p, next]);
      setMore({ busy: false, done: next.length < 50 });
    } catch (e) {
      toast(e.message, 'error');
      setMore({ busy: false, done: false });
    }
  };

  const topItems = (top.data || []).slice(0, 10).map((t) => ({ ...fromTrack(t), plays: t.plays, key: 't' + t.id }));
  let lastDay = '';
  return html`
    ${topItems.length > 0 && html`<h2 class="section-title">${tr('最近 30 天最常播放')}</h2>
      <${TrackList} items=${topItems} showAlbum meta=${(it) => html`<span>${tr('{plays} 次', { plays: it.plays })}</span>`} />`}
    <h2 class="section-title">${tr('最近播放')}</h2>
    ${first.loading && !first.data ? html`<${Spinner} />` : html`<${ErrorBox} error=${first.error} onRetry=${first.reload} />`}
    ${first.data && !list.length && html`<${Empty} icon="history">${tr('還沒有播放記錄。')}<//>`}
    <ul class="list">${list.map((h) => {
      const day = dayLabel(h.updated_at);
      const head = day !== lastDay;
      lastDay = day;
      return html`<li key=${h.play_id}>
        ${head && html`<div class="day-head">${day}</div>`}
        <button class="row plain wide" onClick=${() => playInAlbum({ ...h, position_ms: 0, finished: false })}>
          <${Cover} id=${h.cover_id} size=${96} className="thumb" />
          <span class="grow track-text"><span class="title">${h.title}</span>
            <span class="sub">${[h.artist || tr('未知歌手'), h.album].filter(Boolean).join(' · ')}</span></span>
          <span class="sub">${clock(h.updated_at)}</span>
        </button></li>`;
    })}</ul>
    ${first.data && list.length >= 50 && !more.done && html`<div class="actions center">
      <button class="btn tonal" disabled=${more.busy} onClick=${loadMore}>${tr('載入更多')}</button></div>`}`;
}
