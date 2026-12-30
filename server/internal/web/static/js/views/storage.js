// Storage locations (#95, #99, #100): where imported music is kept, Google Drive among them, and
// collections already somewhere (a NAS, a OneDrive) imported where they are.
import { useEffect, useRef, useState } from '../../vendor/hooks.module.js';
import { api, get, post } from '../api.js';
import { Said, fmtMoment, sentences, tr, words } from '../i18n.js';
import { errorSaid, reasonIs } from '../reasons.js';
import { keepPlaces, loadPlaces, places } from '../places.js';
import { useStore } from '../store.js';
import { confirmDialog, Field, textDialog, useRunner } from './organize.js';
import { Dialog, ErrorBox, Icon, Labeled, Toggle, copyText, fmtBytes, html, showDialog, toast, useLoad, useTip } from '../ui.js';
import { moveFiles } from './moves.js';

const kinds = words({ local: '資料夾', s3: 'R2／S3', onedrive: 'OneDrive' });
const modes = words({ managed: '存放位置', source: '只讀來源' });
const when = (ms) => fmtMoment(ms, { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' });

const odConfig = (st) => (typeof st.config === 'string' ? JSON.parse(st.config) : st.config) || {};
// odReady says whether a OneDrive is signed in to and has its folder; other kinds are.
const odReady = (st) => st.kind !== 'onedrive' || (st.signed_in && !!odConfig(st).folder);

function stateLine(st) {
  if (st.kind === 'onedrive' && !st.signed_in) return html`<span class="sub state-failed">${tr('還沒連線：按「連線 OneDrive」登入要使用的 Microsoft 帳號。')}</span>`;
  if (st.kind === 'onedrive' && !odConfig(st).folder) return html`<span class="sub state-failed">${tr('已連線 {account}，還沒選擇資料夾：按「選擇資料夾」。', { account: odConfig(st).account })}</span>`;
  if (!st.state) return html`<span class="sub">${tr('還沒檢查')}</span>`;
  if (st.state !== 'ok') {
    const auth = st.kind === 'onedrive' && reasonIs(st.error_is, 'store_auth', 'onedrive_secret', 'onedrive_off');
    return html`<span class="sub state-failed">${tr('{x}：{error}', { x: st.state === 'offline' ? tr('目前無法使用（未掛載、離線或連不上）') : tr('無法使用'), error: errorSaid(st) })}</span>
      ${auth && html`<span class="sub state-failed">${tr('Microsoft 不再接受這次登入（密碼改了、在帳號移除了存取權，或用戶端密碼過期）：按「重新連線」，用戶端密碼過期的話先「更新用戶端密碼」。')}</span>`}`;
  }
  const u = st.usage;
  const room = u && u.free ? tr('，剩 {free}{total}', { free: fmtBytes(u.free), total: u.total ? tr('／共 {total}', { total: fmtBytes(u.total) }) : '' })
    : u && u.used ? tr('，已用 {used}（{files} 個檔案）', { used: fmtBytes(u.used), files: u.files || 0 }) : '';
  return html`<span class="sub state-completed">${tr('可以使用{room}', { room })}</span>`;
}

function scanLine(st) {
  const s = st.scan ? (typeof st.scan === 'string' ? JSON.parse(st.scan) : st.scan) : null;
  if (st.running) return html`<span class="sub">${st.mode === 'source' ? tr('正在掃描…') : tr('正在檢查…')}</span>`;
  if (!s) return st.mode === 'source' ? html`<span class="sub">${tr('還沒掃描：按「掃描」把這裡的音樂匯入曲庫。')}</span>` : null;
  // Pictures are told apart from songs (review #244).
  const pictures = [s.pictures_gone && tr('{pictures_gone} 張內頁圖不見了（從圖庫隱藏）', { pictures_gone: s.pictures_gone }), s.pictures_back && tr('{pictures_back} 張內頁圖回來了', { pictures_back: s.pictures_back })];
  const held = [s.held && (st.mode === 'source' ? tr('{n} 個音樂檔', { n: s.held }) : tr('{n} 首歌', { n: s.held })), s.held_pictures && tr('{held_pictures} 張內頁圖', { held_pictures: s.held_pictures })].filter(Boolean).join(tr('和'));
  if (st.mode === 'source') {
    const parts = [s.new && tr('新加入 {new} 個', { new: s.new }), s.changed && tr('內容改變 {changed} 個', { changed: s.changed }), s.moved && tr('搬動 {moved} 個', { moved: s.moved }),
      s.gone && tr('{gone} 首不見了（標成遺失）', { gone: s.gone }), s.back && tr('{back} 首回來了', { back: s.back }), ...pictures, s.covers && tr('封面更新 {covers} 張', { covers: s.covers })].filter(Boolean);
    return html`<span class="sub">${tr('上次掃描：{at}，共 {files} 個檔案{parts}{bytes}', { at: when(s.at), files: s.files, parts: parts.length ? tr('；') + parts.join(tr('、')) : tr('，沒有變動'), bytes: s.bytes ? tr('（匯入要讀 {bytes}）', { bytes: fmtBytes(s.bytes) }) : '' })}</span>
      ${held && html`<span class="sub state-failed">${tr('有 {held}一次不見太多，看起來不是被刪除而是沒有完整掛載，所以沒有標成遺失。確認來源正常後再掃描一次。', { held })}</span>`}
      ${s.error && html`<span class="sub state-failed">${errorSaid(s)}</span>`}`;
  }
  const parts = [s.missing && tr('{missing} 首不見了（標成遺失）', { missing: s.missing }), s.restored && tr('{restored} 首回來了', { restored: s.restored }), ...pictures,
    s.lost && tr('{lost} 個封面或附屬檔不見了', { lost: s.lost })].filter(Boolean);
  return html`<span class="sub">${tr('上次檢查：{at}，這裡有曲庫的 {checked} 首歌{parts}', { at: when(s.at), checked: s.checked, parts: parts.length ? tr('，') + parts.join(tr('，')) : '' })}</span>
    ${held && html`<span class="sub state-failed">${tr('有 {held}一次不見太多，沒有標成遺失；確認位置正常後再檢查一次。', { held })}</span>`}
    ${s.error && html`<span class="sub state-failed">${errorSaid(s)}</span>`}`;
}

// CategoryField picks the category a source's albums go in when they are imported (#92).
function CategoryField({ value, onChange, disabled, field }) {
  const cats = useLoad(() => get('/categories').then((v) => v.categories), []);
  const has = cats.data && cats.data.length > 0;
  const tip = has ? tr('只影響之後匯入的專輯；已在曲庫的，可以在曲庫的專輯頁依來源篩選後全選加入。') : '';
  const note = has ? '' : tr('還沒有分類；可以在曲庫的「分類」建立。');
  const t = useTip(field ? '' : tip, true);
  if (!cats.data) return null;
  const pick = html`<select value=${String(value || 0)} disabled=${disabled} aria-describedby=${t.by} onChange=${(e) => onChange(Number(e.target.value))}>
    <option value="0">${tr('不放進分類')}</option>
    ${cats.data.map((c) => html`<option key=${c.id} value=${String(c.id)}>${c.name}</option>`)}
  </select>`;
  return field
    ? html`<${Labeled} label=${tr('匯入的專輯放進分類')} tip=${tip} note=${note}>${pick}<//>`
    : html`<div class=${'store-category' + t.host + t.at}><label class="select-field">${tr('新匯入的專輯放進分類{mark}{pick}', { mark: t.mark, pick })}</label>${
      note && html`<span class="sub">${note}</span>`}${t.tip}</div>`;
}

// shortState is a location's state in a few words, for its row closed.
function shortState(st) {
  if (st.kind === 'onedrive' && !st.signed_in) return [tr('還沒連線'), true];
  if (st.kind === 'onedrive' && !odConfig(st).folder) return [tr('還沒選擇資料夾'), true];
  if (st.running) return [st.mode === 'source' ? tr('正在掃描…') : tr('正在檢查…'), false];
  if (!st.state) return [tr('還沒檢查'), false];
  if (st.state !== 'ok') return [st.state === 'offline' ? tr('目前無法使用') : tr('無法使用'), true];
  return [tr('可以使用'), false];
}

// StoreRow is a location: closed, a line (its name, state and songs); open, all it says and can do
// (review #233). One still to be set up (a OneDrive to connect, a source not scanned yet) is open.
function StoreRow({ st, isDefault, onChange }) {
  const [busy, run] = useRunner();
  const [open, setOpen] = useState(() => !odReady(st) || (st.mode === 'source' && !st.scan));
  const scan = (preview) => run(async () => {
    await post(`/storage/${st.id}/scan`, { preview });
    toast(st.mode === 'source' ? (preview ? tr('開始掃描，新的檔案會先停在「任務」的預覽') : tr('開始掃描，新的檔案會自動匯入')) : tr('開始檢查'));
    onChange();
  });
  const check = () => run(async () => {
    const v = await post(`/storage/${st.id}/check`);
    toast(v.state === 'ok' ? tr('可以使用') : tr('目前無法使用'), v.state === 'ok' ? 'info' : 'error');
    onChange();
  });
  const rename = () => textDialog(() => ({
    title: tr('重新命名'), label: tr('名稱'), initial: st.name, maxLength: 60,
    onSubmit: async (name) => { await api('PATCH', `/storage/${st.id}`, { name: name.trim() }); onChange(); },
  }));
  const auto = (on) => run(async () => { await api('PATCH', `/storage/${st.id}`, { auto_scan: on }); onChange(); });
  const categorize = (category) => run(async () => {
    await api('PATCH', `/storage/${st.id}`, { category });
    toast(category ? tr('之後從這裡匯入的專輯會放進這個分類') : tr('之後從這裡匯入的專輯不放進分類'));
    onChange();
  });
  const makeDefault = () => run(async () => {
    await api('PUT', '/storage/default', { id: st.id });
    toast(tr('新匯入的音樂會存到「{name}」', { name: st.name }));
    onChange();
  });
  const remove = () => confirmDialog(() => ({
    title: tr('移除「{name}」', { name: st.name }), action: tr('移除'), danger: st.mode === 'source' && st.use.songs > 0,
    children: st.mode === 'source'
      ? html`<p>${tr('{songs}這個來源還在預覽或匯入中的檔案會一起取消，不會再匯入。{location} 裡的檔案不會動。', { songs: st.use.songs > 0 ? tr('這個來源的 {songs} 首歌會從曲庫移除（連同它們的播放記錄、收藏和歌單項目）。', { songs: st.use.songs }) : '', location: st.location })}</p>`
      : html`<p>${tr('只是不再使用這個位置；{location} 裡的檔案不會動（包括垃圾桶裡的，以及剛搬走、還沒移到垃圾桶的舊副本），不需要的話可以自己刪除。', { location: st.location })}</p>`,
    onConfirm: async () => {
      // With how many songs it said, so that those a scan brought since do not go unseen (review #334).
      const r = await api('DELETE', `/storage/${st.id}?songs=${st.use.songs}`).catch((e) => {
        if (e.body && e.body.reason === 'changed') return e.body;
        throw e;
      });
      if (r.reason) toast(tr('「{name}」剛才又匯入了歌，現在有 {songs} 首。沒有移除；要移除請再按一次。', { name: st.name, songs: r.songs }), 'error');
      else toast(r.songs ? tr('已移除，曲庫少了 {songs} 首歌', { songs: r.songs }) : tr('已移除'));
      onChange();
    },
  }));
  const inUse = st.mode === 'managed' && st.use.songs + st.use.others > 0;
  // A move takes files there: it stays (and keeps its folder) until the move is over or canceled.
  const movingIn = st.moving_in > 0;
  // The database's copies go there: it stays until they go elsewhere (#276).
  const backups = !!st.backups;
  const keep = inUse ? tr('曲庫還有檔案存在這裡：先用「搬移到…」把它們搬到別處') : movingIn ? tr('有搬移正把檔案搬到這裡：等它完成，或在「任務」取消它')
    : backups ? tr('資料庫備份存到這裡：先在下方「資料庫備份」改存到別處') : '';
  const scanned = !!st.scan;
  const od = st.kind === 'onedrive';
  const ready = odReady(st);
  const hasFiles = st.use.songs + st.use.others > 0;
  const connect = () => connectOneDrive(st, onChange);
  const pickFolder = () => chooseFolder(st, onChange);
  const [said, bad] = shortState(st);
  const songs = st.use.songs > 0 || st.mode === 'managed' ? tr(' · {songs} 首', { songs: st.use.songs }) : '';
  return html`<div class=${'card pad store-row' + (open ? ' open' : '')}>
    <button class="store-head plain" aria-expanded=${open} onClick=${() => setOpen(!open)}>
      <${Icon} name=${st.kind === 'local' ? 'folder' : 'cloud'} />
      <span class="grow"><span class="title">${st.name}</span>
        ${open ? html`<span class="sub break">${kinds[st.kind] || st.kind} · ${modes[st.mode]}${isDefault ? tr(' · 新匯入存在這裡') : ''} · ${st.location}</span>
          ${od && st.signed_in && odConfig(st).account && html`<span class="sub break">${tr('帳號：{account}', { account: odConfig(st).account })}</span>`}`
        : html`<span class="sub"><span class=${bad ? 'state-failed' : ''}>${said}</span> · ${modes[st.mode]}${isDefault ? tr(' · 新匯入存在這裡') : ''}${songs}${st.use.missing ? html`<span class="state-failed">${tr('，{missing} 首遺失', { missing: st.use.missing })}</span>` : ''}</span>`}</span>
      <span class=${'chev' + (open ? ' open' : '')}><${Icon} name="expand" /></span>
    </button>
    ${open && html`<div class="store-lines">
      ${stateLine(st)}
      ${(st.use.songs > 0 || st.mode === 'managed') && html`<span class="sub">${tr('曲庫有 {songs} 首歌在這裡{bytes}{x}', { songs: st.use.songs, bytes: st.use.bytes ? tr('（{bytes}）', { bytes: fmtBytes(st.use.bytes) }) : '', x: st.use.missing ? html`${tr('，')}<span class="state-failed">${tr('{missing} 首遺失', { missing: st.use.missing })}</span>` : '' })}</span>`}
      ${scanLine(st)}
    </div>
    ${st.mode === 'source' && scanned && html`<${Toggle} label=${tr('自動匯入新檔案')} sub=${tr('每 6 小時掃描一次：新的檔案直接匯入，不見的標成遺失、回來的恢復。')}
      checked=${st.auto_scan} disabled=${busy} onChange=${auto} />`}
    ${st.mode === 'source' && html`<${CategoryField} value=${st.category} disabled=${busy} onChange=${categorize} />`}
    <div class="actions">
      ${od && !st.signed_in && html`<button class="btn filled" onClick=${connect}><${Icon} name="cloud" />${tr('連線 OneDrive')}</button>`}
      ${od && st.signed_in && !odConfig(st).folder && html`<button class="btn filled" onClick=${pickFolder}><${Icon} name="folder" />${tr('選擇資料夾')}</button>`}
      ${ready && (st.mode === 'source'
        ? html`${scanned
            ? html`<button class="btn text" disabled=${busy || st.running} onClick=${() => scan(false)}>${tr('掃描')}</button>`
            : html`<button class="btn tonal" disabled=${busy || st.running} onClick=${() => scan(false)}><${Icon} name="refresh" />${tr('掃描並匯入')}</button>`}
          <button class="btn text" disabled=${busy || st.running} onClick=${() => scan(true)}>${tr('掃描並先預覽')}</button>`
        : html`${!isDefault && html`<button class="btn text" disabled=${busy || st.state !== 'ok'} onClick=${makeDefault}>${tr('設為新匯入的位置')}</button>`}
          <button class="btn text" disabled=${busy || st.running} onClick=${() => scan(false)}>${tr('檢查檔案')}</button>`)}
      ${ready && html`<button class="btn text" disabled=${busy} onClick=${check}>${tr('檢查連線')}</button>`}
      ${st.kind === 's3' && html`<button class="btn text" onClick=${() => changeKeys(st, onChange)}>${tr('更新金鑰')}</button>`}
      ${od && st.signed_in && html`<button class="btn text" onClick=${connect}>${tr('重新連線')}</button>`}
      ${st.mode === 'managed' && hasFiles && html`<button class="btn text" onClick=${() => moveFiles({ origin: String(st.id), title: st.name, onDone: onChange })}>${tr('搬移到…')}</button>`}
      ${od && st.signed_in && odConfig(st).folder && html`<button class="btn text" disabled=${hasFiles || movingIn || st.running} title=${hasFiles ? tr('曲庫還有檔案在這個資料夾：先用「搬移到…」把它們搬到別處') : keep} onClick=${pickFolder}>${tr('更換資料夾')}</button>`}
      ${od && html`<button class="btn text" onClick=${() => changeClientSecret(st, onChange)}>${tr('更新用戶端密碼')}</button>`}
      <button class="btn text" onClick=${rename}>${tr('重新命名')}</button>
      <button class="btn text danger-text" disabled=${inUse || movingIn || backups || st.running} title=${keep} onClick=${remove}>${tr('移除')}</button>
    </div>
    ${movingIn && !inUse && html`<p class="hint tight">${tr('有搬移正把檔案搬到這裡，所以現在不能移除；等它完成，或在「任務」取消它之後就可以。')}</p>`}
    ${backups && !inUse && !movingIn && html`<p class="hint tight">${tr('資料庫備份存到這裡，所以不能移除；在下方「資料庫備份」改存到別處之後就可以（已有的備份會留在這裡）。')}</p>`}
    ${inUse && html`<p class="hint tight">${tr('曲庫還有 {songs} 首歌{others}存在這裡，所以不能移除；用「搬移到…」把它們搬到別處之後就可以{missing}。', { songs: st.use.songs, others: st.use.others ? tr('和 {others} 個封面、附屬檔或內頁圖', { others: st.use.others }) : '', missing: st.use.missing ? tr('（{missing} 首遺失的歌沒辦法搬，要先刪除或找回）', { missing: st.use.missing }) : '' })}</p>`}`}
  </div>`;
}

// DriveRow is Google Drive in the list of locations, a managed one like the others: its
// connection, sign-in and inbox are set up in the Google Drive section below.
function DriveRow({ drive, isDefault, managed, onChange }) {
  const [busy, run] = useRunner();
  const [open, setOpen] = useState(false);
  const songs = drive.songs || 0, others = drive.others || 0;
  const makeDefault = () => run(async () => {
    await api('PUT', '/storage/default', { id: 'drive' });
    toast(tr('新匯入的音樂會存到 Google Drive'));
    onChange();
  });
  const toSettings = () => document.getElementById('drive-settings')?.scrollIntoView({ behavior: 'smooth', block: 'start' });
  return html`<div class=${'card pad store-row' + (open ? ' open' : '')}>
    <button class="store-head plain" aria-expanded=${open} onClick=${() => setOpen(!open)}>
      <${Icon} name="cloud" />
      <span class="grow"><span class="title">Google Drive</span>
        <span class="sub"><span class=${drive.connected ? '' : 'state-failed'}>${drive.connected ? tr('已連線') : tr('尚未連線')}</span> ${tr('· 存放位置{x} · {songs} 首', { x: isDefault ? tr(' · 新匯入存在這裡') : '', songs })}</span></span>
      <span class=${'chev' + (open ? ' open' : '')}><${Icon} name="expand" /></span>
    </button>
    ${open && html`<div class="store-lines">
      <span class="sub">${tr('Google Drive · 存放位置 · 「Kanade」資料夾')}</span>
      <span class="sub">${tr('曲庫有 {songs} 首歌{others}在這裡。', { songs, others: others ? tr('和 {others} 個封面、附屬檔或內頁圖', { others }) : '' })}</span>
      ${!drive.connected && html`<span class="sub state-failed">${tr('還沒連線：在下面的「Google Drive」連線。')}</span>`}
    </div>
    <div class="actions">
      ${!isDefault && html`<button class="btn text" disabled=${busy || !drive.connected} onClick=${makeDefault}>${tr('設為新匯入的位置')}</button>`}
      ${songs + others > 0 && managed.length > 0 && html`<button class="btn text" onClick=${() => moveFiles({ origin: 'drive', title: 'Google Drive', onDone: onChange })}>${tr('搬移到…')}</button>`}
      <button class="btn text" onClick=${toSettings}>${tr('連線與同步設定')}</button>
    </div>`}
  </div>`;
}

// StorageLocations is the settings section: where new imports go, the locations, and adding one.
// first is the page's first read of it: the section is there with the rest of the page, not put
// above it once it answers (review #218).
export function StorageLocations({ first }) {
  const [v, setV] = useState(first && first.data || null);
  const [error, setError] = useState(first && first.error ? new Said(() => tr('讀不到儲存位置')) : null);
  const load = () => loadPlaces().then((r) => {
    if (r) {
      setV(r);
      setError(null);
    } else {
      setError(new Said(() => tr('讀不到儲存位置')));
    }
  });
  useEffect(() => {
    if (!first) load();
    else if (first.data) keepPlaces(first.data);
  }, []);
  // Read again elsewhere (backups sent to another place, #276): shown as read.
  const latest = useStore(places, (p) => p.answer);
  const shown = useRef(latest);
  useEffect(() => {
    if (latest && latest !== shown.current) setV(latest);
    shown.current = latest;
  }, [latest]);
  const running = v && v.stores.some((s) => s.running);
  useEffect(() => {
    if (!running) return undefined;
    const t = setInterval(load, 1500);
    return () => clearInterval(t);
  }, [running]);
  const [busy, run] = useRunner();
  if (error && !v) return html`<${ErrorBox} error=${error} onRetry=${load} />`;
  if (!v) return null;
  const managed = v.stores.filter((s) => s.mode === 'managed');
  const setDefault = (id) => run(async () => {
    await api('PUT', '/storage/default', { id: id === 'drive' ? 'drive' : Number(id) });
    toast(tr('已更改新匯入的位置'));
    load();
  });
  const add = () => showDialog((close) => html`<${AddStore} close=${close} dataDir=${v.data_dir} redirect=${v.onedrive_redirect} paste=${v.onedrive_paste} onAdded=${load} />`);
  const drive = v.drive || {};
  const defaultOffline = v.default === 'drive' ? !drive.connected : (managed.find((s) => String(s.id) === v.default) || {}).state !== 'ok';
  return html`${error && html`<${ErrorBox} error=${error} onRetry=${load} />`}<div class="card pad">
      <${Labeled} label=${tr('新匯入的音樂存到')} tip=${tr('上傳、下載與轉檔完成的音樂、封面、CUE 和 LOG 都存到這裡。只影響之後的匯入，已在曲庫的歌留在原處。')}>
        <select value=${v.default} disabled=${busy} onChange=${(e) => setDefault(e.target.value)}>
          <option value="drive">Google Drive${drive.connected ? '' : tr('（尚未連線）')}</option>
          ${managed.map((s) => html`<option value=${String(s.id)}>${tr('{name}（{kinds}）', { name: s.name, kinds: kinds[s.kind] })}</option>`)}
        </select><//>
      ${defaultOffline && html`<div class="task-error">${sentences(v.default === 'drive'
        ? tr('還沒連線 Google Drive：匯入會失敗。請連線 Google Drive，或新增一個存放位置並選它。')
        : tr('這個位置目前無法使用：匯入會失敗，直到它恢復。'), v.stores.some((s) => s.mode === 'source')
        && tr('只讀來源的歌仍可原位匯入，但需要轉檔或分軌的檔案會匯入失敗（之後可以在任務重試），只內嵌在音檔裡的封面也不會保存。'))}</div>`}
    </div>
    <${DriveRow} drive=${drive} isDefault=${v.default === 'drive'} managed=${managed} onChange=${load} />
    ${v.stores.map((st) => html`<${StoreRow} key=${st.id} st=${st} isDefault=${String(st.id) === v.default} onChange=${load} />`)}
    <div class="actions"><button class="btn tonal" onClick=${add}><${Icon} name="add" />${tr('新增儲存位置')}</button></div>`;
}

// SecretField is a key: typed, not shown, not kept by the browser.
function SecretField({ label, value, onInput, placeholder }) {
  return html`<label class="field">${label}
    <input type="password" autocomplete="new-password" spellcheck="false" value=${value} placeholder=${placeholder} onInput=${(e) => onInput(e.target.value)} />
  </label>`;
}

function Seg({ label, value, options, onChange }) {
  return html`<div class="field">${label}
    <div class="seg stack" role="radiogroup" aria-label=${label}>${options.map(([v, text]) => html`<label key=${v} class=${value === v ? 'on' : ''}>
      <input type="radio" checked=${value === v} onChange=${() => onChange(v)} />${text}</label>`)}</div>
  </div>`;
}

function AddStore({ close, dataDir, redirect, paste, onAdded }) {
  const [kind, setKind] = useState('local');
  const [mode, setMode] = useState('managed');
  const [name, setName] = useState('');
  const [root, setRoot] = useState('');
  const [bucket, setBucket] = useState({ endpoint: '', bucket: '', prefix: 'kanade', region: 'auto', access_key_id: '', secret_access_key: '' });
  const [app, setApp] = useState({ client_id: '', client_secret: '', tenant: 'common', region: '' });
  const [category, setCategory] = useState(0);
  const [error, setError] = useState(null);
  const [busy, run] = useRunner();
  const suggested = dataDir ? dataDir.replace(/\/$/, '') + '/library' : '';
  const setB = (k) => (v) => setBucket((b) => ({ ...b, [k]: v }));
  // An R2 endpoint pasted as a bucket's settings show it ends with the bucket's name: that goes in
  // its own field when that is empty, on leaving the endpoint's or on adding (the server refuses one
  // naming another bucket).
  const r2Split = (b) => {
    const m = !b.bucket.trim() && /^(https:\/\/[^/\s]+\.r2\.cloudflarestorage\.com)\/([^/\s]+)\/?$/i.exec(b.endpoint.trim());
    return m ? { ...b, endpoint: m[1], bucket: m[2] } : b;
  };
  const bk = r2Split(bucket);
  const setA = (k) => (v) => setApp((a) => ({ ...a, [k]: v }));
  const ready = kind === 'local' ? !!root.trim()
    : kind === 'onedrive' ? !!(app.client_id.trim() && app.client_secret.trim())
    : !!(bk.endpoint.trim() && bk.bucket.trim() && bk.access_key_id.trim() && bk.secret_access_key.trim());
  const fallbackName = () => (kind === 'local'
    ? root.trim().split('/').filter(Boolean).pop() || tr('資料夾')
    : kind === 'onedrive' ? 'OneDrive'
    : [bk.bucket.trim(), bk.prefix.trim().replace(/^\/+|\/+$/g, '')].filter(Boolean).join('/'));
  const save = (e) => {
    e && e.preventDefault();
    if (!ready || busy) return;
    setError(null);
    run(async () => {
      const body = { kind, mode, name: name.trim() || fallbackName(), category: mode === 'source' ? category : 0 };
      if (kind === 'local') {
        body.config = { root: root.trim() };
      } else if (kind === 'onedrive') {
        body.config = { client_id: app.client_id.trim(), tenant: app.tenant.trim() || 'common', region: app.region };
        body.secret = { client_secret: app.client_secret.trim() };
      } else {
        body.config = { endpoint: bk.endpoint.trim(), bucket: bk.bucket.trim(), prefix: bk.prefix.trim(), region: bk.region.trim() || 'auto' };
        body.secret = { access_key_id: bucket.access_key_id.trim(), secret_access_key: bucket.secret_access_key.trim() };
      }
      let st;
      try {
        st = await post('/storage', body);
      } catch (err) {
        setError(err);
        return;
      }
      close();
      onAdded();
      if (st.kind === 'onedrive') {
        connectOneDrive(st, onAdded);
      } else if (st.mode === 'source') {
        confirmDialog(() => ({
          title: tr('掃描「{name}」？', { name: st.name }), action: tr('掃描並匯入'),
          children: html`<p>${tr('把 {location} 裡的音樂原位匯入曲庫：不會複製、移動或改寫任何檔案。{x}也可以之後在設定頁按「掃描並先預覽」，先確認專輯分組。', { location: st.location, x: st.kind === 'local' ? '' : tr('匯入時會逐首下載到暫存空間讀取，完成後刪除暫存複本；播放時從原處串流。') })}</p>`,
          onConfirm: async () => { await post(`/storage/${st.id}/scan`, {}); toast(tr('開始掃描')); onAdded(); },
        }));
      } else {
        toast(tr('已新增「{name}」；可以在上面把它設為新匯入的位置', { name: st.name }));
      }
    });
  };
  const modeHint = mode === 'managed'
    ? tr('存放位置：匯入的音樂、封面、CUE、LOG 和內頁圖存在這裡的 library／covers／sidecars／images 資料夾，和存在 Google Drive 時一樣。')
    : tr('只讀來源：已經在這裡的音樂原位匯入，播放時直接讀原檔；不會寫入、移動或刪除任何檔案。');
  return html`<${Dialog} title=${tr('新增儲存位置')} onClose=${close} actions=${html`
      <button class="btn text" onClick=${close}>${tr('取消')}</button>
      <button class="btn filled" disabled=${busy || !ready} onClick=${save}>${busy ? (kind === 's3' ? tr('連線測試中…') : tr('新增中…')) : kind === 'onedrive' ? tr('新增並連線') : tr('新增')}</button>`}>
    <form onSubmit=${save}>
      <${Seg} label=${tr('種類')} value=${kind} onChange=${(v) => { setKind(v); setError(null); }}
        options=${[['local', tr('伺服器上的資料夾或 NAS')], ['s3', tr('Cloudflare R2／S3')], ['onedrive', 'OneDrive']]} />
      <div>
        <${Seg} label=${tr('用途')} value=${mode} onChange=${(v) => { setMode(v); if (kind === 's3' && bucket.prefix === (mode === 'managed' ? 'kanade' : '')) setB('prefix')(v === 'managed' ? 'kanade' : ''); }}
          options=${[['managed', tr('存放位置')], ['source', tr('只讀來源')]]} />
        <span class="hint tight">${modeHint}</span>
      </div>
      ${kind === 'onedrive' ? html`<${OneDriveApp} app=${app} set=${setA} mode=${mode} redirect=${redirect} paste=${paste} />`
      : kind === 'local' ? html`
        <${Field} label=${tr('伺服器上的資料夾路徑')} value=${root} onInput=${setRoot} placeholder=${mode === 'managed' ? suggested || '/mnt/nas/kanade' : '/mnt/nas/music'} autofocus />
        <p class="hint tight">${mode === 'managed'
          ? html`${tr('要先建好資料夾或掛載好 NAS（資料目錄裡的資料夾會自動建立{example}）。Kanade 會在裡面放一個 .kanade-store 檔，用來確認 NAS 有掛載；沒掛載時不會把檔案寫到底下的本機磁碟。執行 Kanade 的帳號要能寫入這個資料夾。', { example: suggested ? tr('，例如 {path}', { path: html`<a class="link" href="#" onClick=${(e) => { e.preventDefault(); setRoot(suggested); }}>${suggested}</a>` }) : '' })}`
          : tr('執行 Kanade 的帳號要能讀取這個資料夾。NAS 沒掛載（資料夾是空的）或一次不見太多檔案時，不會把歌曲標成遺失。')}</p>`
      : html`
        <${Field} label=${tr('S3 API 端點')} value=${bucket.endpoint} onInput=${setB('endpoint')} onBlur=${() => setBucket(r2Split)} placeholder=${tr('https://<帳戶 ID>.r2.cloudflarestorage.com')} autofocus />
        <div class="form-grid">
          <${Field} label=${tr('Bucket 名稱')} value=${bucket.bucket} onInput=${setB('bucket')} placeholder="music" />
          <${Field} label=${mode === 'managed' ? tr('Bucket 裡的資料夾') : tr('Bucket 裡的資料夾（可不填）')} value=${bucket.prefix} onInput=${setB('prefix')} placeholder=${mode === 'managed' ? 'kanade' : tr('整個 bucket')} />
          <${Field} label="Access Key ID" value=${bucket.access_key_id} onInput=${setB('access_key_id')} />
          <${SecretField} label="Secret Access Key" value=${bucket.secret_access_key} onInput=${setB('secret_access_key')} />
          <${Field} label=${tr('區域')} value=${bucket.region} onInput=${setB('region')} placeholder="auto" />
        </div>
        <p class="hint tight">${tr('在 Cloudflare 的 R2 →「管理 API 權杖」建立權杖：{x}，並限定這個 bucket。端點在 bucket 的「設定」裡（S3 API），只到 .r2.cloudflarestorage.com：那裡的網址最後一段是 bucket 名稱（整段貼上時會自動分開）。Bucket 保持私有：播放時由伺服器簽章讀取。金鑰只存在伺服器，不會再顯示。其他 S3 相容服務（MinIO、Backblaze B2 等）也可以，區域照服務填寫。', { x: mode === 'managed' ? tr('權限選「物件讀取和寫入」') : tr('權限選「物件唯讀」即可') })}</p>`}
      ${mode === 'source' && html`<${CategoryField} field value=${category} onChange=${setCategory} />`}
      <${Field} label=${tr('名稱（可不填）')} value=${name} onInput=${setName} placeholder=${kind === 's3' ? tr('例如：R2 音樂庫') : kind === 'onedrive' ? tr('例如：OneDrive 音樂') : mode === 'managed' ? tr('例如：NAS 音樂庫') : tr('例如：NAS 上的收藏')} maxLength=${60} />
      <${ErrorBox} error=${error} />
      <button type="submit" hidden></button>
    </form>
  <//>`;
}

// changeKeys gives a bucket new keys: they are tried before they are kept.
function changeKeys(st, onChange) {
  showDialog((close) => html`<${KeysDialog} st=${st} close=${close} onChange=${onChange} />`);
}

function KeysDialog({ st, close, onChange }) {
  const [keys, setKeys] = useState({ access_key_id: '', secret_access_key: '' });
  const [error, setError] = useState(null);
  const [busy, run] = useRunner();
  const ready = keys.access_key_id.trim() && keys.secret_access_key.trim();
  const save = (e) => {
    e && e.preventDefault();
    if (!ready || busy) return;
    setError(null);
    run(async () => {
      try {
        await api('PATCH', `/storage/${st.id}`, { secret: { access_key_id: keys.access_key_id.trim(), secret_access_key: keys.secret_access_key.trim() } });
      } catch (err) {
        setError(err);
        return;
      }
      toast(tr('已更新金鑰'));
      close();
      onChange();
    });
  };
  return html`<${Dialog} title=${tr('更新「{name}」的金鑰', { name: st.name })} onClose=${close} actions=${html`
      <button class="btn text" onClick=${close}>${tr('取消')}</button>
      <button class="btn filled" disabled=${busy || !ready} onClick=${save}>${busy ? tr('連線測試中…') : tr('更新')}</button>`}>
    <form onSubmit=${save}>
      <${Field} label="Access Key ID" value=${keys.access_key_id} onInput=${(v) => setKeys((k) => ({ ...k, access_key_id: v }))} autofocus />
      <${SecretField} label="Secret Access Key" value=${keys.secret_access_key} onInput=${(v) => setKeys((k) => ({ ...k, secret_access_key: v }))} />
      <p class="hint tight">${tr('新的金鑰先試過能用才會換上。')}</p>
      <${ErrorBox} error=${error} />
      <button type="submit" hidden></button>
    </form>
  <//>`;
}

// ---- OneDrive (#95) ----

// Where an app is registered, by Microsoft's cloud (OneDriveConfig.Region).
const portals = { '': 'https://entra.microsoft.com/', cn: 'https://portal.azure.cn/', us: 'https://portal.azure.us/' };
const clouds = words([['', '全球（一般）'], ['cn', '中國（世紀互聯）'], ['us', '美國政府雲']]);
const azure = (region, text) => html`<a class="link" href=${portals[region] + '#view/Microsoft_AAD_RegisteredApps/ApplicationsListBlade'} target="_blank" rel="noopener noreferrer">${text}</a>`;

// OneDriveApp: registering the app in Microsoft Entra, with this server's redirect URI; then its ID
// and a client secret.
function OneDriveApp({ app, set, mode, redirect, paste }) {
  const copy = () => copyText(redirect).then(() => toast(tr('已複製重新導向 URI')), (e) => toast(e.message, 'error'));
  return html`<${Seg} label=${tr('Microsoft 雲端')} value=${app.region} onChange=${set('region')} options=${clouds} />
    ${app.region && html`<p class="hint tight">${app.region === 'cn' ? tr('世紀互聯營運的 OneDrive：帳號和應用程式都要在中國雲建立，和一般的 Microsoft 帳號不通用。') : tr('美國政府雲（GCC High／DoD）的組織帳號。')}</p>`}
    <ol class="steps">
      <li>${tr('用{account}登入 {azure}，按「新增註冊」：名稱填 Kanade；支援的帳戶類型選「任何組織目錄中的帳戶及個人 Microsoft 帳戶」（只用公司或學校帳號的話選第一項）。', { account: app.region ? tr('這個雲端的 Microsoft 帳號') : tr('任何 Microsoft 帳號'), azure: azure(app.region, app.region ? tr('「應用程式註冊」') : tr('Microsoft Entra 的「應用程式註冊」')) })}</li>
      <li>${tr('重新導向 URI 的平台選「Web」，填下面這個網址，按「註冊」。')}</li>
      <li>${tr('複製概觀頁的「應用程式 (用戶端) 識別碼」。')}</li>
      <li>${tr('到「憑證及秘密」新增用戶端密碼，複製它的「值」（不是秘密識別碼；只顯示這一次）。密碼最長 24 個月後過期，過期前在這裡按「更新用戶端密碼」換新的。')}</li>
    </ol>
    <div class="field"><span>${tr('重新導向 URI')}</span>
      <div class="inline-form"><input readonly value=${redirect} onFocus=${(e) => e.target.select()} />
        <button type="button" class="btn tonal" onClick=${copy}><${Icon} name="copy" />${tr('複製')}</button></div></div>
    ${paste && html`<p class="hint tight">${tr('這台的公開網址不是 https 網域，Microsoft 不會把瀏覽器導回這裡，所以用 localhost：登入後瀏覽器會停在一個打不開的頁面，把那個網址貼回來就完成了。')}</p>`}
    <div class="form-grid">
      <${Field} label=${tr('應用程式（用戶端）識別碼')} value=${app.client_id} onInput=${set('client_id')} placeholder="xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx" autofocus />
      <${SecretField} label=${tr('用戶端密碼的值')} value=${app.client_secret} onInput=${set('client_secret')} />
      <${Field} label=${tr('租用戶')} value=${app.tenant} onInput=${set('tenant')} placeholder="common" />
    </div>
    <p class="hint tight">${tr('租用戶保持 common 即可（個人帳號也可以填 consumers）。登入時會要求{access}你的檔案（{scope}），不需要另外設定 API 權限，也不需要系統管理員同意。{never}用戶端密碼與登入只存在伺服器。', { access: mode === 'managed' ? tr('讀寫##access') : tr('讀取##access'), scope: mode === 'managed' ? 'Files.ReadWrite' : 'Files.Read', never: mode === 'source' ? tr('只讀來源絕不寫入、搬移或刪除 OneDrive 裡的檔案；從曲庫刪除歌曲時，OneDrive 的原檔也留在原處。') : '' })}</p>`;
}

// connectOneDrive signs a OneDrive store in: Microsoft's page in another tab, then back by itself
// (this server's callback) or with the address the browser ended on pasted; then its folder.
export function connectOneDrive(st, onChange) {
  showDialog((close) => html`<${OneDriveConnect} st=${st} close=${close} onChange=${onChange} />`);
}

function OneDriveConnect({ st, close, onChange }) {
  const [start, setStart] = useState(null);
  const [pasted, setPasted] = useState('');
  const [opened, setOpened] = useState(false);
  const [error, setError] = useState(null);
  const [busy, run] = useRunner();
  useEffect(() => {
    post(`/storage/${st.id}/connect`, {}).then(setStart, setError);
  }, []);
  const done = (now) => {
    close();
    onChange();
    toast(tr('已連線 OneDrive{account}', { account: odConfig(now).account ? tr('（{account}）', { account: odConfig(now).account }) : '' }));
    if (!odConfig(now).folder) chooseFolder(now, onChange);
  };
  // Back by itself: the callback signed it in; the store says so.
  useEffect(() => {
    if (!opened || !start || start.paste) return undefined;
    const was = JSON.stringify([st.signed_in, odConfig(st).account, st.checked_at]);
    const t = setInterval(async () => {
      const v = await loadPlaces();
      const now = v && v.stores.find((x) => x.id === st.id);
      // Checked meanwhile and still refused is not signed in again: one with its folder works once it is.
      const works = now && (now.state === 'ok' || !odConfig(now).folder);
      if (now && now.signed_in && works && JSON.stringify([now.signed_in, odConfig(now).account, now.checked_at]) !== was) {
        clearInterval(t);
        done(now);
      }
    }, 2000);
    return () => clearInterval(t);
  }, [opened, start]);
  const submit = (e) => {
    e.preventDefault();
    setError(null);
    run(async () => {
      try {
        done(await post(`/storage/${st.id}/connect`, { url: pasted.trim() }));
      } catch (err) {
        setError(err);
      }
    });
  };
  const open = () => setOpened(true);
  const account = st.signed_in && odConfig(st).account;
  return html`<${Dialog} title=${tr('連線 OneDrive：{name}', { name: st.name })} onClose=${close} actions=${html`
      <button class="btn text" onClick=${close}>${start && !start.paste && opened ? tr('關閉') : tr('取消')}</button>
      ${start && start.paste && html`<button type="submit" form="od-paste" class="btn filled" disabled=${busy || !/[?&]state=/.test(pasted)}>${busy ? tr('連線中…') : tr('完成連線')}</button>`}`}>
    ${!start && !error && html`<div class="spinner"></div>`}
    ${start && html`<ol class="steps">
      <li>${tr('{link}（新分頁），{account}，允許{access}你的檔案。{other}', { link: html`<a class="link" href=${start.url} target="_blank" rel="noopener noreferrer" onClick=${open}>${tr('開啟 Microsoft 登入頁')}</a>`, account: account ? tr('用 {account} 登入', { account }) : tr('登入要使用的帳號'), access: st.mode === 'managed' ? tr('讀寫##access') : tr('讀取##access'), other: account && odConfig(st).folder ? tr('換成別的帳號不行：曲庫的檔案在這個帳號的 OneDrive。') : '' })}</li>
      ${start.paste
        ? html`<li>${tr('允許後，瀏覽器會打開一個無法連線的 localhost 頁面，這是正常的：複製網址列裡的整個網址。')}</li>
          <li>${tr('貼在下面，按「完成連線」。')}</li>`
        : html`<li>${odConfig(st).folder ? tr('登入完成的分頁可以關閉；這裡會自動接著完成。') : tr('登入完成的分頁可以關閉；這裡會自動接著選擇資料夾。')}</li>`}
    </ol>`}
    ${start && start.paste && html`<form id="od-paste" onSubmit=${submit}>
      <label class="field"><span>${tr('登入後的網址')}</span>
        <textarea class="paste-box" rows="3" value=${pasted} placeholder=${start.redirect_uri + '?code=…&state=…'} onInput=${(e) => setPasted(e.target.value)}></textarea></label>
    </form>`}
    ${start && !start.paste && opened && html`<p class="hint tight">${tr('等待登入完成…')}</p>`}
    <${ErrorBox} error=${error} />
  <//>`;
}

// chooseFolder picks a OneDrive store's folder: its drive's folders, one level at a time; a managed
// store can make one.
export function chooseFolder(st, onChange) {
  showDialog((close) => html`<${FolderPicker} st=${st} close=${close} onChange=${onChange} />`);
}

function FolderPicker({ st, close, onChange }) {
  const [trail, setTrail] = useState([{ id: '', name: 'OneDrive' }]); // the folders above, and this one
  // The folder shown, for the place in the trail it was asked for: an answer that comes after the
  // trail moved on is dropped, so the folder chosen is always the one shown (review #216).
  const [shown, setShown] = useState({ at: null, here: null, list: null });
  const [error, setError] = useState(null);
  const [busy, run] = useRunner();
  const at = trail[trail.length - 1];
  const place = trail.map((f) => f.id).join('/');
  useEffect(() => {
    let alive = true;
    setError(null);
    get(`/storage/${st.id}/folders?parent=${encodeURIComponent(at.id)}`).then((r) => {
      if (alive) setShown({ at: place, here: r.here, list: r.folders });
    }, (e) => alive && setError(e));
    return () => { alive = false; };
  }, [place]);
  const current = shown.at === place;
  const here = current ? shown.here : null;
  const list = current ? shown.list : null;
  const into = (f) => setTrail((t) => [...t, { id: f.id, name: f.name }]);
  // The name of a folder to make, asked for here: another dialog would take this one's place, and
  // the way to the folder with it.
  const [naming, setNaming] = useState(null);
  const nameBox = useRef(null);
  useEffect(() => {
    if (nameBox.current) {
      nameBox.current.focus();
      nameBox.current.select();
    }
  }, [naming !== null]);
  const make = (e) => {
    e.preventDefault();
    const name = naming.trim();
    if (name) {
      run(async () => {
        const f = await post(`/storage/${st.id}/folders`, { parent: at.id, name });
        setNaming(null);
        into(f);
      });
    }
  };
  const choose = () => run(async () => {
    if (!here) return;
    const now = await api('PATCH', `/storage/${st.id}`, { folder: here.id });
    close();
    onChange();
    if (now.state === 'ok' && now.mode === 'source') {
      confirmDialog(() => ({
        title: tr('掃描「{name}」？', { name: now.name }), action: tr('掃描並匯入'),
        children: html`<p>${tr('把 {location} 裡的音樂原位匯入曲庫：不會複製、移動或改寫任何檔案。匯入時會逐首下載到暫存空間讀取，用 OneDrive 的 quickXorHash 核對後再計算 SHA-256，完成後刪除暫存複本；播放時從 OneDrive 串流。也可以之後按「掃描並先預覽」。', { location: now.location })}</p>`,
        onConfirm: async () => { await post(`/storage/${now.id}/scan`, {}); toast(tr('開始掃描')); onChange(); },
      }));
    } else {
      toast(now.state === 'ok' ? tr('「{name}」使用 {location}{x}', { name: now.name, location: now.location, x: now.mode === 'managed' ? tr('；可以把它設為新匯入的位置') : '' }) : tr('已選擇資料夾，但目前無法使用：{error}', { error: now.error }), now.state === 'ok' ? 'info' : 'error');
    }
  });
  const path = here ? here.path : '';
  return html`<${Dialog} title=${tr('選擇 OneDrive 資料夾')} onClose=${close} actions=${html`
      <button class="btn text" onClick=${close}>${tr('取消')}</button>
      <button class="btn filled" disabled=${busy || !here || !list} onClick=${choose}>${busy ? tr('檢查中…') : tr('使用這個資料夾')}</button>`}>
    <nav class="crumbs" aria-label=${tr('資料夾路徑')}>${trail.map((f, i) => html`${i > 0 && html`<span aria-hidden="true">›</span>`}
      ${i === trail.length - 1 ? html`<span class="here">${f.name}</span>`
        : html`<button type="button" onClick=${() => setTrail((t) => t.slice(0, i + 1))}>${f.name}</button>`}`)}</nav>
    <p class="hint tight">${st.mode === 'managed'
      ? tr('匯入的音樂、封面、CUE、LOG 和內頁圖會存在這個資料夾的 library／covers／sidecars／images 裡。建議新增一個專用的資料夾，例如 Kanade。')
      : tr('這個資料夾（含子資料夾）裡的音樂會原位匯入曲庫。')}</p>
    <${ErrorBox} error=${error} />
    ${!list && !error && html`<div class="spinner"></div>`}
    ${list && html`<ul class="folder-list">
      ${list.length === 0 && html`<li class="sub empty">${tr('這裡沒有資料夾')}</li>`}
      ${list.map((f) => html`<li key=${f.id}><button type="button" onClick=${() => into(f)}>
        <${Icon} name="folder" /><span class="grow">${f.name}</span><span class="sub" aria-hidden="true">›</span></button></li>`)}
    </ul>`}
    <div class="actions">
      ${trail.length > 1 && html`<button class="btn text" onClick=${() => setTrail((t) => t.slice(0, -1))}><${Icon} name="back" />${tr('上一層')}</button>`}
      ${st.mode === 'managed' && html`<button class="btn text" disabled=${!list || naming !== null} onClick=${() => setNaming('Kanade')}><${Icon} name="add" />${tr('新增資料夾')}</button>`}
    </div>
    ${naming !== null && html`<form class="inline-form" onSubmit=${make}>
      <input aria-label=${tr('新資料夾的名稱')} placeholder=${tr('新資料夾的名稱')} value=${naming} maxlength="120" ref=${nameBox} onInput=${(e) => setNaming(e.target.value)} />
      <button class="btn text" type="button" onClick=${() => setNaming(null)}>${tr('取消')}</button>
      <button class="btn tonal" type="submit" disabled=${busy || !naming.trim()}>${tr('新增')}</button>
    </form>`}
    ${path && html`<p class="hint tight break">${tr('將使用：OneDrive {path}', { path })}</p>`}
  <//>`;
}

// changeClientSecret gives a OneDrive's app a new client secret (they expire).
function changeClientSecret(st, onChange) {
  showDialog((close) => html`<${ClientSecretDialog} st=${st} close=${close} onChange=${onChange} />`);
}

function ClientSecretDialog({ st, close, onChange }) {
  const [secret, setSecret] = useState('');
  const [error, setError] = useState(null);
  const [busy, run] = useRunner();
  const save = (e) => {
    e && e.preventDefault();
    if (!secret.trim() || busy) return;
    setError(null);
    run(async () => {
      try {
        await api('PATCH', `/storage/${st.id}`, { secret: { client_secret: secret.trim() } });
      } catch (err) {
        setError(err);
        return;
      }
      toast(tr('已更新用戶端密碼'));
      close();
      onChange();
    });
  };
  return html`<${Dialog} title=${tr('更新「{name}」的用戶端密碼', { name: st.name })} onClose=${close} actions=${html`
      <button class="btn text" onClick=${close}>${tr('取消')}</button>
      <button class="btn filled" disabled=${busy || !secret.trim()} onClick=${save}>${busy ? tr('確認中…') : tr('更新')}</button>`}>
    <form onSubmit=${save}>
      <p class="hint">${tr('在 Microsoft Entra 的應用程式註冊（用戶端識別碼 {client_id}）→「憑證及秘密」新增一個用戶端密碼，貼上它的「值」。已連線的話會先用它向 Microsoft 確認。', { client_id: odConfig(st).client_id })}</p>
      <${SecretField} label=${tr('用戶端密碼的值')} value=${secret} onInput=${setSecret} />
      <${ErrorBox} error=${error} />
      <button type="submit" hidden></button>
    </form>
  <//>`;
}

