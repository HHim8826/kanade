import { useEffect, useState } from '../../vendor/hooks.module.js';
import { get } from '../api.js';
import { balanceDb, effects } from '../effects.js';
import { href } from '../router.js';
import { useStore } from '../store.js';
import { Dialog, ErrorBox, Spinner, fmtBytes, fmtQuality, fmtTime, html, showDialog } from '../ui.js';
import { vocalsDialog } from './vocals.js';
import { useNames } from './works.js';

// A song's info card: everything known of it and done with it, in one place — how it counts for
// shuffling (its voice), what it is and where it is filed, its files and how they came, what of it
// is kept to play at once, and its plays. Opened from a song's menu, or turned over on the player's
// cover.

export function songInfo(item) {
  showDialog((close) => html`<${Dialog} title=${`歌曲資訊：${item.title}`} onClose=${close} wide
    actions=${html`<button class="btn text" onClick=${close}>關閉</button>`}>
    <${SongInfo} trackId=${item.trackId} onAway=${close} />
  <//>`);
}

const pct = (v) => `${Math.round(v * 100)}%`;
const day = (ms) => (ms ? new Date(ms).toLocaleString('zh-TW', { year: 'numeric', month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit', hour12: false }) : '');
const CLASSES = { yes: '有人聲', no: '純伴奏', maybe: '不確定', talk: '說話（廣播劇、談話）', acappella: '清唱', '': '還沒分析' };
const BY = {
  user: '手動標記', title: '標題或版本說明（伴奏版或清唱版）', model: '模型分數對照門檻', twin: '模型不確定；同一張專輯有它的伴奏版',
  lyrics: '模型不確定；有歌詞', album: '模型不確定；跟著同一張專輯的多數',
};
const ROLES = { artist: '歌手', voice: '配音', composer: '作曲', lyricist: '作詞', arranger: '編曲' };
const ORIGINS = { local: '從資料夾匯入', download: '下載', upload: '上傳' };
const LYRICS = { embedded: '音檔內嵌', lrc: '一起匯入的 LRC 檔', manual: '手動輸入', lrclib: 'LRCLIB 線上歌詞' };
const STATES = { verified: '', missing: '在原位置找不到', uploading: '上傳中' };

// SongInfo loads and shows song trackId's info; onAway is called before a link leaves for another page.
export function SongInfo({ trackId, onAway }) {
  const [info, setInfo] = useState(null);
  const [error, setError] = useState(null);
  const [n, setN] = useState(0);
  useEffect(() => {
    setInfo(null);
    setError(null);
    get(`/tracks/${trackId}/info`).then(setInfo, setError);
  }, [trackId, n]);
  if (error) return html`<${ErrorBox} error=${error} onRetry=${() => setN(n + 1)} />`;
  if (!info) return html`<${Spinner} />`;
  return html`<div class="song-info">
    <${Voice} info=${info} onChanged=${() => setN(n + 1)} />
    <${Song} info=${info} onAway=${onAway} />
    <${Playing} info=${info} />
    ${info.files.map((f, i) => html`<${File} key=${f.id} f=${f} n=${info.files.length > 1 ? i + 1 : 0} />`)}
    <${Mine} info=${info} onAway=${onAway} />
  </div>`;
}

// Row is a fact; none when there is nothing to say (an empty or zero value).
const Row = (label, value, cls) => (value === '' || value === null || value === undefined || value === false || value === 0 ? '' : html`<dt>${label}</dt><dd class=${cls || ''}>${value}</dd>`);

function Voice({ info, onChanged }) {
  const v = info.vocals;
  if (!v) return '';
  const spoken = v.kind === 'spoken';
  return html`<section><h3>人聲</h3><dl class="facts">
    ${Row('判定', spoken ? '廣播劇與談話不分析' : CLASSES[v.class])}
    ${Row('依據', !spoken && BY[v.by])}
    ${Row(v.earlier ? '有人聲的機率（舊模型，待重新分析）' : '有人聲的機率', v.voice != null && `${pct(v.voice)}（${pct(v.share)} 的片段聽得到人聲）`)}
    ${Row('像說話', v.talk != null && `${pct(v.talk)} 的片段（說話機率平均 ${pct(v.speech)}）`)}
    ${Row('無法分析', v.error)}
  </dl>
  ${!spoken && html`<button class="btn text" onClick=${() => vocalsDialog({ trackId: info.id, title: info.title }, onChanged)}>更改判定…</button>`}
  </section>`;
}

function Song({ info, onAway }) {
  const byRole = {};
  for (const c of info.credits || []) (byRole[c.role] = byRole[c.role] || []).push(c.credited_as ? `${c.name}（${c.credited_as}）` : c.name);
  const link = (path, text) => html`<a href=${href(path)} onClick=${onAway}>${text}</a>`;
  return html`<section><h3>曲目</h3><dl class="facts">
    ${Row('標題', info.title, 'break')}
    ${Row('歌手（標籤）', info.artist, 'break')}
    ${Object.keys(ROLES).map((r) => byRole[r] && Row(ROLES[r], byRole[r].join('、'), 'break'))}
    ${Row('也叫', (info.aliases || []).join('、'), 'break')}
    ${Row('版本說明', info.version)}
    ${Row('類型', info.kind === 'spoken' ? '廣播劇、談話' : '音樂')}
    ${Row('版本', { instrumental: '伴奏版', short: '短版（TV size）', acappella: '清唱版（A Cappella）' }[info.variant])}
    ${Row('收錄', info.entries.length > 0 && html`${info.entries.map((e, i) => html`${i ? '、' : ''}${link('album/' + e.album_id, e.album)}${e.track_no ? `（${e.disc_no > 1 ? `第 ${e.disc_no} 片` : ''}第 ${e.track_no} 首）` : ''}`)}`, 'break')}
    ${Row('作品', info.works.length > 0 && html`${info.works.map((w, i) => html`${i ? '、' : ''}${link('work/' + w.id, w.name)}${w.use ? `（${useNames[w.use] || w.use}）` : w.album ? '（專輯的作品）' : ''}`)}`, 'break')}
    ${Row('分類', info.categories.map((c) => c.name).join('、'))}
    ${Row('MusicBrainz', info.mb_recording, 'break mono')}
    ${Row('加入時間', day(info.created_at))}
    ${Row('最後修改', info.updated_at !== info.created_at && day(info.updated_at))}
  </dl></section>`;
}

// Playing is what of the song is kept to play at once, and how the volume balance treats it.
function Playing({ info }) {
  const balance = useStore(effects, (s) => s.balance), target = useStore(effects, (s) => s.target);
  const f = info.files.find((x) => x.playing) || info.files[0];
  if (!f) return '';
  const l = f.loudness;
  let gain = '';
  if (balance === 'off') gain = '音量平衡關閉';
  else if (l && l.lufs != null) {
    const db = balanceDb(l, target);
    gain = `${db > 0 ? '+' : db < 0 ? '−' : ''}${Math.abs(db).toFixed(1)} dB（目標 ${target} LUFS${balance === 'album' ? '；依專輯平衡時以整張專輯的響度為準' : ''}）`;
  }
  const local = f.place && f.place.kind === 'local';
  return html`<section><h3>播放</h3><dl class="facts">
    ${Row('響度', l ? (l.lufs != null ? `${l.lufs.toFixed(1)} LUFS，峰值 ${l.peak.toFixed(1)} dBFS` : `無法測量：${l.error}`) : '還沒測量')}
    ${Row('音量平衡', gain)}
    ${Row('播放快取', local ? '在這台伺服器上，不需要快取' : f.cached ? '整首已在快取' : '沒有（播放時再讀）')}
    ${Row('開頭預熱', !local && (f.start ? '已讀好開頭，點了馬上播' : '沒有'))}
    ${Row('省流版', f.lite ? '已轉好' : '還沒轉（省流模式第一次播放時轉）')}
  </dl></section>`;
}

function File({ f, n }) {
  const where = f.place ? `${f.place.name}${f.path ? `：${f.path}` : ''}` : f.path;
  const o = f.origin;
  return html`<section><h3>${n ? `檔案 ${n}${f.playing ? '（播放這個）' : ''}` : '檔案'}</h3><dl class="facts">
    ${Row('格式', `${fmtQuality(f)}${f.codec && f.codec !== f.format ? `（${f.codec}）` : ''}`)}
    ${Row('取樣率', f.sample_rate && `${f.sample_rate / 1000} kHz${f.bit_depth ? `，${f.bit_depth} bit` : ''}`)}
    ${Row('位元率', f.bitrate && `${Math.round(f.bitrate / 1000)} kbps`)}
    ${Row('聲道', f.channels && (f.channels === 1 ? '單聲道' : f.channels === 2 ? '立體聲' : `${f.channels} 聲道`))}
    ${Row('長度', fmtTime(f.duration_ms))}
    ${Row('大小', fmtBytes(f.size))}
    ${Row('狀態', STATES[f.state] ?? f.state)}
    ${Row('存放位置', where, 'break')}
    ${Row('來源', o && `${ORIGINS[o.kind] || o.kind}${o.source ? `「${o.source}」` : ''}，${day(o.at)}${o.path ? `；${o.path}` : ''}`, 'break')}
    ${Row('加入時間', day(f.added_at))}
    ${Row('SHA-256', f.sha256, 'break mono')}
  </dl></section>`;
}

function Mine({ info, onAway }) {
  const ly = info.lyrics;
  return html`<section><h3>你的紀錄</h3><dl class="facts">
    ${Row('收藏', info.favorite ? '已收藏' : '沒有')}
    ${Row('歌單', info.playlists.length > 0 && html`${info.playlists.map((p, i) => html`${i ? '、' : ''}<a href=${href('playlist/' + p.id)} onClick=${onAway}>${p.name}</a>`)}`, 'break')}
    ${Row('書籤', info.bookmarks > 0 && `${info.bookmarks} 個`)}
    ${Row('播放次數', `${info.plays} 次`)}
    ${Row('聆聽時間', info.listened_ms > 0 && fmtTime(info.listened_ms))}
    ${Row('最後播放', day(info.last_played))}
    ${Row('歌詞', ly ? `${LYRICS[ly.source] || ly.source}${ly.synced ? '，有時間軸' : ''}` : '沒有')}
  </dl></section>`;
}
