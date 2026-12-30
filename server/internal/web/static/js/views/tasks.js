import { useCallback, useEffect, useRef, useState } from '../../vendor/hooks.module.js';
import { api, get, post } from '../api.js';
import { fmtMoment, sentences, tr, words } from '../i18n.js';
import { errorSaid } from '../reasons.js';
import { href } from '../router.js';
import { Dialog, Empty, ErrorBox, FilePick, Icon, IconButton, Spinner, fmtBytes, html, keepAnswer, keptAnswer, showDialog, toast } from '../ui.js';
import { Field, confirmDialog, done } from './organize.js';
import { MoveCard } from './moves.js';
import { go } from '../router.js';

const downloadStates = words({
  metadata: '取得檔案清單', selecting: '等待選擇檔案', queued: '排隊中', downloading: '下載中', paused: '已暫停',
  importing: '匯入這一批', seeding: '做種中', completed: '完成', failed: '失敗', canceled: '已取消',
});
const itemStates = words({
  pending: '等待中', uploading: '上傳中', published: '已入庫', duplicate: '已存在', skipped: '略過', failed: '失敗',
  excluded: '已排除', expanded: '已展開', split: '已分軌', discarded: '已捨棄',
});
const batchStates = words({ analyzing: '分析中', review: '等待確認', running: '進行中', done: '完成', canceled: '已取消' });
const batchKinds = words({ local: '伺服器資料夾', download: 'BT 下載', upload: '上傳', inbox: 'Drive 收件匣', source: '來源掃描' });

const fmtWhen = (ms) => fmtMoment(ms, { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' });

// usePoll reads now and every ms, showing first what it read last time (data). An answer older than
// the one shown is dropped (a reload after cancelling, a page of older ones asked for meanwhile), and
// a poll waits for the last one to answer (review #169).
function usePoll(loader, ms, deps = [], data = null) {
  const [state, setState] = useState({ data, error: null });
  const seq = useRef({ asked: 0, shown: 0, busy: 0 });
  const load = useCallback(() => {
    const q = seq.current, my = ++q.asked;
    q.busy++;
    return loader().then((data) => {
      if (my > q.shown) {
        q.shown = my;
        setState({ data, error: null });
      }
    }, (error) => {
      if (my > q.shown) setState((s) => ({ ...s, error }));
    }).finally(() => { q.busy--; });
  }, deps);
  useEffect(() => {
    load();
    const t = setInterval(() => document.visibilityState === 'visible' && !seq.current.busy && load(), ms);
    return () => clearInterval(t);
  }, [load]);
  return { ...state, reload: load };
}

function Progress({ value }) {
  return html`<div class="progress" role="progressbar" aria-valuenow=${Math.round(value * 100)} aria-valuemin="0" aria-valuemax="100">
    <div style=${{ width: `${Math.min(value, 1) * 100}%` }}></div></div>`;
}

const finished = {
  downloads: (d) => d.state === 'completed' || d.state === 'canceled',
  imports: (b) => b.clearable,
};

// The task center lists every task under way or waiting for the user, and the finished ones a page
// at a time; a finished task's record can be removed (the songs, albums and files stay). The latest
// finished ones are kept up to date; older pages are read once, by ID, so every record can be
// reached (review #68). Once older ones are listed, the update covers every finished task from the
// first page's oldest on, and the older ones that changed since the page opened.
export function Tasks() {
  const [older, setOlder] = useState({ downloads: null, imports: null }); // { items, more, since }
  const changed = useRef(0);
  const query = () => {
    const p = new URLSearchParams();
    for (const k of ['downloads', 'imports']) if (older[k]) p.set('since_' + k, older[k].since);
    if (older.downloads || older.imports) p.set('changed', changed.current);
    return p.toString();
  };
  // The latest tasks are kept, so going back to the page shows them at once rather than a spinner
  // and then the list.
  const tasks = usePoll(() => get('/tasks?' + query()).then((t) => {
    changed.current ||= t.now;
    if (!older.downloads && !older.imports) keepAnswer('tasks', t);
    return t;
  }), 2000, [older], keptAnswer('tasks'));
  const [adding, setAdding] = useState(false);
  const [selecting, setSelecting] = useState(null);
  const [loadingMore, setLoadingMore] = useState('');
  const t = tasks.data;
  // What a kind shows: the kept-up-to-date tasks, then the older pages without the ones that came
  // back with the update (fetched again, finished again).
  const list = (k) => {
    if (!t) return [];
    const o = older[k];
    if (!o) return t[k];
    const fresh = new Set(t[k].map((x) => x.id));
    return [...t[k], ...o.items.filter((x) => !fresh.has(x.id))].sort((a, b) => b.id - a.id);
  };
  const hasMore = (k) => (older[k] ? older[k].more : t && t['more_' + k]);
  const loadMore = async (k) => {
    setLoadingMore(k);
    try {
      const o = older[k];
      const since = o ? o.since : Math.min(...t[k].filter(finished[k]).map((x) => x.id));
      const before = o && o.items.length ? o.items[o.items.length - 1].id : since;
      const r = await get(`/tasks/older?kind=${k}&before=${before}`);
      setOlder((v) => ({ ...v, [k]: { since, items: [...(v[k] ? v[k].items : []), ...r.items], more: r.more } }));
    } catch (e) {
      toast(e.message, 'error');
    }
    setLoadingMore('');
  };
  // An older task acted on (its record removed) leaves its page; when it is still there, it comes
  // back with the update.
  const changedOlder = (k, id) => () => {
    setOlder((v) => (v[k] ? { ...v, [k]: { ...v[k], items: v[k].items.filter((x) => x.id !== id) } } : v));
    tasks.reload();
  };
  const isOlder = (k, id) => older[k] && t && !t[k].some((x) => x.id === id);
  const downloads = list('downloads');
  const imports = list('imports');
  const moves = t ? t.moves || [] : [];
  const clearable = t && (downloads.some((d) => d.clearable) || imports.some((b) => b.clearable) || hasMore('downloads') || hasMore('imports')
    || moves.some((m) => m.state === 'done' || m.state === 'canceled'));
  const clearAll = () => confirmDialog(() => ({
    title: tr('清除已結束的記錄'), action: tr('清除'),
    children: html`<p>${tr('從任務清單移除所有已結束的下載、匯入與搬移記錄。已入庫的歌曲、專輯和存好（或搬好）的檔案都不受影響；還在進行、做種，或還有檔案沒存進曲庫的任務會留著。')}</p>`,
    onConfirm: async () => {
      const r = await post('/tasks/clear');
      toast(tr('已移除 {downloads} 個下載、{imports} 個匯入{moves}的記錄', { downloads: r.downloads, imports: r.imports, moves: r.moves ? tr('和 {moves} 個搬移', { moves: r.moves }) : '' }));
      setOlder({ downloads: null, imports: null });
      tasks.reload();
    },
  }));
  // Moves are listed once there are any: first while one is under way.
  const movesFirst = moves.some((m) => m.state === 'running' || m.state === 'waiting');
  const moveList = moves.length > 0 && html`<h2 class="section-title">${tr('搬移檔案')}</h2>
    ${moves.map((m) => html`<${MoveCard} key=${m.id} v=${m} onChange=${tasks.reload} />`)}`;
  const more = (k) => hasMore(k) && html`<button class="btn text more-tasks" disabled=${loadingMore === k} onClick=${() => loadMore(k)}>
    ${loadingMore === k ? tr('載入中…') : tr('顯示更早的記錄')}</button>`;
  return html`<section>
    <div class="page-head">
      <h1 class="page-title">${tr('任務')}</h1>
      <div class="actions">
        <a class="btn tonal" href=${href('feeds')}><${Icon} name="queue" />${tr('RSS 訂閱')}</a>
        <button class="btn tonal" onClick=${() => setAdding(true)}><${Icon} name="download" />${tr('新增下載')}</button>
        <a class="btn tonal" href=${href('upload')}><${Icon} name="upload" />${tr('上傳音樂')}</a>
      </div>
    </div>
    <${ErrorBox} error=${tasks.error} onRetry=${tasks.reload} />
    ${tasks.data && tasks.data.disk && tasks.data.disk.low && html`<div class="error-box" role="alert"><span>
      ${tr('磁碟空間不足（剩 {free_bytes}，需保留 {reserve_bytes}）：已清掉播放快取{x}。空間恢復後會自動繼續，不會刪除還沒存好的檔案。', { free_bytes: fmtBytes(tasks.data.disk.free_bytes), reserve_bytes: fmtBytes(tasks.data.disk.reserve_bytes), x: tasks.data.disk.stopped ? tr('，並暫停下載、暫不接受新的下載與上傳') : '' })}</span></div>`}
    ${!tasks.data && !tasks.error && html`<${Spinner} />`}
    ${t && html`
      ${clearable && html`<div class="task-tools"><button class="btn text" onClick=${clearAll}><${Icon} name="delete" />${tr('清除已結束的記錄')}</button></div>`}
      ${movesFirst && moveList}
      <h2 class="section-title">${tr('下載##many')}</h2>
      ${downloads.length ? downloads.map((d) => html`<${DownloadCard} key=${d.id} d=${d} onSelect=${() => setSelecting(d.id)}
          onChange=${isOlder('downloads', d.id) ? changedOlder('downloads', d.id) : tasks.reload} />`)
        : html`<${Empty} icon="download">${tr('沒有下載任務')}<//>`}
      ${more('downloads')}
      <h2 class="section-title">${tr('匯入##many')}</h2>
      ${imports.length ? imports.map((b) => html`<${ImportCard} key=${b.id} b=${b}
          onChange=${isOlder('imports', b.id) ? changedOlder('imports', b.id) : tasks.reload} />`)
        : html`<${Empty} icon="upload">${tr('沒有匯入紀錄')}<//>`}
      ${more('imports')}
      ${!movesFirst && moveList}
    `}
    ${adding && html`<${AddDownload} onClose=${() => setAdding(false)} onAdded=${(direct) => { setAdding(false); tasks.reload(); toast(added(direct)); }} />`}
    ${selecting && html`<${SelectFiles} id=${selecting} onClose=${() => setSelecting(null)} onDone=${() => { setSelecting(null); tasks.reload(); }} />`}
  </section>`;
}

function DownloadCard({ d, onSelect, onChange }) {
  const act = (action) => post(`/downloads/${d.id}/${action}`).then(onChange, (e) => toast(e.message, 'error'));
  const progress = d.total_bytes ? d.done_bytes / d.total_bytes : 0;
  const active = d.state === 'downloading' || d.state === 'seeding';
  const direct = d.kind === 'http'; // one file from a web link: nothing to choose or seed
  return html`<article class="task">
    <div class="task-head">
      <div class="grow">
        <div class="title">${d.name || d.source}</div>
        <div class="sub">
          <span class=${'chip state-' + d.state}>${downloadStates[d.state] || d.state}</span>
          ${direct && tr(' 直接下載 · {hostOf} ·', { hostOf: hostOf(d.source) })}
          ${d.total_bytes > 0 && html` ${fmtBytes(Math.min(d.done_bytes, d.total_bytes))} / ${fmtBytes(d.total_bytes)}`}
          ${active && (direct ? html` · ↓${fmtBytes(d.down_speed)}/s` : html` ${tr('· ↓{down_speed}/s ↑{up_speed}/s · {peers} 連線', { down_speed: fmtBytes(d.down_speed), up_speed: fmtBytes(d.up_speed), peers: d.peers })}`)}
          ${d.import_batch_id ? tr(' · 已送入匯入') : ''}
        </div>
      </div>
      <div class="task-actions">
        ${d.state === 'selecting' && html`<button class="btn filled" onClick=${onSelect}>${tr('選擇檔案')}</button>`}
        ${(d.state === 'downloading' || d.state === 'queued' || d.state === 'seeding') && html`<${IconButton} icon="pause" label=${tr('暫停')} onClick=${() => act('pause')} />`}
        ${d.state === 'paused' && html`<${IconButton} icon="play" label=${tr('繼續')} onClick=${() => act('resume')} />`}
        ${d.can_retry && html`<button class="btn tonal" onClick=${() => act('retry')}>${tr('重試')}</button>`}
        ${!['completed', 'canceled'].includes(d.state) && (d.state !== 'failed' || !d.files_removed) && html`<${IconButton} icon="close"
          label=${d.state === 'seeding' ? tr('停止做種') : d.state === 'failed' ? tr('放棄並清除') : tr('取消')}
          onClick=${() => confirmDialog(() => ({
            title: d.state === 'seeding' ? tr('停止做種') : d.state === 'failed' ? tr('放棄下載') : tr('取消下載'),
            action: d.state === 'seeding' ? tr('停止做種') : d.state === 'failed' ? tr('放棄並清除') : tr('取消下載'), danger: true,
            children: html`<p>${cancelPrompt(d)}</p>`,
            onConfirm: () => post(`/downloads/${d.id}/cancel`).then(onChange),
          }))} />`}
        ${d.import_batch_id > 0 && html`<${IconButton} icon="album" label=${tr('整理成合集…')}
          onClick=${() => showDialog((close) => html`<${MakeCollection} d=${d} close=${close} />`)} />`}
        ${d.clearable && html`<${IconButton} icon="delete" label=${tr('移除記錄')} onClick=${() => act('clear')} />`}
      </div>
    </div>
    ${d.grouping && d.grouping.mode === 'collection' && html`<div class="sub">${tr('合集：「{title}」，之後的批次也歸入這張專輯', { title: d.grouping.title })}</div>`}
    ${(d.state === 'downloading' || d.state === 'paused' || d.state === 'queued' || d.state === 'importing') && html`<${Progress} value=${progress} />`}
    ${(d.rounds > 1 || d.left > 0) && !['selecting', 'metadata'].includes(d.state) && html`<div class="sub">
      ${tr('分批下載：{round}{left}', { round: d.state === 'importing' ? tr('第 {round} 批已下載，匯入並清掉後再下載下一批', { round: d.round }) : d.round > 0 ? tr('第 {round} 批', { round: d.round }) : tr('尚未開始'), left: d.left > 0 && d.state !== 'importing' ? tr('，還有 {left} 個檔案等下一批', { left: d.left }) : '' })}</div>`}
    ${d.waiting_space && html`<div class="sub">${tr('等待暫存空間：其他下載、上傳或匯入釋出空間後自動開始。')}</div>`}
    ${d.error && html`<div class="task-error">${errorSaid(d)}</div>`}
  </article>`;
}

const hostOf = (u) => {
  try {
    return new URL(u).host;
  } catch {
    return u;
  }
};

// A failed download keeps what it fetched for a retry (review #49); giving it up clears what no
// import has. Songs already imported stay in the library.
const cancelPrompt = (d) => ({
  seeding: tr('停止做種？檔案已匯入，會在之後清除。'),
  failed: tr('放棄這個下載？還沒匯入的檔案會被清除，已入庫的歌曲保留。'),
}[d.state] || tr('取消這個下載？'));

const added = (direct) => (direct ? tr('已加入，空間足夠時開始下載') : tr('已加入，正在取得檔案清單'));

// addDownload asks for a download from another page (the empty home page): what it starts is on the
// tasks page, a tap away.
export const addDownload = () => showDialog((close) => html`<${AddDownload} onClose=${close} onAdded=${(direct) => {
  close();
  toast(added(direct), 'info', { label: tr('查看任務'), onClick: () => go('tasks') });
}} />`);

function AddDownload({ onClose, onAdded }) {
  const [uri, setUri] = useState('');
  const [file, setFile] = useState(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  const submit = async () => {
    setBusy(true);
    setError(null);
    try {
      const r = file ? await api('POST', '/downloads', file, { contentType: 'application/x-bittorrent' })
        : await post('/downloads', { uri: uri.trim() });
      onAdded(r.kind === 'http');
    } catch (e) {
      setError(e);
      setBusy(false);
    }
  };
  return html`<${Dialog} title=${tr('新增下載')} onClose=${onClose} actions=${html`
    <button class="btn text" onClick=${onClose}>${tr('取消')}</button>
    <button class="btn filled" disabled=${busy || (!uri.trim() && !file)} onClick=${submit}>${busy ? tr('加入中…') : tr('加入')}</button>`}>
    <label class="field"><span>${tr('magnet 連結、.torrent 網址或檔案的網址')}</span>
      <textarea rows="3" value=${uri} onInput=${(e) => setUri(e.target.value)} placeholder=${tr('magnet:?xt=urn:btih:…、https://nyaa.si/download/….torrent 或 https://example.com/album.zip')} disabled=${!!file}></textarea>
    </label>
    <div class="field"><span>${tr('或選擇 .torrent 檔')}</span>
      <span class="file-pick">
        <${FilePick} label=${tr('選擇 .torrent 檔')} icon="upload" accept=".torrent,application/x-bittorrent" chosen=${file ? file.name : ''}
          onPick=${(e) => { setFile(e.target.files[0] || null); e.target.value = ''; }} />
        ${file && html`<${IconButton} icon="close" label=${tr('不用這個檔案')} onClick=${() => setFile(null)} />`}
      </span>
    </div>
    <p class="hint">${tr('magnet 和 .torrent 加入後會先取得檔案清單，選好要下載的檔案才開始下載。HTTP／HTTPS 網址如果直接是音檔或 .zip（伺服器要提供檔案大小），會整個下載後匯入；網頁的網址不行，要用檔案本身的下載連結。')}</p>
    <${ErrorBox} error=${error} />
  <//>`;
}

// audio is what the importer takes as songs (for the collection's preview).
const audioExt = /\.(flac|mp3|m4a|aac|ogg|oga|opus|wav|aif|aiff|ape|tak|wv|tta|alac)$/i;

// sectionsOf previews a collection's sections, as the server lays them out (CollectionLayout): the
// folders right below the folder all chosen files share, songs loose at that level first.
function sectionsOf(paths) {
  const audio = paths.filter((p) => audioExt.test(p));
  const first = audio.length && audio[0].includes('/') ? audio[0].split('/')[0] + '/' : '';
  const top = first && audio.every((p) => p.startsWith(first)) ? first : '';
  const count = new Map();
  for (const p of audio) {
    const rest = p.slice(top.length);
    const s = rest.includes('/') ? rest.split('/')[0] : '';
    count.set(s, (count.get(s) || 0) + 1);
  }
  return [...count.entries()].sort((a, b) => (a[0] === '' ? -1 : b[0] === '' ? 1 : a[0].localeCompare(b[0], undefined, { numeric: true })));
}

// Grouping chooses how a download's songs go into albums (review #82).
function Grouping({ value, onChange, paths }) {
  const sections = value.mode === 'collection' ? sectionsOf(paths) : [];
  const opts = [
    ['tags', tr('依標籤（預設）'), tr('每首歌依自己的專輯標籤分組；合集裡的原始專輯會各自成為一張。')],
    ['folders', tr('每個資料夾一張專輯'), tr('每個放音檔的資料夾成為一張專輯，不論標籤寫什麼。')],
    ['collection', tr('整份合集一張專輯'), tr('整份下載成為一張專輯，裡面的資料夾（例如 Episode 1、Episode 2）成為分區，保留各首歌的歌手與順序。')],
  ];
  return html`<div class="grouping">
    <div class="sub">${tr('專輯分組')}</div>
    <div class="choice-list" role="radiogroup" aria-label=${tr('專輯分組')}>${opts.map(([k, label, sub]) => html`<label key=${k} class=${value.mode === k ? 'on' : ''}>
      <input type="radio" checked=${value.mode === k} onChange=${() => onChange({ ...value, mode: k })} />
      <span><b>${label}</b><span class="sub">${sub}</span></span></label>`)}</div>
    ${value.mode === 'collection' && html`<div class="form-grid">
      <${Field} label=${tr('合集名稱')} value=${value.title} onInput=${(v) => onChange({ ...value, title: v })} />
      <${Field} label=${tr('專輯歌手')} value=${value.artist} onInput=${(v) => onChange({ ...value, artist: v })} placeholder="Various Artists" />
    </div>
    <p class="hint">${sentences(sections.length ? tr('分區：{sections}', { sections: sections.map(([n, c]) => tr('{name} {n} 首', { name: n || tr('（最上層）'), n: c })).join(tr('、')) }) : tr('選取的檔案中沒有音檔。'),
      tr('分批下載時，每一批都會加入同一張合集的對應分區。'))}</p>`}
  </div>`;
}

function SelectFiles({ id, onClose, onDone }) {
  const [d, setD] = useState(null);
  const [chosen, setChosen] = useState(new Set());
  const [error, setError] = useState(null);
  const [busy, setBusy] = useState(false);
  const [grouping, setGrouping] = useState({ mode: 'tags', title: '', artist: '' });
  useEffect(() => {
    get('/downloads/' + id).then((v) => {
      setD(v);
      setChosen(new Set(v.files.filter((f) => f.suggested).map((f) => f.index)));
      setGrouping((g) => ({ ...g, title: v.name }));
    }, setError);
  }, [id]);
  const toggle = (i) => setChosen((s) => {
    const n = new Set(s);
    n.has(i) ? n.delete(i) : n.add(i);
    return n;
  });
  const total = d ? d.files.filter((f) => chosen.has(f.index)).reduce((a, f) => a + f.length, 0) : 0;
  const submit = async () => {
    setBusy(true);
    setError(null);
    try {
      await post(`/downloads/${id}/select`, { files: [...chosen], grouping: grouping.mode === 'tags' ? undefined : grouping });
      toast(tr('開始下載'));
      onDone();
    } catch (e) {
      setError(e);
      setBusy(false);
    }
  };
  const rounds = d && d.budget && total > d.budget;
  return html`<${Dialog} title=${tr('選擇要下載的檔案')} wide onClose=${onClose} actions=${html`
    <span class="grow sub">${tr('已選 {size} 個，{total}{budget}', { size: chosen.size, total: fmtBytes(total), budget: rounds ? tr('，超過暫存空間 {budget}，會分批下載', { budget: fmtBytes(d.budget) }) : '' })}</span>
    <button class="btn text" onClick=${onClose}>${tr('取消')}</button>
    <button class="btn filled" disabled=${busy || !chosen.size || (grouping.mode === 'collection' && !grouping.title.trim())} onClick=${submit}>${busy ? tr('處理中…') : tr('下載')}</button>`}>
    ${!d && !error && html`<${Spinner} />`}
    ${d && html`<div class="sub">${d.name}</div>
      ${rounds && html`<p class="hint">${tr('選取的總量超過伺服器的暫存空間，會自動分批：每批下載、匯入曲庫、清掉後再下載下一批，同一個資料夾的 CUE、LOG、封面會跟著它的音檔。不用減少選取。')}</p>`}
      <${Grouping} value=${grouping} onChange=${setGrouping} paths=${d.files.filter((f) => chosen.has(f.index)).map((f) => f.path)} />
      <div class="file-tools">
        <button class="btn text" onClick=${() => setChosen(new Set(d.files.filter((f) => f.suggested).map((f) => f.index)))}>${tr('建議項目')}</button>
        <button class="btn text" onClick=${() => setChosen(new Set(d.files.map((f) => f.index)))}>${tr('全選')}</button>
        <button class="btn text" onClick=${() => setChosen(new Set())}>${tr('全不選')}</button>
      </div>
      <ul class="files">
        ${d.files.map((f) => html`<li key=${f.index}><label>
          <input type="checkbox" checked=${chosen.has(f.index)} onChange=${() => toggle(f.index)} />
          <span class="grow path">${f.name || f.path}</span><span class="sub">${fmtBytes(f.length)}</span>
        </label></li>`)}
      </ul>`}
    <${ErrorBox} error=${error} />
  <//>`;
}

// retried says what a retry did: files whose source is gone are not simply queued to fail again
// (review #57).
const retried = (r) => [
  r.requeued && tr('重新排入 {requeued} 個檔案', { requeued: r.requeued }),
  r.saved && tr('{saved} 個檔案的來源已不在，但同一個檔案已由其他批次存進曲庫，標為已存在', { saved: r.saved }),
  r.fetching && tr('{fetching} 個檔案已不在伺服器上，正從下載重新取得，取得後自動匯入', { fetching: r.fetching }),
  r.lost && tr('{lost} 個檔案已不在，也無法重新取得（原因見檔案），請重新匯入或捨棄', { lost: r.lost }),
].filter(Boolean).join(tr('；')) || tr('沒有可以重試的檔案');

function ImportCard({ b, onChange }) {
  const [open, setOpen] = useState(false);
  const [detail, setDetail] = useState(null);
  useEffect(() => {
    if (!open) return;
    const load = () => get('/imports/' + b.id).then(setDetail, () => {});
    load();
    const t = b.state === 'running' && setInterval(load, 2000);
    return () => t && clearInterval(t);
  }, [open, b.state]);
  const c = b.counts;
  const total = Object.values(c).reduce((a, n) => a + n, 0);
  const done = total - (c.pending || 0) - (c.uploading || 0);
  const clear = () => post(`/imports/${b.id}/clear`).then(onChange, (e) => toast(e.message, 'error'));
  const retry = () => post(`/imports/${b.id}/retry`).then((r) => { toast(retried(r), r.lost ? 'error' : 'info'); onChange(); }, (e) => toast(e.message, 'error'));
  const kept = { upload: tr('原始檔留在伺服器的暫存空間'), download: tr('下載的檔案會保留'), inbox: tr('檔案留在 Drive 收件匣'), source: tr('檔案留在來源原處') }[b.kind] || '';
  const discard = () => confirmDialog(() => ({
    title: tr('捨棄未存進曲庫的檔案'), action: tr('捨棄'), danger: true,
    children: html`<p>${tr('這次匯入有 {unsaved} 個檔案沒有存進曲庫（原因見下方各檔案）。捨棄後就不再重試，{x}。', { unsaved: b.unsaved, x: b.kind === 'upload' ? tr('伺服器上的上傳暫存會刪除') : b.kind === 'download' ? tr('下載的檔案會在下載任務結束（做種的在做種結束）後刪除') : tr('不會刪除任何檔案') })}</p>`,
    onConfirm: async () => {
      const r = await post(`/imports/${b.id}/discard`);
      toast(tr('已捨棄 {discarded} 個檔案', { discarded: r.discarded }));
      onChange();
    },
  }));
  return html`<article class="task">
    <button class="task-head plain" onClick=${() => setOpen(!open)} aria-expanded=${open}>
      <div class="grow">
        <div class="title">${batchKinds[b.kind] || b.kind}${b.kind !== 'upload' && b.source ? tr('：') + b.source : ''}</div>
        <div class="sub">
          <span class=${'chip state-' + ({ done: 'completed', review: 'selecting', canceled: 'canceled' }[b.state] || 'downloading')}>${batchStates[b.state] || b.state}</span>
          <span class="count">${fmtWhen(b.created_at)}</span>
          ${Object.entries(c).map(([k, n]) => html` <span class=${'count state-' + k}>${itemStates[k] || k} ${n}</span>`)}
        </div>
      </div>
      <span class=${'chev' + (open ? ' open' : '')}><${Icon} name="expand" /></span>
    </button>
    ${b.state === 'running' && html`<${Progress} value=${total ? done / total : 0} />`}
    ${(b.state === 'review' || b.state === 'analyzing') && html`<div class="task-actions">
      <a class="btn filled" href=${href('import/' + b.id)}>${b.state === 'review' ? tr('確認並開始匯入') : tr('查看')}</a></div>`}
    ${b.unsaved > 0 && html`<div class="sub state-failed">${tr('{unsaved} 個檔案沒有存進曲庫{kept}。', { unsaved: b.unsaved, kept: kept ? tr('；{kept}，等你重試或捨棄', { kept }) : '' })}</div>`}
    ${(c.failed > 0 || b.unsaved > 0) && html`<div class="task-actions">
      ${c.failed > 0 && html`<button class="btn text" onClick=${retry}><${Icon} name="refresh" />${tr('重試失敗項目')}</button>`}
      ${b.unsaved > 0 && html`<button class="btn text danger-text" onClick=${discard}><${Icon} name="delete" />${tr('捨棄…')}</button>`}</div>`}
    ${b.clearable && html`<div class="task-actions"><button class="btn text" onClick=${clear}><${Icon} name="delete" />${tr('移除記錄')}</button></div>`}
    ${open && detail && html`<ul class="items">
      ${detail.items.map((it) => html`<li key=${it.id}>
        <span class="grow path">${it.path}</span>
        <span class=${'count state-' + it.state}>${itemStates[it.state] || it.state}${it.state === 'uploading' && it.total_bytes ? ` ${Math.round((it.sent_bytes / it.total_bytes) * 100)}%` : ''}</span>
        ${it.error && html`<div class="task-error">${errorSaid(it)}</div>`}
      </li>`)}
    </ul>`}
  </article>`;
}

// MakeCollection arranges the songs a download already imported into one collection (review #82):
// what moves where is shown first; then it is one edit, which can be undone, and the download's
// later batches join the collection.
function MakeCollection({ d, close }) {
  const [title, setTitle] = useState((d.grouping && d.grouping.title) || d.name);
  const [artist, setArtist] = useState((d.grouping && d.grouping.artist) || 'Various Artists');
  const [term, setTerm] = useState({ title, artist });
  const [plan, setPlan] = useState(null);
  const [error, setError] = useState(null);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    const t = setTimeout(() => setTerm({ title, artist }), 300);
    return () => clearTimeout(t);
  }, [title, artist]);
  useEffect(() => {
    if (!term.title.trim()) return;
    setPlan(null);
    setError(null);
    get(`/downloads/${d.id}/collection?title=${encodeURIComponent(term.title)}&artist=${encodeURIComponent(term.artist)}`).then(setPlan, setError);
  }, [term.title, term.artist]);
  const submit = async () => {
    setBusy(true);
    try {
      const res = await post(`/downloads/${d.id}/collection`, { title, artist });
      if (done(res, tr('已整理成合集「{title}」', { title }))) {
        close();
        go('album/' + res.album_id);
      }
    } catch (e) {
      toast(e.message, 'error');
    }
    setBusy(false);
  };
  const p = plan;
  const songs = p ? [...p.moves.filter((m) => !m.duplicate), ...(p.adds || [])] : [];
  const discs = p ? [...new Set(songs.map((m) => m.disc))].sort((a, b) => a - b) : [];
  const dups = p ? p.moves.filter((m) => m.duplicate).length : 0;
  const loose = p ? (p.adds || []).filter((a) => a.loose).length : 0;
  const others = p ? (p.adds || []).length - loose : 0;
  const [open, setOpen] = useState(0);
  return html`<${Dialog} title=${tr('整理成合集')} wide onClose=${close} actions=${html`
      <button class="btn text" onClick=${close}>${tr('取消')}</button>
      <button class="btn filled" disabled=${busy || !p || !songs.length} onClick=${submit}>${busy ? tr('整理中…') : tr('整理')}</button>`}>
    <p class="hint">${tr('把「{name}」已存進曲庫的歌整理成一張專輯，裡面的資料夾成為分區（例如 Episode 1、Episode 2），各首歌保留自己的歌手；音檔不會重新下載或上傳。之後的批次也會歸入這張合集。', { name: d.name })}</p>
    <div class="form-grid">
      <${Field} label=${tr('合集名稱')} value=${title} onInput=${setTitle} />
      <${Field} label=${tr('專輯歌手')} value=${artist} onInput=${setArtist} />
    </div>
    <${ErrorBox} error=${error} />
    ${!p && !error && html`<${Spinner} />`}
    ${p && html`<p>${sentences(tr('{target}：{songs}，{n} 個分區。', { target: p.target.id ? tr('加入已有的合集「{title}」', { title: p.target.title }) : tr('新增專輯「{title}」', { title: p.target.title }), songs: html`<b>${tr('{n} 首', { n: songs.length })}</b>`, n: discs.length }),
      p.emptied.length > 0 && tr('{n} 張原本的專輯會清空，之後用它們的標籤匯入的檔案也會歸到合集。', { n: p.emptied.length }),
      dups > 0 && tr('{dups} 首已有同一個音檔，不重複加入。', { dups }), loose > 0 && tr('{loose} 首目前不在任何專輯，會放進合集。', { loose }), others > 0 && tr('{others} 首也在其他專輯，會一併加入合集，原處不變。', { others }),
      tr('{sidecars}可在修改紀錄撤回。', { sidecars: p.sidecars ? tr('{sidecars} 個 CUE／LOG 附屬檔案跟著過去。', { sidecars: p.sidecars }) : '' }))}</p>
      <ul class="list sections-preview">${discs.map((n) => {
        const list = songs.filter((m) => m.disc === n).sort((a, b) => a.track - b.track);
        return html`<li key=${n}><button class="row plain wide" aria-expanded=${open === n} onClick=${() => setOpen(open === n ? 0 : n)}>
            <span class="grow"><b>${p.sections[n] || `Disc ${n}`}</b></span><span class="sub">${tr('{n} 首', { n: list.length })}</span></button>
          ${open === n && html`<ol class="plain-list">${list.map((m) => html`<li key=${m.entry_id || 't' + m.track_id}>${m.track}. ${m.title}
            <span class="sub">${m.artist}${m.from && m.from.title && m.from.id !== p.target.id ? tr(' · 原本在「{title}」', { title: m.from.title }) : ''}</span></li>`)}</ol>`}</li>`;
      })}</ul>`}
  <//>`;
}
