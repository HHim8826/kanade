import { useCallback, useEffect, useRef, useState } from '../../vendor/hooks.module.js';
import { get } from '../api.js';
import { addToPlaylist, toggleFav, useFav } from '../actions.js';
import { clock, enqueue, fromEntry, fromTrack, playLibraryShuffle, playNext, playQueue, player, randomAlbum, shuffled, toggle } from '../player.js';
import { driveOnly, places } from '../places.js';
import { go, href, keepInAddress, parseHash } from '../router.js';
import { useStore } from '../store.js';
import { usePageTitle } from '../site.js';
import { control } from '../remote.js';
import { useLook } from '../theme.js';
import { Dots } from '../dots.js';
import { tr, words } from '../i18n.js';
import { Cover, Empty, ErrorBox, Icon, IconButton, PlayButton, SeekLine, Shape, Spinner, Tabs, fmtBytes, fmtTime, html, openMenu, showDialog, toast, useLoad } from '../ui.js';
import { AlbumActions, Categorize, SongActions, editSections } from './batch.js';
import { CategoriesTab } from './categories.js';
import { WorkImage, WorksTab, bindSubject, linkWorks, trackWorks, useTags } from './works.js';
import { SubjectChips } from './bangumi.js';
import { SelectBar, SelectToggle, useSelection } from '../selection.js';
import { AlbumGrid, LoadMore, TrackList, playInAlbum, useParts } from './common.js';
import { addDownload } from './tasks.js';
import { viewCover } from './coverview.js';
import { moveFiles } from './moves.js';
import { vocalsBatch } from './vocals.js';
import { openTab } from './player.js';
import { AlbumGallery, openGallery, uploadImages } from './gallery.js';
import { changeCover, editAlbum, editArtistAliases, folderAlbums, mergeArtist, identifyAlbum, mergeAlbum, removeAlbum, removeFromAlbum, renameArtist,
  restoreAlbum, splitAlbum, useLibRev, vgmdbAlbum } from './organize.js';

// Albums in one horizontally scrolling row (home page shelves).
function Shelf({ title, albums, more }) {
  if (!albums || !albums.length) return null;
  return html`<div class="section-head"><h2 class="section-title">${title}</h2>${more}</div>
    <div class="shelf">${albums.map((a) => html`<a key=${a.id} class="card album-card" href=${href('album/' + a.id)}>
      <${Cover} id=${a.cover_id} alt="" />
      <div class="card-text"><div class="title" title=${a.title}>${a.title}</div><div class="sub" title=${a.album_artist || ''}>${a.sub || a.album_artist || tr('未知歌手')}</div></div>
    </a>`)}</div>`;
}

// The top card: what is playing in this tab, or else the latest playback, from any device.
// Who and from where, under a song's name: an album called as the song is not said twice.
const plain = (s) => (s || '').trim().toLowerCase();
const byline = (title, artist, album) => [artist, plain(title) !== plain(album) && album].filter(Boolean).join(' · ');

function NowCard() {
  const s = useStore(player);
  const item = s.queue[s.index];
  const on = s.playing || s.buffering;
  return html`<div class=${'card resume-card' + (on ? ' playing' : '')}>
    <${HeroShapes} />
    <${Dots} on=${s.playing && !s.nowPlayingOpen} />
    <button class="resume-open" onClick=${() => player.set({ nowPlayingOpen: true })} aria-label=${tr('開啟正在播放')}>
      <${Cover} id=${item.coverId} size=${300} className="resume-cover" />
      <span class="resume-text">
        <span class="overline">${on ? tr('正在播放') : tr('已暫停')}</span>
        <span class="title">${item.title}</span>
        <span class="sub">${byline(item.title, item.artist, item.album)}</span>
        <${NowProgress} duration=${s.duration} on=${s.playing} />
      </span>
    </button>
    <${PlayButton} on=${s.playing} size=${28} onClick=${toggle} />
  </div>`;
}

// NowProgress follows the clock by itself, so the card is not drawn again every tick (review #158).
function NowProgress({ duration, on }) {
  const time = useStore(clock, (c) => c.time);
  return html`<${CardProgress} position=${time} duration=${duration} on=${on} />
    <span class="sub">${fmtTime(time * 1000)} / ${fmtTime(duration * 1000)}</span>`;
}

// CardProgress is the top card's line: the classic look's is a plain one.
function CardProgress({ position, duration, on }) {
  return useLook() === 'classic' ? html`<${ProgressLine} position=${position} duration=${duration} />`
    : html`<${SeekLine} pct=${part(position, duration)} on=${on} className="shown" />`;
}

// HeroShapes are what stands behind the top card's words: they turn while it plays.
const HeroShapes = () => html`<${Shape} className="turning" /><${Shape} lobes=${4} depth=${0.1} className="turning back" />`;

function LastPlayedCard({ item }) {
  const dur = item.asset.duration_ms;
  const action = !item.finished ? (item.kind === 'spoken' ? tr('繼續收聽') : tr('繼續播放')) : item.album_id ? tr('播放下一首') : tr('重新播放');
  return html`<div class="card resume-card">
    <${HeroShapes} />
    <${Dots} />
    <${Cover} id=${item.cover_id} size=${300} className="resume-cover" />
    <div class="resume-text">
      <div class="overline">${item.finished ? tr('上次聽完') : action}</div>
      <div class="title">${item.title}</div>
      <div class="sub">${byline(item.title, item.artist, item.album)}</div>
      <${CardProgress} position=${item.finished ? dur : item.position_ms} duration=${dur} />
      <div class="sub">${item.finished ? fmtTime(dur) : `${fmtTime(item.position_ms)} / ${fmtTime(dur)}`}</div>
    </div>
    <${IconButton} icon=${item.finished && item.album_id ? 'next' : 'play'} label=${action} filled size=${28} className="play" onClick=${() => playInAlbum(item)} />
  </div>`;
}

async function playRandomAlbum() {
  // Stopped and cleared, another queue begun, or a device begun or ceased to be controlled while it
  // is picked: dropped; paused: queued, not played (reviews #297, #312). A device controlled picks
  // it itself, and says which.
  try {
    const a = await randomAlbum(); // stay on this page; the album is a tap away in the player
    if (a) toast(a.held ? tr('已排入「{title}」，按播放開始', { title: a.title }) : tr('正在播放：{title}', { title: a.title }), 'info', { label: tr('前往專輯'), onClick: () => go('album/' + a.id) });
  } catch (e) {
    toast(e.status === 404 ? tr('曲庫還沒有專輯') : e.message, 'error');
  }
}

const part = (position, duration) => (duration ? Math.min(position / duration, 1) * 100 : 0);

function ProgressLine({ position, duration }) {
  return html`<div class="progress thin"><div style=${{ width: part(position, duration) + '%' }}></div></div>`;
}

const downloadLabels = words({ metadata: '取得清單', selecting: '等待選檔', queued: '排隊', downloading: '下載中', paused: '已暫停', seeding: '做種中' });

export function Home() {
  const home = useLoad(() => get('/home'), [], undefined, 'home');
  const d = home.data;
  const local = useStore(player, (s) => s.queue[s.index]); // re-renders on track change, not on every tick
  // Controlling another device (review #138): what is paused here is not what the buttons play.
  const live = useStore(control, (c) => !c.target) ? local : null;
  const busy = d && (Object.keys(d.tasks.downloads).length > 0 || d.tasks.importing > 0);
  const att = d && d.attention;
  useStore(places, (v) => v.stores.length); // how a missing file is worded
  const empty = d && !d.recently_added.length;
  // The track in the top card is not repeated in the drama list below it. The card waits for the
  // page's data like everything else, though the player is back at once after a reload.
  const shown = live ? live.assetId : d && d.continue ? d.continue.asset.id : 0;
  const spoken = d ? d.spoken.filter((t) => t.asset.id !== shown) : [];
  return html`<section>
    <div class="page-head">
      <h1 class="page-title">${tr('首頁')}</h1>
      ${d && !empty && html`<div class="actions">
        <button class="btn tonal" onClick=${() => playLibraryShuffle()}><${Icon} name="shuffle" />${tr('全曲庫隨機播放')}</button>
        <button class="btn tonal" onClick=${playRandomAlbum}><${Icon} name="album" />${tr('隨便聽一張')}</button>
      </div>`}
    </div>
    ${home.loading && !d ? html`<${Spinner} />` : html`<${ErrorBox} error=${home.error} onRetry=${home.reload} />`}
    ${(d || home.error) && (live ? html`<${NowCard} />` : d && d.continue && html`<${LastPlayedCard} item=${d.continue} />`)}
    ${(busy || (att && att.failed_imports > 0)) && html`<a class="card summary-card" href=${href('tasks')}>
      <${Icon} name="tasks" />
      <span class="grow">
        ${Object.entries(d.tasks.downloads).map(([k, n]) => html`<span class="pill">${downloadLabels[k] || k} ${n}</span>`)}
        ${d.tasks.importing > 0 && html`<span class="pill">${tr('匯入中 {importing}', { importing: d.tasks.importing })}</span>`}
        ${att.failed_imports > 0 && html`<span class="pill warn">${tr('匯入失敗 {failed_imports}', { failed_imports: att.failed_imports })}</span>`}
      </span>
      <span class="sub">${tr('任務 ›')}</span>
    </a>`}
    ${empty && html`<${Empty} icon="library">${tr('曲庫還是空的，先加入一些音樂吧。')}
      <div class="actions center">
        <a class="btn filled" href=${href('upload')}><${Icon} name="upload" />${tr('上傳音樂')}</a>
        <button class="btn tonal" onClick=${addDownload}><${Icon} name="download" />${tr('新增下載')}</button>
      </div><//>`}
    ${d && html`<${Shelf} title=${tr('最近播放')} albums=${d.recently_played}
      more=${html`<a class="btn text" href=${href('me/history')}><${Icon} name="history" />${tr('播放記錄')}</a>`} />`}
    ${spoken.length > 0 && html`<h2 class="section-title">${tr('未聽完的廣播劇')}</h2>
      <ul class="list spoken-list">${spoken.map((t) => html`<li key=${t.id}><button class="row plain wide spoken-row" onClick=${() => playInAlbum(t)}>
        <${Cover} id=${t.cover_id} size=${96} className="thumb" />
        <span class="track-text"><span class="title">${t.title}</span>
          <span class=${'sub' + (t.album || t.artist ? '' : ' missing')}>${t.album || t.artist || tr('沒有專輯')}</span>
          <${ProgressLine} position=${t.position_ms} duration=${t.asset.duration_ms} /></span>
        <span class="sub left">${tr('剩 {max}', { max: fmtTime(Math.max(t.asset.duration_ms - t.position_ms, 0)) })}</span>
      </button></li>`)}</ul>`}
    ${d && html`<${Shelf} title=${tr('最近加入')} albums=${d.recently_added} />`}
    ${att && (att.without_album > 0 || att.unknown_artist > 0 || att.missing > 0) && html`<h2 class="section-title">${tr('待整理')}</h2>
      <a class="card summary-card" href=${href('organize')}>
        <${Icon} name="note" />
        <span class="grow">
          ${att.without_album > 0 && html`<span class="pill">${tr('沒有專輯的歌曲 {without_album}', { without_album: att.without_album })}</span>`}
          ${att.unknown_artist > 0 && html`<span class="pill">${tr('沒有歌手 {unknown_artist}', { unknown_artist: att.unknown_artist })}</span>`}
          ${att.missing > 0 && html`<span class="pill warn">${driveOnly() ? tr('Drive 中遺失') : tr('檔案遺失')} ${att.missing}</span>`}
        </span>
        <span class="sub">${tr('整理 ›')}</span>
      </a>`}
  </section>`;
}

// The library is the music itself; what is one's own (playlists, favorites, Bangumi collections)
// is on "my" page (review #190).
const tabs = words([['albums', '專輯'], ['categories', '分類'], ['works', '作品'], ['artists', '歌手##many'], ['tracks', '歌曲']]);
const tabURL = { categories: '/categories', works: '/works' };

const PAGE = 200;
// The later pages of the lists, by list and library version: going back to one shows as much of it
// as was loaded, where it was left (review 2.1).
const pagesKept = new Map();

// Filters of the songs tab: the songs the home page asks to sort out.
const trackFilters = words([['', '全部'], ['no_album', '未分類（沒有專輯）'], ['no_artist', '沒有歌手']]);

// The orders of the lists (review 2.2), the first the server's own; the one chosen for each tab is
// kept in this browser.
const orders = words({
  albums: [['artist', '專輯歌手'], ['title', '標題'], ['recent', '最近加入'], ['date', '發行日'], ['catalog', '型號']],
  tracks: [['title', '標題'], ['artist', '歌手'], ['recent', '最近加入']],
  artists: [['name', '名稱'], ['tracks', '歌曲數']],
});
const ORDERS = 'kanade.orders';
function readOrders() {
  try {
    return JSON.parse(localStorage.getItem(ORDERS) || '{}') || {};
  } catch {
    return {};
  }
}
const findNoun = words({ albums: '專輯、歌手或型號', tracks: '歌名或歌手', artists: '歌手' });

export function Library({ tab = 'albums', filter = '', find = '' }) {
  const rev = useLibRev();
  // What to find in the list, kept in the address (going back finds it again), and the order. Each
  // tab is a page of its own (app.js): another starts with what its address says.
  const [typed, setTyped] = useState(find);
  const [kept, setKept] = useState(readOrders);
  useEffect(() => setTyped(find), [filter, find]);
  const term = typed.trim();
  const [later, setLater] = useState(term);
  useEffect(() => {
    const t = setTimeout(() => setLater(term), 250);
    return () => clearTimeout(t);
  }, [term]);
  // While typing the list waits a moment; emptied or as the address says, it changes at once.
  const q = !term || term === find.trim() ? term : later;
  useEffect(() => { // the lists of the server's pages only: the works tab keeps its own address
    if (!paged) return;
    const qs = [filter && 'filter=' + filter, q && 'q=' + encodeURIComponent(q)].filter(Boolean).join('&');
    keepInAddress('library/' + tab + (qs ? '?' + qs : ''));
  }, [q]);
  const order = orders[tab] && orders[tab].some(([k]) => k === kept[tab]) ? kept[tab] : '';
  const setOrder = (k) => {
    const next = { ...readOrders(), [tab]: k };
    try {
      localStorage.setItem(ORDERS, JSON.stringify(next));
    } catch { /* storage blocked: this visit only */ }
    setKept(next);
  };
  const paged = !tabURL[tab];
  if (!tabs.some(([k]) => k === tab)) tab = 'albums';
  // Albums by where their files are (#95): Google Drive or a storage location, by its ID.
  if (tab === 'tracks' ? !trackFilters.some(([k]) => k === filter) : tab !== 'albums' || !/^(drive|\d+)$/.test(filter)) filter = '';
  const where = useStore(places);
  const stores = where.stores;
  // A location removed since the address was made.
  const gone = tab === 'albums' && where.loaded && /^\d+$/.test(filter) && !stores.some((st) => String(st.id) === filter);
  // Google Drive is a place while connected or holding songs (review #232); a menu, not a row of
  // buttons: ten places, or a name of sixty characters, fit a phone as well.
  const placeList = [...(where.drive.connected || where.drive.songs || filter === 'drive' ? [['drive', 'Google Drive']] : []),
    ...stores.map((st) => [String(st.id), st.name])];
  const placeFilters = tab === 'albums' && (placeList.length > 1 || filter) ? [['', tr('全部')], ...placeList] : [];
  const base = tabURL[tab] || `/${tab}?limit=${PAGE}${filter ? (tab === 'albums' ? '&place=' : '&filter=') + filter : ''}${
    order ? '&sort=' + order : ''}${q ? '&q=' + encodeURIComponent(q) : ''}`;
  const data = useLoad(() => get(base), [base], rev, base);
  // The cards above a list (names to divide or of one artist; songs their folders could put in
  // albums) are read with it, and the list waits for them: a card coming in later pushed it down
  // (review 3.2). They read how many and the first few only, not every pair a large library's names
  // make (#282). Their answers are the page to sort out's, kept for both.
  const cardsAt = tab === 'artists' && !q ? 'artists' : tab === 'tracks' && filter === 'no_album' ? 'folders' : '';
  const useCard = (at, path, keep) => useLoad(() => (cardsAt === at ? get(path) : Promise.resolve(null)), [cardsAt], rev, cardsAt === at ? keep : undefined);
  const splits = useCard('artists', '/artists/splits?limit=3', 'organize:splits:sum');
  const same = useCard('artists', '/artists/same?limit=2', 'organize:same:sum');
  const folders = useCard('folders', '/organize/folders', 'organize:folders');
  const cardsIn = cardsAt === 'artists' ? (splits.data || splits.error) && (same.data || same.error)
    : cardsAt === 'folders' ? folders.data || folders.error : true;
  // Later pages, for this tab, filter and library version only (review #9).
  const key = `${base}:${rev}`;
  const [more, setMore] = useState(() => pagesKept.get(key) || { key: null, pages: [], done: false, busy: false });
  const own = more.key === key ? more : { key, pages: [], done: false, busy: false };
  useEffect(() => {
    if (more.key && !more.busy && !more.failed) {
      pagesKept.delete(more.key);
      pagesKept.set(more.key, more);
      if (pagesKept.size > 10) pagesKept.delete(pagesKept.keys().next().value);
    }
  }, [more]);
  const list = data.data && paged ? [...data.data, ...own.pages.flat()] : data.data;
  const drawn = useParts(tab === 'artists' && list && cardsIn ? list.length : 0);
  const done = !paged || !data.data || data.data.length < PAGE || own.done;
  const loadMore = useCallback(async () => {
    if (own.busy || done) return;
    setMore({ ...own, busy: true, failed: false });
    try {
      const next = await get(`${base}&offset=${list.length}`);
      setMore((m) => (m.key === key ? { key, pages: [...m.pages, next], done: next.length < PAGE, busy: false } : m));
    } catch (e) {
      toast(e.message, 'error');
      setMore((m) => (m.key === key ? { ...m, busy: false, failed: true } : m));
    }
  }, [key, list && list.length, own.busy, done]);
  // Albums and songs can be selected to act on them at once (review #83); another tab or filter
  // starts over.
  const sel = useSelection(tab + '?' + filter + '&' + q + '&' + order);
  const canSelect = tab === 'albums' || tab === 'tracks';
  const selectable = canSelect && list;
  const keys = selectable ? list.map((x) => x.id) : [];
  return html`<section>
    <div class="page-head library-head">
      <h1 class="page-title">${tr('曲庫')}</h1>
      <div class="actions">
        ${!(tab === 'albums' && !filter && list && !list.length) && html`<button class="btn tonal" onClick=${() => playLibraryShuffle()}>
          <${Icon} name="shuffle" />${tr('全曲庫隨機播放')}</button>`}
        ${canSelect && html`<${SelectToggle} sel=${sel} disabled=${!list || !list.length} />`}
        <a class="btn text" href=${href('organize')}><${Icon} name="edit" />${tr('整理')}</a>
      </div>
    </div>
    <${Tabs} label=${tr('曲庫')}>
      ${tabs.map(([k, label]) => html`<a key=${k} aria-current=${k === tab ? 'page' : undefined} class=${k === tab ? 'active' : ''} href=${href('library/' + k)}>${label}</a>`)}
    <//>
    ${tab === 'tracks' && html`<nav class="seg filter-seg" aria-label=${tr('篩選')}>${trackFilters.map(([k, label]) => html`<a key=${k}
      class=${k === filter ? 'on' : ''} aria-current=${k === filter ? 'page' : null} href=${href('library/tracks' + (k ? '?filter=' + k : ''))}>${label}</a>`)}</nav>`}
    ${paged && html`<div class="list-tools library-tools">
      <input type="search" class="grow" placeholder=${tr('找') + findNoun[tab]} aria-label=${tr('在清單中找') + findNoun[tab]} value=${typed}
        onInput=${(e) => setTyped(e.target.value)} onKeyDown=${(e) => e.key === 'Escape' && typed && (e.stopPropagation(), setTyped(''))} />
      <label class="select-field">${tr('排序')}<select value=${order || orders[tab][0][0]} onChange=${(e) => setOrder(e.target.value)}>
        ${orders[tab].map(([k, label]) => html`<option key=${k} value=${k}>${label}</option>`)}</select></label>
      ${placeFilters.length > 0 && html`<label class="select-field place-filter">${tr('位置')}
        <select value=${filter} onChange=${(e) => go('library/albums' + (e.target.value ? '?filter=' + e.target.value : ''))}>
          ${placeFilters.map(([k, label]) => html`<option key=${k} value=${k}>${label}</option>`)}
          ${gone && html`<option value=${filter}>${tr('（已移除的位置）')}</option>`}</select></label>`}
    </div>`}
    ${cardsIn && cardsAt === 'folders' && html`<${FolderCard} groups=${folders.data} />`}
    ${cardsIn && cardsAt === 'artists' && html`<${SplitCard} data=${splits.data} /><${SameCard} data=${same.data} />`}
    ${gone ? html`<${Empty} icon="album">${tr('這個儲存位置已經移除了。')}<//>`
      : (data.loading && !data.data) || !cardsIn ? html`<${Spinner} />` : html`<${ErrorBox} error=${data.error} onRetry=${data.reload} />`}
    ${list && tab === 'albums' && html`<${AlbumGrid} albums=${list} sel=${sel} empty=${q ? tr('沒有符合「{q}」的專輯。', { q }) : filter ? tr('這裡沒有專輯。') : undefined} />`}
    ${list && tab === 'artists' && !list.length && q && html`<${Empty} icon="person">${tr('沒有符合「{q}」的歌手。', { q })}<//>`}
    ${list && cardsIn && tab === 'artists' && html`<ul class="list">
      ${list.slice(0, drawn).map((a) => html`<li key=${a.id}><a class="row" href=${href(`artist/${a.id}?name=${encodeURIComponent(a.name)}`)}>
        <span class="avatar"><${Icon} name="person" /></span><span class="grow">${a.name}${a.kind === 'character' && html`<span class="sub"> ${tr('· 角色')}</span>`}</span><span class="sub">${tr('{tracks} 首', { tracks: a.tracks })}</span></a></li>`)}
    </ul>`}
    ${list && cardsIn && tab === 'tracks' && (list.length
      ? html`<${TrackList} items=${list.map(fromTrack)} showAlbum sel=${sel} whole />`
      : html`<${Empty}>${q ? tr('沒有符合「{q}」的歌。', { q }) : filter === 'no_album' ? tr('每首歌都有專輯了。') : filter === 'no_artist' ? tr('每首歌都有歌手了。') : tr('還沒有歌曲。')}<//>`)}
    ${list && cardsIn && !done && html`<${LoadMore} onMore=${loadMore} busy=${own.busy} failed=${own.failed} />`}
    ${data.data && tab === 'categories' && html`<${CategoriesTab} data=${data.data} />`}
    ${data.data && tab === 'works' && html`<${WorksTab} data=${data.data} />`}
    ${selectable && html`<${SelectBar} sel=${sel} kind=${tab === 'albums' ? 'albums' : 'tracks'} loaded=${keys} more=${!done}
      items=${tab === 'albums' ? list : list.map(fromTrack)}>
      ${tab === 'albums' ? html`<${AlbumActions} sel=${sel} />` : html`<${SongActions} sel=${sel} />`}
    <//>`}
  </section>`;
}

// FolderCard offers albums for songs whose folder names the album though their tags name none.
function FolderCard({ groups: g }) {
  if (!g || !g.length) return null;
  const songs = g.reduce((n, x) => n + x.tracks.length, 0);
  return html`<div class="card summary-card folder-card">
    <${Icon} name="album" />
    <span class="grow track-text"><span class="title">${tr('{songs} 首可以依資料夾歸入專輯', { songs })}</span>
      <span class="sub">${g.slice(0, 3).map((x) => x.title).join(tr('、'))}${g.length > 3 ? tr(' 等 {n} 張', { n: g.length }) : ''}</span></span>
    <button class="btn tonal" onClick=${() => folderAlbums(g)}>${tr('依資料夾整理…')}</button>
  </div>`;
}

// belongs are the ways to say where an album belongs: its categories, the works (anime, games) it
// is music of, and its own entry on Bangumi.
const belongs = (a) => [
  { icon: 'folder', label: a.categories && a.categories.length ? tr('分類…') : tr('加入分類…'),
    onClick: () => showDialog((close) => html`<${Categorize} ids=${[a.id]} close=${close} />`) },
  { icon: 'work', label: tr('動畫、遊戲作品…'), onClick: () => linkWorks(a) },
  { icon: 'note', label: a.subject ? tr('改綁 Bangumi 條目…') : tr('綁定 Bangumi 條目…'), onClick: () => bindSubject(a) },
];

export function Album({ id }) {
  const rev = useLibRev();
  const album = useLoad(() => get('/albums/' + id), [id], rev, 'album/' + id);
  const sel = useSelection(id); // songs of this album, selected to act on at once (review #83)
  usePageTitle(album.data && album.data.title);
  if (album.loading && !album.data) return html`<${Spinner} />`;
  if (album.error && album.error.status === 404) return html`<${Empty} icon="album">${tr('找不到這張專輯。')}<a class="link" href=${href('library')}>${tr('回到曲庫')}</a><//>`;
  if (album.error) return html`<${ErrorBox} error=${album.error} onRetry=${album.reload} />`;
  const a = album.data;
  if (!a.entries.length) return html`<${EmptyAlbum} album=${a} />`;
  const items = a.entries.map((e) => ({ ...fromEntry(e, a), number: e.track_no || '', key: 'e' + e.entry_id, disc: e.disc_no, entryId: e.entry_id,
    uses: e.works || [], tags: useTags(e.works, a.works) }));
  const discs = [...new Set(items.map((i) => i.disc))];
  const named = Object.keys(a.sections || {}).length > 0;
  // The album's own menu, in groups: playing it, what it says, its pictures, where it belongs and
  // how it is put together, and removing it last (review 2.4).
  const menu = (e) => openMenu(e, [
    { icon: 'playNext', label: tr('下一首播放'), onClick: () => playNext(items) },
    { icon: 'queue', label: tr('加入佇列'), onClick: () => enqueue(items) },
    { icon: 'playlistAdd', label: tr('加入歌單…'), onClick: () => addToPlaylist(items) },
    !sel.on && { icon: 'check', label: tr('選取歌曲'), onClick: sel.start },
    '-',
    { icon: 'edit', label: tr('編輯專輯資訊…'), onClick: () => editAlbum(a) },
    { icon: 'order', label: tr('區段名稱…'), onClick: () => editSections(a) },
    { icon: 'identify', label: tr('從 MusicBrainz 辨識…'), onClick: () => identifyAlbum(a) },
    { icon: 'identify', label: tr('從 VGMdb 匯入…'), onClick: () => vgmdbAlbum(a) },
    a.original && { icon: 'restore', label: tr('恢復原標籤…'), onClick: () => restoreAlbum(a) },
    { icon: 'mic', label: tr('人聲判定…'), onClick: () => vocalsBatch([...new Set(items.map((i) => i.trackId))], a.title) },
    '-',
    a.cover_id && { icon: 'image', label: tr('檢視封面'), onClick: () => viewCover(a.cover_id, a.title) },
    { icon: 'image', label: a.cover_id ? tr('更換封面…') : tr('加上封面…'), onClick: () => changeCover(a) },
    a.images > 0 && { icon: 'image', label: tr('檢視內頁圖（{images} 張）', { images: a.images }), onClick: () => openGallery(a) },
    { icon: 'upload', label: tr('上傳內頁圖…'), onClick: () => uploadImages(a) },
    '-',
    ...belongs(a),
    '-',
    { icon: 'merge', label: tr('合併到其他專輯…'), onClick: () => mergeAlbum(a) },
    a.entries.length > 1 && { icon: 'split', label: tr('拆分…'), onClick: () => splitAlbum(a) },
    !driveOnly() && { icon: 'move', label: tr('搬移檔案到…'), onClick: () => moveFiles({ albums: [a.id], title: a.title }) },
    '-',
    { icon: 'delete', label: tr('移除專輯…'), onClick: () => removeAlbum(a), danger: true },
  ]);
  const cats = a.categories || [], works = a.works || [];
  return html`<section>
    <header class="album-head">
      ${a.cover_id
        ? html`<button class="cover-open" onClick=${() => viewCover(a.cover_id, a.title)} aria-label=${tr('檢視封面')} title=${tr('檢視封面')}>
            <${Cover} id=${a.cover_id} size=${600} alt=${a.title} className="big" /></button>`
        : html`<button class="cover-open add" onClick=${() => changeCover(a)} aria-label=${tr('加上封面')} title=${tr('加上封面')}>
            <${Cover} id=${0} alt=${a.title} className="big" /></button>`}
      <div class="album-info">
        <div class="album-titles">
          <div class="overline">${tr('專輯{edition}', { edition: a.edition ? ` · ${a.edition}` : '' })}</div>
          <h1>${a.title}</h1>
          <div class="sub">${[a.album_artist, a.date, a.catalog].filter(Boolean).join(' · ')}</div>
          <div class="sub">${tr('{tracks} 首 · {duration_ms}', { tracks: a.tracks, duration_ms: fmtTime(a.duration_ms) })}</div>
        </div>
        ${/* Where it belongs, as chips when it does; one way in to set any of it (review 2.5). */ ''}
        <div class="chips album-categories">
          ${cats.map((c) => html`<a key=${'c' + c.id} class="chip" href=${href('category/' + c.id)}><${Icon} name="folder" size=${16} />${c.name}</a>`)}
          ${works.map((w) => html`<a key=${'w' + w.id} class="chip work-chip" href=${href('work/' + w.id)} title=${[w.name_cn, w.date].filter(Boolean).join(' · ')}>
            <${WorkImage} id=${w.image ? w.id : 0} size=${96} />${w.name}</a>`)}
          <${SubjectChips} album=${a} />
          <button class="chip ghost" onClick=${(e) => openMenu(e, belongs(a))} aria-label=${tr('分類、作品與 Bangumi 條目')}>
            <${Icon} name=${cats.length || works.length || a.subject ? 'edit' : 'add'} size=${16} />${cats.length || works.length || a.subject ? tr('修改…') : tr('分類、作品…')}</button>
        </div>
        <div class="actions">
          <button class="btn filled" onClick=${() => playQueue(items, 0)}><${Icon} name="play" />${tr('播放')}</button>
          <button class="btn tonal" onClick=${() => playQueue(shuffled(items), 0)}><${Icon} name="shuffle" />${tr('隨機播放')}</button>
          <${AlbumFavorite} id=${a.id} />
          <${IconButton} icon="more" label=${tr('更多')} onClick=${menu} />
          ${sel.on && html`<${SelectToggle} sel=${sel} />`}
        </div>
      </div>
    </header>
    ${discs.map((d) => html`<div key=${d}>
      ${(discs.length > 1 || named) && html`<h2 class="section-title">${(a.sections && a.sections[d]) || `Disc ${d}`}</h2>`}
      <${TrackList} items=${items.filter((i) => i.disc === d)} queue=${items} showNumber warm sel=${sel} selKey=${(it) => it.entryId}
        menuExtra=${(it) => ['-', { icon: 'work', label: tr('作品用途…'), onClick: () => trackWorks(it, a) },
          { icon: 'delete', label: tr('從專輯移除'), onClick: () => removeFromAlbum(a, it), danger: true }]} />
    </div>`)}
    <${SelectBar} sel=${sel} kind="tracks" loaded=${items.map((i) => i.entryId)} items=${items}>
      <${SongActions} sel=${sel} album=${a} />
    <//>
    <${AlbumGallery} album=${a} />
    ${a.sidecars.length > 0 && html`<h2 class="section-title">${tr('附屬檔案')}</h2>
      <ul class="items">${a.sidecars.map((c) => html`<li key=${c.id}>
        <span class="grow path">${c.name}</span>
        <span class="sub">${c.kind === 'cue' ? 'CUE' : c.kind === 'log' ? tr('翻錄紀錄') : c.kind} · ${fmtBytes(c.size)}</span>
        <a class="btn text" href=${'/api/v1/sidecars/' + c.id} download=${c.name}><${Icon} name="download" />${tr('下載')}</a>
      </li>`)}</ul>`}
  </section>`;
}

// An album with no songs left: merged into another one, or removed. It stays so that undo can
// fill it again.
function EmptyAlbum({ album }) {
  return html`<section>
    <h1 class="page-title">${album.title}</h1>
    <${Empty} icon="album">${album.merged_into
      ? tr('這張專輯已合併到{link}。', { link: html`<a class="link" href=${href('album/' + album.merged_into)}>${tr('另一張專輯')}</a>` })
      : tr('這張專輯已經沒有歌曲。')}
      <div class="actions center">
        ${album.original && html`<button class="btn tonal" onClick=${() => restoreAlbum(album)}>${tr('恢復原分組')}</button>`}
        <a class="btn text" href=${href('edits')}>${tr('修改紀錄')}</a>
      </div><//>
  </section>`;
}

function AlbumFavorite({ id }) {
  const on = useFav('album', id);
  return html`<${IconButton} icon=${on ? 'favorite' : 'favoriteOff'} label=${on ? tr('取消收藏專輯') : tr('收藏專輯')} pressed=${on}
    className=${on ? 'fav-on' : ''} onClick=${() => toggleFav('album', id)} />`;
}

// The other roles an artist is credited in, as its page heads them (D13).
const roleTitles = words({ voice: '配音演唱', composer: '作曲', lyricist: '作詞', arranger: '編曲' });

// PeopleLine links the artists paired with this one: who voiced a character, the characters one voiced.
// A character's says it is one first (under the title, which stays where every page has it).
function PeopleLine({ label, list, lead }) {
  if (!list || !list.length) return lead ? html`<div class="sub alias-line">${lead}</div>` : null;
  return html`<div class="sub alias-line">${tr('{lead}{label}：{list}', { lead: lead && `${lead} · `, label, list: list.map((p, i) => html`${i ? tr('、') : ''}<a class="link"
    href=${href(`artist/${p.id}?name=${encodeURIComponent(p.name)}`)}>${p.name}</a>`) })}</div>`;
}

export function Artist({ id, name }) {
  const rev = useLibRev();
  const artist = useLoad(() => get('/artists/' + id), [id], rev, 'artist/' + id);
  const a = artist.data;
  usePageTitle(a ? a.name : name);
  const sung = a ? a.items.map(fromTrack) : [];
  // A voice's songs say which character it sang as.
  const roles = a ? (a.roles || []).map((r) => ({ ...r, items: r.items.map((t) => ({ ...fromTrack(t), key: r.role + t.id,
    tags: t.as ? [{ label: t.as, title: tr('飾演的角色') }] : undefined })) })) : [];
  const every = [...sung, ...roles.flatMap((r) => r.items)].filter((t, i, all) => all.findIndex((x) => x.trackId === t.trackId) === i);
  // The albums the artist is on, those with the most of their songs first (review 2.7).
  const albums = [];
  for (const t of every) {
    if (!t.albumId) continue;
    const al = albums.find((x) => x.id === t.albumId);
    if (al) al.n++;
    else albums.push({ id: t.albumId, title: t.album, cover_id: t.coverId, n: 1 });
  }
  albums.sort((x, y) => y.n - x.n);
  for (const al of albums) al.sub = tr('{n} 首', { n: al.n });
  return html`<section>
    <div class="page-head">
      <div class="grow">
        <h1 class="page-title">${a ? a.name : name || tr('歌手')}</h1>
        ${a && html`<${PeopleLine} lead=${a.kind === 'character' && tr('角色')} label=${tr('聲優')} list=${a.voices} /><${PeopleLine} label=${tr('飾演')} list=${a.characters} />`}
        ${a && a.aliases.length > 0 && html`<div class="sub alias-line">${tr('別名：{aliases}', { aliases: a.aliases.join(tr('、')) })}</div>`}
      </div>
    </div>
    ${a && html`<div class="actions artist-actions">
      ${every.length > 0 && html`<button class="btn filled" onClick=${() => playQueue(every, 0)}><${Icon} name="play" />${tr('播放')}</button>
        <button class="btn tonal" onClick=${() => playQueue(shuffled(every), 0)}><${Icon} name="shuffle" />${tr('隨機播放')}</button>`}
      <${IconButton} icon="more" label=${tr('更多')} onClick=${(e) => openMenu(e, [
        every.length && { icon: 'queue', label: tr('加入佇列'), onClick: () => enqueue(every) },
        every.length && '-',
        { icon: 'edit', label: tr('改名…'), onClick: () => renameArtist(a) },
        { icon: 'note', label: tr('編輯別名…'), onClick: () => editArtistAliases(a) },
        { icon: 'merge', label: tr('和其他歌手合併…'), onClick: () => mergeArtist({ ...a, tracks: every.length }) },
      ])} />
    </div>`}
    ${artist.loading && !a ? html`<${Spinner} />` : html`<${ErrorBox} error=${artist.error} onRetry=${artist.reload} />`}
    ${a && !every.length && html`<${Empty} icon="person">${tr('這位歌手已經沒有歌曲。')}<//>`}
    ${albums.length > 1 && html`<${Shelf} title=${tr('專輯')} albums=${albums} />`}
    ${sung.length > 0 && html`${(roles.length > 0 || albums.length > 1) && html`<h2 class="section-title">${roles.length > 0 ? tr('演唱') : tr('歌曲')}</h2>`}
      <${TrackList} items=${sung} showAlbum hideArtist=${a.name} />`}
    ${roles.map((r) => html`<div key=${r.role}><h2 class="section-title">${roleTitles[r.role] || r.role}</h2>
      <${TrackList} items=${r.items} showAlbum hideArtist=${a.name} /></div>`)}
  </section>`;
}

// SplitCard asks about the names that look like several artists, on the artists tab (D13).
function SplitCard({ data }) {
  const list = data ? data.proposals : [];
  if (!list.length) return null;
  return html`<div class="card summary-card">
    <${Icon} name="person" />
    <span class="grow track-text"><span class="title">${tr('{total} 個歌手名稱看起來是幾位歌手', { total: data.total })}</span>
      <span class="sub">${andMore(list.slice(0, 3).map((x) => x.name), data.total)}</span></span>
    <a class="btn tonal" href=${href('splits')}>${tr('逐一確認…')}</a>
  </div>`;
}

const andMore = (names, total) => (total > names.length ? tr('{names} 等', { names: names.join(tr('、')) }) : names.join(tr('、')));

// SameCard offers the artists that look like one under two names (D13).
function SameCard({ data }) {
  const list = data ? data.pairs : [];
  if (!list.length) return null;
  return html`<div class="card summary-card">
    <${Icon} name="merge" />
    <span class="grow track-text"><span class="title">${tr('{total} 組歌手看起來是同一位', { total: data.total })}</span>
      <span class="sub">${andMore(list.slice(0, 2).map((p) => `${p.a.name} ↔ ${p.b.name}`), data.total)}</span></span>
    <a class="btn tonal" href=${href('same')}>${tr('逐一確認…')}</a>
  </div>`;
}

// Searches made, the latest first, kept in this browser (review 2.8).
const SEARCHES = 'kanade.searches';
function pastSearches() {
  try {
    const v = JSON.parse(localStorage.getItem(SEARCHES) || '[]');
    return Array.isArray(v) ? v.filter((x) => typeof x === 'string' && x.trim()).slice(0, 8) : [];
  } catch {
    return [];
  }
}
function keepSearches(list) {
  try {
    localStorage.setItem(SEARCHES, JSON.stringify(list.slice(0, 8)));
  } catch { /* storage blocked: not kept */ }
}
function rememberSearch(q) {
  if ((q = q.trim())) keepSearches([q, ...pastSearches().filter((x) => x !== q)]);
}

// openSearch goes to the search, its box focused (/ and Ctrl+K, shortcuts.js).
let focusOnArrival = false;
export function openSearch() {
  const box = document.querySelector('.search-page input[type="search"]');
  if (box) {
    box.focus();
    box.select();
    return;
  }
  focusOnArrival = true;
  go('search');
}

// A result's links and songs, in the order shown: the arrows go through them (review 2.8).
const RESULT = '.search-results :is(a.row, a.card, .track-main, .lyric-hit)';
const fold = (t) => (t || '').normalize('NFKC').toLowerCase().replace(/[\s・･·]+/g, '');

// bestOf is the artist, album or work named just as searched (or starting so), shown first.
function bestOf(r, q) {
  const k = fold(q);
  if (!k) return null;
  const all = [
    ...r.artists.map((a) => ({ kind: 'artist', name: a.name, item: a })),
    ...r.albums.map((a) => ({ kind: 'album', name: a.title, item: a })),
    ...(r.works || []).map((w) => ({ kind: 'work', name: w.name, item: w })),
  ];
  return all.find((x) => fold(x.name) === k) || (k.length > 1 && all.find((x) => fold(x.name).startsWith(k))) || null;
}

function BestResult({ best }) {
  const { kind, item } = best;
  const link = kind === 'artist' ? `artist/${item.id}?name=${encodeURIComponent(item.name)}` : kind === 'album' ? 'album/' + item.id : 'work/' + item.id;
  const pic = kind === 'artist' ? html`<span class="avatar best-pic"><${Icon} name="person" size=${36} /></span>`
    : kind === 'album' ? html`<${Cover} id=${item.cover_id} size=${300} className="best-pic" />`
      : html`<${WorkImage} id=${item.image ? item.id : 0} size=${300} className="best-pic" />`;
  const sub = kind === 'artist' ? tr('歌手 · {tracks} 首', { tracks: item.tracks })
    : kind === 'album' ? [tr('專輯##one'), item.album_artist, item.date && item.date.slice(0, 4)].filter(Boolean).join(' · ')
      : [tr('作品##one'), item.name_cn, item.albums && tr('{albums} 張專輯', { albums: item.albums })].filter(Boolean).join(' · ');
  return html`<section class="search-group"><h2 class="section-title">${tr('最佳結果')}</h2>
    <a class="row card best-result" href=${href(link)}>${pic}
      <span class="grow track-text"><span class="title">${kind === 'work' ? item.name : best.name}</span><span class="sub">${sub}</span></span></a></section>`;
}

// Group is a kind of result: its first few, and the rest on asking.
function Group({ title, items, n = 5, children }) {
  const [all, setAll] = useState(false);
  if (!items.length) return null;
  return html`<section class="search-group">
    <div class="group-head"><h2 class="section-title">${title}</h2>
      ${items.length > n && html`<button class="btn text" aria-expanded=${all} onClick=${() => setAll(!all)}>${all ? tr('收起') : tr('顯示全部（{n}）', { n: items.length >= 50 ? items.length + '+' : items.length })}</button>`}</div>
    ${children(all ? items : items.slice(0, n))}
  </section>`;
}

const albumRows = (list) => html`<ul class="list">${list.map((a) => html`<li key=${a.id}><a class="row" href=${href('album/' + a.id)}>
  <${Cover} id=${a.cover_id} size=${96} className="row-pic" />
  <span class="grow track-text"><span class="title">${a.title}</span>
    <span class="sub">${[a.album_artist || tr('未知歌手'), a.date && a.date.slice(0, 4), tr('{tracks} 首', { tracks: a.tracks })].filter(Boolean).join(' · ')}</span></span></a></li>`)}</ul>`;
const artistRows = (list) => html`<ul class="list">${list.map((a) => html`<li key=${a.id}><a class="row" href=${href(`artist/${a.id}?name=${encodeURIComponent(a.name)}`)}>
  <span class="avatar"><${Icon} name="person" /></span><span class="grow">${a.name}${a.kind === 'character' && html`<span class="sub"> ${tr('· 角色')}</span>`}</span><span class="sub">${tr('{tracks} 首', { tracks: a.tracks })}</span></a></li>`)}</ul>`;
const workRows = (list) => html`<ul class="list">${list.map((w) => html`<li key=${w.id}><a class="row" href=${href('work/' + w.id)}>
  <${WorkImage} id=${w.image ? w.id : 0} size=${96} className="row-pic" />
  <span class="grow track-text"><span class="title">${w.name}</span>
    <span class="sub">${[w.name_cn, w.albums && tr('{albums} 張專輯', { albums: w.albums }), w.tracks && tr('{tracks} 首歌', { tracks: w.tracks })].filter(Boolean).join(' · ')}</span></span></a></li>`)}</ul>`;

// Songs found by a line of their lyrics: the line with the words marked, and played from there.
// foldChar is a character as the server searches it (Normalize): width, case, katakana and
// hiragana aside, spaces and symbols dropped.
// A character is all that is seen as one: a half-width kana with its voiced mark, a letter with the
// accent after it, become one character together (review #321).
const seen = globalThis.Intl && Intl.Segmenter ? new Intl.Segmenter('und', { granularity: 'grapheme' }) : null;
const charsOf = (s) => (seen ? Array.from(seen.segment(s), (x) => x.segment) : s.match(/[^\p{M}\uff9e\uff9f][\p{M}\uff9e\uff9f]*|[^]/gu) || []);
const foldChar = (c) => c.normalize('NFKC').toLowerCase().replace(/[\s\p{P}\p{S}]+/gu, '')
  .replace(/[ァ-ヶヽヾ]/g, (k) => String.fromCharCode(k.charCodeAt(0) - 0x60));
function marked(line, q) {
  const words = charsOf(q).map(foldChar).join(''), from = [];
  let text = '', at = 0;
  for (const c of charsOf(line)) {
    const f = foldChar(c);
    for (let i = 0; i < f.length; i++) from.push([at, at + c.length]);
    text += f;
    at += c.length;
  }
  const i = words ? text.indexOf(words) : -1;
  if (i < 0) return line;
  const a = from[i][0], b = from[i + words.length - 1][1];
  return html`${line.slice(0, a)}<mark>${line.slice(a, b)}</mark>${line.slice(b)}`;
}
function playFromLine(hit) {
  const item = fromTrack(hit.track);
  // Without times, from the start, as it says: not where it was left (review #317).
  playQueue([{ ...item, resumeMs: Math.max(hit.at_ms - 300, 0) }], 0);
  if (!control.get().target) openTab('lyrics');
}
const lyricRows = (q) => (list) => html`<ul class="list">${list.map((h) => html`<li key=${h.track.id}>
  <button class="row plain wide lyric-hit" onClick=${() => playFromLine(h)}
    aria-label=${tr('「{line}」：{title}，{artist}，{at_ms}', { line: h.line, title: h.track.title, artist: h.track.artist || tr('未知歌手'), at_ms: h.at_ms < 0 ? tr('從頭播放') : tr('從 {at_ms} 播放', { at_ms: fmtTime(h.at_ms) }) })}>
    <${Cover} id=${h.track.cover_id} size=${96} className="row-pic" />
    <span class="grow track-text"><span class="title">${marked(h.line, q)}</span>
      <span class="sub">${[h.track.title, h.track.artist].filter(Boolean).join(' · ')}</span></span>
    ${h.at_ms >= 0 && html`<span class="lyric-at sub"><${Icon} name="play" size=${18} />${fmtTime(h.at_ms)}</span>`}
  </button></li>`)}</ul>`;

// Search keeps its words in the address (#/search?q=…), so coming back from a result finds them
// and their results again; an error is for the search that made it (review #164). The results come
// in kinds, a few of each, the best one first (review 2.8).
export function Search() {
  const [q, setQ] = useState(() => parseHash().query.get('q') || '');
  const [result, setResult] = useState(null);
  const [error, setError] = useState(null);
  const [past, setPast] = useState(pastSearches);
  const box = useRef(null);
  useEffect(() => { // arriving by / or Ctrl+K, or with a keyboard and mouse: ready to type
    if (focusOnArrival || matchMedia('(pointer: fine)').matches) box.current && box.current.focus();
    focusOnArrival = false;
  }, []);
  useEffect(() => {
    keepInAddress(q.trim() ? 'search?q=' + encodeURIComponent(q) : 'search');
    setError(null);
    if (!q.trim()) {
      setResult(null);
      return;
    }
    const ctrl = new AbortController();
    const t = setTimeout(() => {
      get('/search?q=' + encodeURIComponent(q), { signal: ctrl.signal }).then((r) => { setResult({ q, ...r }); setError(null); },
        (e) => e.name !== 'AbortError' && setError(e));
    }, 250);
    return () => { clearTimeout(t); ctrl.abort(); };
  }, [q]);
  const term = q.trim();
  const shown = term && result ? result : null;
  const nothing = shown && !shown.tracks.length && !shown.albums.length && !shown.artists.length && !(shown.works || []).length && !(shown.lyrics || []).length;
  const best = shown && bestOf(shown, shown.q);
  // What came of it, said by a screen reader: the box keeps the focus.
  const said = !shown ? '' : nothing ? tr('找不到「{q}」', { q: shown.q }) : tr('找到') + [[tr('歌曲'), shown.tracks], [tr('歌手##many'), shown.artists], [tr('專輯'), shown.albums], [tr('作品'), shown.works], [tr('歌詞'), shown.lyrics]]
    .filter(([, l]) => l && l.length).map(([name, l]) => tr('{name} {n} 筆', { name, n: l.length })).join(tr('、'));
  const remember = () => {
    rememberSearch(term);
    setPast(pastSearches());
  };
  // ↓ and ↑ go through the results and back to the box; Enter in the box opens the first.
  const onKeyDown = (e) => {
    if (e.isComposing || e.keyCode === 229 || e.altKey || e.ctrlKey || e.metaKey) return;
    const inBox = e.target === box.current;
    if (inBox && e.key === 'Enter') {
      e.preventDefault();
      remember();
      const first = document.querySelector(RESULT);
      if (first && shown && shown.q === q) first.click();
      return;
    }
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
    const all = [...document.querySelectorAll(RESULT)];
    const at = inBox ? -1 : all.indexOf(e.target);
    if (!inBox && at < 0) return;
    const to = at + (e.key === 'ArrowDown' ? 1 : -1);
    if (to >= all.length) return;
    e.preventDefault();
    const el = to < 0 ? box.current : all[to];
    el.focus();
    if (to >= 0) el.scrollIntoView({ block: 'nearest' });
  };
  return html`<section class="search-page" onKeyDown=${onKeyDown}>
    <h1 class="page-title">${tr('搜尋')}</h1>
    <label class="search-field">
      <${Icon} name="search" />
      <input type="search" ref=${box} placeholder=${tr('歌名、歌手、專輯、作品、歌詞')} aria-label=${tr('搜尋歌名、歌手、專輯、作品、歌詞')} value=${q}
        onInput=${(e) => setQ(e.target.value)} aria-keyshortcuts="/ Control+K" />
    </label>
    <p class="visually-hidden" role="status">${said}</p>
    <${ErrorBox} error=${error} />
    ${!term && past.length > 0 && html`<section class="search-group">
      <div class="group-head"><h2 class="section-title">${tr('最近搜尋')}</h2>
        <button class="btn text" onClick=${() => { keepSearches([]); setPast([]); }}>${tr('清除')}</button></div>
      <ul class="list past-searches">${past.map((p) => html`<li key=${p} class="past-search">
        <button class="row plain wide" onClick=${() => { setQ(p); box.current && box.current.focus(); }}><${Icon} name="history" /><span class="grow">${p}</span></button>
        <${IconButton} icon="close" label=${tr('從最近搜尋移除「{p}」', { p })} onClick=${() => { const left = past.filter((x) => x !== p); keepSearches(left); setPast(left); }} />
      </li>`)}</ul></section>`}
    ${!term && !past.length && html`<p class="hint">${tr('輸入歌名、歌手、專輯或作品的一部分，或記得的一句歌詞。在其他頁按 {key} 或 {keys} 也會來到這裡。', { key: html`<kbd>/</kbd>`, keys: html`<kbd>Ctrl</kbd> + <kbd>K</kbd>` })}</p>`}
    ${nothing && html`<${Empty} icon="search">${tr('找不到「{q}」', { q: shown.q })}<//>`}
    ${shown && html`<div class="search-results" key=${shown.q} onClick=${(e) => e.target.closest('a[href], .track-main, .lyric-hit') && remember()}>
      ${best && html`<${BestResult} best=${best} />`}
      <${Group} title=${tr('歌曲')} items=${shown.tracks}>${(list) => html`<${TrackList} items=${list.map(fromTrack)} showAlbum />`}<//>
      <${Group} title=${tr('歌手##many')} items=${shown.artists}>${artistRows}<//>
      <${Group} title=${tr('專輯')} items=${shown.albums}>${albumRows}<//>
      <${Group} title=${tr('作品')} items=${shown.works || []}>${workRows}<//>
      <${Group} title=${tr('歌詞')} items=${shown.lyrics || []}>${lyricRows(shown.q)}<//>
    </div>`}
    ${/* Under the results, once they are in: before them it stood at the top and they pushed it down. */ ''}
    ${term && (shown || error) && html`<div class="actions"><a class="btn text wraps" href=${href('feeds?q=' + encodeURIComponent(term))}><${Icon} name="download" />${tr('在 RSS 資源中找「{term}」', { term })}</a></div>`}
  </section>`;
}
