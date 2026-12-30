import { useEffect, useRef, useState } from '../../vendor/hooks.module.js';
import { api, get, post } from '../api.js';
import { fmtMoment, sentences, tr, words } from '../i18n.js';
import { errorSaid } from '../reasons.js';
import { go, href, keepInAddress, parseHash } from '../router.js';
import { siteName } from '../site.js';
import { createStore, useStore } from '../store.js';
import { Dialog, Empty, ErrorBox, Icon, Spinner, Tip, copyText, html, radioKeys, showDialog, toast } from '../ui.js';
import { confirmDialog, useLibRev, useRunner } from './organize.js';
import { WorkImage, workLine } from './works.js';

// The album's own entry in Bangumi (a music subject) and its owner's collection of it, through
// their linked Bangumi account (review #94): status, rating, tags, comment, private — written to
// Bangumi only when saved here. And the owner's music collections, with the library's albums of them.

export const statusNames = words({ 1: '想聽', 2: '聽過', 3: '在聽', 4: '擱置', 5: '拋棄' });

const unavailable = (e) => (e && e.status === 503 ? tr('Bangumi 暫時無法連線，請稍後再試。') : e && e.message);

const fmtWhen = (ms) => fmtMoment(ms, { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' });

// ---- an album's collection ----
// Bangumi can take half a minute to answer. What it last said, which the server keeps, shows at once
// while it is asked again. The album page's chip and the dialog share one asking: a second request
// for the same address would wait in the browser until the first has its answer.
const collections = createStore({}); // album and entry -> { data, asking, saving, error, draft }
const keyOf = (album) => `${album.id}:${album.subject.id}`;
const put = (key, patch) => collections.set((s) => ({ [key]: { ...s[key], ...patch } }));
const asks = new Map(); // key -> the asking under way
const saves = new Map(); // key -> { n, last, unsure }: collections saved here, one after another

// readCollection reads how the album is collected: as known, then as Bangumi says now (that alone,
// once a save failed: it may have been written all the same). While one is being saved here it waits
// for that, and an answer asked for before one was saved shows nothing: it may tell of the time before.
function readCollection(album) {
  const key = keyOf(album), path = `/albums/${album.id}/collection`;
  if (asks.has(key)) return;
  put(key, { asking: true, error: null });
  asks.set(key, (async () => {
    let save, n;
    const now = () => saves.get(key)?.n === n;
    const show = (data) => now() && put(key, { data });
    do {
      while ((save = saves.get(key)) && save.n !== n) {
        n = save.n;
        await save.last;
      }
      const sure = save && save.unsure;
      if (sure) save.unsure = false;
      try {
        let d = sure ? null : await get(path);
        if (d) show(d);
        if (!d || (d.linked && d.stale)) show(await get(path + '?fresh=1'));
      } catch (e) {
        if (e.body && e.body.reason === 'not_linked') show({ linked: false });
        else if (now()) put(key, { error: e });
      }
    } while (!now());
    asks.delete(key);
    put(key, { asking: false });
  })());
}

// saveCollection writes to Bangumi what was changed in the form (was: as it was opened), apart: the
// page shows it as saved meanwhile, and says so once it is. It goes on when the page is closed. One
// that failed opens again as it was filled in (draft), until it is saved or let go of.
function saveCollection(album, form, was, tags) {
  const key = keyOf(album), before = collections.get()[key].data;
  const save = saves.get(key) || { n: 0, last: Promise.resolve(), unsure: false };
  saves.set(key, save);
  const my = ++save.n;
  const now = { type: form.type, rate: form.rate, comment: form.comment.trim(), private: form.private, tags: [...new Set(tags)] };
  const body = { type: now.type };
  for (const k of ['rate', 'comment', 'private', 'tags']) if (form[k] !== was[k]) body[k] = now[k];
  put(key, { data: { ...before, known: true, collection: { ...before.collection, ...now } }, saving: true, error: null, draft: null });
  save.last = save.last.then(async () => {
    try {
      const r = await api('PUT', `/albums/${album.id}/collection`, body, { keepalive: true });
      forgetKept(); // the collections tab reads them again (review #192)
      if (my === save.n) put(key, { data: { ...collections.get()[key].data, collection: r.collection, read_at: r.read_at }, saving: false });
      toast(tr('已更新 Bangumi 收藏：{statusNames}', { statusNames: statusNames[form.type] }));
    } catch (e) {
      put(key, { draft: { form, was: collections.get()[key].draft?.was || was } }); // with what one before it did not save
      if (my === save.n) {
        put(key, { data: before, saving: false });
        save.unsure = true;
        readCollection(album);
      }
      toast(tr('沒能更新 Bangumi 收藏：{unavailable}', { unavailable: unavailable(e) }), 'error', { label: tr('重新開啟'), onClick: () => editCollection(album) });
    }
  });
}

// SubjectChips are the album page's chips for its Bangumi entry, when it has one: the entry, and how
// it is collected. Binding one is in the album's "整理" menu (review 2.5).
export function SubjectChips({ album }) {
  const sub = album.subject;
  const { data, asking, saving } = useStore(collections, (s) => (sub ? s[keyOf(album)] : null)) || {};
  useEffect(() => { if (sub) readCollection(album); }, [album.id, sub && sub.id]);
  if (!sub) return null;
  const c = data && data.collection;
  const label = saving ? tr('{statusNames} · 儲存中…', { statusNames: statusNames[c.type] }) : data && !data.linked ? tr('連結帳號以管理收藏')
    : c ? `${statusNames[c.type]}${c.rate ? ` ★${c.rate}` : ''}` : data && data.known ? tr('收藏…') : asking || !data ? '…' : tr('收藏##bangumi');
  return html`<a class="chip work-chip" href=${`https://bgm.tv/subject/${sub.source_id}`} target="_blank" rel="noopener noreferrer"
      title=${['Bangumi', sub.name_cn, sub.date].filter(Boolean).join(' · ')}>
      <${Icon} name="openNew" size=${16} />Bangumi${sub.score ? ` ${sub.score.toFixed(1)}` : ''}</a>
    <button class=${'chip' + (c ? ' on' : ' ghost')} aria-label=${label === '…' ? tr('Bangumi 收藏') : undefined} onClick=${() => editCollection(album)}>
      <${Icon} name=${c ? 'favorite' : 'favoriteOff'} size=${16} />${label}</button>`;
}

export const editCollection = (album) => showDialog((close) => html`<${CollectionDialog} album=${album} close=${close} />`);

const formOf = (c) => ({ type: c ? c.type : 2, rate: c ? c.rate : 0, tags: c ? c.tags.join(' ') : '', comment: c ? c.comment || '' : '', private: c ? c.private : false });

// Waiting says, once it takes a while, that it is Bangumi that is slow.
function Waiting() {
  const [sec, setSec] = useState(0);
  useEffect(() => {
    const t = setInterval(() => setSec((n) => n + 1), 1000);
    return () => clearInterval(t);
  }, []);
  return html`<${Spinner} /><p class="hint tight wait-line" role="status">${sec >= 3 ? tr('Bangumi 回應較慢，還在等它回答…') : ''}</p>`;
}

// CollectionDialog changes how the owner collected the album's subject in Bangumi, as Bangumi's own
// "修改收藏" does. It opens with what is known; what Bangumi says now, a moment later, replaces only
// what was not changed in the form meanwhile.
function CollectionDialog({ album, close }) {
  const { data, asking, error, draft } = useStore(collections, (s) => s[keyOf(album)]) || {};
  // form is what is filled in; was, the same as Bangumi has it, to tell what was changed (#281).
  const [{ form, was }, setBoth] = useState(draft || { form: null, was: null });
  // Closed by the user, what a save that failed left is let go of; by going to another page, not.
  const left = useRef(draft).current;
  const page = useRef(location.hash);
  const leave = () => {
    if (location.hash === page.current) put(keyOf(album), { draft: null });
    close();
  };
  const setForm = (f) => setBoth((v) => ({ ...v, form: typeof f === 'function' ? f(v.form) : f }));
  const [picks, setPicks] = useState(null); // tags to pick from, once asked for
  useEffect(() => readCollection(album), [album.id]);
  useEffect(() => {
    if (!data || !data.linked || !data.known) return;
    const now = formOf(data.collection);
    setBoth(({ form: f, was: w }) => ({ was: now,
      form: !f ? now : w ? Object.fromEntries(Object.keys(now).map((k) => [k, f[k] === w[k] ? now[k] : f[k]])) : f }));
  }, [data]);
  const taken = useRef(draft);
  useEffect(() => { // a save that failed while this one was open: what it left, but for what is typed here
    if (!draft || draft === taken.current) return;
    taken.current = draft;
    setBoth(({ form: f, was: w }) => ({ was: draft.was,
      form: f && w ? Object.fromEntries(Object.keys(draft.form).map((k) => [k, f[k] === w[k] ? draft.form[k] : f[k]])) : draft.form }));
  }, [draft]);
  // The tags to pick from are asked for apart (review #185): the answer waits for Bangumi's.
  const linked = !!data && data.linked;
  useEffect(() => {
    if (!linked) return;
    let alive = true;
    (async () => {
      for (let n = 0; alive && n < 5; n++) {
        const r = await get(`/bangumi/tags?subject=${album.subject.source_id}`);
        if (alive) setPicks(r);
        if (!r.pending) return;
      }
    })().catch(() => alive && setPicks((p) => ({ tags: [], subject_tags: [], ...p, pending: false })));
    return () => { alive = false; };
  }, [linked]);
  const tags = form ? form.tags.split(/[\s,，、]+/).filter(Boolean) : [];
  const toggleTag = (t) => setForm((f) => {
    const list = f.tags.split(/[\s,，、]+/).filter(Boolean);
    const next = list.includes(t) ? list.filter((x) => x !== t) : [...list, t];
    return { ...f, tags: next.join(' ') };
  });
  const save = () => {
    if (tags.length > 10) return toast(tr('標籤最多 10 個'), 'error');
    saveCollection(album, form, was, tags);
    close();
  };
  const ready = linked && data.known && form && was;
  const offered = [[tr('常用標籤'), picks && picks.subject_tags.length ? picks.subject_tags : (data && data.subject_tags) || [], tr('還沒有人加標籤')],
    [tr('我的標籤'), picks && picks.tags.length ? picks.tags : (data && data.my_tags) || [], tr('還沒有用過標籤')]];
  const sub = album.subject;
  return html`<${Dialog} title=${tr('修改收藏')} dirty=${!!ready && JSON.stringify(form) !== JSON.stringify(was)} onClose=${leave} actions=${!data || linked ? html`
      <button class="btn text" onClick=${leave}>${tr('取消')}</button>
      <button class="btn filled" disabled=${!ready} onClick=${save}>${tr('儲存到 Bangumi')}</button>` : html`<button class="btn text" onClick=${close}>${tr('關閉')}</button>`}>
    <div class="collection-head">
      <${WorkImage} id=${sub.image ? sub.id : 0} size=${96} className="thumb" />
      <span class="track-text"><a class="title" href=${`https://bgm.tv/subject/${sub.source_id}`} target="_blank" rel="noopener noreferrer">${sub.name}</a>
        <span class="sub">${[sub.name_cn, workLine(sub), sub.score && `★ ${sub.score.toFixed(1)}`].filter(Boolean).join(' · ')}</span></span>
    </div>
    ${error && !ready && html`<${ErrorBox} error=${{ message: unavailable(error) }} onRetry=${() => readCollection(album)} />`}
    ${!error && (!data || (linked && !ready)) && html`<${Waiting} />`}
    ${data && !data.linked && html`<p>${tr('連結你的 Bangumi 帳號後，就能在這裡標記想聽、聽過，評分、加標籤和吐槽。')}</p>
      <button class="btn tonal" onClick=${() => { close(); go('settings?s=linked'); }}><${Icon} name="link" />${tr('到設定連結 Bangumi')}</button>`}
    ${ready && html`
      <p class="hint tight collection-as" role="status">${sentences(left && tr('這是上次沒能儲存的內容。'), asking ? tr('正在向 Bangumi 確認…')
        : error ? html`${tr('沒能向 Bangumi 確認，這是 {read_at} 的狀態。', { read_at: fmtWhen(data.read_at) })}<button class="link" onClick=${() => readCollection(album)}>${tr('再試一次')}</button>`
          : tr('Bangumi 上 {read_at} 的狀態', { read_at: fmtWhen(data.read_at) }))}</p>
      <div class="seg collection-type" role="radiogroup" aria-label=${tr('收藏狀態')}>${Object.entries(statusNames).map(([k, label]) => html`<label key=${k}
        class=${form.type === Number(k) ? 'on' : ''}><input type="radio" checked=${form.type === Number(k)} onChange=${() => setForm({ ...form, type: Number(k) })} />${label}</label>`)}</div>
      <div class="field">${tr('我的評價')}
        <div class="stars" role="radiogroup" aria-label=${tr('評分')} onKeyDown=${radioKeys}>
          <button type="button" class="star-clear" aria-label=${tr('不評分')} title=${tr('不評分')} onClick=${() => setForm({ ...form, rate: 0 })}><${Icon} name="close" size=${18} /></button>
          ${[1, 2, 3, 4, 5, 6, 7, 8, 9, 10].map((n) => html`<button key=${n} type="button" role="radio" aria-checked=${form.rate === n} aria-label=${tr('{n} 分', { n })} tabindex=${(form.rate || 1) === n ? 0 : -1}
            class=${'star' + (n <= form.rate ? ' on' : '')} onClick=${() => setForm({ ...form, rate: n })}>${n <= form.rate ? '★' : '☆'}</button>`)}
          <span class="sub">${form.rate ? tr('{rate} 分', { rate: form.rate }) : tr('未評分')}</span>
        </div>
      </div>
      <label class="field">${tr('標籤（用空格分開，最多 10 個）')}
        <input value=${form.tags} onInput=${(e) => setForm({ ...form, tags: e.target.value })} /></label>
      ${tags.length > 10 && html`<p class="hint tight warn-text">${tr('標籤超過 10 個。')}</p>`}
      ${offered.map(([label, list, none]) => html`<div key=${label} class="tag-picks"
        role="group" aria-label=${label}>
        <span class="sub">${label}</span>
        <div class="tag-list">${!list.length && html`<span class="sub">${picks && !picks.pending ? none : tr('讀取中…')}</span>`}${list.map((t) => html`<button key=${t} type="button" class=${'chip-check' + (tags.includes(t) ? ' on' : '')}
          aria-pressed=${tags.includes(t)} onClick=${() => toggleTag(t)}>${tags.includes(t) && html`<${Icon} name="check" size=${16} />`}${t}</button>`)}</div>
      </div>`)}
      <label class="field">${tr('吐槽')}<textarea rows="3" maxLength=${1000} value=${form.comment} onInput=${(e) => setForm({ ...form, comment: e.target.value })}></textarea></label>
      <label class="check-row"><input type="checkbox" checked=${form.private} onChange=${(e) => setForm({ ...form, private: e.target.checked })} />${tr('僅自己可見')}</label>
      <p class="hint tight">${tr('儲存時才會寫到 Bangumi（帳號 {username}）；播放或瀏覽不會改動你的收藏。', { username: data.username })}</p>`}
  <//>`;
}

const results = words({
  linked: ['已連結 Bangumi 帳號。', 'info'],
  denied: ['你在 Bangumi 取消了授權，沒有連結。', 'error'],
  expired: ['這次連結已過期，請再按一次「連結 Bangumi 帳號」。', 'error'],
  refused: ['Bangumi 拒絕了這次連結：請確認 App ID、App Secret 與回調地址都正確。', 'error'],
  failed: ['連結失敗：Bangumi 沒有回應，請稍後再試。', 'error'],
});

// BangumiAccount is the settings page's: the Bangumi application and the account linked. first is the
// page's read of it, shown until this one's.
export function BangumiAccount({ first }) {
  const [info, setInfo] = useState(first || null);
  const [error, setError] = useState(null);
  const [id, setId] = useState((first && first.app_id) || '');
  const [secret, setSecret] = useState('');
  const [busy, run] = useRunner();
  const load = () => get('/bangumi/account', { timeout: 10000 }).then((r) => {
    setInfo(r);
    setId(r.app_id || '');
    setError(null);
  }, setError);
  useEffect(() => {
    load();
    const r = parseHash().query.get('bangumi');
    if (r && results[r]) {
      toast(...results[r]);
      keepInAddress('settings?s=linked');
    }
  }, []);
  const save = () => run(async () => {
    await api('PUT', '/bangumi/app', { app_id: id.trim(), app_secret: secret.trim() });
    setSecret('');
    toast(tr('已儲存'));
    load();
  });
  const link = () => run(async () => {
    location.href = (await post('/bangumi/link')).url;
  });
  const unlink = () => confirmDialog(() => ({
    title: tr('解除 Bangumi 連結'), action: tr('解除連結'), danger: true,
    children: html`<p>${tr('{siteName} 會忘記這個帳號的授權，之後無法在這裡管理收藏；已綁定的條目會保留。Bangumi 沒有撤銷授權的功能，舊授權會在一週內自動失效。', { siteName: siteName() })}</p>`,
    onConfirm: () => api('DELETE', '/bangumi/link').then(() => { forgetKept(); load(); }),
  }));
  const l = info && info.link;
  const ready = info && info.app_id && info.has_secret;
  const dirty = info && (id !== (info.app_id || '') || secret !== '');
  const copy = () => copyText(info.redirect_uri).then(() => toast(tr('已複製')), () => toast(tr('無法複製，請手動選取'), 'error'));
  return html`<${Tip} as="h2" className="section-title" tip=${tr('連結後，可以在專輯頁管理音樂條目的收藏（想聽、聽過、評分、標籤、吐槽），在曲庫的「Bangumi」分頁看收藏和曲庫有沒有。只有按儲存時才寫到 Bangumi。')}>${tr('Bangumi 帳號')}<//>
    <div class="card pad">
      <${ErrorBox} error=${error} onRetry=${load} />
      ${!info && !error && html`<${Spinner} />`}
      ${info && html`<details class="app-setup" open=${!ready}>
        <summary>${tr('Bangumi 應用程式{app_id}', { app_id: info.app_id ? tr('：{app_id}', { app_id: info.app_id }) : tr('（還沒設定）') })}</summary>
        <ol class="steps">
          <li>${tr('到 {link} 建立應用程式（名稱例如「{siteName}」）。', { link: html`<a class="link" href="https://bgm.tv/dev/app" target="_blank" rel="noopener noreferrer">bgm.tv/dev/app</a>`, siteName: siteName() })}</li>
          <li>${tr('回調地址（Callback URL）填：')}
            <div class="command"><code>${info.redirect_uri}</code><button class="btn text" onClick=${copy}><${Icon} name="copy" />${tr('複製')}</button></div></li>
          <li>${tr('把 App ID 與 App Secret 填在下面。Secret 只存在伺服器上，不會再顯示。')}</li>
        </ol>
        <div class="form-grid">
          <label class="field">App ID<input value=${id} onInput=${(e) => setId(e.target.value)} placeholder="bgm…" /></label>
          <label class="field">App Secret<input type="password" value=${secret} autocomplete="off" placeholder=${info.has_secret ? tr('已設定（要更換才填）') : ''}
            onInput=${(e) => setSecret(e.target.value)} /></label>
        </div>
        <div class="actions"><button class="btn filled" disabled=${busy || !dirty} onClick=${save}>${tr('儲存')}</button></div>
      </details>
      ${l ? html`<div class="toggle-row">
          <span class="grow"><span class="title">${tr('已連結 {username}（@{username2}）', { username: l.nickname || l.username, username2: l.username })}</span>
            ${l.error && html`<span class="sub state-failed">${errorSaid(l)}</span>`}</span>
          ${l.error && html`<button class="btn tonal" disabled=${busy || !ready} onClick=${link}>${tr('重新連結')}</button>`}
          <button class="btn text" onClick=${unlink}>${tr('解除連結')}</button>
        </div>`
        : html`<div class="actions"><button class="btn filled" disabled=${busy || !ready} onClick=${link}><${Icon} name="link" />${tr('連結 Bangumi 帳號')}</button>
          ${!ready && html`<span class="sub">${tr('先填好上面的 App ID 與 App Secret。')}</span>`}</div>`}`}
    </div>`;
}

// What the collections tab read last, kept a while: back from an album, it shows as it was, with
// the pages loaded, without asking Bangumi again (review #187). A collection saved here, or the
// library changed since (an entry bound, an album removed), and it is read again (review #192). A
// read asked before a collection was saved keeps nothing, however late it answers (review #197).
let kept = null; // { type, pages, at, rev }
let keptGen = 0; // counts what was kept forgotten
const keptFor = 5 * 60 * 1000;
const forgetKept = () => {
  kept = null;
  keptGen++;
};

// CollectionsTab is the owner's music collections in Bangumi, a type at a time, with the library's
// albums of each, on "my" page (review #190). The type is in the address (#/me/bangumi?type=1).
export function CollectionsTab() {
  const [type, setType] = useState(() => {
    const t = Number(parseHash().query.get('type'));
    return statusNames[t] ? t : 2;
  });
  const rev = useLibRev();
  const [pages, setPages] = useState(() => (kept && kept.type === type && kept.rev === rev && Date.now() - kept.at < keptFor ? kept.pages : null));
  const [error, setError] = useState(null);
  const [loading, setLoading] = useState(false);
  const [late, setLate] = useState(null); // the list is as known: 'asking' Bangumi again, or 'failed'
  // Each read is numbered: one that answers after a newer one, after the type changed, or once the
  // list is gone shows nothing (reviews #177, #197).
  const asked = useRef(0);
  useEffect(() => () => { asked.current++; }, []);
  // load reads the first page; 'more', the next one; 'again', as many as are shown, in place of them.
  // A page the server knows from before comes at once and shows until Bangumi has answered; read
  // again as the library changed, it is only which albums each has.
  const load = async (how) => {
    const my = ++asked.current, gen = keptGen;
    const want = how === 'again' && pages ? pages.items.length : 0;
    let next = how === 'more' ? pages : null;
    const page = async (offset, fresh) => {
      const r = await get(`/bangumi/collections?type=${type}&offset=${offset}${fresh ? '&fresh=1' : ''}`);
      if (my !== asked.current) return null;
      next = offset ? { ...r, items: [...next.items.slice(0, offset), ...r.items] } : r;
      return r;
    };
    const show = () => {
      setPages(next);
      if (gen === keptGen) kept = { type, pages: next, at: Date.now(), rev };
    };
    setLoading(true);
    setError(null);
    setLate(null);
    let at = 0, r;
    try {
      for (;;) {
        at = next ? next.items.length : 0;
        if (!(r = await page(at))) return;
        if (!r.items.length || next.items.length >= Math.min(want, next.total)) break;
      }
      show();
    } catch (e) {
      if (my !== asked.current) return;
      setError(e);
      if (how !== 'more') setPages(null);
    }
    setLoading(false);
    if (!r || !r.stale || how === 'again') return;
    setLate('asking');
    try {
      if (!(await page(at, true))) return;
      show();
      setLate(null);
    } catch {
      if (my === asked.current) setLate('failed');
    }
  };
  const shown = useRef(pages ? type : null); // the type shown as it was kept
  useEffect(() => {
    keepInAddress(`me/bangumi?type=${type}`);
    if (shown.current === type) {
      shown.current = null;
      return;
    }
    setPages(null);
    load('first');
  }, [type]);
  // The library changed under the list (an entry bound or its binding undone): which albums each
  // has is read again, the pages shown kept on screen meanwhile (review #200).
  const seenRev = useRef(rev);
  useEffect(() => {
    if (seenRev.current === rev) return;
    seenRev.current = rev;
    if (pages || loading) load(pages ? 'again' : 'first');
  }, [rev]);
  if (error && error.body && error.body.reason === 'not_linked') {
    return html`<${Empty} icon="link">${tr('連結 Bangumi 帳號後，這裡會列出你的音樂收藏（想聽、聽過…），並標出曲庫有沒有。')}
      <div class="actions center"><a class="btn tonal" href=${href('settings?s=linked')}>${tr('到設定連結')}</a></div><//>`;
  }
  return html`<div class="list-tools">
      <nav class="seg" aria-label=${tr('收藏狀態')}>${Object.entries(statusNames).map(([k, label]) => html`<button key=${k}
        class=${Number(k) === type ? 'on' : ''} aria-pressed=${Number(k) === type} onClick=${() => setType(Number(k))}>${label}</button>`)}</nav>
      ${pages && html`<span class="sub" role="status">${tr('@{username} 共 {total} 個{read_at}', { username: pages.username, total: pages.total, read_at: late === 'asking' ? tr(' · 正在向 Bangumi 更新…')
        : late === 'failed' ? tr(' · 沒能更新，這是 {read_at} 的', { read_at: fmtWhen(pages.read_at) }) : '' })}</span>`}
    </div>
    ${error && html`<${ErrorBox} error=${{ message: unavailable(error) }} onRetry=${() => load('first')} />`}
    ${loading && !pages && html`<${Spinner} />`}
    ${pages && !pages.items.length && html`<${Empty} icon="note">${tr('沒有「{statusNames}」的音樂收藏。', { statusNames: statusNames[type] })}<//>`}
    ${pages && pages.items.length > 0 && html`<ul class="items collections">${pages.items.map((c) => html`<li key=${c.subject_id}>
      <${WorkImage} sid=${c.image ? c.subject_id : 0} size=${96} className="thumb" />
      <span class="grow track-text">
        <a class="title" href=${c.url} target="_blank" rel="noopener noreferrer">${c.name || tr('條目 {subject_id}', { subject_id: c.subject_id })}</a>
        <span class="sub">${[c.name_cn, c.date, c.rate ? tr('我的評分 {rate}', { rate: c.rate }) : '', c.tags.join(' ')].filter(Boolean).join(' · ')}</span>
        ${c.comment && html`<span class="sub">${tr('「{comment}」', { comment: c.comment })}</span>`}
      </span>
      <span class="collection-albums">${c.albums.length
        ? c.albums.map((a) => html`<a key=${a.id} class="chip" href=${href('album/' + a.id)}><${Icon} name="album" size=${16} />${a.title}</a>`)
        : html`<span class="sub">${tr('曲庫沒有（或還沒綁定）')}</span>
          <a class="btn text" href=${href('feeds?q=' + encodeURIComponent(c.name || ''))}><${Icon} name="download" />${tr('找資源')}</a>`}</span>
    </li>`)}</ul>`}
    ${pages && pages.items.length < pages.total && html`<div class="actions center">
      <button class="btn tonal" disabled=${loading} onClick=${() => load('more')}>${loading ? tr('載入中…') : tr('載入更多')}</button></div>`}`;
}
