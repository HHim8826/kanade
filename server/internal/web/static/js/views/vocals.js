import { useEffect, useRef, useState } from '../../vendor/hooks.module.js';
import { api, get, post } from '../api.js';
import { driveOnly } from '../places.js';
import { Dialog, ErrorBox, Spinner, fmtBytes, html, radioKeys, rove, showDialog, toast } from '../ui.js';

// Vocal detection: whether each song has a singing voice, told by a model the server runs, for
// shuffling and smart playlists; a drama or a talk not marked as one is told apart too (talk). The
// settings card turns it on (the model is downloaded then), shows how far the analysis got and keeps
// its threads and thresholds; a song's menu says or corrects what one song is.

// SECONDS_A_SONG is about how long a song takes on one thread (four and a half minutes of music).
const SECONDS_A_SONG = 8;

const pct = (v) => Math.round(v * 100);
const hours = (s) => (s < 3600 ? `${Math.max(1, Math.round(s / 60))} 分鐘` : `${(s / 3600).toFixed(1)} 小時`);

export function VocalSettings() {
  const [st, setSt] = useState(null);
  const [error, setError] = useState(null);
  const [form, setForm] = useState(null); // threads and thresholds being edited
  // Each read and write is numbered, and only the answer to the latest is shown: a read answered
  // late does not take back what was saved since (review #296). Reads wait for writes. Writes
  // answered out of turn (the server may take them in another order) are read again once all of
  // them are.
  const seq = useRef(0), writing = useRef(0);
  const load = () => {
    const n = ++seq.current;
    return get('/vocals').then((v) => { if (n === seq.current && !writing.current) { setSt(v); setError(null); } },
      (err) => { if (n === seq.current && !writing.current) setError(err); });
  };
  const busy = !!st && !!((st.download && st.download.running) || (st.scan && st.scan.running));
  useEffect(() => { load(); }, []);
  useEffect(() => {
    const t = setInterval(() => document.visibilityState === 'visible' && load(), busy ? 3000 : 30000);
    return () => clearInterval(t);
  }, [busy]);
  // act writes what changed only, and shows the state the server answers with.
  const act = (p) => {
    const n = ++seq.current;
    writing.current++;
    const done = (latest) => {
      writing.current--;
      if (!latest && !writing.current) load();
    };
    return p.then((v) => {
      if (n === seq.current) setSt(v);
      done(n === seq.current);
      return v;
    }, (err) => {
      done(false);
      toast(err.message, 'error');
    });
  };
  if (error) return html`<h2 class="section-title">人聲偵測</h2><${ErrorBox} error=${error} onRetry=${load} />`;
  if (!st) return html`<h2 class="section-title">人聲偵測</h2><div class="card pad"><${Spinner} /></div>`;
  const c = st.config || { on: false, threads: 2, lo: 0.92, hi: 0.92, talk: 0.1 };
  const n = st.counts, scan = st.scan || {}, dl = st.download;
  const songs = n.yes + n.no + n.maybe + n.talk + n.unknown;
  const f = form || { threads: String(c.threads), lo: String(pct(c.lo)), hi: String(pct(c.hi)), talk: String(pct(c.talk)) };
  const num = (k) => Number(f[k]);
  const ok = num('threads') >= 1 && num('threads') <= st.max_threads && num('lo') >= 0 && num('hi') <= 100 && num('lo') <= num('hi')
    && num('talk') > 0 && num('talk') <= 100;
  const changed = form && (num('threads') !== c.threads || num('lo') !== pct(c.lo) || num('hi') !== pct(c.hi) || num('talk') !== pct(c.talk));
  const save = () => act(api('PUT', '/vocals', { threads: num('threads'), lo: num('lo') / 100, hi: num('hi') / 100, talk: num('talk') / 100 }))
    .then((v) => { if (v) { setForm(null); toast('已儲存人聲偵測設定'); } });
  const turn = (on) => act(api('PUT', '/vocals', { on }));
  const left = n.unknown;
  const why = {
    not_connected: '沒有連線 Google Drive，這次略過了 Drive 上的歌；連線後按「繼續分析」。',
    auth_expired: 'Google Drive 的授權已過期，這次略過了 Drive 上的歌；重新連線後按「繼續分析」。',
    drive: '有些檔案這次沒能從 Google Drive 讀完，下次分析時會再試。',
    offline: '有個儲存位置目前無法使用（未掛載或連不上），這次略過了那裡的歌；恢復後按「繼續分析」。',
    gone: '有些歌曲的檔案在原來的位置找不到，這次跳過了；檔案找回來後，下次分析時會再試。',
    store_auth: '有個儲存位置的授權失效，這次略過了那裡的歌；到「儲存位置」更新後按「繼續分析」。',
    store: '有些檔案這次沒能從儲存位置讀完，下次分析時會再試。',
    room: '暫存空間不夠複製某些檔案，下次分析時會再試。',
    model: '模型檔不見了或不完整；關閉再開啟會重新下載。',
  }[scan.reason] || scan.error;
  const field = (k, label, unit, min, max, hint) => html`<label class="field num-field"><span>${label}</span>
    <span class="with-unit"><input type="number" inputmode="numeric" min=${min} max=${max} value=${f[k]}
      onInput=${(e) => setForm({ ...f, [k]: e.target.value })} /><span class="unit">${unit}</span></span>
    ${hint && html`<span class="hint tight">${hint}</span>`}</label>`;
  return html`<h2 class="section-title">人聲偵測</h2>
    <div class="card pad settings-form">
      <label class="toggle-row">
        <span class="grow"><span class="title">辨識歌曲有沒有人聲</span>
          <span class="sub">在伺服器上逐首分析，結果用在「隨機播放只放有人聲的歌」和智慧歌單的「人聲」條件。第一次開啟會下載模型檔（${fmtBytes(st.model_bytes || 0)}），不需要安裝其他程式。標成廣播劇或談話的不分析；沒標到的會依說話聲認出來，不算有人聲。</span></span>
        <input type="checkbox" role="switch" checked=${c.on} disabled=${!st.available && !c.on} onChange=${(e) => turn(e.target.checked)} />
      </label>
      ${!st.available && html`<p class="hint">伺服器沒有安裝 FFmpeg，無法分析歌曲；裝好之後就能開啟。</p>`}
      ${dl && dl.running && html`<p class="sub">正在下載模型…${dl.size ? ` ${Math.floor((dl.got / dl.size) * 100)}%` : ''}</p>`}
      ${dl && !dl.running && dl.error && html`<p class="hint state-failed">模型下載失敗：${dl.error}。關閉再開啟可以重試。</p>`}
      <div class="measured">
        <span class="sub">${songs} 首歌：有人聲 ${n.yes}、純伴奏 ${n.no}、不確定 ${n.maybe}、說話 ${n.talk}、還沒分析 ${n.unknown}${n.set ? `（其中 ${n.set} 首是手動標記）` : ''}${n.failed ? `；${n.failed} 個檔案無法分析` : ''}</span>
        ${c.on && st.model && (scan.running
          ? html`<button class="btn text" onClick=${() => act(post('/vocals/scan', { run: false }))}>停止</button>`
          : html`${left > 0 && html`<button class="btn text" onClick=${() => act(post('/vocals/scan', { run: true }))}>繼續分析</button>`}
              ${n.failed > 0 && html`<button class="btn text" onClick=${() => act(post('/vocals/scan', { run: true, failed: true }))}>重試無法分析的</button>`}`)}
      </div>
      ${scan.running && html`<p class="hint tight">正在分析（這次 ${scan.done} 首${scan.failed ? `，${scan.failed} 首失敗` : ''}）。剩下的約需 ${hours((left * SECONDS_A_SONG) / c.threads)}。</p>`}
      ${c.on && !scan.running && left > 0 && st.model && html`<p class="hint tight">還沒分析的歌會從${driveOnly() ? ' Google Drive ' : '歌曲所在的位置'}逐首讀取，只讀不存；播放時已完整快取的歌直接從快取分析。伺服器啟動一分鐘後與每六小時會自動繼續。</p>`}
      ${why && html`<p class="hint tight">${why}</p>`}
      ${n.talk > 0 && html`<p class="hint tight">「說話」的 ${n.talk} 首聽起來像廣播劇或談話，可能是匯入時沒標好的音檔；它們不會放進「只放有人聲的歌」，可以用智慧歌單的「人聲：說話」條件找出來。</p>`}
      <label class="toggle-row">
        <span class="grow"><span class="title">不確定的歌跟著同一張專輯判定</span>
          <span class="sub">同一張專輯至少 4 首已判定、其中八成以上是同一類時，模型不確定的歌也算成那一類。原聲帶裡的主題曲可能因此被當成純伴奏。</span></span>
        <input type="checkbox" role="switch" checked=${!!c.album} onChange=${(e) => act(api('PUT', '/vocals', { album: e.target.checked }))} />
      </label>
      <div class="form-grid">
        ${field('threads', '同時使用的 CPU 核心', '個', 1, st.max_threads, `1 到 ${st.max_threads}；越多越快，但會佔用伺服器`)}
        ${field('hi', '判定為有人聲', '% 以上', 0, 100, '歌裡最像有人聲的一成片段，模型認為有人聲的機率')}
        ${field('lo', '判定為純伴奏', '% 以下', 0, 100, '介於兩者之間的算「不確定」；預設兩者相同，模型不留不確定的歌')}
        ${field('talk', '判定為說話', '% 以上', 1, 100, '聽起來像說話的片段比例；歌曲很少超過 3%')}
      </div>
      <p class="hint">門檻改了立即套用，不必重新分析。說話的判定先於人聲：背景音樂很大聲的廣播劇可能認不出來，可以把「判定為說話」調低，或逐首標記。標題寫著 Instrumental、Off Vocal、カラオケ 這類的歌一律算純伴奏。模型不確定的歌（兩個門檻之間），如果同一張專輯有它的伴奏版（同一首歌，標題寫著 Instrumental 這類），或已經有歌詞，就算有人聲。在歌曲的「⋯」選單選「人聲判定…」可以逐首更正；專輯的「⋯」選單或選取多首歌後可以一次標記。手動標記優先於模型。饒舌與很小聲的和聲容易被當成純伴奏。</p>
      <div class="actions">
        <button class="btn filled" disabled=${!changed || !ok} onClick=${save}>儲存</button>
        ${st.model && !c.on && html`<button class="btn text" onClick=${() => act(api('DELETE', '/vocals/model'))}>刪除模型檔</button>`}
      </div>
      <p class="hint tight">模型：Essentia 的 YAMNet 與 voice/instrumental 分類器判斷人聲，YAMNet 的 Speech 類別判斷說話，© Music Technology Group, Universitat Pompeu Fabra，
        以創用 CC 姓名標示-非商業性授權提供，限非商業用途。模型不隨 Kanade 發佈，開啟時從 essentia.upf.edu 下載並檢查 SHA-256。</p>
    </div>`;
}

const CLASSES = { yes: '有人聲', no: '純伴奏', maybe: '不確定', talk: '說話（廣播劇、談話）', '': '還沒分析' };

// vocalsDialog shows what a song counts as and why, and lets it be said sung, instrumental or talk.
// onDone, if given, is called once it is saved.
export function vocalsDialog(item, onDone) {
  showDialog((close) => html`<${VocalsDialog} item=${item} close=${close} onDone=${onDone} />`);
}

function VocalsDialog({ item, close, onDone }) {
  const [v, setV] = useState(null);
  const [error, setError] = useState(null);
  const [pick, setPick] = useState(null);
  useEffect(() => {
    get(`/tracks/${item.trackId}/vocals`).then((r) => { setV(r); setPick(r.set); }, setError);
  }, [item.trackId]);
  const save = () => api('PUT', `/tracks/${item.trackId}/vocals`, { vocals: pick }).then(() => {
    // the song named: the answer may come once another song's dialog is open (review #299)
    toast(pick ? `已把「${item.title}」標記為${CLASSES[pick]}` : `「${item.title}」已改回自動判斷`);
    close();
    if (onDone) onDone();
  }, (err) => toast(err.message, 'error'));
  let why = '';
  if (v) {
    if (v.kind === 'spoken') why = '廣播劇與談話不分析。';
    else if (v.variant === 'instrumental') why = '標題或版本說明表示這是伴奏版。';
    else if (v.voice != null) {
      why = (v.earlier ? `舊模型判斷有人聲的平均機率 ${pct(v.voice)}%，還沒用新模型重新分析（${pct(v.share)}% 的片段聽得到人聲）`
        : `歌裡最像有人聲的一成片段，模型判斷有人聲的機率 ${pct(v.voice)}%（${pct(v.share)}% 的片段聽得到人聲）`)
        + (v.talk != null ? `，${pct(v.talk)}% 的片段聽起來像說話。` : '。')
        + ({
          twin: '模型不確定；同一張專輯有這首歌的伴奏版，所以算有人聲。',
          lyrics: '模型不確定；這首歌有歌詞，所以算有人聲。',
          album: `模型不確定；同一張專輯已判定的歌大多${v.class === 'yes' ? '有人聲' : '是純伴奏'}，所以跟著算。`,
        }[v.by] || '');
    }
    else if (v.error) why = `模型無法分析：${v.error}`;
    else why = '還沒分析。';
  }
  const options = [['', '自動判斷'], ['yes', '有人聲'], ['no', '純伴奏'], ['talk', '說話']];
  const tab = rove(options.map(([k]) => k), pick);
  return html`<${Dialog} title=${`人聲判定：${item.title}`} onClose=${close} dirty=${v && pick !== v.set}
    actions=${html`<button class="btn text" onClick=${close}>取消</button>
      <button class="btn filled" disabled=${!v || pick === v.set} onClick=${save}>儲存</button>`}>
    ${error ? html`<${ErrorBox} error=${error} />` : !v ? html`<${Spinner} />` : html`
      <p>目前算作<b>${CLASSES[v.class]}</b>${v.set ? '（手動標記）' : ''}。${why}</p>
      <div class="choices" role="radiogroup" aria-label="這首歌" onKeyDown=${radioKeys}>
        ${options.map(([k, text]) => html`<button key=${k} type="button" class="choice" role="radio" aria-checked=${pick === k} tabindex=${tab(k)}
          onClick=${() => setPick(k)}>${text}</button>`)}
      </div>
      <p class="hint tight">手動標記優先於標題與模型；隨機播放只放有人聲的歌和智慧歌單都照這裡。</p>`}
  <//>`;
}

// vocalsBatch says songs (an album's, or those chosen) sung, instrumental or talk together, or
// leaves them to their titles and the model again; at first only those the model is not sure of.
export function vocalsBatch(ids, title) {
  showDialog((close) => html`<${VocalsBatch} ids=${ids} title=${title} close=${close} />`);
}

function VocalsBatch({ ids, title, close }) {
  const [n, setN] = useState(null);
  const [error, setError] = useState(null);
  const [pick, setPick] = useState('no');
  const [onlyNotSure, setOnlyNotSure] = useState(true);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    post('/tracks/vocals/count', { tracks: ids }).then((c) => { setN(c); setOnlyNotSure(c.maybe > 0); }, setError);
  }, []);
  // Chosen with buttons, which send no input: changed from what it opened with, it is kept from a tap
  // outside or a back gesture (review #295).
  const dirty = !!n && (pick !== 'no' || onlyNotSure !== n.maybe > 0);
  const songs = n ? n.yes + n.no + n.maybe + n.talk + n.unknown : 0;
  const only = onlyNotSure && pick !== '' && n && n.maybe > 0;
  const save = () => {
    setBusy(true);
    post('/tracks/vocals', { tracks: ids, vocals: pick, only_not_sure: only }).then((r) => {
      toast(!r.changed ? '沒有需要改的歌' : pick ? `已把 ${r.changed} 首標記為${CLASSES[pick]}` : `已把 ${r.changed} 首改回自動判斷`);
      close();
    }, (err) => { setBusy(false); toast(err.message, 'error'); });
  };
  const options = [['yes', '有人聲'], ['no', '純伴奏'], ['talk', '說話'], ['', '改回自動判斷']];
  const tab = rove(options.map(([k]) => k), pick);
  return html`<${Dialog} title=${`人聲判定：${title}`} onClose=${close} dirty=${dirty}
    actions=${html`<button class="btn text" onClick=${close}>取消</button>
      <button class="btn filled" disabled=${!n || !songs || busy} onClick=${save}>儲存</button>`}>
    ${error ? html`<${ErrorBox} error=${error} />` : !n ? html`<${Spinner} />` : !songs ? html`<p>這些都不是音樂類的歌，不做人聲判定。</p>` : html`
      <p>${songs} 首歌：有人聲 ${n.yes}、純伴奏 ${n.no}、不確定 ${n.maybe}、說話 ${n.talk}、還沒分析 ${n.unknown}${n.set ? `（其中 ${n.set} 首是手動標記）` : ''}。</p>
      <div class="choices" role="radiogroup" aria-label="標記為" onKeyDown=${radioKeys}>
        ${options.map(([k, text]) => html`<button key=${k} type="button" class="choice" role="radio" aria-checked=${pick === k} tabindex=${tab(k)}
          onClick=${() => setPick(k)}>${text}</button>`)}
      </div>
      ${pick !== '' && n.maybe > 0 && html`<label class="toggle-row">
        <span class="grow"><span class="title">只改目前不確定的 ${n.maybe} 首</span>
          <span class="sub">關閉時 ${songs} 首都會標記為${CLASSES[pick]}，包括模型已經判定的歌。</span></span>
        <input type="checkbox" role="switch" checked=${onlyNotSure} onChange=${(e) => setOnlyNotSure(e.target.checked)} />
      </label>`}
      <p class="hint tight">${pick === '' ? `清掉這 ${songs} 首的手動標記，改回依標題與模型判斷。` : '手動標記優先於標題與模型；之後可以在這裡或逐首改回自動判斷。'}</p>`}
  <//>`;
}
