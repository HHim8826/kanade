import { useEffect, useRef, useState } from '../../vendor/hooks.module.js';
import { api, get, post } from '../api.js';
import { Said, fmtMoment, tr, words } from '../i18n.js';
import { errorSaid } from '../reasons.js';
import { addPasskey, passkeyMessage, passkeysSupported } from '../passkey.js';
import { EffectsPanel } from './effects.js';
import { confirmDialog, textDialog } from './organize.js';
import { showShortcuts } from '../shortcuts.js';
import { askLite, canGrow, canOpus, modeOf, player, preloadLetGo, resetPlayer, setMode, setPrefs } from '../player.js';
import { fromAgent } from '../presence.js';
import { DiscordSettings } from './discord.js';
import { VocalSettings } from './vocals.js';
import { DevicesSettings } from './remote.js';
import { BangumiAccount } from './bangumi.js';
import { LanguagePicker } from './language.js';
import { StorageLocations } from './storage.js';
import { loadPlaces, places } from '../places.js';
import { href, parseHash } from '../router.js';
import { applySite, builtInIcon, iconURL, setTitleInfo, site, siteName, usePageTitle } from '../site.js';
import { loadTheme, looks, modes, newLooks, setTheme, themes, tinted } from '../theme.js';
import { useStore } from '../store.js';
import { StatsTimeZone } from './stats.js';
import { ActionRow, Dialog, ErrorBox, FilePick, Labeled, NumberField, Tip, Toggle, copyText, Icon, IconButton, PageTitle, Spinner, fmtBytes, html, radioKeys, rove,
  Shape, showDialog, toast, useLoad } from '../ui.js';

const when = (ms) => (ms ? fmtMoment(ms, { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' }) : tr('還沒有'));

// The page's reads give up after ten seconds; a read is { data } or { error }.
const read = (path) => get(path, { timeout: 10000 }).then((data) => ({ data }), (error) => ({ error }));

// useSection keeps a section's data, from the page's first read (null: read it now), and reloads
// that section alone: what the page shows stays in place while it does.
function useSection(path, first) {
  const [s, setS] = useState(first || { loading: true });
  // Each read and each save's answer is numbered: a read that answers after a newer one, or after a
  // save, changes nothing (review #169).
  const seq = useRef({ asked: 0, shown: 0 });
  // reload reads the section again; given data (a save's answer), it shows that instead.
  const reload = (data) => {
    const q = seq.current, my = ++q.asked;
    if (data && !(data instanceof Event)) {
      q.shown = my;
      setS({ data, error: null });
      return;
    }
    setS((v) => ({ ...v, loading: true }));
    read(path).then((r) => {
      if (my < q.shown) return;
      q.shown = my;
      setS((v) => ({ data: r.data ?? v.data, error: r.error || null }));
    });
  };
  useEffect(() => {
    if (!first) reload();
  }, []);
  return { ...s, reload };
}

// Backups: a copy of the database every day, in Google Drive or a managed storage location
// (review #161).
function Backups() {
  const data = useSection('/backup');
  const b = data.data && data.data.state;
  const where = useStore(places);
  useEffect(() => { if (!where.loaded) loadPlaces(); }, []);
  const managed = where.stores.filter((st) => st.mode === 'managed');
  // While it is asked the choice is held; a refused one goes back to where copies still go (the
  // render after shows the place as it is).
  const [placing, setPlacing] = useState(false);
  const choose = async (place) => {
    setPlacing(true);
    try {
      data.reload(await api('PUT', '/backup/place', { place }));
      toast(tr('之後的備份會存到這裡；已有的備份留在原處'));
      loadPlaces(); // the location left can be removed now, the one chosen not (#276)
    } catch (e) {
      toast(e.message, 'error');
    } finally {
      setPlacing(false);
    }
  };
  useEffect(() => { // a copy being made: follow it
    if (!b || !b.running) return;
    const t = setTimeout(data.reload, 2000);
    return () => clearTimeout(t);
  }, [data.data]);
  // Asked for: shown as being made at once, then followed to its end (review #180).
  const [starting, setStarting] = useState(false);
  const now = async () => {
    setStarting(true);
    try {
      data.reload(await post('/backup'));
    } catch (e) {
      toast(e.message, 'error');
    }
    setStarting(false);
  };
  const busy = starting || (b && b.running);
  const why = b && b.error && ({
    not_connected: tr('沒有連線 Google Drive。'), auth_expired: tr('Google Drive 的授權已過期，請重新連線。'), room: tr('暫存空間不夠放複本。'),
    no_place: tr('備份的位置已經移除，請另選一個。'), offline: tr('備份的位置目前連不上。'), store_auth: tr('備份的位置拒絕了它的金鑰或登入。'),
    store_room: tr('備份的位置空間不夠。'),
  }[b.reason] || errorSaid(b));
  const drive = !b || b.place === 'drive';
  const at = drive ? tr(' Google Drive 的「Kanade/backups」') : tr('「{where}」的 backups 資料夾', { where: b.where || tr('已移除的位置') });
  return html`<${Tip} as="h2" className="section-title" tip=${html`${tr('歌單、收藏、聆聽記錄、修改紀錄和各種授權都在資料庫裡，儲存位置上只有音檔。每天自動備份到{at}，保留最近 {keep} 份。備份含授權、金鑰和密碼雜湊，請存在只有自己能讀的地方。', { at, keep: b ? b.keep : 14 })}<br />${tr('還原：下載備份檔放進伺服器資料目錄的 backups/，再執行 {command}。', { command: html`<code>sudo kanade-manager restore</code>` })}`}>${tr('資料庫備份')}<//>
    <div class="card pad">
      ${!data.data && data.loading && html`<${Spinner} />`}
      <${ErrorBox} error=${data.error} onRetry=${data.reload} />
      ${b && (managed.length > 0 || !drive) && html`<${BackupPlace} b=${b} managed=${managed} drive=${drive} placing=${placing} choose=${choose} />`}
      ${b && html`<div class="sub">${tr('上次備份：{last}{kept}', { last: b.last ? tr('{last}（{name}）', { last: when(b.last), name: b.name }) : tr('還沒有'), kept: b.kept > 0 ? tr('；那裡有 {kept} 份', { kept: b.kept }) : '' })}</div>`}
      ${why && html`<div class="task-error">${tr('上次備份失敗{error_at}：{why}', { error_at: b.error_at ? tr('（{error_at}）', { error_at: when(b.error_at) }) : '', why })}</div>`}
      <div class="actions"><button class="btn tonal" disabled=${!b || busy} onClick=${now}><${Icon} name="backup" />${busy ? tr('備份中…') : tr('立即備份')}</button></div>
    </div>`;
}

// BackupPlace picks where the backups go: best not where the music is.
function BackupPlace({ b, managed, drive, placing, choose }) {
  return html`<${Labeled} label=${tr('備份存到')} tip=${tr('放在和音樂不同的地方，其中一個帳號出事時另一邊還在。')}>
    <select value=${b.place} disabled=${placing} onChange=${(e) => choose(e.target.value)}>
      <option value="drive">Google Drive</option>
      ${managed.map((st) => html`<option value=${String(st.id)}>${st.name}</option>`)}
      ${!drive && !managed.some((st) => String(st.id) === b.place) && html`<option value=${b.place}>${tr('（已移除的位置）')}</option>`}
    </select><//>`;
}

// DriveSync: the change feed, the full check and the inbox (P2-6), and how often they run (#77).
function DriveSync({ first, conf }) {
  const sync = useSection('/drive/sync', first);
  const s = sync.data || {};
  const d = conf.data ? conf.data.drive : { check_minutes: 10, settle_minutes: 5, auto_inbox: true };
  useEffect(() => { // a full check runs in the background: follow it
    if (!s.full_running) return;
    const t = setTimeout(sync.reload, 2000);
    return () => clearTimeout(t);
  }, [sync.data]);
  const reconcile = async () => {
    try {
      await post('/drive/reconcile');
      toast(tr('開始完整對帳'));
      sync.reload();
    } catch (e) {
      toast(e.message, 'error');
    }
  };
  const inbox = async () => {
    try {
      const r = await post('/drive/inbox');
      const later = r.waiting ? tr('；{waiting} 個檔案剛放進來，{settle_minutes} 分鐘內沒有新檔案後再匯入', { waiting: r.waiting, settle_minutes: d.settle_minutes }) : '';
      toast((r.files ? tr('收件匣有 {files} 個新檔案，已開始匯入', { files: r.files }) : tr('收件匣沒有可匯入的新檔案')) + later);
      sync.reload();
    } catch (e) {
      toast(e.message, 'error');
    }
  };
  const res = s.last_full_result;
  return html`<${Tip} as="h2" className="section-title" tip=${tr('每 {check_minutes} 分鐘檢查 Drive 的變更：在 Drive 刪除、移到垃圾桶或被改寫的曲庫檔案會標成「遺失」（曲庫資料不刪），還原後自動恢復。完整對帳會逐一檢查所有檔案。', { check_minutes: d.check_minutes })}>${tr('與 Drive 同步')}<//>
    <div class="card pad">
      ${!sync.data && sync.loading && html`<${Spinner} />`}
      <${ErrorBox} error=${sync.error} onRetry=${sync.reload} />
      <div class="sub">${tr('上次檢查：{last_checked}', { last_checked: when(s.last_checked) })}</div>
      ${s.last_error && html`<div class="task-error">${errorSaid({ error: s.last_error, error_is: s.error_is })}</div>`}
      ${s.trash_pending > 0 && html`<div class="sub state-failed">${tr('{trash_pending} 個已永久刪除的檔案還沒移到 Drive 垃圾桶，會自動重試{trash_error}。', { trash_pending: s.trash_pending, trash_error: s.trash_error ? tr('（上次錯誤：{trash_error}）', { trash_error: errorSaid({ error: s.trash_error, error_is: s.trash_error_is }) }) : '' })}</div>`}
      ${s.baseline_pending && html`<div class="sub state-failed">${tr('基準對帳尚未完成：開始同步或變更紀錄過期後，會自動做一次完整對帳；完成前，之前就已在 Drive 刪除的檔案可能還沒標出。')}</div>`}
      <div class="sub">${tr('上次完整對帳：{last_full}{checked}', { last_full: when(s.last_full), checked: res ? tr('（檢查 {checked} 個，標為遺失 {missing}，恢復 {restored}）', { checked: res.checked, missing: res.missing, restored: res.restored }) : '' })}</div>
      <div class="actions"><button class="btn tonal" disabled=${s.full_running} onClick=${reconcile}><${Icon} name="refresh" />${s.full_running ? tr('對帳中…') : tr('完整對帳')}</button>
        <a class="btn text" href=${href('missing')}>${tr('遺失的檔案')}</a></div>
    </div>
    <${Tip} as="h2" className="section-title" tip=${tr('把音樂放進 Google Drive 的「Kanade/inbox」資料夾（可含資料夾、CUE、歌詞、封面、ZIP），會直接在 Drive 上歸檔進曲庫，不必重新上傳。曲庫已有的檔案移到「inbox/重複」，處理完剩下的原始檔移到「inbox/已處理」，都不刪除。')}>${tr('Drive 收件匣')}<//>
    <div class="card pad">
      <div class="sub">${tr('上次檢查：{last_inbox}{x}', { last_inbox: when(s.last_inbox), x: d.auto_inbox ? '' : tr('；自動匯入已關閉') })}</div>
      <div class="actions"><button class="btn tonal" onClick=${inbox}><${Icon} name="download" />${tr('立即檢查收件匣')}</button></div>
      <${DriveTiming} conf=${conf} />
    </div>`;
}

// useForm keeps a form's values beside the saved ones it started from; changed tells them apart.
// Saved ones that come in (a save's answer) leave alone what was typed after sends(body), which
// notes what goes out and returns it.
function useForm(saved) {
  const [v, setV] = useState(saved);
  const was = useRef(saved), sent = useRef([]); // what was sent and not answered yet, the oldest first
  useEffect(() => {
    const old = was.current, waiting = sent.current.filter((b) => !refused.has(b));
    was.current = saved;
    // The one these are the answer to; the server may have made something else of it.
    const n = Math.max(0, waiting.findIndex((b) => Object.keys(b).every((k) => String(b[k]) === String(saved[k]))));
    const out = waiting[n] || {};
    sent.current = waiting.slice(n + 1);
    const typed = (x, k) => k in old && String(x[k]) !== String(old[k]) && !(k in out && String(x[k]) === String(out[k]));
    setV((x) => Object.fromEntries(Object.entries(saved).map(([k, s]) => [k, typed(x, k) ? x[k] : s])));
  }, [JSON.stringify(saved)]);
  const sends = (body) => {
    sent.current = [...sent.current, body];
    return body;
  };
  return [v, (patch) => setV((x) => ({ ...x, ...patch })), JSON.stringify(v) !== JSON.stringify(saved), sends];
}

const refused = new WeakSet(); // what was sent and not saved
// saveSection PUTs a settings group and shows the answer (the settings now) in the page.
async function saveSection(conf, path, body, done) {
  try {
    const r = await api('PUT', path, body);
    conf.reload(r);
    toast(done);
  } catch (e) {
    refused.add(body);
    toast(e.message, 'error');
  }
}

const num = (v) => (v === '' ? NaN : Number(v));

// DriveTiming: whether the inbox is imported by itself, how often Drive is looked at, and how long
// an inbox folder must go without new files (review #77).
function DriveTiming({ conf }) {
  const saved = conf.data ? conf.data.drive : null;
  const [v, set, changed, sends] = useForm(saved || {});
  if (!saved) return null;
  const ok = num(v.check_minutes) >= 1 && num(v.check_minutes) <= 1440 && num(v.settle_minutes) >= 0 && num(v.settle_minutes) <= 1440;
  const save = () => saveSection(conf, '/settings/drive',
    sends({ auto_inbox: v.auto_inbox, check_minutes: num(v.check_minutes), settle_minutes: num(v.settle_minutes) }), tr('已儲存 Drive 同步設定'));
  return html`<div class="settings-form">
    <${Toggle} label=${tr('自動匯入收件匣')} sub=${tr('關閉後只在按「立即檢查收件匣」時匯入；Drive 變更的同步照常進行。')}
      checked=${v.auto_inbox} onChange=${(on) => set({ auto_inbox: on })} />
    <div class="form-grid">
      <${NumberField} label=${tr('檢查間隔')} unit=${tr('分鐘')} min="1" max="1440" value=${v.check_minutes} onInput=${(x) => set({ check_minutes: x })}
        hint=${tr('多久檢查一次 Drive 的變更與收件匣。')} />
      <${NumberField} label=${tr('收件匣等待時間')} unit=${tr('分鐘')} min="0" max="1440" value=${v.settle_minutes} onInput=${(x) => set({ settle_minutes: x })}
        hint=${tr('資料夾這段時間沒有新檔案才匯入，避免還在複製的專輯被拆開。')} />
    </div>
    <div class="actions"><button class="btn filled" disabled=${!changed || !ok} onClick=${save}>${tr('儲存')}</button></div>
  </div>`;
}

// Downloads: speed limits, how many at once, connections and seeding (review #75).
function DownloadSettings({ conf }) {
  const saved = conf.data ? conf.data.downloads : null;
  const [v, set, changed, sends] = useForm(saved || {});
  if (!saved) return null;
  const n = (k) => num(v[k]);
  const ok = n('down_kib') >= 0 && n('up_kib') >= 0 && n('concurrent') >= 1 && n('concurrent') <= 5 && n('max_peers') >= 1 &&
    n('max_peers') <= 500 && n('seed_ratio') >= 0 && n('seed_hours') >= 0;
  const save = () => saveSection(conf, '/settings/downloads', sends({
    down_kib: n('down_kib'), up_kib: n('up_kib'), concurrent: n('concurrent'), max_peers: n('max_peers'),
    seed: v.seed, seed_ratio: n('seed_ratio'), seed_hours: n('seed_hours'), local_links: !!v.local_links,
  }), tr('已儲存下載設定'));
  const forever = v.seed && !n('seed_ratio') && !n('seed_hours');
  return html`<${Tip} as="h2" className="section-title" tip=${tr('儲存後立即套用到進行中的下載。重新啟動服務後，做種中的下載會繼續做種。')}>${tr('下載##many')}<//>
    <div class="card pad settings-form">
      <div class="form-grid">
        <${NumberField} label=${tr('下載速度上限')} unit="KB/s" min="0" value=${v.down_kib} onInput=${(x) => set({ down_kib: x })} hint=${tr('0 為不限速。')} />
        <${NumberField} label=${tr('上傳速度上限')} unit="KB/s" min="0" value=${v.up_kib} onInput=${(x) => set({ up_kib: x })} hint=${tr('0 為不限速。')} />
        <${NumberField} label=${tr('同時下載')} unit=${tr('個##downloads')} min="1" max="5" value=${v.concurrent} onInput=${(x) => set({ concurrent: x })}
          hint=${tr('同時下載的種子共用暫存空間，放不下的會等待。')} />
        <${NumberField} label=${tr('每個種子的連線數上限')} unit=${tr('個##connections')} min="1" max="500" value=${v.max_peers} onInput=${(x) => set({ max_peers: x })} />
      </div>
      <${Toggle} label=${tr('下載完成後做種')} sub=${tr('做種時檔案留在伺服器；停止後，已存進曲庫的檔案才清除，沒存進去的保留。分享率或時間先達到的就停止，都設 0 時一直做種到在任務頁停止。')}
        checked=${v.seed} onChange=${(on) => set({ seed: on })} />
      ${v.seed && html`<div class="form-grid">
        <${NumberField} label=${tr('分享率達到時停止')} unit=${tr('倍')} min="0" step="0.1" value=${v.seed_ratio} onInput=${(x) => set({ seed_ratio: x })}
          hint=${tr('上傳量 ÷ 下載量；0 為不看分享率。')} />
        <${NumberField} label=${tr('做種時間達到時停止')} unit=${tr('小時')} min="0" value=${v.seed_hours} onInput=${(x) => set({ seed_hours: x })}
          hint=${tr('從下載完成算起；0 為不限時間。')} />
      </div>`}
      ${forever && html`<p class="hint tight">${tr('分享率與時間都不限：會一直做種，直到在任務頁按「停止做種」。')}</p>`}
      <${Toggle} label=${tr('允許從區網下載')} sub=${tr('貼上的連結與 RSS 可以連到私人網段（例如家裡的 NAS）。這台機器自己的位址和雲端的中繼資料位址一律不連。')}
        checked=${!!v.local_links} onChange=${(on) => set({ local_links: on })} />
      <div class="actions"><button class="btn filled" disabled=${!changed || !ok} onClick=${save}>${tr('儲存')}</button></div>
    </div>`;
}

const flagName = { cache_mib: '--cache-mib', staging_mib: '--staging-mib', reserve_gib: '--reserve-gib' };

// Storage: the stream cache, the staging space and the disk reserve, with what they use; the
// cache can be emptied (review #74). The server's address and tools are shown, changed elsewhere.
function StorageSettings({ conf, status }) {
  const data = conf.data;
  const saved = data ? data.resources.saved : null;
  const [v, set, changed, sends] = useForm(saved || {});
  const [busy, setBusy] = useState(false);
  if (!data) return html`<h2 class="section-title">${tr('快取與暫存')}</h2><div class="card pad"><${ErrorBox} error=${conf.error} onRetry=${conf.reload} /></div>`;
  const r = data.resources;
  const n = (k) => num(v[k]);
  const ok = n('cache_mib') >= 64 && n('staging_mib') >= 256 && n('reserve_gib') >= 1;
  const save = () => saveSection(conf, '/settings/resources',
    sends({ cache_mib: n('cache_mib'), staging_mib: n('staging_mib'), reserve_gib: n('reserve_gib') }), tr('已儲存快取與暫存設定'));
  const trim = async () => {
    setBusy(true);
    try {
      const t = await post('/cache/trim');
      toast(tr('已清除 {freed_bytes} 的播放快取{cache_bytes}', { freed_bytes: fmtBytes(t.freed_bytes), cache_bytes: t.cache_bytes ? tr('（正在播放的 {cache_bytes} 保留）', { cache_bytes: fmtBytes(t.cache_bytes) }) : '' }));
      conf.reload();
    } catch (e) {
      toast(e.message, 'error');
    }
    setBusy(false);
  };
  const pinned = (k) => r.pinned.includes(k) && html`<span class="hint tight state-failed">${tr('目前由啟動參數 {flagName} 指定為 {now}，不帶這個參數重新啟動後才用這裡的值。', { flagName: flagName[k], now: r.now[k] })}</span>`;
  const sv = data.server;
  const disk = status && status.disk;
  return html`<h2 class="section-title">${tr('快取與暫存')}</h2>
    <div class="card pad settings-form">
      <div class="form-grid">
        <div>
          <${NumberField} label=${tr('播放快取上限')} unit="MB" min="64" value=${v.cache_mib} onInput=${(x) => set({ cache_mib: x })}
            note=${tr('目前用了 {cache_bytes}', { cache_bytes: fmtBytes(r.usage.cache_bytes || 0) })}
            hint=${tr('從 Google Drive 或雲端儲存串流的部分暫存在這裡，重播較快；伺服器上的資料夾直接讀取，不佔快取。「預先讀取歌曲開頭」另外最多用 128 MB，也算在內。清除播放快取不會動到曲庫的音樂。')} />${pinned('cache_mib')}
        </div>
        <div>
          <${NumberField} label=${tr('暫存空間上限')} unit="MB" min="256" value=${v.staging_mib} onInput=${(x) => set({ staging_mib: x })}
            note=${tr('目前用了或預留 {staging_bytes}', { staging_bytes: fmtBytes(r.usage.staging_bytes || 0) })}
            hint=${tr('下載、上傳與匯入共用，超過時下載分批進行。改小時，進行中的工作保留已預留的空間。')} />${pinned('staging_mib')}
        </div>
        <div>
          <${NumberField} label=${tr('磁碟保留空間')} unit="GB" min="1" value=${v.reserve_gib} onInput=${(x) => set({ reserve_gib: x })}
            note=${disk && tr('目前剩 {free_bytes}', { free_bytes: fmtBytes(disk.free_bytes) })}
            hint=${tr('磁碟剩下不到這麼多時，先清播放快取，再暫停下載與上傳。')} />${pinned('reserve_gib')}
        </div>
      </div>
      <div class="actions">
        <button class="btn filled" disabled=${!changed || !ok} onClick=${save}>${tr('儲存')}</button>
        <button class="btn tonal" disabled=${busy || !r.usage.cache_bytes} onClick=${trim}><${Icon} name="delete" />${tr('清除播放快取')}</button>
      </div>
    </div>
    <div class="card pad">
      <${Tip} className="tip-line" tip=${html`${tr('在伺服器上執行 {config} 修改公開網址與監聽位址，{tools} 安裝 aria2 與 FFmpeg，重新啟動後生效。', { config: html`<code>sudo kanade-manager config</code>`, tools: html`<code>sudo kanade-manager tools</code>` })}`}><span class="title">${tr('伺服器')}</span><//>
      <dl class="facts">
        <dt>${tr('公開網址')}</dt><dd class="break">${sv.public_url || tr('（未設定）')}</dd>
        <dt>${tr('監聽位址')}</dt><dd>${sv.listen}</dd>
        <dt>${tr('資料目錄')}</dt><dd class="break">${sv.data_dir}</dd>
        <dt>aria2</dt><dd class="break">${sv.aria2 || tr('沒有（BitTorrent 下載停用）')}</dd>
        <dt>FFmpeg</dt><dd class="break">${sv.ffmpeg || tr('沒有（轉檔與 CUE 切割停用）')}</dd>
      </dl>
    </div>`;
}

// Playback: shuffle and repeat (the player's own switches), keeping on after the queue, where a chosen song starts, preloading (reviews #72, #73, #78) and gapless playback; kept
// in this browser and applied at once without stopping the song playing.
function PlaybackSettings() {
  // One value each: a fresh object would re-render this four times a second while a song plays.
  const s = {
    shuffle: useStore(player, (p) => p.shuffle), repeat: useStore(player, (p) => p.repeat), autoContinue: useStore(player, (p) => p.autoContinue),
    plain: useStore(player, (p) => p.plain),
    sung: useStore(player, (p) => p.sung), sungMaybe: useStore(player, (p) => p.sungMaybe), sungUnknown: useStore(player, (p) => p.sungUnknown),
    preload: useStore(player, (p) => p.preload), warm: useStore(player, (p) => p.warm), gapless: useStore(player, (p) => p.gapless), resume: useStore(player, (p) => p.resume),
    lite: useStore(player, (p) => p.lite), liteServer: useStore(player, (p) => p.liteServer), liteGrow: useStore(player, (p) => p.liteGrow),
  };
  useEffect(askLite, []);
  const choices = (label, list, value, pick, tip) => {
    const tab = rove(list.map(([k]) => k), value);
    return html`<div class="setting"><${Tip} className="sub tip-line" tip=${tip}>${label}<//>
    <div class="choices" role="radiogroup" aria-label=${label} onKeyDown=${radioKeys}>
      ${list.map(([k, text]) => html`<button key=${k} type="button" class="choice" role="radio" aria-checked=${value === k} tabindex=${tab(k)}
        onClick=${() => pick(k)}>${text}</button>`)}
    </div></div>`;
  };
  const resume = (kind, k) => setPrefs({ resume: { ...s.resume, [kind]: k } });
  const where = tr('首頁的「繼續播放／繼續收聽」一定從記錄的位置開始，循環再播時一定從頭開始。');
  return html`<${Tip} as="h2" className="section-title" tip=${tr('這些設定存在這個瀏覽器。')}>${tr('播放##about')}<//>
    <div class="card pad">
      <${Toggle} label=${tr('隨機播放')} sub=${tr('打亂目前佇列的順序，和播放列的按鈕相同。要從整個曲庫隨機挑歌，用首頁或曲庫的「全曲庫隨機播放」。')}
        checked=${s.shuffle} onChange=${(on) => setMode(modeOf(on, s.repeat))} />
      ${choices(tr('循環'), [['off', tr('不循環')], ['all', tr('列表循環')], ['one', tr('單曲循環')]], s.repeat, (k) => setMode(modeOf(s.shuffle, k)), tr('和播放列的按鈕相同。'))}
      <${Toggle} label=${tr('隨機播放時略過伴奏與短版')} sub=${tr('標題或版本寫著 Instrumental、Off Vocal、カラオケ、TV size、Short ver. 等的歌不會被抽到；整個佇列都是這種歌時照常播放。下次隨機播放起生效。')}
        checked=${s.plain} onChange=${(on) => setPrefs({ plain: on })} />
      <${Toggle} label=${tr('全曲庫隨機播放只放有人聲的歌')} sub=${tr('依「人聲偵測」的結果、標題和你在歌曲選單的標記；廣播劇、談話與清唱版不放。播完後自動接續也照這個挑。沒有符合的歌時照常播放。')}
        checked=${s.sung} onChange=${(on) => setPrefs({ sung: on })} />
      ${s.sung && html`<div class="sub-toggles">
        <${Toggle} label=${tr('也放不確定的歌')} sub=${tr('人聲偵測判斷介於兩個門檻之間的歌。')} checked=${s.sungMaybe} onChange=${(on) => setPrefs({ sungMaybe: on })} />
        <${Toggle} label=${tr('也放還沒分析的歌')} sub=${tr('人聲偵測還沒分析到，或沒有開啟時的歌。')} checked=${s.sungUnknown} onChange=${(on) => setPrefs({ sungUnknown: on })} />
      </div>`}
      <${Toggle} label=${tr('播完後自動接續')} sub=${tr('專輯或歌單播完後，從曲庫隨機挑歌接著播；自己加入的歌先播。列表循環時照常從頭再播。')}
        checked=${s.autoContinue} onChange=${(on) => setPrefs({ autoContinue: on })} />
      ${choices(tr('音樂：點一首歌時'), [['start', tr('從頭播放')], ['resume', tr('從上次停下的地方')]], s.resume.music, (k) => resume('music', k), where)}
      ${choices(tr('廣播劇與談話：點一集時'), [['resume', tr('從上次停下的地方')], ['start', tr('從頭播放')]], s.resume.spoken, (k) => resume('spoken', k), where)}
      <${Toggle} label=${tr('預先載入下一首')} sub=${tr('播放時先讓伺服器讀好下一首的開頭，切歌較快；網路流量有限時可以關閉。')}
        checked=${s.preload} onChange=${(on) => setPrefs({ preload: on })} />
      <${Toggle} label=${tr('預先讀取歌曲開頭')} sub=${tr('打開專輯、歌單時和佇列接下來的幾首，先讓伺服器讀好開頭幾秒，點歌、跳歌時約快半秒。用的是伺服器的流量，不是這台裝置的。')}
        checked=${s.warm} onChange=${(on) => setPrefs({ warm: on })} />
      <${Toggle} label=${tr('無縫播放')} sub=${tr('每首歌最後半分鐘先載入下一首，結束時立即接上，現場錄音、組曲不會斷。單曲循環、睡眠定時「這首播完停」和從上次停下處繼續的歌照一般方式換歌。')}
        checked=${s.gapless} onChange=${(on) => setPrefs({ gapless: on })} />
      <${Toggle} label=${tr('省流模式')} sub=${tr('歌曲轉成 Opus 128k 串流，每小時約 58 MB（FLAC 約 350 MB），一般聆聽難以分辨。下一首起生效；本來就小的 MP3 照原檔播放。播放頁的「⋯」選單也能切換。')}
        note=${!canOpus ? tr('這個瀏覽器不能播放 Opus，開了也會播放原檔。') : s.liteServer === false ? tr('伺服器的 FFmpeg 不支援 Opus，開了也會播放原檔。') : ''}
        checked=${s.lite} onChange=${(on) => setPrefs({ lite: on })} />
      <${Toggle} label=${tr('省流模式：邊轉檔邊播放')} sub=${tr('還沒轉好的歌約一秒就開始播，轉好之前進度列用曲庫記錄的長度。關閉時等整首轉好才播（約 3 到 4 秒）。')}
        note=${canGrow ? '' : tr('這個瀏覽器（Safari，或 iPhone、iPad 上的瀏覽器）要整首轉好才能播，開了也照舊等候。')}
        checked=${s.liteGrow} disabled=${!s.lite} onChange=${(on) => setPrefs({ liteGrow: on })} />
      <${ActionRow} label=${tr('鍵盤快捷鍵')} sub=${tr('空白鍵播放／暫停、← → 倒退快轉、↑ ↓ 調音量、/ 搜尋；隨時按 ? 查看全部。')}>
        <button class="btn tonal" onClick=${showShortcuts}>${tr('查看')}</button>
      <//>
    </div>`;
}

// Appearance: the interface style (D16), the color theme, light or dark, and what the tab's title
// says, applied at once and kept in this browser.
function Appearance() {
  const [t, setT] = useState(loadTheme);
  const info = useStore(site, (v) => v.info);
  const choose = (patch) => {
    const next = { ...t, ...patch };
    setT(next);
    setTheme(next);
  };
  const lookTab = rove(looks.map(([k]) => k), t.look), themeTab = rove(themes.map(([k]) => k), t.theme), modeTab = rove(modes.map(([k]) => k), t.mode);
  return html`<${Tip} as="h2" className="section-title" tip=${tr('這些設定存在這個瀏覽器。')}>${tr('外觀')}<//>
    <div class="card pad">
      <div class="setting"><div class="sub">${tr('語言')}</div><${LanguagePicker} /></div>
      ${newLooks && html`<div class="setting"><div class="sub">${tr('介面風格')}</div>
      <div class="look-choices" role="radiogroup" aria-label=${tr('介面風格')} onKeyDown=${radioKeys}>
        ${looks.map(([k, label]) => html`<button key=${k} type="button" class="look-choice" role="radio" aria-checked=${t.look === k}
          tabindex=${lookTab(k)} onClick=${() => choose({ look: k })}><span class=${'look-pic ' + k} aria-hidden="true"><i></i><i></i><i></i></span>${label}</button>`)}
      </div></div>`}
      ${t.look !== 'neural' && html`<div class="setting"><div class="sub">${tr('配色')}</div>
      <div class="choices" role="radiogroup" aria-label=${tr('配色')} onKeyDown=${radioKeys}>
        ${themes.map(([k, label]) => html`<button key=${k} type="button" class="choice" role="radio" aria-checked=${t.theme === k}
          tabindex=${themeTab(k)} onClick=${() => choose({ theme: k })}><span class=${'swatch ' + k}></span>${label}</button>`)}
      </div></div>`}
      <div class="setting"><div class="sub">${tr('明暗')}</div>
      <div class="choices" role="radiogroup" aria-label=${tr('明暗')} onKeyDown=${radioKeys}>
        ${modes.map(([k, label]) => html`<button key=${k} type="button" class="choice" role="radio" aria-checked=${t.mode === k}
          tabindex=${modeTab(k)} onClick=${() => choose({ mode: k })}>${label}</button>`)}
      </div></div>
      ${t.look !== 'classic' && html`<${Toggle} label=${tr('整個介面跟著封面變色')} sub=${tr('用正在播放那張封面的顏色；沒有播放，或封面沒有顏色時，用原本的配色。')}
        checked=${tinted(t)} onChange=${(on) => choose({ tint: on })} />`}
      <${Toggle} label=${tr('分頁標題顯示播放進度')} sub=${tr('站名後面加上播放狀態、進度和歌名：「{siteName} · ▶ 1:23 / 3:45 · 歌名」。', { siteName: siteName() })}
        checked=${info} onChange=${setTitleInfo} />
    </div>`;
}

// SiteSettings: the site's name and icon, the whole service's like the settings below it. A bad
// name or image is said in the page's words (the server's reason).
const siteReasons = words({
  name: '站名最多 32 個字，不能含換行等控制字元。',
  format: '只接受 PNG、JPEG 或 WebP 圖片。',
  small: '圖片的短邊至少要 64 像素。',
  large: '圖片太大：上限 10 MB、2500 萬像素。',
});

function SiteSettings({ first }) {
  const data = useSection('/site', first);
  const [name, setName] = useState(null); // as typed; null: as saved
  const [busy, setBusy] = useState(false);
  const v = data.data;
  if (!v) return html`<h2 class="section-title">${tr('網站')}</h2><div class="card pad"><${ErrorBox} error=${data.error} onRetry=${data.reload} /></div>`;
  const change = async (method, path, body, done, opts) => {
    setBusy(true);
    try {
      const r = await api(method, path, body, opts);
      data.reload(r);
      applySite(r);
      toast(done);
      return true;
    } catch (e) {
      toast((e.body && siteReasons[e.body.reason]) || e.message, 'error');
      return false;
    } finally {
      setBusy(false);
    }
  };
  const typed = name === null ? v.name : name;
  const tooLong = [...typed.trim()].length > 32;
  const saveName = async () => {
    if (await change('PUT', '/site', { name: typed.trim() }, typed.trim() ? tr('已更改站名') : tr('已恢復為「{default}」', { default: v.default }))) setName(null);
  };
  const pick = (e) => {
    const f = e.target.files[0];
    e.target.value = '';
    if (!f) return;
    if (!/^image\/(png|jpeg|webp)$/.test(f.type)) return toast(siteReasons.format, 'error');
    if (f.size > 10 << 20) return toast(siteReasons.large, 'error');
    change('PUT', '/site/icon', f, tr('已更換圖示'), { contentType: f.type });
  };
  return html`<h2 class="section-title">${tr('網站')}</h2>
    <div class="card pad">
      <${SiteName} value=${typed} v=${v} busy=${busy} setName=${setName} />
      ${tooLong && html`<p class="hint tight state-failed">${siteReasons.name}</p>`}
      <div class="actions"><button class="btn filled" disabled=${busy || name === null || typed.trim() === v.name || tooLong} onClick=${saveName}>${tr('儲存站名')}</button></div>
      <div class="setting"><${Tip} className="sub tip-line" tip=${tr('PNG、JPEG 或 WebP，短邊至少 64 像素，取中間的正方形。已安裝的 App：Android 和電腦版 Chrome 通常一天內更新名稱與圖示；iPhone 主畫面上的要刪掉重新加入。')}>${tr('圖示')}<//>
      <div class="site-icon-row">
        <img class="site-icon" src=${v.icon ? iconURL(v.icon, 192) : builtInIcon()} alt=${v.icon ? tr('目前的圖示') : tr('預設圖示')} />
        <${FilePick} label=${tr('上傳圖片')} icon="upload" accept="image/png,image/jpeg,image/webp" onPick=${pick} disabled=${busy} />
        ${v.icon && html`<button class="btn text" disabled=${busy} onClick=${() => change('DELETE', '/site/icon', undefined, tr('已恢復預設圖示'))}>${tr('恢復預設')}</button>`}
      </div></div>
    </div>`;
}

// SiteName is the site's name, with what uses it and what to change elsewhere with it as its tip.
function SiteName({ value, v, busy, setName }) {
  return html`<${Labeled} label=${tr('站名')} tip=${tr('分頁標題、App、登入頁、Discord 狀態和新增的 passkey 都用這個名稱，留空恢復為「{default}」。改了之後，Google Auth Platform 的應用程式名稱和 Discord 應用程式的名稱也要改成一樣；已建立的 passkey 照常可用。', { default: v.default })}>
    <input value=${value} placeholder=${v.default} maxlength="64" disabled=${busy} onInput=${(e) => setName(e.target.value)} /><//>`;
}

// deviceName guesses a name for a passkey made on this device.
const deviceName = () => fromAgent(navigator.userAgent) || 'Passkey';

// loginName shows what a client said it was when logging in; the web client sends its user agent.
function loginName(name) {
  const web = name.match(/^web: (.*?)( \(passkey\))?$/);
  if (!web) return name || tr('未命名的裝置');
  return (fromAgent(web[1]) || tr('瀏覽器')) + (web[2] ? tr('（passkey 登入）') : '');
}

// Passkeys: adding one (after the password) makes the login page offer it.
function Passkeys({ first }) {
  const data = useSection('/passkeys', first);
  const add = () => showDialog((close) => html`<${AddPasskey} close=${close} onAdded=${data.reload} />`);
  // Themed dialogs, not the browser's (review #168).
  const rename = (p) => textDialog(() => ({
    title: tr('重新命名 passkey'), label: tr('名稱'), initial: p.name, maxLength: 60, hint: tr('用來認出是哪一台裝置或哪個密碼管理器，最多 60 字。'),
    onSubmit: async (value) => {
      const name = value.trim();
      if (name === p.name) return;
      await api('PATCH', `/passkeys/${p.id}`, { name });
      data.reload();
    },
  }));
  const remove = (p) => confirmDialog(() => ({
    title: tr('移除 passkey'), action: tr('移除'), danger: true,
    children: html`<p>${tr('移除「{name}」後就不能用它登入。裝置或密碼管理器裡的這個 passkey 也可以一併刪除。', { name: p.name })}</p>`,
    onConfirm: async () => {
      await api('DELETE', `/passkeys/${p.id}`);
      toast(tr('已移除 passkey'));
      data.reload();
    },
  }));
  const list = data.data || [];
  return html`<div class="card pad">
    <${Tip} className="tip-line" tip=${tr('加入後，登入頁會出現「使用 passkey 登入」，用裝置的指紋、臉部或螢幕鎖定登入，不必輸入密碼；密碼仍然可以用。')}><span class="title">${tr('Passkey')}</span><//>
    <${ErrorBox} error=${data.error} onRetry=${data.reload} />
    ${list.length > 0 && html`<ul class="list passkeys">${list.map((p) => html`<li key=${p.id} class="row">
      <${Icon} name="passkey" />
      <span class="grow"><span class="title">${p.name}</span>
        <span class="sub">${tr('加入於 {created_at} · 上次使用 {last_used_at}', { created_at: when(p.created_at), last_used_at: p.last_used_at ? when(p.last_used_at) : tr('還沒有') })}</span></span>
      <${IconButton} icon="edit" label=${tr('重新命名「{name}」', { name: p.name })} onClick=${() => rename(p)} />
      <${IconButton} icon="delete" label=${tr('移除「{name}」', { name: p.name })} onClick=${() => remove(p)} />
    </li>`)}</ul>`}
    <div class="actions">
      ${passkeysSupported()
        ? html`<button class="btn tonal" onClick=${add}><${Icon} name="passkey" />${tr('新增 passkey')}</button>`
        : html`<span class="sub">${tr('這個瀏覽器不支援 passkey。')}</span>`}
    </div>
  </div>`;
}

// Logins: every device logged in to this account, and ending the others (review #76).
function Logins({ first, onLogout }) {
  const data = useSection('/sessions', first);
  const end = (v) => confirmDialog(() => ({
    title: tr('登出這台裝置'), action: tr('登出'), danger: true,
    children: html`<p>${tr('登出「{name}」？那台裝置要重新登入才能使用。', { name: loginName(v.name) })}</p>`,
    onConfirm: async () => {
      await api('DELETE', `/sessions/${v.id}`);
      toast(tr('已登出那台裝置'));
      data.reload();
    },
  }));
  const endOthers = () => confirmDialog(() => ({
    title: tr('登出其他裝置'), action: tr('全部登出'), danger: true,
    children: html`<p>${tr('登出這台以外的所有裝置？它們要重新登入才能使用。')}</p>`,
    onConfirm: async () => {
      const r = await post('/sessions/end-others');
      toast(r.ended ? tr('已登出 {ended} 台裝置', { ended: r.ended }) : tr('沒有其他登入中的裝置'));
      data.reload();
    },
  }));
  const list = data.data || [];
  const others = list.filter((v) => !v.current).length;
  return html`<div class="card pad">
    <${Tip} className="tip-line" tip=${tr('90 天沒有使用就自動登出。最後活動時間每小時更新一次。')}><span class="title">${tr('登入中的裝置')}</span><//>
    <${ErrorBox} error=${data.error} onRetry=${data.reload} />
    ${list.length > 0 && html`<ul class="list passkeys">${list.map((v) => html`<li key=${v.id} class="row">
      <${Icon} name=${v.current ? 'check' : 'devices'} />
      <span class="grow"><span class="title">${loginName(v.name)}${v.current && html` <span class="pill good">${tr('這台裝置')}</span>`}</span>
        <span class="sub">${tr('登入於 {created_at} · 最後活動 {last_used_at}', { created_at: when(v.created_at), last_used_at: when(v.last_used_at) })}</span></span>
      ${!v.current && html`<${IconButton} icon="logout" label=${tr('登出「{name}」', { name: loginName(v.name) })} onClick=${() => end(v)} />`}
    </li>`)}</ul>`}
    <div class="actions">
      <button class="btn tonal" onClick=${() => showDialog((close) => html`<${ChangePassword} close=${close} onDone=${onLogout} />`)}>
        <${Icon} name="key" />${tr('更改密碼')}</button>
      <button class="btn text" disabled=${!others} onClick=${endOthers}>${tr('登出其他裝置')}</button>
    </div>
  </div>`;
}

// ChangePassword confirms the current password; every device, this one too, then logs in again.
function ChangePassword({ close, onDone }) {
  const [current, setCurrent] = useState('');
  const [next, setNext] = useState('');
  const [again, setAgain] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  const problem = next && next.length < 10 ? tr('新密碼至少要 10 個字元。')
    : again && again !== next ? tr('兩次輸入的新密碼不一樣。')
    : next && next === current ? tr('新密碼和目前的密碼相同。') : '';
  const submit = async (e) => {
    e.preventDefault();
    if (problem) return;
    setBusy(true);
    setError(null);
    try {
      await post('/account/password', { current, password: next });
      close();
      toast(tr('已更改密碼，所有裝置都已登出；請用新密碼重新登入'));
      resetPlayer(true, true);
      onDone();
    } catch (err) {
      setError(err.status === 403 ? new Said(() => tr('目前的密碼不對。')) : err.status === 429 ? new Said(() => tr('錯誤太多次，請 15 分鐘後再試。')) : err);
      setBusy(false);
    }
  };
  return html`<${Dialog} title=${tr('更改密碼')} onClose=${close} actions=${html`
      <button class="btn text" onClick=${close}>${tr('取消')}</button>
      <button type="submit" form="password-form" class="btn filled" disabled=${busy || !current || !next || next !== again || !!problem}>
        ${busy ? tr('更改中…') : tr('更改密碼')}</button>`}>
    <form id="password-form" onSubmit=${submit}>
      <p class="hint">${tr('更改後，所有裝置（包括這台）都會登出，要用新密碼重新登入；passkey 不受影響。')}</p>
      <label class="field"><span>${tr('目前的密碼')}</span><input type="password" autocomplete="current-password" value=${current}
        onInput=${(e) => setCurrent(e.target.value)} required /></label>
      <label class="field"><span>${tr('新密碼（至少 10 個字元）')}</span><input type="password" autocomplete="new-password" value=${next}
        onInput=${(e) => setNext(e.target.value)} required /></label>
      <label class="field"><span>${tr('再次輸入新密碼')}</span><input type="password" autocomplete="new-password" value=${again}
        onInput=${(e) => setAgain(e.target.value)} required /></label>
      ${problem && html`<p class="sub state-failed">${problem}</p>`}
      <${ErrorBox} error=${error} />
    </form>
  <//>`;
}

function AddPasskey({ close, onAdded }) {
  const [name, setName] = useState(deviceName);
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  const submit = async (e) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      await addPasskey(password, name.trim());
      toast(tr('已加入 passkey，之後可以在登入頁使用'));
      onAdded();
      close();
    } catch (err) {
      setError(new Error(passkeyMessage(err) || tr('已取消，沒有加入 passkey。')));
      setBusy(false);
    }
  };
  return html`<${Dialog} title=${tr('新增 passkey')} onClose=${close} actions=${html`
      <button class="btn text" onClick=${close}>${tr('取消')}</button>
      <button type="submit" form="passkey-form" class="btn filled" disabled=${busy || !password}>${busy ? tr('請在裝置上確認…') : tr('繼續')}</button>`}>
    <form id="passkey-form" onSubmit=${submit}>
      <p class="hint">${tr('先輸入目前的密碼確認是你本人，接著依裝置的提示建立 passkey（指紋、臉部或螢幕鎖定）。')}</p>
      <label class="field"><span>${tr('名稱')}</span><input value=${name} maxlength="60" onInput=${(e) => setName(e.target.value)} /></label>
      <label class="field"><span>${tr('目前的密碼')}</span><input type="password" autocomplete="current-password" value=${password}
        onInput=${(e) => setPassword(e.target.value)} required /></label>
      <${ErrorBox} error=${error} />
    </form>
  <//>`;
}

const outLink = (url, text) => html`<a class="link" href=${url} target="_blank" rel="noopener noreferrer">${text}</a>`;
const cloud = (path, text) => outLink('https://console.cloud.google.com/' + path, text);
const unverified = () => tr('出現「Google 尚未驗證這個應用程式」時，這是你自己建立的用戶端，按「進階」→「前往…」繼續。');

// Drive: Kanade reaches Drive with the administrator's own OAuth client from Google Cloud, so first
// that client, then the connection.
function Drive({ drive }) {
  const d = drive.data;
  const st = d && d.status;
  const setup = () => showDialog((close) => html`<${ClientSetup} status=${st} close=${close} onSaved=${drive.reload} />`);
  const connect = async () => {
    if (st.paste) {
      showDialog((close) => html`<${PasteConnect} close=${close} onDone=${drive.reload} />`);
      return;
    }
    try {
      const { url } = await post('/drive/auth', {});
      location.href = url; // Google returns to /oauth/google/callback on this server
    } catch (e) {
      toast(e.message, 'error');
    }
  };
  return html`<div class="card pad">
    <${ErrorBox} error=${drive.error} onRetry=${drive.reload} />
    ${st && !st.has_client && html`<div class="title">${tr('尚未設定')}</div>
      <div class="sub">${tr('{siteName} 透過你自己在 Google Cloud 建立的 OAuth 用戶端存取 Google Drive，音樂存在你的 Drive。先建立用戶端（約 10 分鐘，設定頁會帶著做），再連線。', { siteName: siteName() })}</div>
      <div class="actions"><button class="btn filled" onClick=${setup}>${tr('設定 OAuth 用戶端')}</button></div>`}
    ${st && st.has_client && html`${!st.connected
        ? html`<div class="title">${tr('尚未連線')}</div>
          <div class="sub">${tr('連線時選擇要存放音樂的 Google 帳號，並允許存取 Google Drive。{unverified}', { unverified: unverified() })}</div>`
        : d.account
        ? html`<div class="title">${d.account.email}</div>
          <div class="sub">${tr('已使用 {usage_bytes}{limit_bytes}', { usage_bytes: fmtBytes(d.account.usage_bytes), limit_bytes: d.account.limit_bytes ? ` / ${fmtBytes(d.account.limit_bytes)}` : '' })}</div>
          ${st.testing_mode && html`<div class="task-error">${tr('OAuth 應用程式仍在「測試中」，授權 7 天後失效。')}</div>`}`
        : html`<div class="title">${tr('無法讀取 Google Drive')}</div>
          <div class="task-error">${d.account_error}</div>
          <div class="sub">${d.reconnect
            ? tr('Google 不再接受這次的授權：可能已過期{x}，或在 Google 帳號移除了 {siteName} 的存取權。按「重新連線」重新授權。', { x: st.testing_mode ? tr('（應用程式在「測試中」，授權 7 天後失效）') : '', siteName: siteName() })
            : tr('可能暫時連不上 Google：稍後按「重試」。一直失敗的話，按「重新連線」重新授權。')}</div>`}
      <div class="sub break">${tr('OAuth 用戶端：{client_id}', { client_id: st.client_id })}</div>
      <div class="actions"><button class=${'btn ' + (d.reconnect ? 'filled' : 'tonal')} onClick=${connect}><${Icon} name="refresh" />${st.connected ? tr('重新連線') : tr('連線 Google Drive')}</button>
        ${d.account_error && !d.reconnect && html`<button class="btn text" disabled=${drive.loading} onClick=${drive.reload}>${tr('重試')}</button>`}
        <button class="btn text" onClick=${setup}>${tr('更換用戶端')}</button></div>`}
  </div>`;
}

// ClientSetup: creating the OAuth client in Google Cloud step by step, with this server's redirect
// URI to register; then its ID and secret, typed or read from the JSON Google offers to download.
function ClientSetup({ status, close, onSaved }) {
  const [id, setId] = useState('');
  const [secret, setSecret] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  const [jsonName, setJsonName] = useState('');
  const pick = async (e) => {
    const f = e.target.files[0];
    e.target.value = ''; // the same file can be chosen again
    if (!f) return;
    setJsonName(f.name);
    try {
      const j = JSON.parse(await f.text());
      const c = j.web || j.installed || j;
      if (!c.client_id || !c.client_secret) throw new Error();
      setId(c.client_id);
      setSecret(c.client_secret);
      setError(null);
    } catch {
      setError(new Said(() => tr('這不是 Google 的 OAuth 用戶端 JSON 檔。')));
    }
  };
  const save = async (e) => {
    e.preventDefault();
    if (!id.trim().endsWith('.apps.googleusercontent.com')) {
      setError(new Said(() => tr('用戶端 ID 應該以 .apps.googleusercontent.com 結尾。')));
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await post('/drive/client', { client_id: id.trim(), client_secret: secret.trim() });
      toast(tr('已儲存 OAuth 用戶端，接著按「連線 Google Drive」'));
      onSaved();
      close();
    } catch (err) {
      setError(err);
      setBusy(false);
    }
  };
  const copy = () => copyText(status.redirect_uri).then(() => toast(tr('已複製重新導向 URI')), (e) => toast(e.message, 'error'));
  return html`<${Dialog} title=${tr('設定 OAuth 用戶端')} wide onClose=${close} actions=${html`
      <button class="btn text" onClick=${close}>${tr('取消')}</button>
      <button type="submit" form="client-form" class="btn filled" disabled=${busy || !id.trim() || !secret.trim()}>${busy ? tr('儲存中…') : tr('儲存')}</button>`}>
    <p class="hint">${tr('{siteName} 用你自己在 Google Cloud 建立的 OAuth 用戶端存取 Drive，不經過其他服務。請用要存放音樂的 Google 帳號操作：', { siteName: siteName() })}</p>
    <ol class="steps">
      <li>${tr('{cloud}（或選一個現有的），然後{enable}。', { cloud: cloud('projectcreate', tr('建立 Google Cloud 專案')), enable: cloud('apis/library/drive.googleapis.com', tr('啟用 Google Drive API')) })}</li>
      <li>${tr('到 {cloud} 按「開始」：應用程式名稱填 {siteName}，填支援與聯絡信箱，目標對象選「外部」。', { cloud: cloud('auth/overview', 'Google Auth Platform'), siteName: siteName() })}</li>
      <li>${tr('到{cloud}按「發布應用程式」改為正式版。若停在「測試中」，要把自己的帳號加為測試使用者，而且授權每 7 天就失效。', { cloud: cloud('auth/audience', tr('「目標對象」')) })}</li>
      <li>${tr('到{cloud}：應用程式類型選「網頁應用程式」，在「已授權的重新導向 URI」新增下面這個網址。', { cloud: cloud('auth/clients/create', tr('「用戶端」建立用戶端')) })}</li>
      <li>${tr('按「建立」後，用戶端密鑰只會顯示這一次：按「下載 JSON」，在下面選擇這個檔案；或複製用戶端 ID 與密鑰貼上。')}</li>
    </ol>
    <div class="field"><span>${tr('重新導向 URI')}</span>
      <div class="inline-form"><input readonly value=${status.redirect_uri} onFocus=${(e) => e.target.select()} />
        <button type="button" class="btn tonal" onClick=${copy}><${Icon} name="copy" />${tr('複製')}</button></div></div>
    ${status.paste && html`<p class="hint">${tr('這台的公開網址不是 https 網域，Google 不會把瀏覽器導回這裡，所以用 localhost：連線時，授權後瀏覽器會停在一個打不開的頁面，把那個網址貼回 {siteName} 就完成了。之後設好 https 網域、改了公開網址（kanade-manager config），要在用戶端加上新的重新導向 URI。', { siteName: siteName() })}</p>`}
    <form id="client-form" onSubmit=${save}>
      <div class="field"><span>${tr('下載的 JSON 檔')}</span>
        <${FilePick} label=${tr('選擇 JSON 檔')} icon="upload" accept=".json,application/json" onPick=${pick} chosen=${jsonName} /></div>
      <label class="field"><span>${tr('用戶端 ID')}</span><input value=${id} autocomplete="off" spellcheck="false" placeholder="….apps.googleusercontent.com"
        onInput=${(e) => setId(e.target.value)} /></label>
      <label class="field"><span>${tr('用戶端密鑰')}</span><input type="password" value=${secret} autocomplete="off" onInput=${(e) => setSecret(e.target.value)} /></label>
      ${status.connected && html`<p class="hint">${tr('換成另一個用戶端後，要重新連線 Google Drive。')}</p>`}
      <${ErrorBox} error=${error} />
    </form>
  <//>`;
}

// PasteConnect: connecting where Google cannot send the browser back to Kanade (no https domain):
// Google's page in another tab, then the address the browser ends on, pasted here.
function PasteConnect({ close, onDone }) {
  const [authURL, setAuthURL] = useState(null);
  const [pasted, setPasted] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  useEffect(() => {
    post('/drive/auth', {}).then((r) => setAuthURL(r.url), setError);
  }, []);
  const submit = async (e) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      await post('/drive/auth/paste', { url: pasted.trim() });
      toast(tr('已連線 Google Drive'));
      onDone();
      close();
    } catch (err) {
      setError(err);
      setBusy(false);
    }
  };
  return html`<${Dialog} title=${tr('連線 Google Drive')} onClose=${close} actions=${html`
      <button class="btn text" onClick=${close}>${tr('取消')}</button>
      <button type="submit" form="paste-form" class="btn filled" disabled=${busy || !/[?&]state=/.test(pasted)}>${busy ? tr('連線中…') : tr('完成連線')}</button>`}>
    <ol class="steps">
      <li>${tr('{link}（新分頁），選擇要存放音樂的帳號，允許存取 Google Drive。{unverified}', { link: authURL ? outLink(authURL, tr('開啟 Google 授權頁')) : tr('準備授權頁…'), unverified: unverified() })}</li>
      <li>${tr('允許後，瀏覽器會打開一個無法連線的 localhost 頁面，這是正常的：複製網址列裡的整個網址。')}</li>
      <li>${tr('貼在下面，按「完成連線」。')}</li>
    </ol>
    <form id="paste-form" onSubmit=${submit}>
      <label class="field"><span>${tr('授權後的網址')}</span>
        <textarea class="paste-box" rows="3" value=${pasted} placeholder="http://localhost/oauth/google/callback?state=…&code=…"
          onInput=${(e) => setPasted(e.target.value)}></textarea></label>
      <${ErrorBox} error=${error} />
    </form>
  <//>`;
}

// Settings shows once its first reads are done (each waits at most ten seconds), all at once and in
// a fixed order: the Drive connection decides whether the sync and inbox sections are there, so no
// section appears above one already shown. A read that failed shows its error in its section.
// Settings are two levels (review 2.11): a list of the sections, one's own preferences apart from
// running the server, and a page for each. #/settings?s=<id> is a section's page.
const groups = words([
  ['playback', '播放##about', '循環、音效、省流模式、人聲偵測', 'play'],
  ['look', '外觀', '語言、介面風格、配色、網站名稱', 'contrast'],
  ['linked', '連結的帳號', 'Discord 狀態、Bangumi 帳號', 'link'],
  ['account', '帳號', '登入中的裝置、通行金鑰、登出', 'key'],
  ['storage', '音樂存放', '儲存位置、Google Drive、備份', 'folder'],
  ['service', '下載與服務', '下載、服務狀態、磁碟與快取', 'download'],
]);
const mine = ['playback', 'look', 'linked', 'account'];

export function Settings({ onLogout, section }) {
  // Back from linking Discord or Bangumi with an address of before (review 2.11): their section.
  const q = parseHash().query;
  const id = groups.some(([k]) => k === section) ? section : q.get('discord') || q.get('bangumi') ? 'linked' : '';
  return id ? html`<${SettingsSection} id=${id} onLogout=${onLogout} />` : html`<${SettingsList} />`;
}

function SettingsList() {
  const lobes = [9, 4, 6, 5, 8];
  const row = ([id, label, sub, icon], i) => html`<li key=${id}><a class="row" href=${href('settings?s=' + id)}>
    <span class="avatar"><${Shape} lobes=${lobes[i % lobes.length]} depth=${0.08} /><${Icon} name=${icon} /></span>
    <span class="grow track-text"><span class="title">${label}</span><span class="sub">${sub}</span></span>
    <${Icon} name="right" /></a></li>`;
  return html`<section>
    <h1 class="page-title">${tr('設定')}</h1>
    <h2 class="section-title">${tr('我的偏好')}</h2>
    <ul class="list settings-list">${groups.filter(([k]) => mine.includes(k)).map(row)}</ul>
    <h2 class="section-title">${tr('伺服器管理')}</h2>
    <ul class="list settings-list">${groups.filter(([k]) => !mine.includes(k)).map(row)}</ul>
  </section>`;
}

function SettingsSection({ id, onLogout }) {
  const label = groups.find(([k]) => k === id)[1];
  usePageTitle(label);
  // All is read at once, in one round: the Drive sync's state too, used when Drive is connected (a
  // second round made the wait long enough for the spinner to flicker), and the linked accounts, so
  // Discord's answer does not push Bangumi's down (review 3.2).
  const first = useLoad(async () => {
    // The vocal detection and the loudness too, on the playback page: shown later, they pushed down
    // what is below them, as the place gone back to (review 2026-12-12).
    const [status, drive, passkeys, sessions, conf, named, storage, synced, discord, bangumi, vocals, loudness] = await Promise.all([read('/status'),
      read('/drive'), read('/passkeys'), read('/sessions'), read('/settings'), read('/site'), read('/storage'), read('/drive/sync'),
      ...(id === 'linked' ? [read('/discord'), read('/bangumi/account')] : [null, null]),
      ...(id === 'playback' ? [read('/vocals'), read('/loudness/scan')] : [])]);
    const sync = drive.data && drive.data.status.connected ? synced : null;
    return { status, drive, passkeys, sessions, conf, sync, named, storage, discord, bangumi, vocals, loudness };
  }, [id]);
  const head = html`<${PageTitle} up=${['settings', tr('設定')]}>${label}<//>`;
  if (!first.data) return html`<section>${head}<${Spinner} /></section>`;
  return html`<section class="settings">${head}<${SettingsPage} first=${first.data} onLogout=${onLogout} section=${id} /></section>`;
}

function SettingsPage({ first, onLogout, section }) {
  const status = useSection('/status', first.status);
  const drive = useSection('/drive', first.drive);
  const conf = useSection('/settings', first.conf);
  const logout = async () => {
    resetPlayer(true, true); // stop and report the playback while the login still works (review #14)
    await preloadLetGo(); // and let go of what the server preloads for it (review #240)
    await post('/logout').catch(() => {});
    onLogout();
  };
  const d = drive.data;
  const st = status.data;
  const pages = {
    storage: () => html`
      <h2 class="section-title">${tr('儲存位置')}</h2>
      <${StorageLocations} first=${first.storage} />
      <h2 class="section-title" id="drive-settings">Google Drive</h2>
      <${Drive} drive=${drive} />
      ${d && d.status.connected && html`<${DriveSync} first=${first.sync} conf=${conf} />`}
      <${Backups} />`,
    playback: () => html`
      <${PlaybackSettings} />
      <${VocalSettings} first=${first.vocals} />
      <${DevicesSettings} />
      <h2 class="section-title">${tr('音效')}</h2>
      <div class="card pad"><${EffectsPanel} first=${first.loudness} /></div>
      <${StatsTimeZone} />`,
    look: () => html`
      <${Appearance} />
      <${SiteSettings} first=${first.named} />`,
    linked: () => html`
      <${DiscordSettings} first=${first.discord && first.discord.data} />
      <${BangumiAccount} first=${first.bangumi && first.bangumi.data} />`,
    service: () => html`
      <${DownloadSettings} conf=${conf} />
      <h2 class="section-title">${tr('服務')}</h2>
      <div class="card pad">
        <${ErrorBox} error=${status.error} onRetry=${status.reload} />
        ${st && html`<div class="sub">${tr('Kanade 版本：{version}（{link}）', { version: st.version || tr('未知'), link: html`<a class="link" href="https://github.com/HHim8826/kanade/releases" target="_blank" rel="noopener">${tr('發佈紀錄')}</a>` })}</div>
          <div class="sub">${tr('下載器（aria2）：{x}', { x: st.aria2_ready ? tr('運作中') : tr('未就緒') })}</div>
          <div class="sub">${tr('格式轉換與 CUE 分軌（FFmpeg）：{x}', { x: st.ffmpeg ? tr('可用') : tr('未安裝') })}</div>
          ${st.disk && html`<div class=${'sub' + (st.disk.low ? ' state-failed' : '')}>${tr('磁碟：剩 {free_bytes}（保留 {reserve_bytes}）{x}', { free_bytes: fmtBytes(st.disk.free_bytes), reserve_bytes: fmtBytes(st.disk.reserve_bytes), x: st.disk.low ? tr('，空間不足') : '' })}</div>`}
          <div class="sub">${tr('已運行 {hours} 小時 {minutes} 分', { hours: Math.floor(st.uptime_seconds / 3600), minutes: Math.floor((st.uptime_seconds % 3600) / 60) })}</div>`}
      </div>
      <${StorageSettings} conf=${conf} status=${st} />`,
    account: () => html`
      <h2 class="section-title">${tr('登入##about')}</h2>
      <${Logins} first=${first.sessions} onLogout=${onLogout} />
      <${Passkeys} first=${first.passkeys} />
      <div class="actions"><button class="btn outlined" onClick=${logout}><${Icon} name="logout" />${tr('登出')}</button></div>`,
  };
  return html`<div class="settings-group">${pages[section]()}</div>`;
}
