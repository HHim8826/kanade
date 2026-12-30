import { useEffect, useLayoutEffect, useMemo, useRef, useState } from '../../vendor/hooks.module.js';
import { api, get } from '../api.js';
import { fmtDate, sentences, tr, words } from '../i18n.js';
import { fromTrack, playQueue } from '../player.js';
import { href, keepInAddress, parseHash } from '../router.js';
import { Cover, Dialog, Empty, ErrorBox, Icon, IconButton, Spinner, html, radioKeys, showDialog, toast, useLoad } from '../ui.js';
import { useRunner } from './organize.js';
import { showYearCard } from './yearcard.js';

// My listening (review #93): how long was listened each day of the year (a heat map), today, this
// week, month and year, what was listened to most, and when. Times are what was really heard; a
// play counts once it reaches the D9 threshold. Every number a chart shows is also in its table.

// The time zone days are counted in (review #117): the browser's, or one chosen in the settings,
// kept in this browser. A zone chosen before the setting had a mode stays chosen.
const TZ_KEY = 'kanade.statsTz', TZ_MODE_KEY = 'kanade.statsTzMode';
const browserTz = () => Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
const validTz = (z) => {
  try {
    new Intl.DateTimeFormat('en', { timeZone: z });
    return !!z;
  } catch {
    return false;
  }
};
export function tzSetting() {
  try {
    const zone = localStorage.getItem(TZ_KEY) || '';
    const mode = localStorage.getItem(TZ_MODE_KEY) || (zone ? 'manual' : 'auto');
    return { mode: mode === 'manual' ? 'manual' : 'auto', zone };
  } catch {
    return { mode: 'auto', zone: '' };
  }
}
function saveTzSetting({ mode, zone }) {
  try {
    localStorage.setItem(TZ_MODE_KEY, mode);
    localStorage.setItem(TZ_KEY, zone || '');
  } catch { /* the browser keeps nothing: the browser's zone then */ }
}
// statsTz is the zone days are counted in now; a zone this browser does not know falls back.
export function statsTz() {
  const s = tzSetting();
  return s.mode === 'manual' && validTz(s.zone) ? s.zone : browserTz();
}

// fmtDur says a listening time: 2 小時 5 分, 45 分, 30 秒.
export function fmtDur(ms) {
  if (!ms) return tr('0 分');
  if (ms < 60_000) return tr('{n} 秒', { n: Math.round(ms / 1000) });
  const min = Math.round(ms / 60_000);
  const h = Math.floor(min / 60), m = min % 60;
  return h ? (m ? tr('{h} 小時 {m} 分', { h, m }) : tr('{n} 小時', { n: h })) : tr('{n} 分##minutes', { n: m });
}
// Dates are calendar days (YYYY-MM-DD) of the time zone the server counted in; arithmetic on them
// uses UTC so the browser's own zone never shifts them.
const dayOf = (s) => new Date(s + 'T00:00:00Z');
const ymd = (d) => d.toISOString().slice(0, 10);
const addDays = (s, n) => { const d = dayOf(s); d.setUTCDate(d.getUTCDate() + n); return ymd(d); };
const day = (s, how) => fmtDate(dayOf(s), { timeZone: 'UTC', ...how });
const longDate = (s) => day(s, { year: 'numeric', month: 'long', day: 'numeric', weekday: 'short' });
// weekday names the i-th day of a week begun on Monday (1 January 2024 was one).
const weekday = (i, how) => day(`2024-01-0${i + 1}`, { weekday: how });
const shortDate = (s) => { const d = dayOf(s); return `${d.getUTCMonth() + 1}/${d.getUTCDate()}`; };
function todayIn(tz) {
  const p = Object.fromEntries(new Intl.DateTimeFormat('en-CA', { timeZone: tz, year: 'numeric', month: '2-digit', day: '2-digit' })
    .formatToParts(new Date()).map((x) => [x.type, x.value]));
  return `${p.year}-${p.month}-${p.day}`;
}

const kinds = words([['', '全部'], ['music', '音樂'], ['spoken', '廣播劇／談話']]);

// StatsTab is the listening tab of "my" page (review #190); the kind shown is in the address
// (#/me/stats?kind=music).
export function StatsTab() {
  const [kind, setKind] = useState(() => {
    const k = parseHash().query.get('kind') || '';
    return kinds.some(([x]) => x === k) ? k : '';
  });
  useEffect(() => keepInAddress('me/stats' + (kind ? '?kind=' + kind : '')), [kind]);
  const [tz] = useState(statsTz);
  const q = `tz=${encodeURIComponent(tz)}${kind ? '&kind=' + kind : ''}`;
  const today = todayIn(tz);
  const [rev, setRev] = useState(0);
  return html`<div class="stats">
    <div class="filter-row" role="group" aria-label=${tr('篩選')}>
      <nav class="seg" aria-label=${tr('類型')}>${kinds.map(([k, label]) => html`<button key=${k} class=${k === kind ? 'on' : ''}
        aria-pressed=${k === kind} onClick=${() => setKind(k)}>${label}</button>`)}</nav>
    </div>
    <${Overview} q=${q} rev=${rev} />
    <${Heatmap} q=${q} today=${today} rev=${rev} />
    <${Period} q=${q} today=${today} rev=${rev} />
    <${DataTools} q=${q} onCleared=${() => setRev(rev + 1)} />
  </div>`;
}

// useShown is a load that keeps showing its last answer while another (a kind, period or order
// chosen) is read, dimmed (refreshing): the charts stay where they are instead of going and coming
// back (review 3.2).
function useShown(load) {
  const last = useRef(null);
  if (load.data) last.current = load.data;
  else if (load.error) last.current = null;
  return { ...load, data: load.data || last.current };
}

// Overview: today, this week, month and year. Each tile has what is under the time from the start (in the new looks, two lines),
// so the answer does not push what is below down.
function Overview({ q, rev }) {
  const data = useShown(useLoad(() => get('/stats/summary?' + q), [q], rev, 'stats/summary?' + q));
  if (data.error) return html`<${ErrorBox} error=${data.error} onRetry=${data.reload} />`;
  const s = data.data;
  const tiles = [['today', tr('今天')], ['week', tr('本週')], ['month', tr('本月')], ['year', tr('今年')]];
  return html`<div class=${'stat-tiles' + (data.loading ? ' refreshing' : '')}>${tiles.map(([k, label]) => html`<div key=${k} class="stat-tile">
    <div class="label">${label}</div>
    <div class="value">${s ? fmtDur(s[k].ms) : '—'}</div>
    <div class="sub"><span>${s ? tr('有效播放 {plays} 次', { plays: s[k].plays }) : '\u00a0'}</span>${s && html`<i> · </i>`}<span>${s ? tr('{tracks} 首歌{active_days}', { tracks: s[k].tracks, active_days: k !== 'today' ? tr(' · {active_days} 天有聽', { active_days: s[k].active_days }) : '' }) : '\u00a0'}</span></div>
  </div>`)}</div>`;
}

// levels splits the days with listening into four steps: by quartile, so a few long days do not
// wash the rest out; with only a few days, by their share of the longest, which is always the top.
function levels(days) {
  const v = days.map((d) => d.ms).filter((x) => x > 0).sort((a, b) => a - b);
  if (v.length < 8) return (ms) => (ms <= 0 ? 0 : Math.max(1, Math.ceil((ms / v[v.length - 1]) * 4)));
  const at = (p) => v[Math.min(v.length - 1, Math.floor(p * v.length))];
  const cuts = [at(0.25), at(0.5), at(0.75)];
  return (ms) => (ms <= 0 ? 0 : ms <= cuts[0] ? 1 : ms <= cuts[1] ? 2 : ms <= cuts[2] ? 3 : 4);
}

// Heatmap shows a year of days, a week a column (Monday first); a day opens what was heard in it.
function Heatmap({ q, today, rev }) {
  const thisYear = Number(today.slice(0, 4));
  const [year, setYear] = useState(thisYear);
  const [picked, setPicked] = useState('');
  const [focus, setFocus] = useState('');
  const [tip, setTip] = useState(null);
  const [cell, setCell] = useState(12);
  const grid = useRef(null), area = useRef(null), tipBox = useRef(null);
  const data = useShown(useLoad(() => get(`/stats/days?year=${year}&${q}`), [year, q], rev, `stats/days?year=${year}&${q}`));
  const byDate = useMemo(() => Object.fromEntries((data.data ? data.data.days : []).map((d) => [d.date, d])), [data.data]);
  const level = useMemo(() => levels(data.data ? data.data.days : []), [data.data]);
  const first = `${year}-01-01`, last = `${year}-12-31`;
  const start = addDays(first, -((dayOf(first).getUTCDay() + 6) % 7));
  const weeks = [];
  for (let d = start; d <= last; d = addDays(d, 7)) weeks.push(d);
  const months = weeks.map((w, i) => {
    const m = [0, 1, 2, 3, 4, 5, 6].map((k) => addDays(w, k)).find((d) => d.slice(8) === '01' && d.slice(0, 4) === String(year));
    return m && i < weeks.length - 1 ? day(m, { month: 'short' }) : '';
  });
  // The day Tab reaches: the one focused last, when it is of this year (review #113).
  const current = focus && focus.startsWith(year + '-') ? focus : today.startsWith(String(year)) ? today : first;
  const toYear = (y) => { // the same day of the other year keeps the keyboard's way in
    setYear(y);
    setPicked('');
    setTip(null);
    if (focus) {
      const md = focus.slice(5), leap = (y % 4 === 0 && y % 100 !== 0) || y % 400 === 0;
      setFocus(`${y}-${md === '02-29' && !leap ? '02-28' : md}`);
    }
  };
  // The year fills the width there is, with square days of 12 to 24 px; a phone scrolls it (review
  // #118). Measured before the page is drawn, so the map does not grow under the eyes (review 3.2).
  useLayoutEffect(() => {
    const el = grid.current;
    if (!el) return;
    const fit = () => {
      const label = el.querySelector('.heat-day');
      const n = weeks.length, gap = 2;
      setCell(Math.max(12, Math.min(24, Math.floor((el.clientWidth - (label ? label.offsetWidth : 24) - gap * n) / n))));
    };
    fit();
    if (typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(fit);
    ro.observe(el);
    return () => ro.disconnect();
  }, [weeks.length]);
  useEffect(() => { // where the year does not fit (a phone), start at today's week, not January
    const el = grid.current, cell = el && el.querySelector(`[data-date="${current}"]`);
    if (cell && el.scrollWidth > el.clientWidth) el.scrollLeft = Math.max(0, cell.offsetLeft - el.clientWidth + 48);
  }, [!!data.data, year, cell]);
  // The day's tip sits outside the scrolling map, so neither scrolling nor its edges cut it: within
  // the section's width, above the day, or below it where the window has no room above (review #112).
  const place = (cell, d) => {
    const box = area.current.getBoundingClientRect(), r = cell.getBoundingClientRect(), view = grid.current.getBoundingClientRect();
    if (r.right < view.left || r.left > view.right) return setTip(null); // scrolled out of sight
    setTip({ d, x: r.left - box.left + r.width / 2, top: r.top - box.top, bottom: r.bottom - box.top, room: r.top });
  };
  const show = (e, d) => place(e.currentTarget, d);
  const follow = () => { // the map scrolled (by hand, or to a day the keyboard moved to): the tip follows its day
    const cell = tip && grid.current.querySelector(`[data-date="${tip.d}"]`);
    if (cell) place(cell, tip.d);
  };
  useLayoutEffect(() => {
    const el = tipBox.current;
    if (!el || !tip) return;
    const w = el.offsetWidth, h = el.offsetHeight;
    el.style.left = `${Math.max(0, Math.min(area.current.clientWidth - w, tip.x - w / 2))}px`;
    el.style.top = `${tip.room - h - 8 >= 0 ? tip.top - h - 8 : tip.bottom + 8}px`;
    el.style.visibility = 'visible';
  }, [tip]);
  const move = (e) => {
    const step = { ArrowLeft: -7, ArrowRight: 7, ArrowUp: -1, ArrowDown: 1 }[e.key];
    if (!step) return;
    e.preventDefault();
    const next = addDays(current, step);
    if (next < first || next > last) return;
    setFocus(next);
    requestAnimationFrame(() => {
      const el = grid.current && grid.current.querySelector(`[data-date="${next}"]`);
      if (el) el.focus();
    });
  };
  const total = data.data ? data.data.days.reduce((a, d) => a + d.ms, 0) : 0;
  return html`<section class="stats-section">
    <div class="section-head">
      <h2 class="section-title grow">${tr('每日聆聽')}</h2>
      <${IconButton} icon="back" label=${tr('前一年')} onClick=${() => toYear(year - 1)} />
      <span class="year">${year}</span>
      <${IconButton} icon="back" label=${tr('後一年')} className="flip" disabled=${year >= thisYear} onClick=${() => toYear(year + 1)} />
    </div>
    <div class="heat-line"><p class="sub">${sentences(data.data ? tr('{year} 年共聽了 {total}，{n} 天有聽。', { year, total: fmtDur(total), n: data.data.days.filter((d) => d.ms >= 60_000).length }) : '\u00a0',
      data.data && data.data.estimated_until && tr('{estimated_until} 以前的時間是從舊的播放紀錄推算的（每次播放從最後回報往前算），跨午夜的部分可能歸錯日子。', { estimated_until: data.data.estimated_until }))}</p>
      <button class="btn tonal" disabled=${!total} onClick=${() => showYearCard(year, q, today)}><${Icon} name="image" />${tr('{year} 年回顧圖卡', { year })}</button></div>
    ${data.error && html`<${ErrorBox} error=${data.error} onRetry=${data.reload} />`}
    <div class="heat-area" ref=${area}>
    <div class=${'heat-wrap' + (data.loading ? ' refreshing' : '')} ref=${grid} onScroll=${follow}>
      <div class="heat" role="group" aria-label=${tr('{year} 年每天的聆聽時間，用方向鍵換日子', { year })} onKeyDown=${move}
        style=${`--cell: ${cell}px; grid-template-columns: auto repeat(${weeks.length}, var(--cell))`}>
        <span aria-hidden="true"></span>${months.map((m, i) => html`<span key=${'m' + i} class="heat-month" aria-hidden="true">${m}</span>`)}
        ${[0, 1, 2, 3, 4, 5, 6].map((row) => html`
          <span key=${'w' + row} class="heat-day" aria-hidden="true">${row % 2 === 0 ? weekday(row, 'narrow') : ''}</span>
          ${weeks.map((wk) => {
            const d = addDays(wk, row);
            if (d < first || d > last) return html`<span key=${d} class="heat-pad" aria-hidden="true"></span>`;
            const t = byDate[d];
            const ms = t ? t.ms : 0;
            return html`<button key=${d} data-date=${d} class=${`heat-cell l${level(ms)}${d === picked ? ' picked' : ''}${d > today ? ' future' : ''}`}
              tabindex=${d === current ? 0 : -1} aria-label=${tr('{longDate}：{ms}{plays}', { longDate: longDate(d), ms: fmtDur(ms), plays: t ? tr('，有效播放 {plays} 次', { plays: t.plays }) : '' })}
              aria-pressed=${d === picked}
              onPointerEnter=${(e) => show(e, d)} onPointerLeave=${() => setTip(null)} onFocus=${(e) => { setFocus(d); show(e, d); }}
              onBlur=${() => setTip(null)} onClick=${() => setPicked(d === picked ? '' : d)}></button>`;
          })}`)}
      </div>
    </div>
      ${tip && html`<div class="chart-tip heat-tip" ref=${tipBox} role="status">
        <b>${fmtDur(byDate[tip.d] ? byDate[tip.d].ms : 0)}</b>
        <span>${longDate(tip.d)}${byDate[tip.d] ? tr(' · 有效播放 {plays} 次 · {tracks} 首', { plays: byDate[tip.d].plays, tracks: byDate[tip.d].tracks }) : ''}</span></div>`}
    </div>
    <div class="heat-legend sub" aria-hidden="true">${tr('少')}<span class="heat-cell l0"></span><span class="heat-cell l1"></span><span class="heat-cell l2"></span>
      <span class="heat-cell l3"></span><span class="heat-cell l4"></span>${tr('多')}<span class="grow"></span>${tr('點一天看當天聽了什麼')}</div>
    <details class="table-view"><summary>${tr('以表格檢視')}</summary>
      <table><thead><tr><th>${tr('日期')}</th><th>${tr('聆聽時間')}</th><th>${tr('有效播放')}</th><th>${tr('歌曲')}</th></tr></thead>
        <tbody>${(data.data ? data.data.days : []).map((d) => html`<tr key=${d.date}><td>${d.date}</td><td>${fmtDur(d.ms)}</td><td>${d.plays}</td><td>${d.tracks}</td></tr>`)}</tbody></table>
    </details>
    ${picked && html`<${DayDetail} date=${picked} q=${q} rev=${rev} onClose=${() => setPicked('')} />`}
  </section>`;
}

// DayDetail lists what was heard on a day.
function DayDetail({ date, q, rev, onClose }) {
  const data = useLoad(() => get(`/stats/day?date=${date}&${q}`), [date, q], rev);
  const [all, setAll] = useState(false);
  return html`<div class="day-detail card">
    <div class="section-head"><h3 class="grow">${longDate(date)}</h3><${IconButton} icon="close" label=${tr('關閉')} onClick=${onClose} /></div>
    ${data.loading && !data.data && html`<${Spinner} />`}
    ${data.error && html`<${ErrorBox} error=${data.error} onRetry=${data.reload} />`}
    ${data.data && (data.data.ms > 0 || data.data.plays > 0
      ? html`<p class="sub">${tr('聽了 {ms} · 有效播放 {plays} 次 · {tracks} 首歌', { ms: fmtDur(data.data.ms), plays: data.data.plays, tracks: data.data.tracks })}</p>
        <${RankList} items=${all ? data.data.songs : data.data.songs.slice(0, 10)} group="tracks" by="time" />
        ${!all && data.data.songs.length > 10 && html`<button class="btn text" onClick=${() => setAll(true)}>${tr('顯示全部 {n} 首', { n: data.data.songs.length })}</button>`}
        ${data.data.albums.length > 0 && html`<h4>${tr('專輯')}</h4><${RankList} items=${data.data.albums} group="albums" by="time" />`}`
      : html`<p class="sub">${tr('這天沒有聆聽紀錄。')}</p>`)}
  </div>`;
}

const presets = words([['7', '近 7 天'], ['30', '近 30 天'], ['90', '近 90 天'], ['year', '今年'], ['custom', '自訂']]);

// Period ranks and charts a stretch of days: the presets, or a range chosen (at most 400 days).
function Period({ q, today, rev }) {
  const [preset, setPreset] = useState('30');
  const [custom, setCustom] = useState({ from: addDays(today, -29), to: today });
  const range = preset === 'custom' ? custom : preset === 'year' ? { from: today.slice(0, 4) + '-01-01', to: today }
    : { from: addDays(today, 1 - Number(preset)), to: today };
  const bad = !range.from || !range.to || range.from > range.to || (dayOf(range.to) - dayOf(range.from)) / 86400000 >= 400;
  const rq = `${q}&from=${range.from}&to=${range.to}`;
  // The summary and the charts show together, once both are read, and the rankings under them only
  // then: a part coming in later would push the others down (review 3.2).
  const sum = useShown(useLoad(() => (bad ? Promise.resolve(null) : get('/stats/summary?' + rq)), [rq], rev, 'stats/summary?' + rq));
  const trends = useShown(useLoad(() => (bad ? Promise.resolve(null) : get('/stats/trends?' + rq)), [rq], rev, 'stats/trends?' + rq));
  const ready = (sum.data || sum.error) && (trends.data || trends.error);
  return html`<section class="stats-section">
    <div class="section-head"><h2 class="section-title grow">${tr('排行與趨勢')}</h2></div>
    <div class="filter-row" role="group" aria-label=${tr('期間')}>
      <nav class="seg" aria-label=${tr('期間')}>${presets.map(([k, label]) => html`<button key=${k} class=${k === preset ? 'on' : ''}
        aria-pressed=${k === preset} onClick=${() => setPreset(k)}>${label}</button>`)}</nav>
      ${preset === 'custom' && html`<span class="date-range">
        <input type="date" value=${custom.from} max=${today} aria-label=${tr('開始日期')} onChange=${(e) => setCustom({ ...custom, from: e.target.value })} />
        <span>${tr('～')}</span>
        <input type="date" value=${custom.to} max=${today} aria-label=${tr('結束日期')} onChange=${(e) => setCustom({ ...custom, to: e.target.value })} /></span>`}
    </div>
    ${bad ? html`<p class="hint warn-text">${tr('期間要從開始到結束，最長 400 天。')}</p>` : html`
      ${ready ? html`<${PeriodSummary} data=${sum} /><${Trends} data=${trends} />` : html`<div class="stats-wait"><${Spinner} /></div>`}
      <${Rankings} rq=${rq} rev=${rev} hold=${!ready} />`}
  </section>`;
}

function PeriodSummary({ data }) {
  const s = data.data && data.data.range;
  if (!s) return null;
  return html`<p class="period-line"><b>${fmtDur(s.ms)}</b><span class="sub">${tr('有效播放 {plays} 次 · {tracks} 首歌 · {albums} 張專輯 · {active_days} 天有聽', { plays: s.plays, tracks: s.tracks, albums: s.albums, active_days: s.active_days })}</span></p>`;
}

// niceMax rounds a maximum up to a clean scale: minutes up to two hours, then hours.
function niceMax(ms) {
  const steps = [5, 10, 15, 20, 30, 45, 60, 90, 120, 180, 240, 360, 480, 600, 720, 960, 1200, 1440].map((m) => m * 60_000);
  return steps.find((s) => s >= ms) || Math.ceil(ms / 3600000) * 3600000;
}
const axis = (ms) => (ms >= 3600000 ? tr('{n} 小時', { n: +(ms / 3600000).toFixed(1) }) : tr('{n} 分##minutes', { n: Math.round(ms / 60_000) }));

// Columns is a column chart of times: a column per item, its own tooltip on hover and focus, a
// clean scale, a few x labels, and a table of the same numbers. The columns are a list of one tab
// stop, the arrow keys going from one to the next and Home and End to the ends; they are not buttons,
// pressing one does nothing (review #267).
function Columns({ title, items, label = () => '', detail = () => '' }) {
  const [tip, setTip] = useState(null);
  const [at, setAt] = useState(0); // the column that is the tab stop
  const box = useRef(null);
  const top = niceMax(Math.max(...items.map((i) => i.ms), 1));
  const show = (e, i) => {
    const b = box.current.getBoundingClientRect(), r = e.currentTarget.getBoundingClientRect();
    setTip({ i, x: r.left - b.left + r.width / 2, y: r.top - b.top + r.height * (1 - items[i].ms / top) });
  };
  const cur = Math.min(at, items.length - 1);
  const move = (e) => {
    const to = { ArrowLeft: cur - 1, ArrowRight: cur + 1, Home: 0, End: items.length - 1 }[e.key];
    if (to === undefined) return;
    e.preventDefault();
    const col = box.current.querySelectorAll('.col')[Math.max(0, Math.min(items.length - 1, to))];
    if (col) col.focus();
  };
  return html`<figure class="colchart">
    <figcaption>${title}</figcaption>
    <div class="col-plot" ref=${box}>
      <div class="col-grid" aria-hidden="true">${[top, top / 2, 0].map((v) => html`<span key=${v}><i>${axis(v)}</i></span>`)}</div>
      <div class="col-bars" role="list" aria-label=${tr('{title}，用方向鍵移動', { title })} onKeyDown=${move}>${items.map((it, i) => html`<div key=${i}
        class="col" role="listitem" tabindex=${i === cur ? 0 : -1} aria-label=${tr('{name}：{ms}', { name: it.name, ms: fmtDur(it.ms) })}
        onPointerEnter=${(e) => show(e, i)} onPointerLeave=${() => setTip(null)} onFocus=${(e) => { setAt(i); show(e, i); }}
        onBlur=${() => setTip(null)}><span class="bar" style=${`height:${(it.ms / top) * 100}%`}></span></div>`)}</div>
      ${tip && html`<div class="chart-tip" style=${`left:${tip.x}px; top:${tip.y}px`} role="status">
        <b>${fmtDur(items[tip.i].ms)}</b><span>${items[tip.i].name}${detail(items[tip.i])}</span></div>`}
    </div>
    <div class="col-labels" aria-hidden="true">${items.map((it, i) => html`<span key=${i}>${label(it, i)}</span>`)}</div>
    <details class="table-view"><summary>${tr('以表格檢視')}</summary>
      <table><tbody>${items.map((it, i) => html`<tr key=${i}><td>${it.name}</td><td>${fmtDur(it.ms)}</td>${it.plays !== undefined && html`<td>${tr('{plays} 次', { plays: it.plays })}</td>`}</tr>`)}</tbody></table>
    </details>
  </figure>`;
}

function Trends({ data }) {
  if (data.error) return html`<${ErrorBox} error=${data.error} onRetry=${data.reload} />`;
  const t = data.data;
  const n = t.days.length;
  const every = n <= 10 ? 1 : n <= 31 ? 7 : n <= 92 ? 14 : 30;
  const days = t.days.map((d) => ({ ...d, name: longDate(d.date) }));
  const hours = t.hours.map((ms, h) => ({ name: `${h}:00–${h + 1}:00`, ms }));
  const week = t.weekdays.map((ms, i) => ({ name: weekday(i, 'long'), ms }));
  return html`<div class=${'trends' + (data.loading ? ' refreshing' : '')}>
    <div class="stat-tiles small">
      <div class="stat-tile"><div class="label">${tr('連續聆聽')}</div><div class="value">${tr('{streak} 天', { streak: t.streak })}</div><div class="sub">${tr('一天聽滿 1 分鐘算一天')}</div></div>
      <div class="stat-tile"><div class="label">${tr('最長連續')}</div><div class="value">${tr('{longest} 天', { longest: t.longest })}</div>
        <div class="sub">${t.longest_to ? tr('到 {date}', { date: day(t.longest_to, { year: 'numeric', month: 'long', day: 'numeric' }) }) : tr('還沒有紀錄')}</div></div>
      <div class="stat-tile"><div class="label">${tr('新開始聽的歌')}</div><div class="value">${tr('{new_count} 首', { new_count: t.new_count })}</div><div class="sub">${tr('這段期間第一次聽')}</div></div>
    </div>
    <${Columns} title=${tr('每天的聆聽時間')} items=${days} label=${(d, i) => ((n - 1 - i) % every === 0 ? shortDate(d.date) : '')}
      detail=${(d) => (d.plays ? tr(' · 有效播放 {plays} 次', { plays: d.plays }) : '')} />
    <div class="chart-pair">
      <${Columns} title=${tr('常聽的時段')} items=${hours} label=${(h, i) => (i % 6 === 0 ? `${i}` : '')} />
      <${Columns} title=${tr('一週中的哪幾天')} items=${week} label=${(w, i) => weekday(i, 'narrow')} />
    </div>
    ${t.new_songs.length > 0 && html`<h3>${tr('新開始聽的歌{new_count}', { new_count: t.new_count > 10 ? tr('（最近 10 首，共 {new_count} 首）', { new_count: t.new_count }) : '' })}</h3>
      <${RankList} items=${t.new_songs.slice(0, 10)} group="tracks" plain />`}
  </div>`;
}

const groups = words([['tracks', '歌曲'], ['artists', '歌手##many'], ['albums', '專輯']]);

// Rankings reads along with the charts above it, and shows once they do (hold).
function Rankings({ rq, rev, hold }) {
  const [group, setGroup] = useState('tracks');
  const [by, setBy] = useState('plays');
  const data = useShown(useLoad(() => get(`/stats/top?${rq}&group=${group}&by=${by}&limit=50`), [rq, group, by], rev, `stats/top?${rq}&group=${group}&by=${by}`));
  if (hold) return null;
  return html`<div class="rankings">
    <div class="filter-row">
      <h3 class="grow">${tr('排行')}</h3>
      <nav class="seg" aria-label=${tr('排行對象')}>${groups.map(([k, label]) => html`<button key=${k} class=${k === group ? 'on' : ''}
        aria-pressed=${k === group} onClick=${() => setGroup(k)}>${label}</button>`)}</nav>
      <nav class="seg" aria-label=${tr('排序')}>${[['plays', tr('播放次數')], ['time', tr('聆聽時間')]].map(([k, label]) => html`<button key=${k}
        class=${k === by ? 'on' : ''} aria-pressed=${k === by} onClick=${() => setBy(k)}>${label}</button>`)}</nav>
    </div>
    ${data.error && html`<${ErrorBox} error=${data.error} onRetry=${data.reload} />`}
    ${data.loading && !data.data && html`<${Spinner} />`}
    ${data.data && (data.data.length
      ? html`<div class=${data.loading ? 'refreshing' : ''}><${RankList} items=${data.data} group=${group} by=${by} /></div>`
      : html`<${Empty} icon="history">${tr('這段期間沒有聆聽紀錄。')}<//>`)}
  </div>`;
}

// RankList lists ranked songs, artists or albums with their plays and time, a thin bar against the
// first; a song plays from the list, an album or artist opens.
function RankList({ items, group, by, plain }) {
  const top = Math.max(...items.map((it) => (by === 'plays' ? it.plays : it.ms)), 1);
  const playable = items.filter((it) => it.track).map((it) => fromTrack(it.track));
  const open = (it) => {
    if (group === 'tracks' && it.track) playQueue(playable, playable.findIndex((p) => p.trackId === it.track.id));
  };
  return html`<ol class=${'rank-list' + (plain ? ' plain' : '')}>${items.map((it, i) => {
    const name = it.removed ? tr('（已從曲庫移除的歌）') : it.name;
    const sub = group === 'artists' ? tr('{tracks} 首歌', { tracks: it.tracks }) : group === 'albums' ? [it.artist, tr('{tracks} 首歌', { tracks: it.tracks })].filter(Boolean).join(' · ') : it.artist;
    const inner = html`
      ${!plain && html`<span class="rank">${i + 1}</span>`}
      ${group !== 'artists' && html`<${Cover} id=${it.cover_id} size=${300} className="thumb" alt="" />`}
      <span class="rank-text"><span class="title">${name}</span><span class="sub">${sub}</span>
        ${!plain && html`<span class="rank-bar" aria-hidden="true"><span style=${`width:${((by === 'plays' ? it.plays : it.ms) / top) * 100}%`}></span></span>`}</span>
      ${!plain && html`<span class="rank-value"><b>${by === 'plays' ? tr('{plays} 次', { plays: it.plays }) : fmtDur(it.ms)}</b>
        <span class="sub">${by === 'plays' ? fmtDur(it.ms) : tr('{plays} 次', { plays: it.plays })}</span></span>`}`;
    return html`<li key=${(it.id || it.name) + ':' + i}>${group === 'albums'
      ? html`<a class="row" href=${href('album/' + it.id)}>${inner}</a>`
      : group === 'artists'
        ? it.id ? html`<a class="row" href=${href(`artist/${it.id}?name=${encodeURIComponent(it.name)}`)}>${inner}</a>` : html`<div class="row">${inner}</div>`
        : html`<button class="row" disabled=${!it.track} onClick=${() => open(it)} aria-label=${it.track ? tr('播放「{name}」', { name }) : name}>${inner}</button>`}</li>`;
  })}</ol>`;
}

// DataTools: exporting and clearing the listening.
function DataTools({ q, onCleared }) {
  const clear = () => showDialog((close) => html`<${ClearStats} close=${close} onDone=${onCleared} />`);
  return html`<section class="stats-section data-tools">
    <h2 class="section-title">${tr('資料')}</h2>
    <p class="hint">${tr('日子依{link}裡「聆聽統計」的時區來分。聆聽時間只算真正播放的部分：暫停、緩衝和拖動進度都不算；同一次播放重送的回報不會重複計算。播放滿一半或 4 分鐘（較短者）算一次有效播放，30 秒以下的歌不算次數，但聆聽時間照算。', { link: html`<a href=${href('settings?s=playback')}>${tr('設定')}</a>` })}</p>
    <div class="actions">
      <a class="btn tonal" href=${'/api/v1/stats/export?format=csv&' + q} download><${Icon} name="download" />${tr('匯出 CSV')}</a>
      <a class="btn tonal" href=${'/api/v1/stats/export?format=json&' + q} download><${Icon} name="download" />${tr('匯出 JSON')}</a>
      <button class="btn text danger-text" onClick=${clear}><${Icon} name="delete" />${tr('清除聆聽統計…')}</button>
    </div>
  </section>`;
}

// StatsTimeZone sets the zone listening days are counted in, on the settings page (review #117):
// following the browser, or one chosen, which stays chosen even when it is the browser's.
export function StatsTimeZone() {
  const [s, setS] = useState(tzSetting);
  const zones = useMemo(() => (Intl.supportedValuesOf ? Intl.supportedValuesOf('timeZone') : [browserTz()]), []);
  const choose = (patch) => {
    const next = { ...s, ...patch };
    if (next.mode === 'manual' && !validTz(next.zone)) next.zone = browserTz();
    setS(next);
    saveTzSetting(next);
  };
  return html`<h2 class="section-title">${tr('聆聽統計')}</h2>
    <div class="card pad">
      <div class="sub">${tr('「我的聆聽」用哪個時區分日')}</div>
      <div class="choices" role="radiogroup" aria-label=${tr('聆聽統計的時區')} onKeyDown=${radioKeys}>
        <button type="button" class="choice" role="radio" aria-checked=${s.mode === 'auto'} tabindex=${s.mode === 'manual' ? -1 : 0}
          onClick=${() => choose({ mode: 'auto' })}>${tr('跟隨瀏覽器')}</button>
        <button type="button" class="choice" role="radio" aria-checked=${s.mode === 'manual'} tabindex=${s.mode === 'manual' ? 0 : -1}
          onClick=${() => choose({ mode: 'manual' })}>${tr('手動選擇')}</button>
      </div>
      ${s.mode === 'manual'
        ? html`<label class="field">${tr('時區')}<select value=${s.zone} onChange=${(e) => choose({ zone: e.target.value })}>
            ${!zones.includes(s.zone) && html`<option value=${s.zone}>${s.zone}</option>`}
            ${zones.map((z) => html`<option key=${z} value=${z}>${z}${z === browserTz() ? tr('（瀏覽器的時區）') : ''}</option>`)}
          </select></label>`
        : html`<p class="hint tight">${tr('目前是 {browserTz}。', { browserTz: browserTz() })}</p>`}
    </div>`;
}

function ClearStats({ close, onDone }) {
  const [busy, run] = useRunner();
  const submit = () => run(async () => {
    await api('DELETE', '/stats');
    toast(tr('已清除聆聽統計'));
    close();
    onDone();
  });
  return html`<${Dialog} title=${tr('清除聆聽統計')} onClose=${close} actions=${html`
      <button class="btn text" onClick=${close}>${tr('取消')}</button>
      <button class="btn filled danger" disabled=${busy} onClick=${submit}>${tr('清除')}</button>`}>
    <p>${tr('這會刪除所有的每日聆聽時間、播放次數與排行資料，無法復原；建議先匯出。曲庫、歌單、收藏和「繼續播放」的位置不受影響。')}</p>
  <//>`;
}
