import { useState } from '../vendor/hooks.module.js';
import { api, get, inTurn, post } from './api.js';
import { tr } from './i18n.js';
import { enqueue, playNext } from './player.js';
import { go } from './router.js';
import { createStore, useStore } from './store.js';
import { Cover, Dialog, ErrorBox, Spinner, dropToast, html, openMenu, showDialog, staying, toast, useLoad } from './ui.js';
import { editTrack } from './views/organize.js';
import { vocalsDialog } from './views/vocals.js';
import { songInfo } from './views/songinfo.js';

// Actions shared by every list of songs: favorites, the track menu, adding to playlists.

// ---- favorites ----
// All favorite IDs are loaded once, so any row, the album page and the player can show the heart
// without each query carrying a flag. Not answered, they are asked for again, a while later each time.
export const favs = createStore({ tracks: new Set(), albums: new Set() });

let retry = 0;
export function loadFavorites(wait = 2000) {
  clearTimeout(retry);
  return get('/favorites/ids').then((r) => favs.set({ tracks: new Set(r.tracks), albums: new Set(r.albums) }), (e) => {
    if (e.status !== 401) retry = setTimeout(loadFavorites, wait, Math.min(wait * 2, 60_000));
  });
}

export const useFav = (kind, id) => useStore(favs, (s) => s[kind + 's'].has(id));

export async function toggleFav(kind, id) {
  const key = kind + 's';
  const on = !favs.get()[key].has(id);
  const apply = (value) => favs.set((s) => {
    const set = new Set(s[key]);
    if (value) set.add(id);
    else set.delete(id);
    return { [key]: set };
  });
  apply(on);
  try {
    await inTurn('fav:' + key + id, () => api(on ? 'PUT' : 'DELETE', `/favorites/${key}/${id}`));
    toast(on ? tr('已加入收藏') : tr('已從收藏移除'));
  } catch (e) {
    apply(!on);
    toast(e.message, 'error');
  }
}

// ---- menus ----

// trackMenu opens the "more" menu of one queue item; extra entries go at the end.
export function trackMenu(e, item, extra = []) {
  const fav = item.trackId && favs.get().tracks.has(item.trackId);
  const opener = e.currentTarget;
  openMenu(e, [
    { icon: 'playNext', label: tr('下一首播放'), onClick: () => playNext(item) },
    { icon: 'queue', label: tr('加入佇列'), onClick: () => enqueue(item) },
    item.trackId && { icon: 'playlistAdd', label: tr('加入歌單…'), onClick: () => addToPlaylist([item]) },
    item.trackId && { icon: fav ? 'favorite' : 'favoriteOff', label: fav ? tr('取消收藏') : tr('收藏##do'), onClick: () => toggleFav('track', item.trackId) },
    '-',
    item.albumId && { icon: 'album', label: tr('前往專輯'), onClick: () => go('album/' + item.albumId) },
    item.trackId && { icon: 'person', label: tr('前往歌手'), onClick: () => goToArtist(item, opener) },
    item.trackId && { icon: 'edit', label: tr('編輯資訊…'), onClick: () => editTrack(item.trackId) },
    item.trackId && { icon: 'mic', label: tr('人聲判定…'), onClick: () => vocalsDialog(item) },
    item.trackId && { icon: 'info', label: tr('歌曲資訊…'), onClick: () => songInfo(item) },
    ...extra,
  ]);
}

// goToArtist goes to the page of the song's artist; when it has several (a duet, a character and
// its voice), a menu by opener asks which (review 2.7). An answer that comes once the user went on to
// something else leads nowhere.
export async function goToArtist(item, opener) {
  const still = staying();
  let credits, said = 0;
  const slow = setTimeout(() => { said = toast(tr('正在讀取歌手…')); }, 600);
  try {
    credits = (await get('/tracks/' + item.trackId)).credits || [];
  } catch (err) {
    return toast(err.message, 'error');
  } finally {
    clearTimeout(slow);
    if (said) dropToast(said);
  }
  if (!still()) return;
  const seen = new Set();
  const people = credits.filter((c) => (c.role === 'artist' || c.role === 'voice') && !seen.has(c.artist_id) && seen.add(c.artist_id));
  if (!people.length) return toast(tr('這首歌沒有歌手資料'));
  if (people.length === 1) return go('artist/' + people[0].artist_id);
  if (!opener || !opener.isConnected) opener = document.body;
  openMenu({ currentTarget: opener, type: 'click', stopPropagation() {} },
    people.map((c) => ({ icon: 'person', label: c.role === 'voice' ? tr('{name}（聲優）', { name: c.name }) : c.name, onClick: () => go('artist/' + c.artist_id) })));
}

// ---- playlists ----

export function addToPlaylist(items) {
  showDialog((close) => html`<${AddToPlaylist} items=${items} close=${close} />`);
}

function AddToPlaylist({ items, close }) {
  const lists = useLoad(() => get('/playlists?plain=1'), []); // smart playlists pick their songs themselves (review #162)
  const [name, setName] = useState('');
  const [busy, setBusy] = useState(false);
  const payload = items.map((q) => ({ track_id: q.trackId, album_id: q.albumId || 0, asset_id: q.assetId }));
  const run = async (f) => {
    setBusy(true);
    try {
      await f();
      close();
    } catch (e) {
      toast(e.message, 'error');
      setBusy(false);
    }
  };
  const addTo = (p) => run(async () => {
    await post(`/playlists/${p.id}/items`, { items: payload });
    toast(tr('已加入「{name}」', { name: p.name }));
  });
  const create = (e) => {
    e.preventDefault();
    if (!name.trim()) return;
    run(async () => {
      const p = await post('/playlists', { name, items: payload });
      toast(tr('已建立「{name}」', { name: p.name }));
    });
  };
  return html`<${Dialog} title=${items.length > 1 ? tr('將 {n} 首加入歌單', { n: items.length }) : tr('加入歌單')} onClose=${close}
      actions=${html`<button class="btn text" onClick=${close}>${tr('取消')}</button>`}>
    <form class="inline-form" onSubmit=${create}>
      <input placeholder=${tr('新歌單名稱')} value=${name} maxlength="200" onInput=${(e) => setName(e.target.value)} aria-label=${tr('新歌單名稱')} />
      <button class="btn tonal" disabled=${busy || !name.trim()}>${tr('建立並加入')}</button>
    </form>
    ${lists.loading ? html`<${Spinner} />` : html`<${ErrorBox} error=${lists.error} onRetry=${lists.reload} />`}
    ${lists.data && html`<ul class="list">${lists.data.map((p) => html`<li key=${p.id}>
      <button class="row plain wide" disabled=${busy} onClick=${() => addTo(p)}>
        <${Cover} id=${p.cover_id} size=${96} className="thumb" />
        <span class="grow title">${p.name}</span><span class="sub">${tr('{tracks} 首', { tracks: p.tracks })}</span>
      </button></li>`)}</ul>`}
  <//>`;
}
