import { useEffect, useRef, useState } from '../../vendor/hooks.module.js';
import { ApiError, api, get, post } from '../api.js';
import { editSummary, valueSaid } from '../edits.js';
import { forgetAlbums } from '../effects.js';
import { Said, fmtMoment, tr, words } from '../i18n.js';
import { reasonSaid } from '../reasons.js';
import { go, href } from '../router.js';
import { driveOnly, missingNote, places, trashLeft, trashNote } from '../places.js';
import { createStore, useStore } from '../store.js';
import { siteName } from '../site.js';
import { Cover, Dialog, Empty, ErrorBox, Icon, IconButton, PageTitle, Spinner, html, showDialog, toast, useLoad } from '../ui.js';
import { hasKana, parseVGMdb } from '../vgmdb.js';

// Organizing the library (P2-2): edit dialogs, merge / split / remove, MusicBrainz identification,
// and the edit log. Every change is one entry in the log and can be undone.

// The pages under "to sort out" name it on their title's line.
const up = words(['organize', '待整理']);

// Bumped after every change, so pages that show library data load it again.
export const libRev = createStore({ n: 0 });
export const useLibRev = () => useStore(libRev, (s) => s.n);
export const changed = () => {
  forgetAlbums(); // an album's loudness is its songs'
  libRev.set((s) => ({ n: s.n + 1 }));
};

// done reports a change; the toast offers to undo it right away.
export function done(res, message) {
  if (!res || !res.group) {
    toast(tr('沒有任何變更'));
    return false;
  }
  changed();
  toast(message, 'info', { label: tr('撤回'), onClick: () => undo(res.group) });
  return true;
}

export async function undo(group) {
  try {
    const r = await post(`/edits/${group}/undo`);
    changed();
    if (r.conflicts.length) showConflicts(r.conflicts, false);
    else toast(tr('已撤回'));
  } catch (e) {
    if (e.status === 409 && e.body && e.body.conflicts) showConflicts(e.body.conflicts, true);
    else toast(e.status === 409 ? tr('這項修改已經撤回過了') : e.message, 'error');
  }
}

const fieldNames = words({
  artist: '歌手', version: '版本說明', kind: '類型', aliases: '別名', mb_recording: 'MusicBrainz 錄音', album_artist: '專輯歌手',
  date: '日期', catalog: '型號', edition: '版本', cover_id: '封面', merged_into: '合併到', mb_release: 'MusicBrainz 發行',
  album_id: '所屬專輯', disc_no: '碟號', track_no: '曲序', row: '收錄##row', sections: '區段名稱', grouping: '下載的分組方式',
  source: '之後批次歸入', categories: '分類', favorite: '收藏', works: '作品', subject: 'Bangumi 條目',
  composer: '作曲', lyricist: '作詞', arranger: '編曲', parts: '拆分方式',
});
const fieldName = (target, field) => (field === 'title' ? (target === 'album' ? tr('專輯名稱') : tr('曲名'))
  : field === 'works' && target === 'track' ? tr('作品用途') : fieldNames[field] || field);

function shown(v, field, label, is) {
  if (is) return valueSaid(is);
  if (label) return label;
  if (v === null || v === undefined) return tr('（無）');
  if (v === '') return tr('（空白）');
  if (field === 'kind') return v === 'spoken' ? tr('廣播劇／談話') : tr('音樂');
  if (field === 'aliases') return v.split('\n').join(tr('、'));
  if (field === 'cover_id') return tr('另一張封面');
  if (field === 'parts') return partsText(v); // how a credited name divides (D13)
  if (field === 'sections') { // {"1": "Episode 1", …}
    try {
      const names = Object.entries(JSON.parse(v));
      return names.length ? names.map(([d, n]) => tr('{d}：{n}', { d, n })).join(tr('、')) : tr('（無）');
    } catch { return v; }
  }
  return v;
}

function conflictText(c) {
  if (c.reason === 'gone') return tr('已不存在');
  if (c.field === 'row') return c.now ? tr('收錄已在專輯中') : tr('收錄之後被移除了');
  if (c.reason === 'failed') return tr('無法還原（例如會和其他收錄重複）');
  if (c.reason === 'merged') return c.field === 'album_id' ? tr('原來的專輯之後合併到現在這張了') : tr('之後反過來合併了');
  return tr('之後改成了「{shown}」', { shown: shown(c.now, c.field) });
}

function showConflicts(list, none) {
  showDialog((close) => html`<${Dialog} title=${none ? tr('無法撤回') : tr('部分欄位沒有撤回')} onClose=${close}
      actions=${html`<button class="btn filled" onClick=${close}>${tr('知道了')}</button>`}>
    <p>${none ? tr('這項修改的欄位之後都被改過，或對象已不存在，所以保留目前的值。') : tr('其他欄位已撤回。下面這些之後又被修改過，所以保留目前的值，不會覆蓋你後來的修改：')}</p>
    <ul class="plain-list">${list.map((c, i) => html`<li key=${i}><b>${c.name || tr('（已刪除）')}</b> ${tr('的{fieldName}：{conflictText}', { fieldName: fieldName(c.target, c.field), conflictText: conflictText(c) })}</li>`)}</ul>
  <//>`);
}

// ---- small form pieces ----

export function Field({ label, value, onInput, onBlur, multiline, rows = 3, placeholder, autofocus, wide, maxLength }) {
  return html`<label class=${'field' + (wide ? ' span' : '')}>${label}
    ${multiline
      ? html`<textarea rows=${rows} value=${value} placeholder=${placeholder} maxLength=${maxLength} onInput=${(e) => onInput(e.target.value)}></textarea>`
      : html`<input value=${value} placeholder=${placeholder} autofocus=${autofocus} maxLength=${maxLength} onInput=${(e) => onInput(e.target.value)} onBlur=${onBlur} />`}
  </label>`;
}

export function KindPicker({ value, onChange, allowKeep }) {
  const opts = [...(allowKeep ? [['', tr('不變')]] : []), ['music', tr('音樂')], ['spoken', tr('廣播劇／談話')]];
  return html`<div class="field span">${tr('類型')}
    <div class="seg" role="radiogroup" aria-label=${tr('類型')}>${opts.map(([v, label]) => html`<label key=${v} class=${value === v ? 'on' : ''}>
      <input type="radio" checked=${value === v} onChange=${() => onChange(v)} />${label}</label>`)}</div>
    <span class="hint tight">${tr('廣播劇／談話會記住播放位置，也不會出現在「隨便聽一張」。')}</span>
  </div>`;
}

const lines = (s) => s.split('\n').map((x) => x.trim()).filter(Boolean);

// gone is GONE for a song, album or playlist no longer there (404): the page asking was left open
// while it was deleted elsewhere. Its number is not given to another (review #300), so nothing else
// was touched.
export const GONE = Symbol('gone');
export const gone = (e) => {
  if (e instanceof ApiError && e.status === 404) return GONE;
  throw e;
};

// stale is gone, or CHANGED for an album whose songs are no longer those the page showed (409,
// review #305): songs were imported into it again, or added; nothing was done.
export const CHANGED = Symbol('changed');
export const stale = (e) => (e instanceof ApiError && e.status === 409 ? CHANGED : gone(e));

// run wraps a dialog action: busy flag, error toast.
export function useRunner() {
  const [busy, setBusy] = useState(false);
  const run = async (f) => {
    setBusy(true);
    try {
      await f();
    } catch (e) {
      toast(e.message, 'error');
    }
    setBusy(false);
  };
  return [busy, run];
}

function TextDialog({ title, label, initial = '', multiline, hint, action = tr('儲存'), maxLength, onSubmit, close }) {
  const [value, setValue] = useState(initial);
  const [busy, run] = useRunner();
  const submit = (e) => {
    e.preventDefault();
    run(async () => {
      if (await onSubmit(value) !== false) close();
    });
  };
  return html`<${Dialog} title=${title} onClose=${close}>
    <form onSubmit=${submit}>
      ${hint && html`<p class="hint">${hint}</p>`}
      <${Field} label=${label} value=${value} onInput=${setValue} multiline=${multiline} rows=${5} maxLength=${maxLength} autofocus />
      <div class="dialog-actions">
        <button type="button" class="btn text" onClick=${close}>${tr('取消')}</button>
        <button class="btn filled" disabled=${busy || (!multiline && !value.trim())}>${action}</button>
      </div>
    </form>
  <//>`;
}

function Confirm({ title, children, action, danger, onConfirm, close }) {
  const [busy, run] = useRunner();
  return html`<${Dialog} title=${title} onClose=${close} actions=${html`
      <button class="btn text" onClick=${close}>${tr('取消')}</button>
      <button class=${'btn filled' + (danger ? ' danger' : '')} disabled=${busy} onClick=${() => run(async () => { await onConfirm(); close(); })}>${action}</button>`}>
    ${children}
  <//>`;
}

// confirmDialog asks before something is done: props gives its texts and what to do ({ title, children,
// action, danger, onConfirm }), called each time it is drawn, so that it says all of itself in the
// language shown (review #338).
export const confirmDialog = (props) => showDialog((close) => html`<${Confirm} ...${props()} close=${close} />`);
// textDialog asks for a line (or lines) of text, the same way; onSubmit gets it, and false from it keeps
// the dialog.
export const textDialog = (props) => showDialog((close) => html`<${TextDialog} ...${props()} close=${close} />`);

// ---- tracks ----

export function editTrack(trackId) {
  showDialog((close) => html`<${TrackEditor} id=${trackId} close=${close} />`);
}

function TrackEditor({ id, close }) {
  const t = useLoad(() => get('/tracks/' + id), [id]);
  const [form, setForm] = useState(null);
  const [busy, run] = useRunner();
  const d = t.data;
  const init = d && { title: d.title, artist: d.artist, version: d.version, kind: d.kind, composer: d.composer || '', lyricist: d.lyricist || '',
    arranger: d.arranger || '', aliases: d.aliases.join('\n') };
  const f = form || init;
  const set = (k) => (v) => setForm({ ...f, [k]: v });
  const save = () => run(async () => {
    if (!f.title.trim()) throw new Error(tr('曲名不能是空白'));
    const body = {};
    for (const k of ['title', 'artist', 'version', 'kind', 'composer', 'lyricist', 'arranger']) if (f[k] !== init[k]) body[k] = f[k];
    if (f.aliases !== init.aliases) body.aliases = lines(f.aliases);
    const res = await api('PATCH', '/tracks/' + id, body);
    done(res, tr('已更新歌曲資訊'));
    close();
  });
  const restore = () => confirmDialog(() => ({
    title: tr('恢復原標籤'), action: tr('恢復'),
    children: html`<p>${tr('把「{title}」的曲名、歌手、類型、作曲、作詞、編曲改回匯入時音檔標籤的值。別名不變。可在修改紀錄撤回。', { title: d.title })}</p>`,
    onConfirm: async () => done(await post(`/tracks/${id}/restore`), tr('已恢復原標籤')),
  }));
  const destroy = () => confirmDialog(() => ({
    title: tr('永久刪除歌曲'), action: tr('永久刪除'), danger: true,
    children: html`<p>${tr('要永久刪除「{title}」嗎？', { title: d.title })}</p>
      <p class="hint">${tr('會一併刪除它在所有專輯的收錄、歌單項目、收藏、歌詞與播放記錄。{trashNote}。這個操作無法在 {siteName} 撤回。', { trashNote: trashNote(), siteName: siteName() })}</p>`,
    onConfirm: async () => {
      const r = await api('DELETE', '/tracks/' + id).catch(gone);
      changed();
      if (r === GONE) toast(tr('「{title}」已經不在曲庫裡（在別處刪除了），這次沒有刪除任何歌曲', { title: d.title }));
      else toast(tr('已永久刪除') + trashLeft(r));
    },
  }));
  return html`<${Dialog} title=${tr('編輯歌曲資訊')} onClose=${close} actions=${d && html`
      <button class="btn text" onClick=${restore}>${tr('恢復原標籤')}</button>
      <button class="btn text danger-text" onClick=${destroy}>${tr('永久刪除…')}</button>
      <span class="grow"></span>
      <button class="btn text" onClick=${close}>${tr('取消')}</button>
      <button class="btn filled" disabled=${busy} onClick=${save}>${tr('儲存')}</button>`}>
    ${t.loading ? html`<${Spinner} />` : html`<${ErrorBox} error=${t.error} onRetry=${t.reload} />`}
    ${d && d.missing && html`<div class="task-error">${missingNote(d.place)}</div>`}
    ${f && html`<div class="form-grid">
      <${Field} label=${tr('曲名')} value=${f.title} onInput=${set('title')} wide />
      <${Field} label=${tr('歌手')} value=${f.artist} onInput=${set('artist')} />
      <${Field} label=${tr('版本說明')} value=${f.version} onInput=${set('version')} placeholder=${tr('Live、Remix、TV size…')} />
      <${KindPicker} value=${f.kind} onChange=${set('kind')} />
      <${Field} label=${tr('作曲')} value=${f.composer} onInput=${set('composer')} />
      <${Field} label=${tr('作詞')} value=${f.lyricist} onInput=${set('lyricist')} />
      <${Field} label=${tr('編曲')} value=${f.arranger} onInput=${set('arranger')} />
      <${Field} label=${tr('別名（每行一個，搜尋時也找得到）')} value=${f.aliases} onInput=${set('aliases')} multiline wide />
    </div>
    <${CreditLine} credits=${d.credits || []} onGo=${close} />
    ${d.entries.length > 0 && html`<p class="hint">${tr('收錄於：{entries}', { entries: d.entries.map((e, i) => html`${i ? tr('、') : ''}<a class="link" href=${href('album/' + e.album_id)} onClick=${close}>${e.album}</a>`) })}</p>`}`}
  <//>`;
}

// CreditLine says who a song is credited to, each name a link to its page (D13): the names as
// written above are what they come from, divided as the user said on the page of names.
const roleNames = words({ artist: '演唱', voice: '聲優', composer: '作曲', lyricist: '作詞', arranger: '編曲' });

export function CreditLine({ credits, onGo }) {
  if (!credits.length) return null;
  const roles = [...new Set(credits.map((c) => c.role))];
  return html`<dl class="credit-line">${roles.map((r) => html`<div key=${r}><dt>${roleNames[r] || r}</dt><dd>
    ${credits.filter((c) => c.role === r).map((c, i) => html`${i ? tr('、') : ''}<a class="link" href=${href(`artist/${c.artist_id}?name=${encodeURIComponent(c.name)}`)}
      onClick=${onGo}>${c.name}</a>${c.credited_as ? tr('（{credited_as}）', { credited_as: c.credited_as }) : ''}`)}</dd></div>`)}</dl>
    <p class="hint">${tr('一個名稱其實是幾位歌手時，到{link}確認。', { link: html`<a class="link" href=${href('splits')} onClick=${onGo}>${tr('拆分歌手名稱')}</a>` })}</p>`;
}

// ---- albums ----

export function editAlbum(album) {
  showDialog((close) => html`<${AlbumEditor} album=${album} close=${close} />`);
}

// numberIn reads a disc or a track number typed (in the row-th row of several), or fails saying it is
// none: "9/12", say.
export function numberIn(typed, disc, row = 0) {
  const n = Number(typed);
  if (!Number.isInteger(n) || n < (disc ? 1 : 0) || n > 999) {
    throw new Error(row ? (disc ? tr('第 {row} 列的碟號不是有效的數字', { row }) : tr('第 {row} 列的曲序不是有效的數字', { row }))
      : disc ? tr('碟號不是有效的數字') : tr('曲序不是有效的數字'));
  }
  return n;
}

function AlbumEditor({ album, close }) {
  const init = { title: album.title, album_artist: album.album_artist, date: album.date, catalog: album.catalog, edition: album.edition,
    aliases: album.aliases.join('\n'), kind: '' };
  const [f, setF] = useState(init);
  const start = album.entries.map((e) => ({ entry_id: e.entry_id, disc_no: String(e.disc_no), track_no: String(e.track_no), title: e.title, artist: e.artist }));
  const [rows, setRows] = useState(start);
  const [busy, run] = useRunner();
  const set = (k) => (v) => setF({ ...f, [k]: v });
  const setRow = (i, k) => (v) => setRows(rows.map((r, j) => (j === i ? { ...r, [k]: v } : r)));
  const save = () => run(async () => {
    if (!f.title.trim()) throw new Error(tr('專輯名稱不能是空白'));
    const body = {};
    for (const k of ['title', 'album_artist', 'date', 'catalog', 'edition']) if (f[k] !== init[k]) body[k] = f[k];
    if (f.aliases !== init.aliases) body.aliases = lines(f.aliases);
    if (f.kind) body.kind = f.kind;
    const entries = [];
    rows.forEach((r, i) => {
      const o = start[i], e = { entry_id: r.entry_id };
      for (const k of ['disc_no', 'track_no']) {
        if (r[k] === o[k]) continue;
        e[k] = numberIn(r[k], k === 'disc_no', i + 1);
      }
      if (r.title !== o.title) {
        if (!r.title.trim()) throw new Error(tr('第 {i} 列的曲名是空白', { i: i + 1 }));
        e.title = r.title;
      }
      if (r.artist !== o.artist) e.artist = r.artist;
      if (Object.keys(e).length > 1) entries.push(e);
    });
    if (entries.length) body.entries = entries;
    done(await api('PATCH', '/albums/' + album.id, body), tr('已更新專輯資訊'));
    close();
  });
  return html`<${Dialog} title=${tr('編輯專輯資訊')} wide onClose=${close} actions=${html`
      <button class="btn text" onClick=${close}>${tr('取消')}</button>
      <button class="btn filled" disabled=${busy} onClick=${save}>${tr('儲存')}</button>`}>
    <p class="hint">${tr('只改 {siteName} 的資料，不改寫音檔。每次儲存都會記在修改紀錄，可以撤回。', { siteName: siteName() })}</p>
    <div class="form-grid">
      <${Field} label=${tr('專輯名稱')} value=${f.title} onInput=${set('title')} wide />
      <${Field} label=${tr('專輯歌手')} value=${f.album_artist} onInput=${set('album_artist')} />
      <${Field} label=${tr('日期')} value=${f.date} onInput=${set('date')} placeholder=${tr('年-月-日')} />
      <${Field} label=${tr('型號')} value=${f.catalog} onInput=${set('catalog')} placeholder=${tr('CD 上的型號')} />
      <${Field} label=${tr('版本')} value=${f.edition} onInput=${set('edition')} placeholder=${tr('初回限定盤、Remaster…')} />
      <${KindPicker} value=${f.kind} onChange=${set('kind')} allowKeep />
      <${Field} label=${tr('別名（每行一個）')} value=${f.aliases} onInput=${set('aliases')} multiline rows=${2} wide />
    </div>
    <div class="section-head"><h3 class="section-title small">${tr('歌曲')}</h3>
      <button class="btn text wraps" disabled=${!f.album_artist.trim()} onClick=${() => setRows(rows.map((r) => ({ ...r, artist: f.album_artist })))}>${tr('全部的歌手設為專輯歌手')}</button></div>
    <div class="entry-rows">
      <div class="entry-row head" aria-hidden="true"><span>${tr('碟')}</span><span>${tr('曲序')}</span><span>${tr('曲名')}</span><span>${tr('歌手')}</span></div>
      ${rows.map((r, i) => html`<div class="entry-row" role="group" aria-label=${tr('第 {i} 列', { i: i + 1 })} key=${r.entry_id}>
        <input aria-label=${tr('碟號')} inputmode="numeric" value=${r.disc_no} onInput=${(e) => setRow(i, 'disc_no')(e.target.value)} />
        <input aria-label=${tr('曲序')} inputmode="numeric" value=${r.track_no} onInput=${(e) => setRow(i, 'track_no')(e.target.value)} />
        <input aria-label=${tr('曲名')} value=${r.title} onInput=${(e) => setRow(i, 'title')(e.target.value)} />
        <input aria-label=${tr('歌手')} value=${r.artist} placeholder=${tr('歌手')} onInput=${(e) => setRow(i, 'artist')(e.target.value)} />
      </div>`)}
    </div>
  <//>`;
}

export function changeCover(album) {
  const input = document.createElement('input');
  input.type = 'file';
  input.accept = 'image/jpeg,image/png';
  input.onchange = async () => {
    const file = input.files[0];
    if (!file) return;
    if (file.size > 16 << 20) return toast(tr('圖片超過 16 MB'), 'error');
    toast(tr('上傳封面中…'));
    try {
      done(await api('PUT', `/albums/${album.id}/cover`, file, { contentType: file.type }), tr('已更換封面'));
    } catch (e) {
      toast(e.message, 'error');
    }
  };
  input.click();
}

export function restoreAlbum(album) {
  confirmDialog(() => ({
    title: tr('恢復原標籤'), action: tr('恢復'),
    children: html`<p>${tr('把「{title}」恢復成匯入時音檔標籤的樣子：', { title: album.title })}</p>
      <ul class="plain-list"><li>${tr('專輯名稱、專輯歌手、日期，以及每首歌的曲名、歌手、碟號、曲序')}</li>
      <li>${tr('合併進來的歌曲回到原本的專輯，拆分出去的歌曲回到這張專輯')}</li>
      <li>${tr('型號、版本與 MusicBrainz 資料清除；別名與封面不變')}</li></ul>
      <p class="hint">${tr('可在修改紀錄撤回。')}</p>`,
    onConfirm: async () => done(await post(`/albums/${album.id}/restore`), tr('已恢復原標籤')),
  }));
}

export function removeFromAlbum(album, item) {
  post(`/albums/${album.id}/remove`, { entries: [item.entryId] })
    .then((res) => done(res, tr('已從專輯移除「{title}」，歌曲仍在「歌曲」分頁', { title: item.title })), (e) => toast(e.message, 'error'));
}

export function removeAlbum(album) {
  showDialog((close) => html`<${RemoveAlbum} album=${album} close=${close} />`);
}

// extrasNote says what albums keep besides their songs, which goes with them (review #318): map is the
// answer of GET /albums/extras.
export function extrasNote(map) {
  const sum = (k) => Object.values(map || {}).reduce((n, x) => n + x[k], 0);
  const list = [sum('pictures') && tr('內頁圖 {sum} 張', { sum: sum('pictures') }), sum('sidecars') && tr('CUE 與 log {sum} 個', { sum: sum('sidecars') }), sum('covers') && tr('封面')].filter(Boolean);
  return list.length ? tr('{list}也一起刪除。', { list: list.join(tr('、')) }) : '';
}

function RemoveAlbum({ album, close }) {
  const [mode, setMode] = useState('keep');
  const [busy, run] = useRunner();
  const extras = useLoad(() => get('/albums/extras?ids=' + album.id), [album.id]);
  const submit = () => run(async () => {
    const q = new URLSearchParams({ members: album.members || '' });
    if (mode === 'delete') {
      q.set('tracks', '1');
      q.set('extras', extras.data[album.id].token); // what it keeps, as said here (review #318)
    }
    const res = await api('DELETE', `/albums/${album.id}?${q}`).catch(stale);
    if (res === CHANGED) {
      changed();
      toast(tr('專輯「{title}」在別處有了變動（加入或換了歌曲、圖片），這次沒有移除任何東西；請看過現在的內容再決定', { title: album.title }), 'error');
      close();
      return;
    }
    if (res === GONE) {
      changed();
      toast(tr('專輯「{title}」已經不在曲庫裡（在別處移除了），這次沒有刪除任何東西', { title: album.title }));
    } else if (mode === 'delete') {
      changed();
      toast(tr('已刪除專輯與 {deleted_tracks} 首歌曲{trashLeft}', { deleted_tracks: res.deleted_tracks, trashLeft: trashLeft(res) }));
    } else {
      done(res, tr('已移除「{title}」，歌曲仍在「歌曲」分頁', { title: album.title }));
    }
    close();
    go('library/albums');
  });
  return html`<${Dialog} title=${tr('移除專輯')} onClose=${close} actions=${html`
      <button class="btn text" onClick=${close}>${tr('取消')}</button>
      <button class=${'btn filled' + (mode === 'delete' ? ' danger' : '')} disabled=${busy || (mode === 'delete' && !extras.data)} onClick=${submit}>${mode === 'delete' ? tr('永久刪除') : tr('移除')}</button>`}>
    <div class="choice-list" role="radiogroup">
      <label class=${mode === 'keep' ? 'on' : ''}><input type="radio" checked=${mode === 'keep'} onChange=${() => setMode('keep')} />
        <span><b>${tr('只移除專輯')}</b><span class="sub">${tr('歌曲留在「歌曲」分頁，音檔不動。可在修改紀錄撤回。')}</span></span></label>
      <label class=${mode === 'delete' ? 'on' : ''}><input type="radio" checked=${mode === 'delete'} onChange=${() => setMode('delete')} />
        <span><b>${tr('連同歌曲永久刪除')}</b><span class="sub">${tr('只在這張專輯的歌曲從曲庫刪除；{trashNote}。{extrasNote}無法在 {siteName} 撤回。也收錄在其他專輯的歌曲與音檔不受影響。', { trashNote: trashNote(), extrasNote: extrasNote(extras.data), siteName: siteName() })}</span></span></label>
    </div>
    ${mode === 'delete' && html`<${ErrorBox} error=${extras.error} onRetry=${extras.reload} />`}
  <//>`;
}

export function splitAlbum(album) {
  showDialog((close) => html`<${Split} album=${album} close=${close} />`);
}

function Split({ album, close }) {
  const [title, setTitle] = useState(album.title);
  const [sel, setSel] = useState(() => new Set());
  const [busy, run] = useRunner();
  const toggle = (id) => setSel((s) => {
    const n = new Set(s);
    if (n.has(id)) n.delete(id);
    else n.add(id);
    return n;
  });
  const submit = () => run(async () => {
    const res = await post(`/albums/${album.id}/split`, { title, entries: [...sel] });
    if (done(res, tr('已拆分出「{title}」', { title }))) {
      close();
      go('album/' + res.album_id);
    }
  });
  return html`<${Dialog} title=${tr('拆分專輯')} onClose=${close} actions=${html`
      <button class="btn text" onClick=${close}>${tr('取消')}</button>
      <button class="btn filled" disabled=${busy || !sel.size || !title.trim()} onClick=${submit}>${tr('拆分 {size} 首', { size: sel.size || '' })}</button>`}>
    <p class="hint">${tr('選取的歌曲會移到一張新專輯（專輯歌手、日期、封面沿用這張）。可在修改紀錄撤回。')}</p>
    <${Field} label=${tr('新專輯名稱')} value=${title} onInput=${setTitle} />
    <ul class="check-list">${album.entries.map((e) => html`<li key=${e.entry_id}><label>
      <input type="checkbox" checked=${sel.has(e.entry_id)} onChange=${() => toggle(e.entry_id)} />
      <span class="num">${e.disc_no > 1 ? e.disc_no + '-' : ''}${e.track_no || ''}</span><span class="grow">${e.title}</span></label></li>`)}</ul>
  <//>`;
}

export function mergeAlbum(album) {
  showDialog((close) => html`<${Merge} album=${album} close=${close} />`);
}

function Merge({ album, close }) {
  const [q, setQ] = useState(album.title);
  const [term, setTerm] = useState(album.title);
  const [target, setTarget] = useState(null);
  const [busy, run] = useRunner();
  useEffect(() => {
    const t = setTimeout(() => setTerm(q), 250);
    return () => clearTimeout(t);
  }, [q]);
  const res = useLoad(() => (term.trim() ? get('/search?q=' + encodeURIComponent(term)) : Promise.resolve({ albums: [] })), [term]);
  const albums = res.data ? res.data.albums.filter((a) => a.id !== album.id) : [];
  const submit = () => run(async () => {
    if (done(await post(`/albums/${album.id}/merge`, { into: target.id }), tr('已合併到「{title}」', { title: target.title }))) {
      close();
      go('album/' + target.id);
    }
  });
  if (target) {
    return html`<${Dialog} title=${tr('合併專輯')} onClose=${close} actions=${html`
        <button class="btn text" onClick=${() => setTarget(null)}>${tr('返回')}</button>
        <button class="btn filled" disabled=${busy} onClick=${submit}>${tr('合併')}</button>`}>
      <p>${tr('把「{title}」的 {n} 首移到「{title2}」{album_artist}？', { title: album.title, n: album.entries.length, title2: target.title, album_artist: target.album_artist ? tr('（{album_artist}）', { album_artist: target.album_artist }) : '' })}</p>
      <ul class="plain-list hint">
        <li>${tr('同一個音檔已在「{title}」的不會重複加入。', { title: target.title })}</li>
        ${album.original && html`<li>${tr('之後用「{title}」原本的標籤匯入的檔案也會歸到「{title2}」。', { title: album.title, title2: target.title })}</li>`}
        <li>${tr('可在修改紀錄撤回，或在專輯頁「恢復原標籤」拆回來。')}</li>
      </ul>
    <//>`;
  }
  return html`<${Dialog} title=${tr('合併到其他專輯')} onClose=${close} actions=${html`<button class="btn text" onClick=${close}>${tr('取消')}</button>`}>
    <p class="hint">${tr('選擇要把「{title}」併入的專輯，例如同一張專輯被拆成兩張時。', { title: album.title })}</p>
    <label class="search-field small"><${Icon} name="search" /><input type="search" value=${q} placeholder=${tr('搜尋專輯')} aria-label=${tr('搜尋專輯')}
      onInput=${(e) => setQ(e.target.value)} autofocus /></label>
    ${res.loading ? html`<${Spinner} />` : html`<${ErrorBox} error=${res.error} onRetry=${res.reload} />`}
    ${res.data && !albums.length && html`<${Empty} icon="album">${tr('找不到其他專輯')}<//>`}
    <ul class="list">${albums.map((a) => html`<li key=${a.id}><button class="row plain wide" onClick=${() => setTarget(a)}>
      <${Cover} id=${a.cover_id} size=${96} className="thumb" />
      <span class="grow track-text"><span class="title">${a.title}</span><span class="sub">${[a.album_artist, a.date, tr('{tracks} 首', { tracks: a.tracks })].filter(Boolean).join(' · ')}</span></span>
    </button></li>`)}</ul>
  <//>`;
}

// ---- MusicBrainz ----

export function identifyAlbum(album) {
  showDialog((close) => html`<${Identify} album=${album} close=${close} />`);
}

// The artist to search with: the album artist, or for "Various Artists" the most common track artist
// (singles get that album artist when their instrumentals credit someone else).
function searchArtist(album) {
  if (album.album_artist && album.album_artist.toLowerCase() !== 'various artists') return album.album_artist;
  const n = {};
  for (const e of album.entries) if (e.artist) n[e.artist] = (n[e.artist] || 0) + 1;
  return Object.keys(n).sort((a, b) => n[b] - n[a])[0] || '';
}

function Identify({ album, close }) {
  const [q, setQ] = useState({ title: album.title, artist: searchArtist(album), catalog: album.catalog });
  const [cands, setCands] = useState(null);
  const [prop, setProp] = useState(null);
  const [error, setError] = useState(null);
  const [busy, setBusy] = useState(false);
  const step = async (f) => {
    setBusy(true);
    setError(null);
    try {
      await f();
    } catch (e) {
      setError(e);
    }
    setBusy(false);
  };
  const search = (e) => {
    e && e.preventDefault();
    step(async () => {
      const p = new URLSearchParams({ title: q.title, artist: q.artist, catalog: q.catalog });
      setCands((await get(`/albums/${album.id}/identify?${p}`)).candidates);
    });
  };
  const choose = (c) => step(async () => setProp(await get(`/albums/${album.id}/identify/${c.id}`)));

  if (prop) {
    const r = prop.release;
    return html`<${ProposalStep} album=${album} prop=${prop} source="MusicBrainz" close=${close} onBack=${() => setProp(null)}
      head=${html`<b>${r.title}</b><span class="sub">${[r.artist, r.date, r.country, r.label, r.catalog, r.discs ? tr('{discs} 張', { discs: r.discs }) : r.format].filter(Boolean).join(' · ')}</span>
        <a class="sub link" href=${'https://musicbrainz.org/release/' + r.id} target="_blank" rel="noopener noreferrer">${tr('在 MusicBrainz 查看')}</a>`}
      coverText=${tr('使用 Cover Art Archive 的封面')} linkText=${tr('記住對應的 MusicBrainz 發行與錄音 ID')}
      apply=${async (keys) => done(await post(`/albums/${album.id}/identify/${r.id}`, { keys }), tr('已套用 MusicBrainz 的資料'))} />`;
  }

  return html`<${Dialog} title=${tr('從 MusicBrainz 辨識')} wide onClose=${close} actions=${html`<button class="btn text" onClick=${close}>${tr('關閉')}</button>`}>
    <p class="hint">${tr('按「搜尋」時，會把下面三個欄位，以及這張專輯的年份與歌曲數，送到 MusicBrainz（musicbrainz.org）查詢；不會送出音檔或其他資料。找到的資料只在你勾選並套用後才會寫入。')}</p>
    <form class="form-grid" onSubmit=${search}>
      <${Field} label=${tr('專輯名稱')} value=${q.title} onInput=${(v) => setQ({ ...q, title: v })} wide />
      <${Field} label=${tr('歌手')} value=${q.artist} onInput=${(v) => setQ({ ...q, artist: v })} />
      <${Field} label=${tr('型號')} value=${q.catalog} onInput=${(v) => setQ({ ...q, catalog: v })} placeholder=${tr('CD 上的型號')} />
      <div class="span"><button class="btn tonal" disabled=${busy || (!q.title.trim() && !q.catalog.trim())}><${Icon} name="search" />${tr('搜尋')}</button></div>
    </form>
    <${ErrorBox} error=${error} />
    ${busy && html`<${Spinner} />`}
    ${cands && !cands.length && html`<${Empty} icon="search">${tr('MusicBrainz 沒有找到。可以改用型號，或縮短專輯名稱再試。')}<//>`}
    ${cands && cands.length > 0 && html`<ul class="list">${cands.map((c) => html`<li key=${c.id}>
      <button class="row plain wide" disabled=${busy} onClick=${() => choose(c)}>
        <span class="grow track-text"><span class="title">${c.title}${c.disambiguation ? html` <span class="sub">(${c.disambiguation})</span>` : ''}</span>
          <span class="sub">${[c.artist, c.date, c.country, c.label, c.catalog].filter(Boolean).join(' · ')}</span>
          <span class="sub">${[c.format, tr('{tracks} 首', { tracks: c.tracks }), c.type].filter(Boolean).join(' · ')}${album.tracks !== c.tracks ? tr('（這張有 {tracks} 首）', { tracks: album.tracks }) : ''}</span></span>
        <span class="chip">${c.score}</span>
      </button></li>`)}</ul>`}
  <//>`;
}

// ProposalStep lists what applying looked-up data would change; the user picks the fields. Changes
// of linked IDs (mb_*) are one switch, the cover another.
function ProposalStep({ album, prop, source, head, coverText, linkText, onBack, apply, close }) {
  const ids = prop.changes.filter((x) => x.field.startsWith('mb_'));
  const visible = prop.changes.filter((x) => !x.field.startsWith('mb_'));
  const [picked, setPicked] = useState(() => new Set(visible.filter((x) => x.default).map((x) => x.key)));
  const [link, setLink] = useState(true);
  const [cover, setCover] = useState(prop.cover && !album.cover_id);
  const [error, setError] = useState(null);
  const [busy, setBusy] = useState(false);
  const submit = async () => {
    const keys = [...picked];
    if (link) keys.push(...ids.map((x) => x.key));
    if (cover) keys.push('cover');
    setBusy(true);
    setError(null);
    try {
      await apply(keys);
      close();
    } catch (e) {
      setError(e);
      setBusy(false);
    }
  };
  const toggle = (key) => setPicked((s) => {
    const n = new Set(s);
    if (n.has(key)) n.delete(key);
    else n.add(key);
    return n;
  });
  const groups = [];
  for (const c of visible) {
    const g = groups.find((x) => x.label === c.label);
    if (g) g.items.push(c);
    else groups.push({ label: c.label, items: [c] });
  }
  return html`<${Dialog} title=${tr('套用 {source} 資料', { source })} wide onClose=${close} actions=${html`
      <button class="btn text" onClick=${onBack}>${tr('返回')}</button>
      <span class="grow"></span>
      <button class="btn text" onClick=${close}>${tr('取消')}</button>
      <button class="btn filled" disabled=${busy || (!picked.size && !cover && !(link && ids.length))} onClick=${submit}>${tr('套用')}</button>`}>
    <div class="mb-head">${head}</div>
    <p class="hint">${tr('對上 {matched} 首{unmatched}。勾選要套用的欄位；長度不符的預設不勾。套用後可在修改紀錄撤回。', { matched: prop.matched, unmatched: prop.unmatched ? tr('，{unmatched} 首對不上（保持不變）', { unmatched: prop.unmatched }) : '' })}</p>
    ${visible.length > 0 && html`<div class="file-tools">
      <button class="btn text" onClick=${() => setPicked(new Set(visible.map((x) => x.key)))}>${tr('全選')}</button>
      <button class="btn text" onClick=${() => setPicked(new Set())}>${tr('全不選')}</button></div>`}
    ${!visible.length && html`<p>${tr('這張專輯的資料已和 {source} 一致。', { source })}</p>`}
    ${groups.map((g) => html`<div class="diff-group" key=${g.label}>
      <div class="diff-label">${g.label || tr('專輯##one')}</div>
      ${g.items.map((c) => html`<label class="diff-row" key=${c.key}>
        <input type="checkbox" checked=${picked.has(c.key)} onChange=${() => toggle(c.key)} />
        <span class="diff-field">${fieldName(c.target, c.field)}</span>
        <span class="diff-values"><span class="old">${shown(c.old, c.field)}</span><span class="arrow">→</span><span class="new">${c.new}</span>
          ${c.warn && html`<span class="warn-text">${reasonSaid(c.warn_is) || c.warn}</span>`}</span>
      </label>`)}
    </div>`)}
    ${(prop.cover || ids.length > 0) && html`<div class="diff-group">
      ${prop.cover && html`<label class="diff-row"><input type="checkbox" checked=${cover} onChange=${() => setCover(!cover)} />
        <span class="diff-field">${tr('封面')}</span><span class="diff-values">${coverText}${album.cover_id ? tr('（取代目前的封面）') : ''}</span></label>`}
      ${ids.length > 0 && html`<label class="diff-row"><input type="checkbox" checked=${link} onChange=${() => setLink(!link)} />
        <span class="diff-field">${tr('連結')}</span><span class="diff-values">${linkText}</span></label>`}
    </div>`}
    <${ErrorBox} error=${error} />
  <//>`;
}

// ---- VGMdb ----

export function vgmdbAlbum(album) {
  showDialog((close) => html`<${VGMdbImport} album=${album} close=${close} />`);
}

// The credit to use as album artist when the user does not choose: who performs, else who wrote it.
const artistRoles = [/perform|vocal|cast|voice|artist|singer|出演|歌/i, /compos|作曲/i];

function creditValue(c, other) {
  const names = c.names.map((n, i) => (other && c.others[i]) || n);
  return names.join(', ');
}

function VGMdbImport({ album, close }) {
  const [found, setFound] = useState(null); // what the pasted page gave
  const [text, setText] = useState('');
  const [title, setTitle] = useState('');
  const [artist, setArtist] = useState('');
  const [prop, setProp] = useState(null);
  const [error, setError] = useState(null);
  const [busy, setBusy] = useState(false);
  const read = (pasted) => {
    const a = parseVGMdb(pasted);
    if (!a) {
      setError(new Said(() => tr('看不出是 VGMdb 的專輯頁。請在專輯頁全選後複製，再貼上整頁內容。')));
      return;
    }
    setError(null);
    setFound(a);
    setTitle(a.titles.find(hasKana) || a.titles[0]);
    const credit = artistRoles.map((re) => a.credits.find((c) => re.test(c.role))).find(Boolean);
    setArtist(credit ? creditValue(credit, hasKana(credit.others.join(''))) : '');
  };
  const onPaste = (e) => {
    const html = e.clipboardData.getData('text/html');
    const plain = e.clipboardData.getData('text/plain');
    if (!html && !plain) return;
    e.preventDefault();
    setText(plain);
    read({ html, text: plain });
  };
  const body = () => ({
    album: { id: found.id, title, album_artist: artist, date: found.date, catalog: found.catalog, cover: found.cover,
      discs: found.discs.map((d) => ({ tracks: d.tracks })) },
  });
  const compare = async () => {
    setBusy(true);
    setError(null);
    try {
      setProp(await post(`/albums/${album.id}/vgmdb`, body()));
    } catch (e) {
      setError(e);
    }
    setBusy(false);
  };

  if (prop) {
    const tracks = found.discs.reduce((n, d) => n + d.tracks.length, 0);
    return html`<${ProposalStep} album=${album} prop=${prop} source="VGMdb" close=${close} onBack=${() => setProp(null)}
      head=${html`<b>${title}</b><span class="sub">${[artist, found.date, found.catalog, tr('{n} 張 {tracks} 首', { n: found.discs.length, tracks })].filter(Boolean).join(' · ')}</span>
        ${found.id > 0 && html`<a class="sub link" href=${'https://vgmdb.net/album/' + found.id} target="_blank" rel="noopener noreferrer">${tr('在 VGMdb 查看')}</a>`}`}
      coverText=${tr('使用 VGMdb 的封面（套用時從 media.vgm.io 下載）')}
      apply=${async (keys) => done(await post(`/albums/${album.id}/vgmdb/apply`, { ...body(), keys }), tr('已套用 VGMdb 的資料'))} />`;
  }

  const words = album.catalog || album.title;
  const search = 'https://vgmdb.net/search?' + new URLSearchParams({ q: words });
  // VGMdb's own search wants the words in its order; Google finds pages by other names too.
  const google = 'https://www.google.com/search?' + new URLSearchParams({ q: 'site:vgmdb.net ' + words });
  if (!found) {
    return html`<${Dialog} title=${tr('從 VGMdb 匯入')} wide onClose=${close} actions=${html`
        <button class="btn text" onClick=${close}>${tr('取消')}</button>
        <button class="btn filled" disabled=${!text.trim()} onClick=${() => read({ text })}>${tr('讀取')}</button>`}>
      <p class="hint">${tr('VGMdb 沒有開放 API，也會擋下伺服器的連線，所以請在你自己的瀏覽器打開專輯頁，複製後貼到這裡。{siteName} 不會連到 vgmdb.net；只有在你選擇套用封面時，才會從 VGMdb 的圖片網址（media.vgm.io）下載封面。', { siteName: siteName() })}</p>
      <ol class="steps">
        <li>${tr('搜尋「{words}」：{vgmdb}，找不到時{google}；打開對的專輯頁。', { words,
          vgmdb: html`<a class="link" href=${search} target="_blank" rel="noopener noreferrer">${tr('在 VGMdb 搜尋')}</a>`,
          google: html`<a class="link" href=${google} target="_blank" rel="noopener noreferrer">${tr('用 Google 搜尋 VGMdb')}</a>` })}</li>
        <li>${tr('想要日文曲名，先把曲目表（Tracklist）切到「Japanese」。')}</li>
        <li>${tr('在專輯頁全選（Ctrl+A／⌘A）並複製，回到這裡貼在下面。')}</li>
      </ol>
      <label class="field">${tr('VGMdb 專輯頁內容')}
        <textarea class="paste-box" rows="6" value=${text} placeholder=${tr('在這裡貼上')} onPaste=${onPaste} onInput=${(e) => setText(e.target.value)}></textarea></label>
      <${ErrorBox} error=${error} />
    <//>`;
  }

  const tracks = found.discs.reduce((n, d) => n + d.tracks.length, 0);
  const first = found.discs[0].tracks.slice(0, 3).map((t) => t.title).join(tr('、'));
  return html`<${Dialog} title=${tr('從 VGMdb 匯入')} wide onClose=${close} actions=${html`
      <button class="btn text" onClick=${() => { setFound(null); setText(''); }}>${tr('重新貼上')}</button>
      <span class="grow"></span>
      <button class="btn text" onClick=${close}>${tr('取消')}</button>
      <button class="btn filled" disabled=${busy || !title.trim()} onClick=${compare}>${tr('比對')}</button>`}>
    <p class="hint">${tr('讀到 {n} 張 {tracks} 首{language}：{first}。這張專輯有 {n2} 首。', { n: found.discs.length, tracks, language: found.language ? tr('（曲目表：{language}）', { language: found.language }) : '', first: tracks > 3 ? first + '…' : first, n2: album.entries.length })}</p>
    <div class="form-grid">
      <label class="field span">${tr('專輯名稱')}
        <select value=${title} onChange=${(e) => setTitle(e.target.value)}>${found.titles.map((t) => html`<option key=${t} value=${t}>${t}</option>`)}</select></label>
      <label class="field span">${tr('專輯歌手')}
        <select value=${artist} onChange=${(e) => setArtist(e.target.value)}>
          <option value="">${tr('不變')}</option>
          ${found.credits.flatMap((c) => [creditValue(c, false), creditValue(c, true)].filter((v, i, all) => all.indexOf(v) === i)
            .map((v) => html`<option key=${c.role + v} value=${v}>${tr('{role}：{v}', { role: c.role, v })}</option>`))}
        </select></label>
      <div class="field">${tr('型號')}<span class="value">${found.catalog || tr('（沒有）')}</span></div>
      <div class="field">${tr('發行日期')}<span class="value">${found.date || tr('（沒有）')}</span></div>
    </div>
    <p class="hint">${tr('VGMdb 沒有每首的歌手；選擇的專輯歌手也會填到沒有歌手的歌曲。{x}下一步會列出所有差異，由你勾選要套用的欄位。', { x: found.cover ? '' : tr('貼上的內容裡沒有封面（用純文字貼上時會這樣）。') })}</p>
    <${ErrorBox} error=${error} />
  <//>`;
}

// ---- folders as albums ----

// FolderAlbums offers albums for standalone songs imported from a folder that names the album.
export function folderAlbums(groups) {
  showDialog((close) => html`<${FolderAlbumsDialog} groups=${groups} close=${close} />`);
}

// sourceName says where a folder was imported from: folders of different imports are told apart.
const sourceName = (s) => {
  const at = s.at ? fmtMoment(s.at, { year: 'numeric', month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' }) : '';
  const kind = { download: tr('下載'), upload: tr('上傳'), local: tr('伺服器資料夾'), inbox: tr('Drive 收件匣'), source: tr('來源') }[s.kind] || tr('匯入');
  return [s.kind === 'download' || s.kind === 'local' || s.kind === 'source' ? tr('{kind}「{name}」', { kind, name: s.name }) : kind, at].filter(Boolean).join(' · ');
};

function FolderAlbumsDialog({ groups, close }) {
  const [rows, setRows] = useState(() => groups.map((g) => ({ key: g.key, title: g.title, album_artist: g.album_artist, on: true })));
  const [error, setError] = useState(null);
  const [busy, setBusy] = useState(false);
  const set = (i, patch) => setRows((rs) => rs.map((r, j) => (j === i ? { ...r, ...patch } : r)));
  const chosen = rows.filter((r) => r.on && r.title.trim());
  const songs = chosen.reduce((n, r) => n + groups.find((g) => g.key === r.key).tracks.length, 0);
  const submit = async () => {
    setBusy(true);
    setError(null);
    try {
      const res = await post('/organize/folders', { folders: chosen.map(({ key, title, album_artist }) => ({ key, title, album_artist })) });
      done(res, tr('已整理 {n} 個資料夾', { n: chosen.length }));
      close();
    } catch (e) {
      setError(e);
      setBusy(false);
    }
  };
  return html`<${Dialog} title=${tr('依資料夾整理專輯')} wide onClose=${close} actions=${html`
      <button class="btn text" onClick=${close}>${tr('取消')}</button>
      <button class="btn filled" disabled=${busy || !chosen.length} onClick=${submit}>${tr('整理 {n} 個資料夾（{songs} 首）', { n: chosen.length, songs })}</button>`}>
    <p class="hint">${tr('這些歌曲的檔案沒有專輯標籤，但資料夾說明了它們屬於哪張專輯：同一資料夾的其他檔案已在某張專輯裡的，就加入那張（例如 Disc1 的廣播加入 Disc2 已有的專輯）；整個資料夾都沒有標籤的，以資料夾名稱建立新專輯。碟號取自 Disc 資料夾，曲序取自檔名裡的數字；沒有歌手的歌曲會填上專輯歌手。之後下載到同一資料夾的檔案也會歸到同一張。可在修改紀錄撤回。')}</p>
    <div class="file-tools">
      <button class="btn text" onClick=${() => setRows((rs) => rs.map((r) => ({ ...r, on: true })))}>${tr('全選')}</button>
      <button class="btn text" onClick=${() => setRows((rs) => rs.map((r) => ({ ...r, on: false })))}>${tr('全不選')}</button></div>
    ${rows.map((r, i) => {
      const g = groups[i];
      const names = g.tracks.map((t) => t.file);
      return html`<div class="diff-group folder-group" key=${r.key}>
        <label class="diff-row"><input type="checkbox" checked=${r.on} onChange=${() => set(i, { on: !r.on })} />
          <span class="grow track-text"><span class="path">${g.folder}</span>
            <span class="sub">${sourceName(g.source)}</span>
            <span class="sub">${tr('{n} 首 · {names}', { n: g.tracks.length, names: names.length > 2 ? `${names[0]} … ${names[names.length - 1]}` : names.join(tr('、')) })}</span>
            ${g.join
              ? html`<span class="sub">${tr('加入專輯「{title}」{album_artist}', { title: g.title, album_artist: g.album_artist ? tr('（{album_artist}）', { album_artist: g.album_artist }) : '' })}</span>`
              : html`<span class="sub">${g.album_id ? tr('加入曲庫中同名的專輯') : tr('建立新專輯')}</span>`}</span></label>
        ${r.on && !g.join && html`<div class="form-grid">
          <${Field} label=${tr('專輯名稱')} value=${r.title} onInput=${(v) => set(i, { title: v })} wide />
          <${Field} label=${tr('專輯歌手')} value=${r.album_artist} placeholder=${tr('未知')} onInput=${(v) => set(i, { album_artist: v })} wide />
        </div>`}
      </div>`;
    })}
    <${ErrorBox} error=${error} />
  <//>`;
}

// ---- artists ----

export function renameArtist(artist) {
  showDialog((close) => html`<${TextDialog} title=${tr('歌手改名')} label=${tr('名稱')} initial=${artist.name} close=${close}
    hint=${tr('所有歌手或專輯歌手剛好是「{name}」的歌曲與專輯都會改成新名稱。新名稱已存在時會合在一起。可在修改紀錄撤回。', { name: artist.name })}
    onSubmit=${async (name) => {
      const res = await api('PATCH', '/artists/' + artist.id, { name });
      if (done(res, tr('已改名')) && res.artist_id !== artist.id) go('artist/' + res.artist_id);
    }} />`);
}

export function editArtistAliases(artist) {
  showDialog((close) => html`<${TextDialog} title=${tr('編輯別名')} label=${tr('別名（每行一個）')} multiline initial=${artist.aliases.join('\n')} close=${close}
    hint=${tr('例如羅馬字、舊名、簡稱。搜尋別名時也會找到這位歌手。')}
    onSubmit=${async (text) => done(await api('PATCH', '/artists/' + artist.id, { aliases: lines(text) }), tr('已更新別名'))} />`);
}

// ---- one artist under two names (D13) ----

const sameReasons = words({
  case: '只差大小寫、全形半形、平假名片假名或空格', order: '同一個羅馬字名字，姓和名的順序相反', reading: '假名的讀音和羅馬字一樣',
  given: '名字的讀音一樣，姓氏一個是漢字：請確認是同一人',
});

// mergeArtist says an artist is another one, under a name chosen of the two: picked from those that
// look like the same artist, or found by name.
export function mergeArtist(artist) {
  showDialog((close) => html`<${MergeArtist} artist=${artist} close=${close} />`);
}

function MergeArtist({ artist, close }) {
  const same = useLoad(() => get(`/artists/same?artist=${artist.id}`), []); // this artist's pairs only (#282)
  const [q, setQ] = useState('');
  const [found, setFound] = useState(null);
  const [other, setOther] = useState(null);
  const [keep, setKeep] = useState(null);
  const [busy, run] = useRunner();
  // Only what is typed now is answered: what was found for it goes as soon as it changes, and an
  // answer to an earlier one coming in late is not taken, nor its names offered (#280).
  useEffect(() => {
    setFound(null);
    const term = q.trim();
    if (!term) return undefined;
    const asked = new AbortController();
    const t = setTimeout(() => get('/artists?limit=20&q=' + encodeURIComponent(term), { signal: asked.signal })
      .then((v) => !asked.signal.aborted && setFound(v), () => !asked.signal.aborted && setFound([])), 250);
    return () => {
      clearTimeout(t);
      asked.abort();
    };
  }, [q]);
  const likely = same.data ? same.data.pairs.filter((p) => p.a.id === artist.id || p.b.id === artist.id).map((p) => ({ ...(p.a.id === artist.id ? p.b : p.a), reason: p.reason })) : [];
  const list = (q.trim() ? found || [] : likely).filter((x) => x.id !== artist.id);
  const pick = (x) => {
    setOther(x);
    setKeep(x.tracks > (artist.tracks || 0) ? x.id : artist.id);
  };
  const me = { id: artist.id, name: artist.name };
  const submit = () => run(async () => {
    const drop = keep === artist.id ? other.id : artist.id;
    const res = await post(`/artists/${drop}/merge`, { into: keep });
    if (done(res, tr('已合併'))) {
      close();
      if (keep !== artist.id) go(`artist/${keep}?name=${encodeURIComponent(other.name)}`);
    }
  });
  return html`<${Dialog} title=${tr('和其他歌手合併')} onClose=${close} actions=${html`
      <button class="btn text" onClick=${close}>${tr('取消')}</button>
      <button class="btn filled" disabled=${busy || !other} onClick=${submit}>${tr('合併')}</button>`}>
    <p class="hint">${tr('同一個人在不同歌曲寫成不同名字（羅馬字、日文、其他寫法）時，合併成一位。歌曲的標籤不會改；之後匯入、寫著另一個名字的歌也會算在這位歌手；另一個名字會成為別名，搜尋時也找得到。可在修改紀錄撤回。')}</p>
    ${!other ? html`
      <label class="search-field small"><${Icon} name="search" /><input type="search" placeholder=${tr('找另一個名字')} aria-label=${tr('找另一個名字')} value=${q}
        onInput=${(e) => setQ(e.target.value)} autofocus /></label>
      ${!q.trim() && likely.length > 0 && html`<div class="sub">${tr('看起來是同一位：')}</div>`}
      ${(q.trim() ? found && !list.length : !likely.length && same.data) && html`<p class="hint">${q.trim() ? tr('找不到這個名字。') : tr('輸入另一個名字的一部分，例如羅馬字或日文。')}</p>`}
      <ul class="list">${list.map((x) => html`<li key=${x.id}><button class="row plain wide" onClick=${() => pick(x)}>
        <span class="avatar"><${Icon} name="person" /></span>
        <span class="grow track-text"><span class="title">${x.name}</span>${x.reason && html`<span class="sub">${sameReasons[x.reason]}</span>`}</span>
        <span class="sub">${tr('{tracks} 首', { tracks: x.tracks })}</span></button></li>`)}</ul>`
    : html`
      <div class="sub">${tr('合併「{name}」和「{name2}」，保留哪個名字？', { name: artist.name, name2: other.name })}</div>
      <div class="choice-list" role="radiogroup" aria-label=${tr('保留的名字')}>${[me, other].map((x) => html`<label key=${x.id} class=${keep === x.id ? 'on' : ''}>
        <input type="radio" name="keep" checked=${keep === x.id} onChange=${() => setKeep(x.id)} />
        <span><span class="title">${x.name}</span><span class="sub">${x.id === artist.id ? tr('這一頁的歌手') : tr('{tracks} 首', { tracks: x.tracks })}</span></span></label>`)}</div>
      <div class="actions"><button class="btn text" onClick=${() => setOther(null)}>${tr('選別的名字')}</button></div>`}
  <//>`;
}

const pairKey = (p) => `${p.a.id}:${p.b.id}`;

// SameArtists are the pairs of artists whose names look like one artist's, for the user to say.
export function SameArtists() {
  const rev = useLibRev();
  // A page at a time: a large library's names can make tens of thousands of pairs (#282). Each pair
  // comes once (#288): showing more reads the next page alone, and a pair said to be two leaves
  // those shown. A change in the library reads again as many as were shown, in one request.
  const shown = useRef(SHOWN);
  const data = useLoad(() => get(`/artists/same?limit=${shown.current}`), [], rev, shown.current === SHOWN ? 'organize:same' : undefined);
  const last = useRef(null);
  if (data.data) last.current = data.data;
  else if (data.error) last.current = null;
  const base = data.data || last.current;
  // What came after the list read last (base): the pages read after it, the pairs said to be two.
  const [after, setAfter] = useState({ base: null, pairs: [], gone: [] });
  const ours = base && after.base === base;
  const d = base && (ours ? {
    pairs: [...base.pairs, ...after.pairs].filter((p) => !after.gone.includes(pairKey(p))),
    total: after.total, left: after.left,
  } : base);
  const add = (f) => setAfter((x) => f(x.base === base ? x : { base, pairs: [], gone: [], total: base.total, left: base.left }));
  const [more, setMore] = useState(false);
  const showMore = async () => {
    setMore(true);
    try {
      const v = await get(`/artists/same?offset=${d.pairs.length}&limit=${SHOWN}`);
      add((x) => ({ ...x, pairs: [...x.pairs, ...v.pairs], total: v.total, left: v.left }));
      shown.current = d.pairs.length + v.pairs.length;
    } catch (e) {
      toast(e.message, 'error');
    }
    setMore(false);
  };
  const [busy, run] = useRunner();
  const merge = (drop, keep) => run(async () => done(await post(`/artists/${drop.id}/merge`, { into: keep.id }), tr('已合併為「{name}」', { name: keep.name })));
  const notSame = (p) => run(async () => {
    await post('/artists/same/not', { a: p.a.name, b: p.b.name });
    add((x) => ({ ...x, gone: [...x.gone, pairKey(p)], total: x.total - 1, left: x.left + 1 }));
    shown.current = Math.max(SHOWN, d.pairs.length - 1);
  });
  const again = () => run(async () => {
    await api('DELETE', '/artists/same/not');
    data.reload();
  });
  const name = (x) => html`<a class="link" href=${href(`artist/${x.id}?name=${encodeURIComponent(x.name)}`)}>${x.name}</a><span class="sub"> ${tr('· {tracks} 首', { tracks: x.tracks })}</span>`;
  return html`<section>
    <${PageTitle} up=${up}>${tr('同一位歌手')}<//>
    <p class="hint">${tr('這些名字看起來是同一個人的不同寫法（羅馬字和假名、姓名順序、大小寫）。合併後歌曲標籤不變，之後匯入的歌也會算在保留的名字；可在修改紀錄撤回。只寫漢字的名字讀音沒辦法自動判斷，請在歌手頁的「⋯ › 和其他歌手合併…」自己合併。')}</p>
    ${data.loading && !d ? html`<${Spinner} />` : html`<${ErrorBox} error=${data.error} onRetry=${data.reload} />`}
    ${d && !d.pairs.length && html`<${Empty} icon="person">${tr('沒有看起來是同一位的歌手。')}<//>`}
    ${d && d.pairs.length > 0 && html`<ul class="same-pairs">${d.pairs.map((p) => html`<li key=${pairKey(p)} class="card pad same-pair">
      <div class="same-names">${name(p.a)}<span class="same-and" aria-label=${tr('和')}>↔</span>${name(p.b)}</div>
      <div class="sub">${p.sure ? '' : html`<span class="pill">${tr('請確認')}</span> `}${sameReasons[p.reason]}</div>
      <div class="actions">
        <button class="btn tonal" disabled=${busy} onClick=${() => merge(p.b, p.a)}>${tr('保留「{name}」', { name: p.a.name })}</button>
        <button class="btn tonal" disabled=${busy} onClick=${() => merge(p.a, p.b)}>${tr('保留「{name}」', { name: p.b.name })}</button>
        <button class="btn text" disabled=${busy} onClick=${() => notSame(p)}>${tr('不是同一位')}</button>
      </div></li>`)}</ul>
      ${d.total > d.pairs.length && html`<div class="actions center"><button class="btn tonal" disabled=${more || data.loading}
        onClick=${showMore}>${tr('顯示更多（還有 {total} 組）', { total: d.total - d.pairs.length })}</button></div>`}`}
    ${d && d.left > 0 && html`<div class="actions center"><button class="btn text" disabled=${busy} onClick=${again}>${tr('重新顯示說過不是同一位的 {left} 組', { left: d.left })}</button></div>`}
  </section>`;
}

// ---- files gone from where they were (P2-6, #99) ----

// ---- what is left to sort out (review 2.3) ----
// One page for it all, where the home page's "to sort out" card and the library lead: names that
// look like several artists, songs that could go into albums by their folders or have no album or
// artist, files gone missing, imports that failed, and the log of every change, to undo one.
export function Organize() {
  const rev = useLibRev();
  const home = useLoad(() => get('/home'), [], rev, 'home');
  // How many names and pairs there are and the first few, as the library's cards read them (#282).
  const splits = useLoad(() => get('/artists/splits?limit=3'), [], rev, 'organize:splits:sum');
  const same = useLoad(() => get('/artists/same?limit=2'), [], rev, 'organize:same:sum');
  const folders = useLoad(() => get('/organize/folders'), [], rev, 'organize:folders');
  useStore(places, (v) => v.stores.length);
  // The page shows once all four are read, not a part at a time: "nothing to sort out", then cards
  // pushing the rest down. Going back to it shows the last answers at once.
  const reads = [home, splits, same, folders];
  const ready = reads.every((r) => r.data || r.error);
  const failed = reads.find((r) => r.error);
  const att = home.data && home.data.attention;
  const proposals = splits.data ? splits.data.total : 0;
  const pairs = same.data ? same.data.pairs : [];
  const pairCount = same.data ? same.data.total : 0;
  const groups = folders.data || [];
  const songs = groups.reduce((n, x) => n + x.tracks.length, 0);
  const row = (to, icon, title, sub, warn) => html`<a class="card summary-card" href=${href(to)}>
    <${Icon} name=${icon} /><span class="grow track-text"><span class="title">${title}</span>${sub && html`<span class="sub">${sub}</span>`}</span>
    ${warn ? html`<span class="pill warn">${warn}</span>` : html`<${Icon} name="right" />`}</a>`;
  const nothing = att && !proposals && !pairCount && !songs && !att.without_album && !att.unknown_artist && !att.missing && !att.failed_imports;
  return html`<section class="organize">
    <h1 class="page-title">${tr('待整理')}</h1>
    ${!ready ? html`<${Spinner} />` : failed && html`<${ErrorBox} error=${failed.error} onRetry=${failed.reload} />`}
    ${ready && html`${nothing && html`<p class="hint">${tr('目前沒有需要整理的項目。')}</p>`}
    ${proposals > 0 && row('splits', 'person', tr('{proposals} 個歌手名稱看起來是幾位歌手', { proposals }), splits.data.proposals.slice(0, 3).map((x) => x.name).join(tr('、')))}
    ${pairCount > 0 && row('same', 'merge', tr('{pairCount} 組歌手看起來是同一位', { pairCount }), pairs.slice(0, 2).map((p) => `${p.a.name} ↔ ${p.b.name}`).join(tr('、')))}
    ${songs > 0 && html`<div class="card summary-card">
      <${Icon} name="album" />
      <span class="grow track-text"><span class="title">${tr('{songs} 首可以依資料夾歸入專輯', { songs })}</span>
        <span class="sub">${groups.slice(0, 3).map((x) => x.title).join(tr('、'))}${groups.length > 3 ? tr(' 等 {n} 張', { n: groups.length }) : ''}</span></span>
      <button class="btn tonal" onClick=${() => folderAlbums(groups)}>${tr('依資料夾整理…')}</button>
    </div>`}
    ${att && att.without_album > 0 && row('library/tracks?filter=no_album', 'note', tr('沒有專輯的歌曲'), tr('加進專輯，或依資料夾整理'), att.without_album)}
    ${att && att.unknown_artist > 0 && row('library/tracks?filter=no_artist', 'person', tr('沒有歌手的歌曲'), tr('在「編輯資訊」填上歌手'), att.unknown_artist)}
    ${att && att.missing > 0 && row('missing', 'note', driveOnly() ? tr('Drive 中遺失的檔案') : tr('遺失的檔案'), tr('暫時無法播放；檔案放回原位就會恢復'), att.missing)}
    ${att && att.failed_imports > 0 && row('tasks', 'tasks', tr('匯入失敗'), tr('在任務頁重試或捨棄'), att.failed_imports)}
    <h2 class="section-title">${tr('其他')}</h2>
    ${proposals === 0 && row('splits', 'person', tr('拆分歌手名稱'), tr('把「A & B」這類合寫的名字拆成各自的歌手'))}
    ${pairCount === 0 && row('same', 'merge', tr('合併同一位歌手'), tr('同一個人寫成羅馬字和日文這類不同名字時，合併成一位'))}
    ${row('edits', 'history', tr('修改紀錄'), tr('曲庫的每一次修改，都可以在這裡撤回'))}`}
  </section>`;
}

export function Missing() {
  const list = useLoad(() => get('/library/missing'), [], undefined, 'missing');
  useStore(places, (v) => v.stores.length);
  return html`<section>
    <${PageTitle} up=${up}>${driveOnly() ? tr('Drive 中遺失的檔案') : tr('遺失的檔案')}<//>
    <p class="hint">${tr('{x}若是不要了，可以在歌曲的「編輯資訊」裡永久刪除。', { x: driveOnly()
      ? tr('這些歌曲的音檔在 Google Drive 被刪除或移到垃圾桶，暫時無法播放；曲庫資料都還在。從 Drive 垃圾桶還原後，下一次同步（或設定頁的「完整對帳」）會自動恢復。')
      : tr('這些歌曲的音檔不在原本的位置（被刪除、移到垃圾桶或搬走），暫時無法播放；曲庫資料都還在。在 Google Drive 從垃圾桶還原後，下一次同步會自動恢復；在其他儲存位置把檔案放回原位後，下一次檢查或掃描會自動恢復。') })}</p>
    ${list.loading && !list.data ? html`<${Spinner} />` : html`<${ErrorBox} error=${list.error} onRetry=${list.reload} />`}
    ${list.data && !list.data.length && html`<${Empty} icon="note">${tr('沒有遺失的檔案。')}<//>`}
    ${list.data && list.data.length > 0 && html`<ul class="list">${list.data.map((m) => html`<li key=${m.track_id}>
      <button class="row plain wide" onClick=${() => editTrack(m.track_id)}>
        <span class="avatar"><${Icon} name="note" /></span>
        <span class="grow track-text"><span class="title">${m.title}</span>
          <span class="sub">${[m.artist || tr('未知歌手'), m.album, m.format.toUpperCase(), !driveOnly() && m.place && m.place.name].filter(Boolean).join(' · ')}</span></span>
      </button></li>`)}</ul>`}
  </section>`;
}

// ---- the edit log ----

const sourceNames = words({ user: '手動', identify: 'MusicBrainz', vgmdb: 'VGMdb', restore: '恢復原標籤', undo: '撤回' });
const when = (ms) => fmtMoment(ms, { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' });

export function Edits() {
  const rev = useLibRev();
  const first = useLoad(() => get('/edits?limit=50'), [], rev, 'edits');
  const [more, setMore] = useState({ key: null, pages: [], done: false });
  const [open, setOpen] = useState(null);
  const pages = more.key === rev ? more.pages : [];
  const list = [...(first.data || []), ...pages.flat()];
  const loadMore = async () => {
    try {
      const next = await get(`/edits?limit=50&before=${list[list.length - 1].id}`);
      setMore({ key: rev, pages: [...pages, next], done: next.length < 50 });
    } catch (e) {
      toast(e.message, 'error');
    }
  };
  return html`<section>
    <${PageTitle} up=${up}>${tr('修改紀錄')}<//>
    <p class="hint">${tr('曲庫資料的每次修改。「撤回」只還原那次改過的欄位；之後又被改過的欄位會保留，不會覆蓋你後來的修改。')}</p>
    ${first.loading && !first.data ? html`<${Spinner} />` : html`<${ErrorBox} error=${first.error} onRetry=${first.reload} />`}
    ${first.data && !list.length && html`<${Empty} icon="history">${tr('還沒有修改紀錄。')}<//>`}
    <ul class="edit-log">${list.map((g) => html`<li key=${g.id} class=${g.undone_by ? 'undone' : ''}>
      <div class="edit-head">
        <button class="plain grow edit-title" onClick=${() => setOpen(open === g.id ? null : g.id)} aria-expanded=${open === g.id}>
          <span class="title">${editSummary(g)}</span>
          <span class="sub">${when(g.created_at)} · ${sourceNames[g.source] || g.source}${g.changes ? tr(' · {changes} 個欄位', { changes: g.changes }) : ''}${g.undone_by ? tr(' · 已撤回') : ''}</span>
        </button>
        ${!g.undone_by && g.changes > 0 && html`<button class="btn text" onClick=${() => undo(g.id)}><${Icon} name="undo" />${tr('撤回')}</button>`}
      </div>
      ${open === g.id && html`<${EditDetails} id=${g.id} />`}
    </li>`)}</ul>
    ${first.data && list.length >= 50 && !(more.key === rev && more.done) && html`<div class="actions center">
      <button class="btn tonal" onClick=${loadMore}>${tr('載入更多')}</button></div>`}
  </section>`;
}

function EditDetails({ id }) {
  const g = useLoad(() => get('/edits/' + id), [id]);
  if (g.loading) return html`<${Spinner} />`;
  if (g.error) return html`<${ErrorBox} error=${g.error} onRetry=${g.reload} />`;
  if (!g.data.edits || !g.data.edits.length) return html`<p class="hint">${tr('這項操作沒有可撤回的欄位（例如永久刪除）。')}</p>`;
  return html`<ul class="edit-details">${g.data.edits.map((e, i) => html`<li key=${i}>
    <span class="diff-field">${e.name || tr('（已刪除）')} · ${fieldName(e.target, e.field)}</span>
    ${e.field === 'row'
      ? html`<span>${e.target === 'category' ? (e.new ? tr('建立分類') : tr('刪除分類')) : e.new ? tr('加入專輯') : tr('從專輯移除')}</span>`
      : html`<span class="diff-values"><span class="old">${shown(e.old, e.field, e.old_label, e.old_is)}</span><span class="arrow">→</span><span class="new">${shown(e.new, e.field, e.new_label, e.new_is)}</span></span>`}
  </li>`)}</ul>`;
}

// ---- names that are several artists (D13) ----

// partsText says how a credited name divides, as stored (JSON).
export function partsText(v) {
  try {
    const parts = JSON.parse(v);
    return parts.length ? parts.map((p) => (p.cv ? tr('{name}（CV：{cv}）', { name: p.name, cv: p.cv }) : p.name)).join(tr('、')) : tr('保持完整，是一位歌手');
  } catch { return v; }
}

const creditRoles = words({ artist: '演唱', composer: '作曲', lyricist: '作詞', arranger: '編曲' });
const SHOWN = 30;

// Splits are the names in the songs' tags that look like several artists ("A & B", "角色 (CV: 聲優)"),
// for the user to say how each divides; nothing is divided until then. What was said holds for
// songs imported later too, and is one edit to undo.
export function Splits() {
  const rev = useLibRev();
  const data = useLoad(() => get('/artists/splits'), [], rev, 'organize:splits');
  const [tab, setTab] = useState('proposals');
  const [count, setCount] = useState(SHOWN);
  const [busy, run] = useRunner();
  const d = data.data;
  const list = d ? d[tab] : [];
  const decide = (items, message) => run(async () => done(await post('/artists/splits', { items }), message));
  const all = () => confirmDialog(() => ({
    title: tr('全部照建議拆分'), action: tr('全部拆分'),
    children: html`<p>${tr('把 {n} 個名稱都照建議拆成個別歌手。歌曲標籤的文字不會改；可在修改紀錄一次撤回。', { n: d.proposals.length })}</p>`,
    onConfirm: () => decide(d.proposals.map((p) => ({ name: p.name, parts: p.parts })), tr('已拆分 {n} 個名稱', { n: d.proposals.length })),
  }));
  return html`<section>
    <${PageTitle} up=${up}>${tr('拆分歌手名稱')}<//>
    <p class="hint">${tr('標籤裡的歌手有時是幾位合寫在一起，例如「A & B」或「角色（CV：聲優）」。確認拆分後，每個名字各自成為一位歌手，有自己的頁面；之後匯入的歌曲也照這樣拆。歌曲標籤的文字不會改，可在修改紀錄撤回。')}</p>
    ${/* "Divide all" comes with the list, beside its tabs: in the title's row it came later and, on a
      phone, pushed the page down (review 3.2). */ ''}
    ${d && html`<div class="filter-row"><nav class="seg" aria-label=${tr('名稱')}>${[['proposals', tr('待確認（{n}）', { n: d.proposals.length })], ['decided', tr('已確認（{n}）', { n: d.decided.length })]]
      .map(([k, label]) => html`<button key=${k} class=${tab === k ? 'on' : ''} aria-pressed=${tab === k}
        onClick=${() => { setTab(k); setCount(SHOWN); }}>${label}</button>`)}</nav>
      ${tab === 'proposals' && d.proposals.length > 1 && html`<button class="btn tonal" disabled=${busy} onClick=${all}>${tr('全部照建議拆分')}</button>`}</div>`}
    ${data.loading && !d ? html`<${Spinner} />` : html`<${ErrorBox} error=${data.error} onRetry=${data.reload} />`}
    ${d && !list.length && html`<${Empty} icon="person">${tab === 'proposals' ? tr('沒有看起來是多位歌手的名稱。') : tr('還沒有確認過任何名稱。')}<//>`}
    <ul class="split-list">${list.slice(0, count).map((s) => html`<${SplitItem} key=${tab + ':' + s.name + (tab === 'decided' ? JSON.stringify(s.parts) : '')} s=${s} decided=${tab === 'decided'} busy=${busy} decide=${decide} />`)}</ul>
    ${list.length > count && html`<div class="actions center"><button class="btn tonal" onClick=${() => setCount(count + SHOWN)}>${tr('顯示更多（還有 {n} 個）', { n: list.length - count })}</button></div>`}
  </section>`;
}

function SplitItem({ s, decided, busy, decide }) {
  const [editing, setEditing] = useState(!decided);
  const [parts, setParts] = useState(() => (s.parts.length ? s.parts : [{ name: s.name }]).map((p) => ({ name: p.name, cv: p.cv || '' })));
  const set = (i, patch) => setParts(parts.map((p, j) => (j === i ? { ...p, ...patch } : p)));
  const clean = parts.map((p) => ({ name: p.name.trim(), cv: p.cv.trim() })).filter((p) => p.name);
  const roles = s.roles.map((r) => creditRoles[r] || r).join(tr('、'));
  const head = html`<span class="grow track-text"><span class="title">${s.name}</span>
    <span class="sub">${tr('{tracks} 首 · {roles}{partsText}', { tracks: s.tracks, roles, partsText: decided && !editing ? ` · ${partsText(JSON.stringify(s.parts))}` : '' })}</span></span>`;
  if (!editing) {
    return html`<li class="card pad split-item"><div class="split-head">${head}
      <button class="btn text" onClick=${() => setEditing(true)}>${tr('修改')}</button>
      <button class="btn text" disabled=${busy} onClick=${() => decide([{ name: s.name, parts: null }], tr('已取消「{name}」的拆分', { name: s.name }))}>${tr('取消確認')}</button></div></li>`;
  }
  return html`<li class="card pad split-item">
    <div class="split-head">${head}</div>
    <ol class="split-parts">${parts.map((p, i) => html`<li key=${i}>
      <input value=${p.name} aria-label=${tr('第 {i} 位歌手', { i: i + 1 })} placeholder=${tr('名字')} onInput=${(e) => set(i, { name: e.target.value })} />
      <input value=${p.cv} aria-label=${tr('{i}的聲優（選填）', { i: p.name || tr('第 {i} 位', { i: i + 1 }) })} placeholder=${tr('聲優（角色才填）')} onInput=${(e) => set(i, { cv: e.target.value })} />
      ${parts.length > 1 && html`<${IconButton} icon="close" label=${tr('移除「{name}」', { name: p.name })} onClick=${() => setParts(parts.filter((_, j) => j !== i))} />`}
    </li>`)}</ol>
    <div class="actions">
      <button class="btn text" onClick=${() => setParts([...parts, { name: '', cv: '' }])}><${Icon} name="add" />${tr('加一位')}</button>
      <span class="grow"></span>
      ${decided && html`<button class="btn text" onClick=${() => setEditing(false)}>${tr('取消')}</button>`}
      <button class="btn text" disabled=${busy} onClick=${() => decide([{ name: s.name, parts: [] }], tr('「{name}」保持完整', { name: s.name }))}>${tr('保持完整')}</button>
      <button class="btn filled" disabled=${busy || !clean.length || (clean.length === 1 && !clean[0].cv && clean[0].name === s.name)}
        onClick=${() => decide([{ name: s.name, parts: clean }], tr('已拆分「{name}」', { name: s.name }))}>${tr('拆分')}</button>
    </div>
  </li>`;
}
