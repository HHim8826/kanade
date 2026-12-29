import { useEffect, useRef, useState } from '../../vendor/hooks.module.js';
import { get, post } from '../api.js';
import { BANDS, MAX_DB, PRESETS, TARGETS, boost as boostOf, effects, presetOf, setEffects } from '../effects.js';
import { tr } from '../i18n.js';
import { errorSaid } from '../reasons.js';
import { driveOnly } from '../places.js';
import { useStore } from '../store.js';
import { Dialog, ErrorBox, Tip, Toggle, fmtBytes, html, radioKeys, rove, showDialog, toast } from '../ui.js';

// The sound effects' controls (reviews #136, #139), in the settings and from now playing.

const fmtHz = (f) => (f >= 1000 ? `${f / 1000}k` : String(f));
const fmtDb = (g) => (g > 0 ? `+${g}` : String(g));
// fill colors the track from 0 dB, its middle, to the value.
const fill = (g) => {
  const at = ((g + MAX_DB) / (2 * MAX_DB)) * 100;
  return { '--lo': `${Math.min(50, at)}%`, '--hi': `${Math.max(50, at)}%` };
};

export function showEffects() {
  showDialog((close) => html`<${Dialog} title=${tr('音效')} onClose=${close} actions=${html`<button class="btn filled" onClick=${close}>${tr('完成')}</button>`}>
    <${EffectsPanel} />
  <//>`);
}

// first is the page's first read of the loudness analysis ({ data } or { error }), if it made one.
export function EffectsPanel({ first }) {
  const e = useStore(effects);
  const [naming, setNaming] = useState(null); // the name a curve is being saved under
  const pick = (key) => {
    const built = PRESETS.find(([k]) => k === key);
    const gains = built ? built[2].slice() : e.customs[key.slice('custom:'.length)].slice();
    setEffects({ preset: key, gains });
  };
  const setBand = (i, v) => {
    const gains = e.gains.slice();
    gains[i] = v;
    setEffects({ gains, preset: presetOf(gains, e.customs) });
  };
  const save = (ev) => {
    ev.preventDefault();
    const name = naming.trim();
    if (!name) return;
    setEffects({ customs: { ...e.customs, [name]: e.gains.slice() }, preset: 'custom:' + name });
    setNaming(null);
    toast(tr('已儲存「{name}」', { name }));
  };
  const remove = (name) => {
    const customs = { ...e.customs };
    delete customs[name];
    setEffects({ customs, preset: presetOf(e.gains, customs) });
  };
  const custom = e.preset.startsWith('custom:') ? e.preset.slice('custom:'.length) : '';
  const boost = boostOf(e.gains);
  const shaped = e.eq && e.gains.some((g) => g !== 0); // the equalizer has a curve to apply
  const presetTab = rove([...PRESETS.map(([k]) => k), ...Object.keys(e.customs).map((n) => 'custom:' + n)], e.preset);
  const choice = (key, label) => html`<button key=${key} type="button" class="choice" role="radio" aria-checked=${e.preset === key}
    tabindex=${presetTab(key)} disabled=${!e.eq} onClick=${() => pick(key)}>${label}</button>`;
  const pickChoice = (label, list, value, set, tip) => {
    const tab = rove(list.map(([k]) => k), value);
    return html`<div class="setting"><${Tip} className="sub tip-line" tip=${tip}>${label}<//>
    <div class="choices" role="radiogroup" aria-label=${label} onKeyDown=${radioKeys}>
      ${list.map(([k, text]) => html`<button key=${k} type="button" class="choice" role="radio" aria-checked=${value === k} tabindex=${tab(k)}
        onClick=${() => set(k)}>${text}</button>`)}
    </div></div>`;
  };
  return html`<div class="effects">
    ${e.unsupported && html`<div class="error-box" role="alert"><span>${tr('這個瀏覽器無法處理音效；播放照常，不受影響。')}</span></div>`}
    ${e.suspended && html`<p class="hint">${tr('瀏覽器暫停了音效處理，點一下畫面或按任一鍵就會恢復。')}</p>`}
    ${pickChoice(tr('音量平衡'), [['off', tr('關閉##off')], ['track', tr('曲目平衡')], ['album', tr('專輯平衡')]], e.balance, (k) => setEffects({ balance: k }),
      tr('曲目平衡把每首歌調到差不多響，適合跨專輯隨機播放；專輯平衡讓同一張專輯用同一個音量，保留曲目間原本的強弱。只在播放時調整，不改動音檔。'))}
    ${e.balance !== 'off' && pickChoice(tr('目標響度'), TARGETS, e.target, (k) => setEffects({ target: k }),
      shaped ? '' : tr('只能把較大聲的歌調小，比目標小聲的歌維持原音量；均衡器設了曲線時才會一併調大。'))}
    <${Measured} first=${first} />
    <hr class="divider" />
    <${Toggle} label=${tr('均衡器')} sub=${tr('10 段，各 ±{MAX_DB} dB。只在這台裝置播放時處理，不改動音檔；關閉或曲線平直時聲音完全不經處理。', { MAX_DB })}
      checked=${e.eq} disabled=${e.unsupported} onChange=${(on) => setEffects({ eq: on })} />
    <div class=${'eq' + (e.eq ? '' : ' off')}>
      <div class="choices" role="radiogroup" aria-label=${tr('預設曲線')} onKeyDown=${radioKeys}>
        ${PRESETS.map(([k, label]) => choice(k, label))}
        ${Object.keys(e.customs).map((n) => choice('custom:' + n, n))}
        ${e.preset === '' && html`<span class="choice ghost" aria-current="true">${tr('自訂（未儲存）')}</span>`}
      </div>
      <div class="eq-bands">
        ${BANDS.map((f, i) => html`<label key=${f} class="eq-band">
          <span class="eq-val">${fmtDb(e.gains[i])}</span>
          <input type="range" min=${-MAX_DB} max=${MAX_DB} step="0.5" value=${e.gains[i]} disabled=${!e.eq} style=${fill(e.gains[i])}
            aria-label=${`${fmtHz(f)}Hz`} aria-valuetext=${`${fmtDb(e.gains[i])} dB`} onInput=${(ev) => setBand(i, parseFloat(ev.target.value))} />
          <span class="eq-hz">${fmtHz(f)}</span>
        </label>`)}
      </div>
      ${boost > 0 && html`<p class="hint tight">${tr('曲線最多增強 {boost} dB（相鄰頻段會疊加），已把整體降低同樣多，避免破音。', { boost })}</p>`}
      ${naming === null
        ? html`<div class="actions">
            <button class="btn text" disabled=${!e.eq || e.gains.every((g) => g === 0)} onClick=${() => setEffects({ gains: PRESETS[0][2].slice(), preset: 'flat' })}>${tr('歸零')}</button>
            <button class="btn text" disabled=${!e.eq} onClick=${() => setNaming(custom)}>${tr('另存為預設…')}</button>
            ${custom && html`<button class="btn text danger-text" disabled=${!e.eq} onClick=${() => remove(custom)}>${tr('刪除「{custom}」', { custom })}</button>`}
          </div>`
        : html`<form class="actions eq-save" onSubmit=${save}>
            <input aria-label=${tr('預設名稱')} placeholder=${tr('預設名稱')} value=${naming} maxLength="20" onInput=${(ev) => setNaming(ev.target.value)} autoFocus />
            <button class="btn tonal" type="submit" disabled=${!naming.trim()}>${tr('儲存')}</button>
            <button class="btn text" type="button" onClick=${() => setNaming(null)}>${tr('取消')}</button>
          </form>`}
    </div>
  </div>`;
}

// Measured is how much of the library the server has measured for the balance, with the scan that
// measures the rest: by itself once the balance is on, until it is stopped here (which lasts), or
// once more for the files that failed (review #155).
function Measured({ first }) {
  const [st, setSt] = useState(first ? first.data || null : null);
  const [error, setError] = useState(first ? first.error || null : null);
  const load = () => get('/loudness/scan').then((v) => { setSt(v); setError(null); }, setError);
  const loaded = useRef(!!first);
  useEffect(() => {
    if (!loaded.current) load();
    loaded.current = false;
    const t = setInterval(() => document.visibilityState === 'visible' && load(), st && st.scan.running ? 3000 : 30000);
    return () => clearInterval(t);
  }, [st && st.scan.running]);
  const act = (body) => post('/loudness/scan', body).then((v) => setSt(v), (err) => toast(err.message, 'error'));
  if (error && !st) return html`<${ErrorBox} error=${error} onRetry=${load} />`;
  if (!st) return null;
  const { status: s, scan } = st;
  if (!st.available) return html`<p class="hint">${tr('伺服器沒有安裝 FFmpeg，無法分析歌曲的響度；裝好之後就會開始。')}</p>`;
  const left = s.files - s.measured - s.failed;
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
  }[scan.reason] || errorSaid(scan);
  return html`${error && html`<${ErrorBox} error=${error} onRetry=${load} />`}<div class="measured">
    <${Tip} as="span" className="sub tip-line" tip=${left > 0 ? tr('分析從{x}逐首讀取還沒分析的歌（約 {pending_bytes}），只讀不存。', { x: driveOnly() ? ' Google Drive ' : tr('歌曲所在的位置'), pending_bytes: fmtBytes(s.pending_bytes) }) : ''}>${tr('已分析 {measured}／{files} 首{done}{failed}', { measured: s.measured, files: s.files, done: scan.running ? tr('，正在分析（這次 {done} 首）…', { done: scan.done }) : left > 0 ? tr('，還有 {left} 首', { left }) : '', failed: s.failed ? tr('；{failed} 首無法分析', { failed: s.failed }) : '' })}<//>
    ${scan.running
      ? html`<button class="btn text" onClick=${() => act({ auto: false })}>${tr('停止')}</button>`
      : html`${left > 0 && html`<button class="btn text" onClick=${() => act({ auto: true })}>${st.auto === '' ? tr('開始分析') : tr('繼續分析')}</button>`}
          ${s.failed > 0 && html`<button class="btn text" onClick=${() => act({ run: true, failed: true })}>${tr('重試無法分析的')}</button>`}`}
    ${!scan.running && left > 0 && st.auto === 'off' && html`<p class="hint tight">${tr('自動分析已停止。')}</p>`}
    ${why && html`<p class="hint tight">${why}</p>`}
  </div>`;
}
