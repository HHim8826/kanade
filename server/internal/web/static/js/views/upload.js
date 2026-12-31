import { useEffect } from '../../vendor/hooks.module.js';
import { ApiError, api, get, post } from '../api.js';
import { Said, fmtMoment, tr } from '../i18n.js';
import { go } from '../router.js';
import { createStore, useStore } from '../store.js';
import { ErrorBox, FilePick, Icon, PageTitle, Tip, fmtBytes, html, toast, useLoad } from '../ui.js';
import { confirmDialog } from './organize.js';
import { uuid } from '../uuid.js';

const AUDIO = /\.(flac|mp3|m4a|mp4|aac|ogg|oga|opus|wav|aiff?|ape|tak|wv|tta|dsf|dff|wma)$/i;
const IMAGE = /\.(jpe?g|png)$/i;
const SIDECAR = /\.(lrc|cue|log)$/i; // lyrics; CUE sheets and rip logs are kept with the album
const ARCHIVE = /\.zip$/i; // expanded on the server, after its limits are checked

// some names the first n of a list.
const some = (list, n) => list.slice(0, n).join(tr('、')) + (list.length > n ? '…' : '');
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// again sends a request until it is answered: one the network lost, or the server failed at, is sent
// again up to five times, each time later. What the server refuses (a full disk, too: 507) is not.
async function again(send) {
  for (let attempt = 0; ;) {
    try {
      return await send();
    } catch (e) {
      if (attempt++ >= 5 || (e instanceof ApiError && e.status && (e.status < 500 || e.status === 507))) throw e;
      await sleep(1000 * 2 ** attempt);
    }
  }
}

// Sends one file in chunks, resuming from whatever the server already has (decision D4).
async function sendFile(group, entry, onProgress) {
  const { upload: up, chunk_size: chunk } = await again(() => post('/uploads', { group, path: entry.path, size: entry.file.size })).catch((e) => {
    if (e.status === 400 || (e.body && e.body.changed)) e.refused = true; // this file, for good: its name, say, or another sent as it
    throw e;
  });
  if (up.state !== 'receiving') return;
  let offset = up.received;
  while (offset < entry.file.size) {
    const part = entry.file.slice(offset, Math.min(offset + chunk, entry.file.size));
    const r = await again(() => api('PUT', `/uploads/${up.id}?offset=${offset}`, part, { contentType: 'application/octet-stream' })).catch((e) => {
      if (e instanceof ApiError && e.status === 409 && e.body && typeof e.body.received === 'number') return e.body; // the server has a different count: continue from there
      throw e;
    });
    offset = r.received;
    onProgress(offset);
  }
  await again(() => post(`/uploads/${up.id}/complete`));
}

// The same selection keeps its upload group across retries and reloads (review #6): choosing the
// same files again continues where they stopped instead of reserving the space a second time.
const GROUPS = 'kanade.uploadGroups';
const selectionKey = (list) => list.map((e) => `${e.path}\u0000${e.file.size}\u0000${e.file.lastModified}`).sort().join('\n');
function groupFor(key) {
  try {
    const map = JSON.parse(localStorage.getItem(GROUPS) || '{}');
    if (map[key]) return map[key].group;
    const group = 'web-' + uuid();
    map[key] = { group, at: Date.now() };
    for (const [k, v] of Object.entries(map)) if (Date.now() - v.at > 7 * 86400000) delete map[k]; // the server forgets them too
    localStorage.setItem(GROUPS, JSON.stringify(map));
    return group;
  } catch {
    return 'web-' + uuid();
  }
}

// sample tells files apart that have a name, a size and a time in common: a number made of some of
// their bytes (the first, the middle, the last).
async function sample(file) {
  const some = 65536, at = [0, Math.max(0, Math.floor((file.size - some) / 2)), Math.max(0, file.size - some)];
  let h = 0x811c9dc5;
  for (const from of at) {
    for (const b of new Uint8Array(await file.slice(from, from + some).arrayBuffer())) h = Math.imul(h ^ b, 0x01000193) >>> 0;
  }
  return h;
}

// apart gives files chosen together that have one name (from folders apart, picked from a search,
// say) a name each: "Same.wav", "Same (2).wav". The server takes two of one name and size for one
// file (review #315). Which is which does not depend on the order they come in, so that the same
// files chosen again go on where they stopped. It is { list }, or { clash }: names it cannot tell
// apart, a CUE sheet or lyrics among the files, whose song it goes with only the folders say.
export async function apart(list) {
  const named = new Map();
  for (const e of list) named.set(e.path, [...(named.get(e.path) || []), e]);
  const same = [...named.values()].filter((l) => l.length > 1);
  if (!same.length) return { list };
  const stem = (p) => p.replace(/\.[^./]+$/, '');
  const stems = new Set(same.map((l) => stem(l[0].path)));
  if (list.some((e) => SIDECAR.test(e.path) && (/\.cue$/i.test(e.path) || stems.has(stem(e.path))))) return { clash: same.map((l) => l[0].path) };
  const paths = new Map();
  for (const l of same) {
    const order = await Promise.all(l.map(async (e) => ({ e, by: [e.file.size, e.file.lastModified, await sample(e.file)] })));
    order.sort((a, b) => a.by[0] - b.by[0] || a.by[1] - b.by[1] || a.by[2] - b.by[2]);
    let n = 1;
    for (const { e } of order.slice(1)) {
      let path;
      do path = `${stem(e.path)} (${++n})${e.path.slice(stem(e.path).length)}`; while (named.has(path));
      paths.set(e, path);
    }
  }
  return { list: list.map((e) => (paths.has(e) ? { ...e, path: paths.get(e) } : e)) };
}

function forgetGroup(key) {
  try {
    const map = JSON.parse(localStorage.getItem(GROUPS) || '{}');
    delete map[key];
    localStorage.setItem(GROUPS, JSON.stringify(map));
  } catch { /* nothing kept */ }
}

// A tab holds this lock while it sends a group: other tabs then tell it from one that was broken off.
const lockOf = (group) => 'kanade.upload.' + group;
const locked = () => (navigator.locks ? navigator.locks.query().then((q) => q.held.map((l) => l.name), () => []) : []);
const holding = (group, send) => (navigator.locks ? navigator.locks.request(lockOf(group), { ifAvailable: true }, send) : send());

// Unfinished lists selections the server still holds: sent in part, or sent and not imported; not
// the one being sent from here (sending).
function Unfinished({ rev, sending, onChange }) {
  const list = useLoad(async () => {
    const [groups, locks] = await Promise.all([get('/uploads'), locked()]);
    return groups.map((g) => ({ ...g, elsewhere: locks.includes(lockOf(g.group)) }));
  }, [rev]);
  const groups = (list.data || []).filter((g) => !g.importing && g.group !== sending);
  const others = !!list.error || groups.some((g) => g.elsewhere);
  useEffect(() => { // how far another tab is
    if (!others) return;
    const t = setInterval(list.reload, 5000);
    return () => clearInterval(t);
  }, [others]);
  if (!groups.length) return null;
  const cancel = (g) => confirmDialog(() => ({
    title: tr('取消這次上傳'), action: tr('取消上傳'), danger: true,
    children: html`<p>${tr('刪除伺服器上這次上傳已收到的 {received}，釋出它預留的暫存空間。檔案還在你的電腦上，之後可以重新上傳。', { received: fmtBytes(g.received) })}</p>`,
    onConfirm: async () => {
      await api('DELETE', '/uploads/groups/' + encodeURIComponent(g.group));
      toast(tr('已取消上傳'));
      onChange();
    },
  }));
  return html`<${Tip} as="h2" className="section-title" tip=${tr('重新選擇同樣的檔案再上傳，就會從中斷的地方繼續。一週沒有動靜會自動清除。')}>${tr('未完成的上傳')}<//>
    <ul class="items">${groups.map((g) => html`<li key=${g.group}>
      <span class="grow"><span class="title">${tr('{files} 個檔案，已收到 {received} / {size}', { files: g.files, received: fmtBytes(g.received), size: fmtBytes(g.size) })}</span>
        <span class="sub">${g.elsewhere ? tr('正在另一個分頁上傳') : g.complete === g.files ? tr('已傳完，尚未匯入') : tr('上傳中斷')} · ${fmtMoment(g.updated_at)}</span></span>
      ${!g.elsewhere && html`<button class="btn text danger-text" onClick=${() => cancel(g)}>${tr('取消上傳')}</button>`}
    </li>`)}</ul>`;
}

// The upload goes on while other pages are shown: what is chosen and how far it is stay here, for the
// page to show when it is come back to. group: what the server knows it by; progress: { sent, total,
// index, fileSent }; empty: files of no bytes left out; refused: files the server did not take.
const job = createStore({ entries: [], empty: 0, group: null, progress: null, error: null, refused: [], rev: 0 });
let shown = 0; // the upload page on screen

function start() {
  const { entries } = job.get();
  const key = selectionKey(entries), group = groupFor(key);
  job.set({ group, error: null, refused: [] });
  return holding(group, () => sendAll(entries, key, group));
}

// sendAll sends the files chosen one after another, then hands them to an import.
async function sendAll(entries, key, group) {
  const total = entries.reduce((a, e) => a + e.file.size, 0);
  const refused = [];
  let sent = 0;
  try {
    for (const [index, entry] of entries.entries()) {
      const base = sent;
      job.set({ progress: { sent, total, index, fileSent: 0 } });
      try {
        await sendFile(group, entry, (n) => job.set({ progress: { sent: base + n, total, index, fileSent: n } }));
      } catch (e) {
        if (!e.refused) throw e;
        refused.push(entry.path); // one the server cannot take does not keep the others from it
      }
      sent = base + entry.file.size;
    }
    job.set({ progress: { sent: total, total, index: entries.length, importing: true } });
    const r = await again(() => post('/imports', { upload_group: group, preview: true })); // asked again, it is the same import
    forgetGroup(key);
    job.set((s) => ({ entries: [], empty: 0, group: null, progress: null, rev: s.rev + 1 }));
    const but = refused.length ? tr('（{n} 個檔案伺服器沒有收：{refused}）', { n: refused.length, refused: some(refused, 3) }) : '';
    if (shown) {
      toast(tr('已上傳{but}，請確認要怎麼匯入', { but }), but ? 'error' : 'info');
      go('import/' + r.id);
    } else { // on another page: left there
      toast(tr('已上傳{but}，確認要怎麼匯入後才會開始', { but }), but ? 'error' : 'info', { label: tr('前往確認'), onClick: () => go('import/' + r.id) });
    }
  } catch (e) {
    job.set((s) => ({ error: e, refused, group: null, progress: null, rev: s.rev + 1 }));
    if (!shown) toast(tr('上傳中斷：') + e.message, 'error', { label: tr('查看'), onClick: () => go('upload') });
  }
}

export function Upload() {
  const { entries, empty, group, progress, error, refused, rev } = useStore(job);
  useEffect(() => {
    shown++;
    return () => { shown--; };
  }, []);

  const pick = async (e) => {
    const files = [...e.target.files];
    e.target.value = '';
    const folder = files.some((f) => f.webkitRelativePath);
    // From a folder, keep cover and scan images too: the server picks album art from them.
    const list = files
      .filter((f) => AUDIO.test(f.name) || SIDECAR.test(f.name) || ARCHIVE.test(f.name) || (folder && IMAGE.test(f.name)))
      .map((f) => ({ file: f, path: f.webkitRelativePath || f.name }));
    const full = list.filter((x) => x.file.size > 0);
    const { list: entries = [], clash, error = null } = await apart(full).catch((error) => ({ error }));
    if (job.get().progress) return; // begun meanwhile
    job.set({ entries, empty: list.length - full.length, refused: [], error: clash
      ? new Said(() => tr('選到了同名的檔案（{clash}），分不出 CUE 或歌詞是哪一首的。請用「選擇資料夾」，或分開上傳。', { clash: some(clash, 3) })) : error });
  };

  const audioCount = entries.filter((e) => AUDIO.test(e.path)).length;
  const zipCount = entries.filter((e) => ARCHIVE.test(e.path)).length;
  const imageCount = entries.filter((e) => IMAGE.test(e.path)).length;
  const otherCount = entries.length - audioCount - zipCount - imageCount;
  const totalBytes = entries.reduce((a, e) => a + e.file.size, 0);

  const busy = progress !== null;
  return html`<section>
    <${PageTitle} up=${['tasks', tr('任務')]}>${tr('上傳音樂')}<//>
    <${Tip} className="hint tip-line" tip=${tr('資料夾裡的 Disc 子資料夾、封面與掃描圖都會用來整理專輯。上傳後先確認怎麼分成專輯，才開始匯入。')}>${tr('可以選檔案、資料夾或 ZIP')}<//>
    <div class="actions">
      <${FilePick} label=${tr('選擇檔案')} icon="note" multiple disabled=${busy} onPick=${pick}
        accept="audio/*,.flac,.ape,.tak,.wv,.opus,.lrc,.cue,.log,.zip,application/zip" />
      <${FilePick} label=${tr('選擇資料夾')} icon="album" directory disabled=${busy} onPick=${pick} />
    </div>
    ${!entries.length && empty > 0 && html`<p class="hint">${tr('選擇的檔案都是空的（0 位元組），沒有可以上傳的。')}</p>`}
    ${entries.length > 0 && html`<div class="card pad">
      <div class="title">${tr('{what}，共 {size}', { what: [audioCount && tr('{audioCount} 首音樂', { audioCount }), zipCount && tr('{zipCount} 個壓縮檔', { zipCount }), imageCount && tr('{imageCount} 張圖片', { imageCount }), otherCount && tr('{otherCount} 個歌詞或附屬檔', { otherCount })].filter(Boolean).join(tr('、')), size: fmtBytes(totalBytes) })}</div>
      <ul class="items compact">${entries.slice(0, 50).map((e, i) => html`<li key=${e.path} class=${busy && i === progress.index ? 'current' : ''}>
        <span class="grow path">${e.path}</span><span class="sub">${!busy ? fmtBytes(e.file.size) : i < progress.index ? tr('已上傳')
          : i === progress.index ? tr('上傳中 {fileSent} / {size}', { fileSent: fmtBytes(progress.fileSent), size: fmtBytes(e.file.size) }) : tr('等待中 · {size}', { size: fmtBytes(e.file.size) })}</span></li>`)}</ul>
      ${entries.length > 50 && html`<div class="sub">${tr('…還有 {n} 個檔案', { n: entries.length - 50 })}</div>`}
      ${empty > 0 && html`<div class="sub">${tr('略過 {empty} 個空的檔案', { empty })}</div>`}
      ${refused.length > 0 && !busy && html`<div class="sub">${tr('伺服器沒有收 {n} 個檔案：{refused}', { n: refused.length, refused: some(refused, 5) })}</div>`}
      ${busy
        ? html`<div class="upload-progress">
            <div class="progress"><div style=${{ width: `${(progress.sent / progress.total) * 100}%` }}></div></div>
            ${(progress.importing || entries.length > 1) && html`<div class="sub">${progress.importing ? tr('已上傳，正在建立匯入…')
              : tr('第 {index} / {n} 個檔案 · 共 {sent} / {total}', { index: progress.index + 1, n: entries.length, sent: fmtBytes(progress.sent), total: fmtBytes(progress.total) })}</div>`}</div>`
        : html`<div class="actions"><button class="btn filled" disabled=${!audioCount && !zipCount} onClick=${start}><${Icon} name="upload" />${error ? tr('繼續上傳') : tr('開始上傳')}</button></div>`}
    </div>`}
    <${ErrorBox} error=${error} />
    <${Unfinished} rev=${rev} sending=${group} onChange=${() => job.set((s) => ({ rev: s.rev + 1 }))} />
  </section>`;
}
