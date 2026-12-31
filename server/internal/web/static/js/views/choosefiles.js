import { useEffect, useRef, useState } from '../../vendor/hooks.module.js';
import { get, post } from '../api.js';
import { tr } from '../i18n.js';
import { useStore } from '../store.js';
import { Dialog, ErrorBox, Icon, Spinner, Tip, fmtBytes, html, toast } from '../ui.js';
import { Field } from './organize.js';

// What of a download is fetched, and how its songs go into albums (review #82): of one (SelectFiles),
// or of all that wait for it at once (ChooseMany).

// audio is what the importer takes as songs (importer.audioExt); a disc's folder belongs to the album
// folder above it (discDir).
const audioExt = /\.(flac|mp3|m4a|mp4|aac|ogg|oga|opus|wav|aif|aiff|ape|tak|wv|tta|dsf|dff|wma)$/i;
const discDir = /^(?:disc|disk|cd)\s*\d{1,2}$/i;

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

// foldersOf counts the folders that would each be an album.
function foldersOf(paths) {
  const folders = new Set();
  for (const p of paths) {
    if (!audioExt.test(p)) continue;
    const at = p.split('/').slice(0, -1);
    if (at.length > 1 && discDir.test(at[at.length - 1])) at.pop();
    folders.add(at.join('/'));
  }
  return folders.size;
}

const groupings = () => [
  ['tags', tr('依標籤（預設）'), tr('照每首歌的專輯標籤分。')],
  ['folders', tr('每個資料夾一張專輯'), tr('一個資料夾一張專輯，不看標籤。')],
  ['collection', tr('整份合集一張專輯'), tr('全部成為一張專輯，資料夾是分區。')],
];

// Modes are the ways to group; mode is the one chosen ('' when several downloads differ).
const Modes = ({ mode, onPick, disabled, label = tr('專輯分組') }) => html`<div class="grouping">
  <${Tip} className="sub tip-line" tip=${groupings().map(([k, name, about]) => html`<span key=${k} class="tip-item"><b>${name}</b> ${about}</span>`)}>${label}<//>
  <div class="choice-list" role="radiogroup" aria-label=${label}>${groupings().map(([k, name]) => html`<label key=${k} class=${mode === k ? 'on' : ''}>
    <input type="radio" checked=${mode === k} disabled=${disabled} onChange=${() => onPick(k)} />
    <b>${name}</b></label>`)}</div>
</div>`;

// Collection names a collection, and says its sections.
function Collection({ value, onChange, paths }) {
  const sections = sectionsOf(paths);
  return html`<div class="form-grid">
      <${Field} label=${tr('合集名稱')} value=${value.title} onInput=${(v) => onChange({ ...value, title: v })} />
      <${Field} label=${tr('專輯歌手')} value=${value.artist} onInput=${(v) => onChange({ ...value, artist: v })} placeholder="Various Artists" />
    </div>
    <p class="hint">${sections.length ? tr('分區：{sections}', { sections: sections.map(([n, c]) => tr('{name}（{n} 首）', { name: n || tr('（最上層）'), n: c })).join(tr('、')) }) : tr('選取的檔案中沒有音檔。')}</p>`;
}

function Files({ d, chosen, onChange }) {
  const toggle = (i) => {
    const n = new Set(chosen);
    n.has(i) ? n.delete(i) : n.add(i);
    onChange(n);
  };
  return html`<div class="file-tools">
      <button class="btn text" onClick=${() => onChange(suggested(d))}>${tr('建議項目')}</button>
      <button class="btn text" onClick=${() => onChange(new Set(d.files.map((f) => f.index)))}>${tr('全選')}</button>
      <button class="btn text" onClick=${() => onChange(new Set())}>${tr('全不選')}</button>
    </div>
    <ul class="files">
      ${d.files.map((f) => html`<li key=${f.index}><label>
        <input type="checkbox" checked=${chosen.has(f.index)} onChange=${() => toggle(f.index)} />
        <span class="grow path">${f.name || f.path}</span><span class="sub">${fmtBytes(f.length)}</span>
      </label></li>`)}
    </ul>`;
}

const suggested = (d) => new Set(d.files.filter((f) => f.suggested).map((f) => f.index));
const pathsOf = (d, chosen) => d.files.filter((f) => chosen.has(f.index)).map((f) => f.path);
const sizeOf = (d, chosen) => d.files.reduce((n, f) => (chosen.has(f.index) ? n + f.length : n), 0);
const groupingOf = (d) => ({ mode: 'tags', artist: '', ...d.grouping, title: (d.grouping && d.grouping.title) || d.name });
const nameless = (g) => g.mode === 'collection' && !g.title.trim();
const select = (id, chosen, g) => post(`/downloads/${id}/select`, { files: [...chosen], grouping: { mode: g.mode, title: g.title, artist: g.artist } });

export function SelectFiles({ id, onClose, onDone }) {
  const [d, setD] = useState(null);
  const [chosen, setChosen] = useState(new Set());
  const [error, setError] = useState(null);
  const [busy, setBusy] = useState(false);
  const [grouping, setGrouping] = useState({ mode: 'tags', title: '', artist: '' });
  useEffect(() => {
    get('/downloads/' + id).then((v) => {
      setD(v);
      setChosen(suggested(v));
      setGrouping(groupingOf(v));
    }, setError);
  }, [id]);
  const total = d ? sizeOf(d, chosen) : 0;
  const submit = async () => {
    setBusy(true);
    setError(null);
    try {
      await select(id, chosen, grouping);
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
    <button class="btn filled" disabled=${busy || !chosen.size || nameless(grouping)} onClick=${submit}>${busy ? tr('處理中…') : tr('下載')}</button>`}>
    ${!d && !error && html`<${Spinner} />`}
    ${d && html`<div class="sub">${d.name}</div>
      ${rounds && html`<${Tip} className="hint tip-line" tip=${tr('超過伺服器的暫存空間：每批匯入後再下載下一批，不用減少選取。')}>${tr('會自動分批下載')}<//>`}
      <${Modes} mode=${grouping.mode} onPick=${(mode) => setGrouping({ ...grouping, mode })} />
      ${grouping.mode === 'collection' && html`<${Collection} value=${grouping} onChange=${setGrouping} paths=${pathsOf(d, chosen)} />`}
      <${Files} d=${d} chosen=${chosen} onChange=${setChosen} />`}
    <${ErrorBox} error=${error} />
  <//>`;
}

// ChooseMany chooses for every download that waits for it at once (choices: a store of them, which the
// task page keeps up to date): one way to group for all, another for one of them where it needs it, the suggested
// files unless a row is opened to choose others. One whose file list comes while this is open joins
// (fetching: how many still read theirs), chosen too as long as all the others are; one that was chosen
// for elsewhere leaves. What the server refuses stays, with why.
export function ChooseMany({ choices, onClose, onChange }) {
  const { waiting, fetching } = useStore(choices);
  const [rows, setRows] = useState({}); // by download: { d, files, grouping, on, open, error }, or { failed }
  const [sent, setSent] = useState(new Set());
  const [busy, setBusy] = useState(false);
  const asked = useRef(new Set()), all = useRef(''), gone = useRef(false);
  useEffect(() => () => { gone.current = true; }, []);
  const put = (id, change) => setRows((v) => ({ ...v, [id]: { ...v[id], ...change } }));
  const read = (id) => get('/downloads/' + id).then((d) => setRows((v) => {
    const files = suggested(d), g = groupingOf(d);
    return { ...v, [id]: { d, files, grouping: { ...g, mode: all.current || g.mode }, on: files.size > 0 && Object.values(v).every((r) => !r.d || r.on || !r.files.size) } };
  }), (failed) => put(id, { failed }));
  const list = waiting.filter((d) => !sent.has(d.id));
  useEffect(() => {
    for (const { id } of list) if (!asked.current.has(id)) { asked.current.add(id); read(id); }
    if (!list.length && !fetching && !busy) onClose();
  }, [list.map((d) => d.id).join(), fetching, busy]);

  const ready = list.filter((d) => rows[d.id] && rows[d.id].d);
  const modes = new Set(ready.map((d) => rows[d.id].grouping.mode));
  const pickAll = (mode) => {
    all.current = mode;
    setRows((v) => Object.fromEntries(Object.entries(v).map(([id, r]) => [id, r.d ? { ...r, grouping: { ...r.grouping, mode } } : r])));
  };
  const tick = (on) => setRows((v) => Object.fromEntries(Object.entries(v).map(([id, r]) => [id, r.d ? { ...r, on: on && r.files.size > 0 } : r])));
  const picked = ready.filter((d) => rows[d.id].on);
  const wrong = (r) => (r.on && !r.files.size ? tr('還沒選要下載的檔案') : r.on && nameless(r.grouping) ? tr('要有合集名稱') : '');
  const total = picked.reduce((n, d) => n + sizeOf(rows[d.id].d, rows[d.id].files), 0);
  const submit = async () => {
    setBusy(true);
    let started = 0, refused = 0;
    for (const { id } of picked) {
      if (gone.current) break; // canceled: the others wait as they did
      const r = rows[id];
      put(id, { error: null });
      try {
        await select(id, r.files, r.grouping);
        started++;
        setSent((s) => new Set(s).add(id));
      } catch (error) {
        refused++;
        put(id, { error });
      }
    }
    onChange();
    if (started) toast(started > 1 ? tr('已開始 {n} 個下載，會依序進行', { n: started }) : tr('開始下載'));
    if (gone.current) return;
    if (!refused) return onClose();
    setBusy(false);
  };

  return html`<${Dialog} title=${tr('一起確認下載')} wide onClose=${onClose} actions=${html`
    <span class="grow sub">${tr('已選 {n} 個下載，{total}', { n: picked.length, total: fmtBytes(total) })}</span>
    <button class="btn text" onClick=${onClose}>${tr('取消')}</button>
    <button class="btn filled" disabled=${busy || !picked.length || picked.some((d) => wrong(rows[d.id]))} onClick=${submit}>${busy ? tr('處理中…') : tr('下載 {n} 個', { n: picked.length })}</button>`}>
    <${Modes} label=${tr('專輯分組（全部套用）')} mode=${modes.size === 1 ? [...modes][0] : ''} onPick=${pickAll} disabled=${busy} />
    <div class="file-tools">
      <button class="btn text" disabled=${busy} onClick=${() => tick(true)}>${tr('全選')}</button>
      <button class="btn text" disabled=${busy} onClick=${() => tick(false)}>${tr('全不選')}</button>
    </div>
    <ul class="choose-list">${list.map((d) => html`<li key=${d.id}>${rows[d.id] && rows[d.id].d
      ? html`<${ChooseRow} r=${rows[d.id]} busy=${busy} wrong=${wrong(rows[d.id])} put=${(change) => put(d.id, change)} />`
      : html`<div class="title">${d.name || d.source}</div>${rows[d.id] && rows[d.id].failed
        ? html`<${ErrorBox} error=${rows[d.id].failed} onRetry=${() => { put(d.id, { failed: null }); read(d.id); }} />` : html`<div class="sub">${tr('載入中…')}</div>`}`}</li>`)}</ul>
    ${fetching > 0 && html`<p class="hint">${tr('還有 {n} 個正在取得檔案清單', { n: fetching })}</p>`}
  <//>`;
}

function ChooseRow({ r, busy, wrong, put }) {
  const { d, files, grouping: g } = r;
  const paths = pathsOf(d, files), size = sizeOf(d, files);
  const into = !files.size ? '' : g.mode === 'folders' ? tr('{n} 張專輯', { n: foldersOf(paths) })
    : g.mode === 'collection' ? tr('合集「{title}」，{n} 個分區', { title: g.title.trim(), n: sectionsOf(paths).length }) : '';
  return html`<div class="choose-row">
      <label class="choose-name">
        <input type="checkbox" class="row-check" checked=${r.on} disabled=${busy} onChange=${(e) => put({ on: e.target.checked, open: r.open || (e.target.checked && !files.size) })} />
        <span class="grow"><span class="title">${d.name}</span>
          <span class="sub">${[tr('{n} 個檔案', { n: files.size }), fmtBytes(size), into, d.budget && size > d.budget && tr('會分批下載')].filter(Boolean).join(' · ')}</span></span>
      </label>
      <span class="choose-how">
        <span class="select-field"><select aria-label=${tr('「{name}」的專輯分組', { name: d.name })} value=${g.mode} disabled=${busy} onChange=${(e) => put({ grouping: { ...g, mode: e.target.value } })}>
          ${groupings().map(([k, name]) => html`<option key=${k} value=${k}>${name}</option>`)}</select></span>
        <button class="icon-btn" aria-expanded=${!!r.open} aria-label=${tr('「{name}」的檔案', { name: d.name })} title=${tr('選擇檔案')} onClick=${() => put({ open: !r.open })}>
          <span class=${'chev' + (r.open ? ' open' : '')}><${Icon} name="expand" /></span></button>
      </span>
    </div>
    ${(wrong || r.error) && html`<div class="task-error" role="alert">${wrong || r.error.message}</div>`}
    ${r.open && html`<fieldset class="choose-more" disabled=${busy}>
      ${g.mode === 'collection' && html`<${Collection} value=${g} onChange=${(v) => put({ grouping: v })} paths=${paths} />`}
      <${Files} d=${d} chosen=${files} onChange=${(v) => put({ files: v, on: v.size > 0 && (r.on || !files.size) })} />
    </fieldset>`}`;
}
