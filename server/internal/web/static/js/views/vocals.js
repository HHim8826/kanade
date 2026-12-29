import { useEffect, useRef, useState } from '../../vendor/hooks.module.js';
import { api, get, post } from '../api.js';
import { tr, words } from '../i18n.js';
import { errorSaid } from '../reasons.js';
import { driveOnly } from '../places.js';
import { Dialog, ErrorBox, NumberField, Spinner, Tip, Toggle, fmtBytes, html, radioKeys, rove, showDialog, toast } from '../ui.js';

// Vocal detection: whether each song has a singing voice, told by a model the server runs, for
// shuffling and smart playlists; a drama or a talk not marked as one is told apart too (talk). The
// settings card turns it on (the model is downloaded then), shows how far the analysis got and keeps
// its threads and thresholds; a song's menu says or corrects what one song is.

// SECONDS_A_SONG is about how long a song takes on one thread (four and a half minutes of music).
const SECONDS_A_SONG = 8;

const pct = (v) => Math.round(v * 100);
const hours = (s) => (s < 3600 ? tr('{max} 分鐘', { max: Math.max(1, Math.round(s / 60)) }) : tr('{s} 小時', { s: (s / 3600).toFixed(1) }));

// first is the page's first read of the settings ({ data } or { error }), if it made one.
export function VocalSettings({ first }) {
  const [st, setSt] = useState(first ? first.data || null : null);
  const [error, setError] = useState(first ? first.error || null : null);
  const [form, setForm] = useState(null); // threads and thresholds being edited
  // A read begun before a write is not shown, nor one begun before a read shown already: a read
  // answered late does not take back what was saved since (review #296). Reads wait for writes.
  // Writes answered out of turn (the server may take them in another order) are read again once
  // all of them are. Reads answered in turn are shown, however slow (review #309).
  const seq = useRef(0), writes = useRef(0), shown = useRef(0), writing = useRef(0);
  const load = () => {
    const n = ++seq.current, w = writes.current;
    const mine = () => w === writes.current && !writing.current && n > shown.current && (shown.current = n);
    return get('/vocals').then((v) => { if (mine()) { setSt(v); setError(null); } }, (err) => { if (mine()) setError(err); });
  };
  const busy = !!st && !!((st.download && st.download.running) || (st.scan && st.scan.running));
  useEffect(() => { if (!first) load(); }, []);
  // One read at a time: the next is asked for a while after the last is answered (review #309).
  useEffect(() => {
    let timer, over = false;
    const next = () => {
      timer = setTimeout(async () => {
        if (document.visibilityState === 'visible') await load();
        if (!over) next();
      }, busy ? 3000 : 30000);
    };
    next();
    return () => { over = true; clearTimeout(timer); };
  }, [busy]);
  // act writes what changed only, and shows the state the server answers with.
  const act = (p) => {
    const n = ++writes.current;
    writing.current++;
    const done = (latest) => {
      writing.current--;
      if (!latest && !writing.current) load();
    };
    return p.then((v) => {
      if (n === writes.current) setSt(v);
      done(n === writes.current);
      return v;
    }, (err) => {
      done(false);
      toast(err.message, 'error');
    });
  };
  if (error && !st) return html`<h2 class="section-title">${tr('人聲偵測')}</h2><${ErrorBox} error=${error} onRetry=${load} />`;
  if (!st) return html`<h2 class="section-title">${tr('人聲偵測')}</h2><div class="card pad"><${Spinner} /></div>`;
  const c = st.config || { on: false, threads: 2, lo: 0.92, hi: 0.92, talk: 0.1 };
  const n = st.counts, scan = st.scan || {}, dl = st.download;
  const songs = n.yes + n.no + n.maybe + n.talk + n.acappella + n.unknown;
  const f = form || { threads: String(c.threads), lo: String(pct(c.lo)), hi: String(pct(c.hi)), talk: String(pct(c.talk)) };
  const num = (k) => (String(f[k]).trim() === '' ? NaN : Number(f[k])); // emptied is not 0
  const ok = num('threads') >= 1 && num('threads') <= st.max_threads && num('lo') >= 0 && num('hi') <= 100 && num('lo') <= num('hi')
    && num('talk') > 0 && num('talk') <= 100;
  const changed = form && (num('threads') !== c.threads || num('lo') !== pct(c.lo) || num('hi') !== pct(c.hi) || num('talk') !== pct(c.talk));
  const save = () => act(api('PUT', '/vocals', { threads: num('threads'), lo: num('lo') / 100, hi: num('hi') / 100, talk: num('talk') / 100 }))
    .then((v) => { if (v) { setForm(null); toast(tr('已儲存人聲偵測設定')); } });
  const turn = (on) => act(api('PUT', '/vocals', { on }));
  const left = n.pending ?? n.unknown; // files, those the model before analyzed too (review #310)
  const why = {
    not_connected: tr('沒有連線 Google Drive，這次略過了 Drive 上的歌；連線後按「繼續分析」。'),
    auth_expired: tr('Google Drive 的授權已過期，這次略過了 Drive 上的歌；重新連線後按「繼續分析」。'),
    drive: tr('有些檔案這次沒能從 Google Drive 讀完，下次分析時會再試。'),
    offline: tr('有個儲存位置目前無法使用（未掛載或連不上），這次略過了那裡的歌；恢復後按「繼續分析」。'),
    gone: tr('有些歌曲的檔案在原來的位置找不到，這次跳過了；檔案找回來後，下次分析時會再試。'),
    store_auth: tr('有個儲存位置的授權失效，這次略過了那裡的歌；到「儲存位置」更新後按「繼續分析」。'),
    store: tr('有些檔案這次沒能從儲存位置讀完，下次分析時會再試。'),
    room: tr('暫存空間不夠複製某些檔案，下次分析時會再試。'),
    ffmpeg: tr('FFmpeg 沒能執行（正在更新，或記憶體不足），還沒分析的檔案下次再處理。'),
    changed: tr('有些檔案和匯入時的內容不同（在原來的位置被換掉了），這次沒有分析；換回原檔，或重新檢查那個儲存位置後再分析。'),
    model: tr('模型檔不見了或不完整；關閉再開啟會重新下載。'),
  }[scan.reason] || errorSaid(scan);
  const field = (k, label, unit, min, max, hint) => html`<${NumberField} label=${label} unit=${unit} min=${min} max=${max} value=${f[k]}
    onInput=${(x) => setForm({ ...f, [k]: x })} hint=${hint} />`;
  const heading = tr('門檻改了立即套用，不必重新分析。標題寫著 Instrumental、Off Vocal、カラオケ 等的歌一律算純伴奏，寫著 A Cappella 的算清唱。在歌曲或專輯的「⋯」選單可以手動標記，手動標記優先於模型。');
  return html`<${Tip} as="h2" className="section-title" tip=${heading}>${tr('人聲偵測')}<//>
    ${error && html`<${ErrorBox} error=${error} onRetry=${load} />`}
    <div class="card pad settings-form">
      <${Toggle} label=${tr('辨識歌曲有沒有人聲')} sub=${tr('在伺服器上逐首分析，用在「只放有人聲的歌」和智慧歌單的「人聲」條件。第一次開啟會下載模型檔（{model_bytes}），不必安裝其他程式。標成廣播劇或談話的不分析，沒標到的依說話聲認出來。', { model_bytes: fmtBytes(st.model_bytes || 0) })}
        checked=${c.on} disabled=${!st.available && !c.on} onChange=${turn} />
      ${!st.available && html`<p class="hint">${tr('伺服器沒有安裝 FFmpeg，無法分析歌曲；裝好之後就能開啟。')}</p>`}
      ${dl && dl.running && html`<p class="sub">${tr('正在下載模型…{percent}', { percent: dl.size ? ` ${Math.floor((dl.got / dl.size) * 100)}%` : '' })}</p>`}
      ${dl && !dl.running && dl.error && html`<p class="hint state-failed">${tr('模型下載失敗：{error}。關閉再開啟可以重試。', { error: errorSaid(dl) })}</p>`}
      <div class="measured">
        <${Tip} as="span" className="sub tip-line" tip=${tr('還沒分析的歌從{x}逐首讀取，只讀不存；伺服器啟動一分鐘後與每六小時自動繼續。「說話」是聽起來像廣播劇或談話的音檔，「清唱」是標題寫著 A Cappella 的版本，兩者都不放進「只放有人聲的歌」，可以用智慧歌單的「人聲」條件找出來。', { x: driveOnly() ? ' Google Drive ' : tr('歌曲所在的位置') })}>${tr('{songs} 首歌：有人聲 {yes}、純伴奏 {no}、不確定 {maybe}、說話 {talk}、清唱 {acappella}、還沒分析 {unknown}{set}{left}{failed}', { songs, yes: n.yes, no: n.no, maybe: n.maybe, talk: n.talk, acappella: n.acappella, unknown: n.unknown, set: n.set ? tr('（其中 {set} 首是手動標記）', { set: n.set }) : '', left: left !== n.unknown ? tr('；待分析 {left} 個檔案', { left }) : '', failed: n.failed ? tr('；{failed} 個檔案無法分析', { failed: n.failed }) : '' })}<//>
        ${c.on && st.model && (scan.running
          ? html`<button class="btn text" onClick=${() => act(post('/vocals/scan', { run: false }))}>${tr('停止')}</button>`
          : html`${left > 0 && html`<button class="btn text" onClick=${() => act(post('/vocals/scan', { run: true }))}>${tr('繼續分析')}</button>`}
              ${n.failed > 0 && html`<button class="btn text" onClick=${() => act(post('/vocals/scan', { run: true, failed: true }))}>${tr('重試無法分析的')}</button>`}`)}
      </div>
      ${scan.running && html`<p class="hint tight">${tr('正在分析（這次 {done} 首{failed}）。剩下的約需 {hours}。', { done: scan.done, failed: scan.failed ? tr('，{failed} 首失敗', { failed: scan.failed }) : '', hours: hours((left * SECONDS_A_SONG) / c.threads) })}</p>`}
      ${why && html`<p class="hint tight">${why}</p>`}
      <${Toggle} label=${tr('不確定的歌跟著同一張專輯判定')} sub=${tr('同一張專輯至少 4 首已判定、八成以上是同一類時，不確定的歌也算成那一類。原聲帶裡的主題曲可能因此被當成純伴奏。')}
        checked=${!!c.album} onChange=${(on) => act(api('PUT', '/vocals', { album: on }))} />
      <div class="form-grid">
        ${field('threads', tr('同時使用的 CPU 核心'), tr('個##cores'), 1, st.max_threads, tr('1 到 {max_threads}；越多越快，但會佔用伺服器。', { max_threads: st.max_threads }))}
        ${field('hi', tr('判定為有人聲'), tr('% 以上'), 0, 100, tr('歌裡最像有人聲的一成片段，模型認為有人聲的機率。饒舌與很小聲的和聲容易被當成純伴奏。'))}
        ${field('lo', tr('判定為純伴奏'), tr('% 以下'), 0, 100, tr('介於兩者之間的算「不確定」；預設兩者相同，不留不確定的歌。不確定的歌如果同專輯有它的伴奏版或已有歌詞，算有人聲。'))}
        ${field('talk', tr('判定為說話'), tr('% 以上'), 1, 100, tr('聽起來像說話的片段比例，歌曲很少超過 3%。說話的判定先於人聲；背景音樂很大的廣播劇認不出來時可以調低。'))}
      </div>
      <div class="actions">
        <button class="btn filled" disabled=${!changed || !ok} onClick=${save}>${tr('儲存')}</button>
        ${st.model && !c.on && html`<button class="btn text" onClick=${() => act(api('DELETE', '/vocals/model'))}>${tr('刪除模型檔')}</button>`}
      </div>
      <${Tip} as="p" className="hint tight tip-line" tip=${tr('Essentia 的 YAMNet 與 voice/instrumental 分類器判斷人聲，YAMNet 的 Speech 類別判斷說話。模型不隨 Kanade 發佈，開啟時從 essentia.upf.edu 下載並檢查 SHA-256。')}>${tr('模型 © Music Technology Group, Universitat Pompeu Fabra，創用 CC 姓名標示-非商業性授權，限非商業用途。')}<//>
    </div>`;
}

const CLASSES = words({ yes: '有人聲', no: '純伴奏', maybe: '不確定', talk: '說話（廣播劇、談話）', acappella: '清唱', '': '還沒分析' });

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
    toast(pick ? tr('已把「{title}」標記為{CLASSES}', { title: item.title, CLASSES: CLASSES[pick] }) : tr('「{title}」已改回自動判斷', { title: item.title }));
    close();
    if (onDone) onDone();
  }, (err) => toast(err.message, 'error'));
  let why = '';
  if (v) {
    if (v.kind === 'spoken') why = tr('廣播劇與談話不分析。');
    else if (v.variant === 'instrumental') why = tr('標題或版本說明表示這是伴奏版。');
    else if (v.variant === 'acappella' && v.by === 'title') why = tr('標題或版本說明表示這是清唱版（A Cappella）：照常隨機播放，但不算有人聲。');
    else if (v.voice != null) {
      why = (v.earlier ? tr('舊模型判斷有人聲的平均機率 {pct}%，還沒用新模型重新分析（{pct2}% 的片段聽得到人聲）', { pct: pct(v.voice), pct2: pct(v.share) })
        : tr('歌裡最像有人聲的一成片段，模型判斷有人聲的機率 {pct}%（{pct2}% 的片段聽得到人聲）', { pct: pct(v.voice), pct2: pct(v.share) }))
        + (v.talk != null ? tr('，{pct}% 的片段聽起來像說話。', { pct: pct(v.talk) }) : tr('。'))
        + ({
          twin: tr('模型不確定；同一張專輯有這首歌的伴奏版，所以算有人聲。'),
          lyrics: tr('模型不確定；這首歌有歌詞，所以算有人聲。'),
          album: v.class === 'yes' ? tr('模型不確定；同一張專輯已判定的歌大多有人聲，所以跟著算。') : tr('模型不確定；同一張專輯已判定的歌大多是純伴奏，所以跟著算。'),
        }[v.by] || '');
    }
    else if (v.error) why = tr('模型無法分析：{error}', { error: errorSaid(v) });
    else why = tr('還沒分析。');
  }
  const options = [['', tr('自動判斷')], ['yes', tr('有人聲')], ['no', tr('純伴奏')], ['talk', tr('說話')], ['acappella', tr('清唱')]];
  const tab = rove(options.map(([k]) => k), pick);
  return html`<${Dialog} title=${tr('人聲判定：{title}', { title: item.title })} onClose=${close} dirty=${v && pick !== v.set}
    actions=${html`<button class="btn text" onClick=${close}>${tr('取消')}</button>
      <button class="btn filled" disabled=${!v || pick === v.set} onClick=${save}>${tr('儲存')}</button>`}>
    ${error ? html`<${ErrorBox} error=${error} />` : !v ? html`<${Spinner} />` : html`
      <p>${tr('目前算作{class}{set}。', { class: html`<b>${CLASSES[v.class]}</b>`, set: v.set ? tr('（手動標記）') : '' })} ${why}</p>
      <div class="choices" role="radiogroup" aria-label=${tr('這首歌')} onKeyDown=${radioKeys}>
        ${options.map(([k, text]) => html`<button key=${k} type="button" class="choice" role="radio" aria-checked=${pick === k} tabindex=${tab(k)}
          onClick=${() => setPick(k)}>${text}</button>`)}
      </div>
      <p class="hint tight">${tr('手動標記優先於標題與模型；隨機播放只放有人聲的歌和智慧歌單都照這裡。')}</p>`}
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
  const songs = n ? n.yes + n.no + n.maybe + n.talk + n.acappella + n.unknown : 0;
  const only = onlyNotSure && pick !== '' && n && n.maybe > 0;
  const save = () => {
    setBusy(true);
    post('/tracks/vocals', { tracks: ids, vocals: pick, only_not_sure: only }).then((r) => {
      toast(!r.changed ? tr('沒有需要改的歌') : pick ? tr('已把 {changed} 首標記為{CLASSES}', { changed: r.changed, CLASSES: CLASSES[pick] }) : tr('已把 {changed} 首改回自動判斷', { changed: r.changed }));
      close();
    }, (err) => { setBusy(false); toast(err.message, 'error'); });
  };
  const options = [['yes', tr('有人聲')], ['no', tr('純伴奏')], ['talk', tr('說話')], ['acappella', tr('清唱')], ['', tr('改回自動判斷')]];
  const tab = rove(options.map(([k]) => k), pick);
  return html`<${Dialog} title=${tr('人聲判定：{title}', { title })} onClose=${close} dirty=${dirty}
    actions=${html`<button class="btn text" onClick=${close}>${tr('取消')}</button>
      <button class="btn filled" disabled=${!n || !songs || busy} onClick=${save}>${tr('儲存')}</button>`}>
    ${error ? html`<${ErrorBox} error=${error} />` : !n ? html`<${Spinner} />` : !songs ? html`<p>${tr('這些都不是音樂類的歌，不做人聲判定。')}</p>` : html`
      <p>${tr('{songs} 首歌：有人聲 {yes}、純伴奏 {no}、不確定 {maybe}、說話 {talk}、清唱 {acappella}、還沒分析 {unknown}{set}。', { songs, yes: n.yes, no: n.no, maybe: n.maybe, talk: n.talk, acappella: n.acappella, unknown: n.unknown, set: n.set ? tr('（其中 {set} 首是手動標記）', { set: n.set }) : '' })}</p>
      <div class="choices" role="radiogroup" aria-label=${tr('標記為')} onKeyDown=${radioKeys}>
        ${options.map(([k, text]) => html`<button key=${k} type="button" class="choice" role="radio" aria-checked=${pick === k} tabindex=${tab(k)}
          onClick=${() => setPick(k)}>${text}</button>`)}
      </div>
      ${pick !== '' && n.maybe > 0 && html`<label class="toggle-row">
        <span class="grow"><span class="title">${tr('只改目前不確定的 {maybe} 首', { maybe: n.maybe })}</span>
          <span class="sub">${tr('關閉時 {songs} 首都會標記為{CLASSES}，包括模型已經判定的歌。', { songs, CLASSES: CLASSES[pick] })}</span></span>
        <input type="checkbox" role="switch" checked=${onlyNotSure} onChange=${(e) => setOnlyNotSure(e.target.checked)} />
      </label>`}
      <p class="hint tight">${pick === '' ? tr('清掉這 {songs} 首的手動標記，改回依標題與模型判斷。', { songs }) : tr('手動標記優先於標題與模型；之後可以在這裡或逐首改回自動判斷。')}</p>`}
  <//>`;
}
