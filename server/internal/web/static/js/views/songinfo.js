import { useEffect, useState } from '../../vendor/hooks.module.js';
import { get } from '../api.js';
import { balanceDb, effects } from '../effects.js';
import { fmtMoment, tr, words } from '../i18n.js';
import { errorSaid } from '../reasons.js';
import { href } from '../router.js';
import { useStore } from '../store.js';
import { Dialog, ErrorBox, Spinner, fmtBytes, fmtQuality, fmtTime, html, showDialog } from '../ui.js';
import { vocalsDialog } from './vocals.js';
import { useNames } from './works.js';

// A song's info card: everything known of it and done with it, in one place — how it counts for
// shuffling (its voice), what it is and where it is filed, its files and how they came, what of it
// is kept to play at once, and its plays. Opened from a song's menu, or the player's.

export function songInfo(item) {
  showDialog((close) => html`<${Dialog} title=${tr('歌曲資訊：{title}', { title: item.title })} onClose=${close} wide
    actions=${html`<button class="btn text" onClick=${close}>${tr('關閉')}</button>`}>
    <${SongInfo} trackId=${item.trackId} onAway=${close} />
  <//>`);
}

const pct = (v) => `${Math.round(v * 100)}%`;
const day = (ms) => (ms ? fmtMoment(ms, { year: 'numeric', month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' }) : '');
const CLASSES = words({ yes: '有人聲', no: '純伴奏', maybe: '不確定', talk: '說話（廣播劇、談話）', acappella: '清唱', '': '還沒分析' });
const BY = words({
  user: '手動標記', title: '標題或版本說明（伴奏版或清唱版）', model: '模型分數對照門檻', twin: '模型不確定；同一張專輯有它的伴奏版',
  lyrics: '模型不確定；有歌詞', album: '模型不確定；跟著同一張專輯的多數',
});
const ROLES = words({ artist: '歌手', voice: '配音', composer: '作曲', lyricist: '作詞', arranger: '編曲' });
const ORIGINS = words({ local: '從資料夾匯入', download: '下載', upload: '上傳' });
const LYRICS = words({ embedded: '音檔內嵌', lrc: '一起匯入的 LRC 檔', manual: '手動輸入', lrclib: 'LRCLIB 線上歌詞' });
const STATES = words({ verified: '', missing: '在原位置找不到', uploading: '上傳中' });

// SongInfo loads and shows song trackId's info; onAway is called before a link leaves for another page.
function SongInfo({ trackId, onAway }) {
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
  return html`<section><h3>${tr('人聲')}</h3><dl class="facts">
    ${Row(tr('判定'), spoken ? tr('廣播劇與談話不分析') : CLASSES[v.class])}
    ${Row(tr('依據'), !spoken && BY[v.by])}
    ${Row(v.earlier ? tr('有人聲的機率（舊模型，待重新分析）') : tr('有人聲的機率'), v.voice != null && tr('{pct}（{pct2} 的片段聽得到人聲）', { pct: pct(v.voice), pct2: pct(v.share) }))}
    ${Row(tr('像說話'), v.talk != null && tr('{pct} 的片段（說話機率平均 {pct2}）', { pct: pct(v.talk), pct2: pct(v.speech) }))}
    ${Row(tr('無法分析'), errorSaid(v))}
  </dl>
  ${!spoken && html`<button class="btn text" onClick=${() => vocalsDialog({ trackId: info.id, title: info.title }, onChanged)}>${tr('更改判定…')}</button>`}
  </section>`;
}

function Song({ info, onAway }) {
  const byRole = {};
  for (const c of info.credits || []) (byRole[c.role] = byRole[c.role] || []).push(c.credited_as ? tr('{name}（{credited_as}）', { name: c.name, credited_as: c.credited_as }) : c.name);
  const link = (path, text) => html`<a href=${href(path)} onClick=${onAway}>${text}</a>`;
  return html`<section><h3>${tr('曲目')}</h3><dl class="facts">
    ${Row(tr('標題'), info.title, 'break')}
    ${Row(tr('歌手（標籤）'), info.artist, 'break')}
    ${Object.keys(ROLES).map((r) => byRole[r] && Row(ROLES[r], byRole[r].join(tr('、')), 'break'))}
    ${Row(tr('也叫'), (info.aliases || []).join(tr('、')), 'break')}
    ${Row(tr('版本說明'), info.version)}
    ${Row(tr('類型'), info.kind === 'spoken' ? tr('廣播劇、談話') : tr('音樂'))}
    ${Row(tr('版本##song'), { instrumental: tr('伴奏版'), short: tr('短版（TV size）'), acappella: tr('清唱版（A Cappella）') }[info.variant])}
    ${Row(tr('收錄'), info.entries.length > 0 && html`${info.entries.map((e, i) => html`${i ? tr('、') : ''}${link('album/' + e.album_id, e.album)}${e.track_no ? e.disc_no > 1 ? tr('（第 {disc} 片第 {track} 首）', { disc: e.disc_no, track: e.track_no }) : tr('（第 {track} 首）', { track: e.track_no }) : ''}`)}`, 'break')}
    ${Row(tr('作品'), info.works.length > 0 && html`${info.works.map((w, i) => html`${i ? tr('、') : ''}${link('work/' + w.id, w.name)}${w.use ? tr('（{use}）', { use: useNames[w.use] || w.use }) : w.album ? tr('（專輯的作品）') : ''}`)}`, 'break')}
    ${Row(tr('分類'), info.categories.map((c) => c.name).join(tr('、')))}
    ${Row('MusicBrainz', info.mb_recording, 'break mono')}
    ${Row(tr('加入時間'), day(info.created_at))}
    ${Row(tr('最後修改'), info.updated_at !== info.created_at && day(info.updated_at))}
  </dl></section>`;
}

// Playing is what of the song is kept to play at once, and how the volume balance treats it.
function Playing({ info }) {
  const balance = useStore(effects, (s) => s.balance), target = useStore(effects, (s) => s.target);
  const f = info.files.find((x) => x.playing) || info.files[0];
  if (!f) return '';
  const l = f.loudness;
  let gain = '';
  if (balance === 'off') gain = tr('音量平衡關閉');
  else if (l && l.lufs != null) {
    const db = balanceDb(l, target);
    gain = tr('{gain} dB（目標 {target} LUFS{album}）', { gain: (db > 0 ? '+' : db < 0 ? '−' : '') + Math.abs(db).toFixed(1), target, album: balance === 'album' ? tr('；依專輯平衡時以整張專輯的響度為準') : '' });
  }
  const local = f.place && f.place.kind === 'local';
  return html`<section><h3>${tr('播放##about')}</h3><dl class="facts">
    ${Row(tr('響度'), l ? (l.lufs != null ? tr('{lufs} LUFS，峰值 {peak} dBFS', { lufs: l.lufs.toFixed(1), peak: l.peak.toFixed(1) }) : tr('無法測量：{error}', { error: errorSaid(l) })) : tr('還沒測量'))}
    ${Row(tr('音量平衡'), gain)}
    ${Row(tr('播放快取'), local ? tr('在這台伺服器上，不需要快取') : f.cached ? tr('整首已在快取') : tr('沒有（播放時再讀）'))}
    ${Row(tr('開頭預熱'), !local && (f.start ? tr('已讀好開頭，點了馬上播') : tr('沒有')))}
    ${Row(tr('省流版'), f.lite ? tr('已轉好') : tr('還沒轉（省流模式第一次播放時轉）'))}
  </dl></section>`;
}

function File({ f, n }) {
  const where = f.place ? `${f.place.name}${f.path ? tr('：{path}', { path: f.path }) : ''}` : f.path;
  const o = f.origin;
  return html`<section><h3>${!n ? tr('檔案') : f.playing ? tr('檔案 {n}（播放這個）', { n }) : tr('檔案 {n}', { n })}</h3><dl class="facts">
    ${Row(tr('格式'), `${fmtQuality(f)}${f.codec && f.codec !== f.format ? tr('（{codec}）', { codec: f.codec }) : ''}`)}
    ${Row(tr('取樣率'), f.sample_rate && `${f.sample_rate / 1000} kHz${f.bit_depth ? tr('，{bit_depth} bit', { bit_depth: f.bit_depth }) : ''}`)}
    ${Row(tr('位元率'), f.bitrate && `${Math.round(f.bitrate / 1000)} kbps`)}
    ${Row(tr('聲道'), f.channels && (f.channels === 1 ? tr('單聲道') : f.channels === 2 ? tr('立體聲') : tr('{channels} 聲道', { channels: f.channels })))}
    ${Row(tr('長度'), fmtTime(f.duration_ms))}
    ${Row(tr('大小'), fmtBytes(f.size))}
    ${Row(tr('狀態'), STATES[f.state] ?? f.state)}
    ${Row(tr('存放位置'), where, 'break')}
    ${Row(tr('來源'), o && tr('{kind}{source}，{at}{path}', { kind: ORIGINS[o.kind] || o.kind, source: o.source ? tr('「{source}」', { source: o.source }) : '', at: day(o.at), path: o.path ? tr('；{path}', { path: o.path }) : '' }), 'break')}
    ${Row(tr('加入時間'), day(f.added_at))}
    ${Row('SHA-256', f.sha256, 'break mono')}
  </dl></section>`;
}

function Mine({ info, onAway }) {
  const ly = info.lyrics;
  return html`<section><h3>${tr('你的紀錄')}</h3><dl class="facts">
    ${Row(tr('收藏'), info.favorite ? tr('已收藏') : tr('沒有'))}
    ${Row(tr('歌單'), info.playlists.length > 0 && html`${info.playlists.map((p, i) => html`${i ? tr('、') : ''}<a href=${href('playlist/' + p.id)} onClick=${onAway}>${p.name}</a>`)}`, 'break')}
    ${Row(tr('書籤'), info.bookmarks > 0 && tr('{bookmarks} 個', { bookmarks: info.bookmarks }))}
    ${Row(tr('播放次數'), tr('{plays} 次', { plays: info.plays }))}
    ${Row(tr('聆聽時間'), info.listened_ms > 0 && fmtTime(info.listened_ms))}
    ${Row(tr('最後播放'), day(info.last_played))}
    ${Row(tr('歌詞'), ly ? `${LYRICS[ly.source] || ly.source}${ly.synced ? tr('，有時間軸') : ''}` : tr('沒有'))}
  </dl></section>`;
}
