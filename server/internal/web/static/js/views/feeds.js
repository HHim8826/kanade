import { useEffect, useRef, useState } from '../../vendor/hooks.module.js';
import { api, get, post } from '../api.js';
import { fmtMoment, tr, words } from '../i18n.js';
import { errorSaid } from '../reasons.js';
import { go, href } from '../router.js';
import { SelectBar, SelectToggle, useSelection } from '../selection.js';
import { Dialog, Empty, ErrorBox, FormField, Icon, IconButton, PageTitle, Spinner, Tabs, Tip, fmtBytes, html, openMenu, showDialog, toast, useLoad } from '../ui.js';
import { GONE, gone } from './organize.js';

// RSS sources of torrents (P2-5): items from the feeds, rules, automatic download.

const ago = (ms) => {
  if (!ms) return tr('從未');
  const s = Math.round((Date.now() - ms) / 1000);
  if (s < 60) return tr('剛剛');
  if (s < 3600) return tr('{n} 分鐘前', { n: Math.round(s / 60) });
  if (s < 86400) return tr('{n} 小時前', { n: Math.round(s / 3600) });
  return tr('{n} 天前', { n: Math.round(s / 86400) });
};
const clock = (ms) => fmtMoment(ms, { ...(new Date(ms).getFullYear() !== new Date().getFullYear() && { year: 'numeric' }), month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' });

export function Feeds({ tab = 'items', q = '' }) {
  const [rev, setRev] = useState(0);
  const sources = useLoad(() => get('/rss/sources'), [], rev, 'rss/sources');
  const reload = () => setRev((n) => n + 1);
  return html`<section>
    <div class="page-head">
      <${PageTitle} up=${['tasks', tr('任務')]}>${tr('RSS 訂閱')}<//>
      <div class="actions tight">
        <button class="btn tonal" onClick=${() => editSource(null, reload)}><${Icon} name="add" />${tr('新增來源')}</button>
      </div>
    </div>
    <${Tabs} label="RSS">
      ${[['items', tr('條目')], ['sources', tr('來源##many')]].map(([k, label]) => html`<a key=${k} aria-current=${k === tab ? 'page' : undefined} class=${k === tab ? 'active' : ''}
        href=${href('feeds?tab=' + k)}>${label}</a>`)}
    <//>
    ${sources.loading && !sources.data ? html`<${Spinner} />` : html`<${ErrorBox} error=${sources.error} onRetry=${sources.reload} />`}
    ${sources.data && !sources.data.length && html`<${Empty} icon="download">${tr('還沒有 RSS 來源。按「新增來源」，可以用 Nyaa 範本。')}<//>`}
    ${sources.data && sources.data.length > 0 && (tab === 'sources'
      ? html`<${SourceList} sources=${sources.data} reload=${reload} />`
      : html`<${ItemList} sources=${sources.data} initialQ=${q} rev=${rev} />`)}
  </section>`;
}

// ---- items ----

function ItemList({ sources, initialQ, rev }) {
  const [q, setQ] = useState(initialQ);
  const [term, setTerm] = useState(initialQ);
  const [source, setSource] = useState(0);
  const [only, setOnly] = useState(false);
  const [more, setMore] = useState({ key: '', pages: [], done: false });
  const [live, setLive] = useState(null); // { source, q, items } from a search on the site
  const [liveBusy, setLiveBusy] = useState(false);
  useEffect(() => {
    const t = setTimeout(() => setTerm(q), 300);
    return () => clearTimeout(t);
  }, [q]);
  const params = (extra = '') => `/rss/items?limit=50&q=${encodeURIComponent(term)}&source=${source}${only ? '&only=included' : ''}${extra}`;
  const key = [term, source, only, rev].join('|');
  const first = useLoad(() => get(params()), [term, source, only], rev, params());
  const pages = more.key === key ? more.pages : [];
  const list = [...(first.data || []), ...pages.flat()];
  const loadMore = async () => {
    const last = list[list.length - 1];
    try {
      const next = await get(params(`&before=${last.id}&before_at=${last.at}`));
      setMore({ key, pages: [...pages, next], done: next.length < 50 });
    } catch (e) {
      toast(e.message, 'error');
    }
  };
  // Several items can be selected and downloaded together: of the list, or of a live search. started
  // holds what was downloaded here, by the row's key, and failed why some were not.
  const [started, setStarted] = useState({});
  const [failed, setFailed] = useState({});
  const [adding, setAdding] = useState(false);
  const picks = useSelection([term, source, only].join('|'));
  const livePicks = useSelection(live ? live.source.id + '|' + live.q : '');
  const rows = list.map((it) => ({ key: 'i' + it.id, it, url: `/rss/items/${it.id}/download` }));
  const liveRows = live ? live.items.map((it, i) => ({ key: liveKey(live, it, i), it, url: `/rss/sources/${live.source.id}/download`, body: { link: it.download } })) : [];
  const stateOf = (row) => (started[row.key] ? 'queued' : row.it.download_state);
  const canPick = (row) => row.it.download && !busyNow(stateOf(row));
  const begin = async (row) => {
    setFailed((f) => ({ ...f, [row.key]: null }));
    const { id } = await post(row.url, row.body);
    setStarted((v) => ({ ...v, [row.key]: id }));
  };
  // One after another: they are the same few sites'. What could not be added stays selected, and so does
  // what was selected meanwhile.
  const beginAll = async (sel) => {
    const chosen = sel.chosen();
    setAdding(true);
    let n = 0;
    for (const row of chosen) {
      try {
        await begin(row);
        n++;
        sel.setMany([row.key], false);
      } catch (e) {
        setFailed((f) => ({ ...f, [row.key]: e }));
      }
    }
    setAdding(false);
    sel.done();
    if (n) toast(tr('已加入 {n} 個下載，取得檔案清單後可以一起確認', { n }), 'info', { label: tr('前往任務'), onClick: () => go('tasks') });
    if (n < chosen.length) toast(tr('{n} 個沒有加入，原因在各條目下方', { n: chosen.length - n }), 'error');
  };
  const bar = (sel, of, more) => {
    const open = of.filter(canPick);
    return html`<${SelectBar} sel=${sel} kind="items" loaded=${open.map((x) => x.key)} items=${open} more=${more}>
      <button class="btn filled" disabled=${adding} onClick=${() => beginAll(sel)}><${Icon} name="download" />${adding ? tr('加入中…') : tr('下載 {n} 個', { n: sel.count })}</button><//>`;
  };
  const showRows = (sel, of) => {
    const open = of.filter(canPick).map((x) => x.key);
    return html`<ul class="feed-items">${of.map((row) => html`<${ItemRow} key=${row.key} it=${row.it} state=${stateOf(row)} failed=${failed[row.key]} onDownload=${() => begin(row)}
      selecting=${sel.on} selected=${sel.has(row.key)} onSelect=${canPick(row) ? (e) => sel.click(e, open, open.indexOf(row.key)) : null} />`)}</ul>`;
  };
  // Selecting in one list ends it in the other: one bar at the bottom.
  const toggle = (sel, other, of) => html`<${SelectToggle} sel=${{ ...sel, start: () => { other.stop(); sel.start(); } }} disabled=${!of.some(canPick)} />`;
  const searchable = sources.filter((s) => s.searchable && (!source || s.id === source));
  const liveSeq = useRef(0);
  const searchSite = async (s) => {
    const seq = ++liveSeq.current; // a slower earlier search never replaces a later one
    setLiveBusy(true);
    try {
      const items = await get(`/rss/sources/${s.id}/search?q=${encodeURIComponent(term)}`);
      if (seq === liveSeq.current) setLive({ source: s, q: term, items });
    } catch (e) {
      if (seq === liveSeq.current) toast(e.message, 'error');
    }
    if (seq === liveSeq.current) setLiveBusy(false);
  };
  return html`
    <div class="toolbar">
      <label class="search-field small grow"><${Icon} name="search" />
        <input type="search" placeholder=${tr('篩選標題（同一格的詞都要出現）')} value=${q} onInput=${(e) => setQ(e.target.value)} aria-label=${tr('篩選標題')} /></label>
      <label class="select-field">${tr('來源')}<select value=${source} onChange=${(e) => setSource(Number(e.target.value))}>
        <option value="0">${tr('全部')}</option>${sources.map((s) => html`<option value=${s.id}>${s.name}</option>`)}</select></label>
      <label class="check-field"><input type="checkbox" checked=${only} onChange=${(e) => setOnly(e.target.checked)} />${tr('只看符合規則')}</label>
      ${toggle(picks, livePicks, rows)}
    </div>
    ${term.trim() && searchable.length > 0 && html`<div class="actions">
      ${searchable.map((s) => html`<button class="btn tonal" disabled=${liveBusy} onClick=${() => searchSite(s)}><${Icon} name="search" />${tr('在「{name}」站內搜尋「{term}」', { name: s.name, term })}</button>`)}
    </div>`}
    ${liveBusy && html`<${Spinner} />`}
    ${live && html`<div class="card pad live-results">
      <div class="section-head"><${Tip} as="h2" className="section-title" tip=${tr('結果不會存起來；網站的 RSS 不一定有完整的歷史。')}>${tr('「{name}」站內搜尋「{q}」', { name: live.source.name, q: live.q })}<//>
        <span class="actions tight">${toggle(livePicks, picks, liveRows)}
          <${IconButton} icon="close" label=${tr('關閉搜尋結果')} onClick=${() => setLive(null)} /></span></div>
      ${live.items.length ? showRows(livePicks, liveRows)
        : html`<${Empty} icon="search">${tr('沒有結果')}<//>`}
    </div>`}
    ${first.loading && !first.data ? html`<${Spinner} />` : html`<${ErrorBox} error=${first.error} onRetry=${first.reload} />`}
    ${first.data && !list.length && html`<${Empty} icon="download">${term || only ? tr('沒有符合的條目') : tr('還沒有條目；來源第一次更新後會出現在這裡。')}<//>`}
    ${showRows(picks, rows)}
    ${first.data && list.length >= 50 && !(more.key === key && more.done) && html`<div class="actions center">
      <button class="btn tonal" onClick=${loadMore}>${tr('載入更多')}</button></div>`}
    ${bar(picks, rows, list.length >= 50 && !(more.key === key && more.done))}
    ${bar(livePicks, liveRows)}`;
}

// liveKey ties a live result's row (and the download it started) to that torrent, not to its place
// in the list.
const liveKey = (live, it, i) => `${live.source.id}|${it.guid || it.info_hash || it.download || 'i' + i}`;

// What an item's download is doing (review #50): only a finished one counts as downloaded; a
// failed one can be retried in place and a canceled one downloaded again.
const dlLook = words({
  seeding: ['已下載', ''], completed: ['已下載', ''], failed: ['下載失敗', 'warn'], canceled: ['下載已取消', ''],
});
const underWay = (state) => state && !dlLook[state];
const busyNow = (state) => underWay(state) || state === 'seeding' || state === 'completed'; // nothing to download

// ItemRow is one item, with what its download is doing (state). While items are selected a click on
// it checks it (onSelect; null: it has nothing to download).
function ItemRow({ it, state, failed, onDownload, selecting, selected, onSelect }) {
  const [busy, setBusy] = useState(false);
  const download = async () => {
    setBusy(true);
    try {
      await onDownload();
      toast(state === 'failed' ? tr('已重新開始下載，已入庫的部分會保留') : tr('已加入下載，取得檔案清單後請選擇要下載的檔案'), 'info',
        { label: tr('前往任務'), onClick: () => go('tasks') });
    } catch (e) {
      toast(e.message, 'error');
    }
    setBusy(false);
  };
  const going = busyNow(state);
  const error = errorSaid({ error: it.auto_error, error_is: it.error_is });
  const [label, tone] = underWay(state) ? [tr('下載中'), ''] : dlLook[state] || [];
  return html`<li class=${'feed-item' + (selecting ? ' selecting' : '') + (selecting && !onSelect ? ' off' : '')}>
    ${selecting && html`<input type="checkbox" class="row-check" checked=${selected} disabled=${!onSelect} aria-label=${tr('選取「{title}」', { title: it.title })} onClick=${onSelect} />`}
    <div class="grow" onClick=${selecting && onSelect ? onSelect : undefined}>
      <div class="title">${it.title}</div>
      <div class="sub">
        ${[it.source, it.size ? fmtBytes(it.size) : '', it.seeders >= 0 ? tr('做種 {seeders}', { seeders: it.seeders }) : '', it.published_at ? clock(it.published_at) : ''].filter(Boolean).join(' · ')}
        ${it.match === 'included' && html` <span class="pill good">${tr('符合規則')}</span>`}
        ${it.match === 'excluded' && html` <span class="pill">${tr('已排除')}</span>`}
        ${label && html` <span class=${'pill ' + tone}>${label}</span>`}
        ${!going && it.auto_state === 'pending' && html` <span class="pill">${tr('等待自動下載')}</span>`}
        ${!going && it.auto_state === 'failed' && html` <span class="pill warn">${tr('自動下載失敗')}</span>`}
        ${!it.download && html` <span class="pill warn">${tr('只有網頁，無法直接下載')}</span>`}
      </div>
      ${failed && html`<div class="task-error">${failed.message}</div>`}
      ${!going && it.auto_error && html`<div class="task-error">${it.auto_state === 'failed' ? tr('自動下載失敗，已停止重試：{error}', { error })
        : it.auto_state === 'pending' ? tr('自動下載暫時失敗，稍後再試：{error}', { error }) : tr('自動下載：{error}', { error })}</div>`}
    </div>
    <div class="feed-actions">
      ${it.download && !going && !selecting && html`<button class="btn tonal" disabled=${busy} onClick=${download}>
        <${Icon} name="download" />${state === 'failed' ? tr('重試') : state === 'canceled' ? tr('重新下載') : tr('下載')}</button>`}
      ${state ? html`<a class="btn text" href=${href('tasks')}>${tr('任務')}</a>` : null}
      ${it.page && html`<a class="btn text" href=${it.page} target="_blank" rel="noopener noreferrer">${tr('網頁')}</a>`}
    </div>
  </li>`;
}

// ---- sources ----

function SourceList({ sources, reload }) {
  const refresh = async (s) => {
    toast(tr('正在更新「{name}」…', { name: s.name }));
    try {
      const r = await post(`/rss/sources/${s.id}/refresh`);
      toast(tr('「{name}」：取得 {fetched} 個條目，新的 {new} 個{downloaded}', { name: s.name, fetched: r.fetched, new: r.new, downloaded: r.downloaded ? tr('，自動下載 {downloaded} 個', { downloaded: r.downloaded }) : '' }));
    } catch (e) {
      toast(tr('「{name}」更新失敗：{message}', { name: s.name, message: e.message }), 'error');
    }
    reload();
  };
  const remove = (s) => showDialog((close) => html`<${Dialog} title=${tr('刪除來源')} onClose=${close} actions=${html`
      <button class="btn text" onClick=${close}>${tr('取消')}</button>
      <button class="btn filled danger" onClick=${async () => {
        try {
          const r = await api('DELETE', '/rss/sources/' + s.id).catch(gone);
          close();
          // its number is not given to another (review #303): gone, nothing else was deleted
          toast(r === GONE ? tr('「{name}」已經不在了（在別處刪除了）', { name: s.name }) : tr('已刪除「{name}」', { name: s.name }));
          reload();
        } catch (e) {
          toast(e.message, 'error');
        }
      }}>${tr('刪除')}</button>`}>
    <p>${tr('刪除「{name}」與它的 {items} 個條目？已開始的下載不受影響。', { name: s.name, items: s.items })}</p>
  <//>`);
  return html`<div class="source-list">${sources.map((s) => html`<article class="task" key=${s.id}>
    <div class="task-head">
      <div class="grow">
        <div class="title">${s.name}${!s.enabled && html` <span class="chip">${tr('已停用')}</span>`}${s.auto_download && html` <span class="chip state-completed">${tr('自動下載')}</span>`}</div>
        <div class="sub path">${s.url}</div>
        <div class="sub">
          ${s.last_error ? html`<span class="state-failed">${tr('更新失敗 {failures} 次：{last_error}', { failures: s.failures, last_error: errorSaid({ error: s.last_error, error_is: s.error_is }) })}</span>` : tr('上次更新：{ago}', { ago: ago(s.last_ok_at) })}
          ${tr('· {items} 個條目 · 每 {interval_min} 分鐘{next_poll_at}', { items: s.items, interval_min: s.interval_min, next_poll_at: s.enabled && s.next_poll_at ? tr(' · 下次 {next_poll_at}', { next_poll_at: clock(s.next_poll_at) }) : '' })}${s.searchable ? tr(' · 可站內搜尋') : ''}
        </div>
        ${(s.include || s.exclude) && html`<div class="sub rules">${s.include && html`<span>${tr('包含：{split}', { split: s.include.split('\n').join(tr('｜')) })}</span>`}
          ${s.exclude && html`<span>${tr('排除：{split}', { split: s.exclude.split('\n').join(tr('｜')) })}</span>`}</div>`}
        ${s.auto_download && s.baseline && html`<div class="sub">${tr('下次更新只記錄目前的條目，不下載')}</div>`}
      </div>
      <div class="task-actions">
        <${IconButton} icon="refresh" label=${tr('立即更新')} onClick=${() => refresh(s)} />
        <${IconButton} icon="more" label=${tr('更多')} onClick=${(e) => openMenu(e, [
          { icon: 'edit', label: tr('編輯…'), onClick: () => editSource(s, reload) },
          { icon: 'search', label: tr('查看條目'), onClick: () => go('feeds?tab=items') },
          { icon: 'delete', label: tr('刪除…'), onClick: () => remove(s) },
        ])} />
      </div>
    </div>
  </article>`)}</div>`;
}

function editSource(src, reload) {
  showDialog((close) => html`<${SourceDialog} src=${src} close=${close} reload=${reload} />`);
}

const nyaaCategories = words([['2_1', '無損音樂'], ['2_2', '有損音樂'], ['2_0', '所有音訊']]);
const nyaaFilters = words([['0', '不篩選'], ['1', '排除 remake'], ['2', '只要 trusted']]);

function SourceDialog({ src, close, reload }) {
  const [f, setF] = useState(() => ({
    name: src ? src.name : '', url: src ? src.url : '', search: src ? src.search_url : '', interval: String(src ? src.interval_min : 30), enabled: src ? src.enabled : true,
    include: src ? src.include : '', exclude: src ? src.exclude : '', auto: src ? src.auto_download : false,
    user: src ? src.auth_user : '', pass: '', cookie: '', clearAuth: false, clearCookie: false, origins: src ? src.auth_origins || '' : '',
  }));
  const [nyaa, setNyaa] = useState({ c: '2_1', f: '0', q: '' });
  const [busy, setBusy] = useState(false);
  const set = (k) => (e) => setF({ ...f, [k]: e.target.type === 'checkbox' ? e.target.checked : e.target.value });
  const applyNyaa = () => {
    const url = `https://nyaa.si/?page=rss&c=${nyaa.c}&f=${nyaa.f}&q=${encodeURIComponent(nyaa.q.trim())}`;
    const cat = nyaaCategories.find(([k]) => k === nyaa.c)[1];
    setF({ ...f, url, name: f.name || `Nyaa ${nyaa.q.trim() || cat}` });
  };
  const save = async (e) => {
    e.preventDefault();
    if (f.auto && !f.include.trim()) return toast(tr('自動下載需要至少一條包含規則'), 'error');
    const body = { name: f.name, url: f.url, search_url: f.search, interval_min: Number(f.interval), enabled: f.enabled, include: f.include, exclude: f.exclude,
      auto_download: f.auto, auth_user: f.user, auth_origins: f.origins, clear_auth: f.clearAuth, clear_cookie: f.clearCookie };
    if (f.pass) body.auth_pass = f.pass;
    if (f.cookie) body.cookie = f.cookie;
    setBusy(true);
    try {
      if (src) await api('PATCH', '/rss/sources/' + src.id, body);
      else await post('/rss/sources', body);
      toast(src ? tr('已儲存') : tr('已新增，正在第一次更新（只記錄目前的條目）'));
      close();
      reload();
      if (!src) setTimeout(reload, 4000);
    } catch (err) {
      toast(err.message, 'error');
      setBusy(false);
    }
  };
  // The buttons stay in view below the scrolling form (review #29).
  return html`<${Dialog} title=${src ? tr('編輯來源') : tr('新增 RSS 來源')} wide onClose=${close} actions=${html`
      <button type="button" class="btn text" onClick=${close}>${tr('取消')}</button>
      <button type="submit" form="source-form" class="btn filled" disabled=${busy}>${src ? tr('儲存') : tr('新增')}</button>`}>
    <form id="source-form" onSubmit=${save}>
      ${!src && html`<div class="card pad template">
        <div class="title">${tr('Nyaa 範本')}</div>
        <div class="form-grid three">
          <label class="field">${tr('分類##one')}<select value=${nyaa.c} onChange=${(e) => setNyaa({ ...nyaa, c: e.target.value })}>
            ${nyaaCategories.map(([k, label]) => html`<option value=${k}>${label}</option>`)}</select></label>
          <label class="field">${tr('篩選')}<select value=${nyaa.f} onChange=${(e) => setNyaa({ ...nyaa, f: e.target.value })}>
            ${nyaaFilters.map(([k, label]) => html`<option value=${k}>${label}</option>`)}</select></label>
          <label class="field">${tr('關鍵字')}<input value=${nyaa.q} placeholder=${tr('作品、歌手等關鍵字')} onInput=${(e) => setNyaa({ ...nyaa, q: e.target.value })} /></label>
        </div>
        <button type="button" class="btn tonal wraps" onClick=${applyNyaa}>${tr('套用到下面的網址')}</button>
      </div>`}
      <div class="form-grid">
        <label class="field">${tr('名稱')}<input value=${f.name} required maxlength="200" onInput=${set('name')} /></label>
        <label class="field">${tr('更新間隔（分鐘，至少 10）')}<input type="number" min="10" max="1440" value=${f.interval} onInput=${set('interval')} /></label>
        <label class="field span">${tr('RSS 網址')}<input value=${f.url} required placeholder="https://…" onInput=${set('url')} /></label>
        <${FormField} label=${tr('站內搜尋網址（選填）')} className="span" tip=${tr('RSS 網址裡有 q、keyword、search 這類參數時不用填。其他網站用 {mark} 標出關鍵字的位置。', { mark: '{keyword}' })}>${(id) => html`
          <input id=${id} value=${f.search} placeholder=${(src && src.url === f.url && src.search_found) || 'https://example.org/search/{keyword}/rss'} onInput=${set('search')} />`}<//>
        <${FormField} label=${tr('包含規則')} tip=${tr('同一行的詞都要出現，符合任一行就算。不分大小寫、全半形與假名。排除規則優先。')}>${(id) => html`
          <textarea id=${id} rows="3" value=${f.include} placeholder=${tr('要有的詞，每行一條')} onInput=${set('include')}></textarea>`}<//>
        <label class="field">${tr('排除規則')}<textarea rows="3" value=${f.exclude} placeholder=${tr('要排除的詞，每行一條')} onInput=${set('exclude')}></textarea></label>
        <label class="check-field span"><input type="checkbox" checked=${f.enabled} onChange=${set('enabled')} />${tr('定時更新')}</label>
        <${Tip} className="span tip-line" tip=${tr('只下載開啟之後才出現的條目，每次更新最多 5 個。空間不足時會停在選檔。')}>
          <label class="check-field"><input type="checkbox" checked=${f.auto} onChange=${set('auto')} />${tr('自動下載符合包含規則的新條目')}</label><//>
      </div>
      <details class="auth">
        <summary>${tr('認證（私人站台用，選填）')}</summary>
        <div class="form-grid">
          <label class="field">${tr('使用者名稱')}<input value=${f.user} autocomplete="off" onInput=${set('user')} /></label>
          <label class="field">${tr('密碼')}<input type="password" value=${f.pass} autocomplete="new-password" placeholder=${src && src.has_password ? tr('已設定；留空不變') : ''} onInput=${set('pass')} /></label>
          <label class="field span">Cookie<input value=${f.cookie} autocomplete="off" placeholder=${src && src.has_cookie ? tr('已設定；留空不變') : 'name=value; …'} onInput=${set('cookie')} /></label>
          ${src && (src.has_password || src.auth_user) && html`<label class="check-field"><input type="checkbox" checked=${f.clearAuth} onChange=${set('clearAuth')} />${tr('清除帳號密碼')}</label>`}
          ${src && src.has_cookie && html`<label class="check-field"><input type="checkbox" checked=${f.clearCookie} onChange=${set('clearCookie')} />${tr('清除 Cookie')}</label>`}
        </div>
        <${FormField} label=${tr('也送到這些網站（選填）')} tip=${tr('帳密與 Cookie 只送到 RSS 的網站。.torrent 放在別的網站而需要登入時，把那個網站加在這裡，每行一個。')}>${(id) => html`
          <textarea id=${id} rows="2" value=${f.origins} placeholder="https://dl.example.org" onInput=${set('origins')}></textarea>`}<//>
      </details>
    </form>
  <//>`;
}
