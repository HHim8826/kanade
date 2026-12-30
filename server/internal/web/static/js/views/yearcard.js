import { useEffect, useState } from '../../vendor/hooks.module.js';
import { coverURL, get } from '../api.js';
import { drawDots } from '../dots.js';
import { Said, fmtDate, fmtNumber, sentences, tr, useLang } from '../i18n.js';
import { siteName } from '../site.js';
import { coloursOf } from '../tint.js';
import { Dialog, ErrorBox, Icon, Spinner, html, showDialog } from '../ui.js';

// A year of listening as a picture to keep or to share: how long and how many days, the months, the
// album, artists and songs heard longest, in the colours of that album's cover. It is drawn here, in
// the browser; nothing of it goes to a server.
const W = 1080, H = 1350, EDGE = 72;

export const showYearCard = (year, q, today) => showDialog((close) => html`<${YearCard} year=${year} q=${q} today=${today} onClose=${close} />`);

const picture = (id) => new Promise((done) => {
  if (!id) return done(null);
  const img = new Image();
  img.onload = () => done(img);
  img.onerror = () => done(null);
  img.src = coverURL(id, 300);
});

// inWords is a time in whole minutes, or hours; hours, the same as its number and its unit, which the
// picture writes apart. The unit goes by the number as it is written (review #340).
const long = (ms) => ms >= 3_600_000;
const number = (ms) => (long(ms) ? fmtNumber(Math.round(ms / 3_600_000)) : String(Math.round(ms / 60_000)));
const inWords = (ms) => (long(ms) ? tr('{n} 小時##whole', { n: number(ms) }) : tr('{n} 分鐘', { n: number(ms) }));
export const hours = (ms) => [number(ms), inWords(ms).replace(number(ms), '').trim()];
const dayMs = 86_400_000;

// facts is what the picture says, from the days of the year and what was heard longest in it.
export function facts(year, days, today) {
  const heard = days.filter((d) => d.ms >= 60_000), months = Array(12).fill(0);
  let run = 0, streak = 0, last = 0;
  for (const d of days) months[Number(d.date.slice(5, 7)) - 1] += d.ms;
  for (const d of [...heard].sort((a, b) => (a.date < b.date ? -1 : 1))) {
    const at = Date.parse(d.date + 'T00:00:00Z');
    run = at - last === dayMs ? run + 1 : 1;
    last = at;
    streak = Math.max(streak, run);
  }
  const now = today.startsWith(year + '-');
  return { ms: months.reduce((a, b) => a + b, 0), days: heard.length, streak, months,
    until: now ? tr('到 {date}', { date: fmtDate(today + 'T00:00:00Z', { timeZone: 'UTC', month: 'long', day: 'numeric' }) }) : '' };
}

async function make(year, q, today) {
  const top = (group, limit, more = '') => get(`/stats/top?${q}&from=${year}-01-01&to=${year}-12-31&group=${group}&by=time&limit=${limit}${more}`);
  const [{ days }, albums, artists, songs] = await Promise.all([get(`/stats/days?year=${year}&${q}`), top('albums', 1), top('artists', 5), top('tracks', 5, '&kept=1')]);
  const f = facts(year, days, today), album = albums[0];
  const [cover, ...pics] = await Promise.all([album && album.cover_id, ...songs.map((s) => s.cover_id)].map(picture));
  const canvas = document.createElement('canvas');
  canvas.width = W;
  canvas.height = H;
  const g = canvas.getContext('2d');
  const face = getComputedStyle(document.body).fontFamily;
  const type = (size, weight = 400) => { g.font = `${weight} ${size}px ${face}`; };
  const ink = 'rgb(255 255 255)', soft = 'rgb(255 255 255 / .74)';

  // The ground: the light and the dots of Neural Expressive, in the album's colours.
  const c = (cover && colours(cover)) || { h: 285, h2: 250, k: 0.8 };
  const chroma = 0.13 * Math.max(0.7, c.k);
  g.fillStyle = `oklch(19% ${0.03 * c.k} ${c.h})`;
  g.fillRect(0, 0, W, H);
  for (const [x, y, r, hue, l] of [[W * 0.9, 60, 760, c.h, 42], [40, H, 820, c.h2, 38], [W, H, 620, 2 * c.h2 - c.h, 34]]) {
    const light = g.createRadialGradient(x, y, 0, x, y, r);
    for (let i = 0; i <= 8; i++) light.addColorStop(i / 8, `oklch(${l}% ${chroma} ${hue} / ${(0.5 + 0.5 * Math.cos((Math.PI * i) / 8)) * 0.9})`);
    g.fillStyle = light;
    g.fillRect(0, 0, W, H);
  }
  // The same cloth of dots, larger, at a moment a wave is in this corner; it thins out downwards.
  const veil = document.createElement('canvas'), v = veil.getContext('2d');
  veil.width = W * 0.8;
  veil.height = 420;
  v.scale(1.9, 1.9);
  v.fillStyle = '#fff';
  drawDots(v, veil.width / 1.9, veil.height / 1.9, 8.8);
  v.setTransform(1, 0, 0, 1, 0, 0);
  const thin = v.createLinearGradient(0, veil.height * 0.4, 0, veil.height);
  thin.addColorStop(0, '#000');
  thin.addColorStop(1, 'transparent');
  v.globalCompositeOperation = 'destination-in';
  v.fillStyle = thin;
  v.fillRect(0, 0, veil.width, veil.height);
  g.globalAlpha = 0.7;
  g.drawImage(veil, W - veil.width, 0);
  g.globalAlpha = 1;

  const text = (words, x, y, width = W, align = 'left') => {
    g.textAlign = align;
    let t = String(words);
    if (g.measureText(t).width > width) {
      const all = [...t];
      while (all.length && g.measureText(all.join('') + '…').width > width) all.pop();
      t = all.join('').trimEnd() + '…';
    }
    g.fillText(t, x, y);
    return g.measureText(t).width;
  };
  const art = (img, x, y, size, round) => {
    g.save();
    g.beginPath();
    g.roundRect(x, y, size, size, round);
    g.fillStyle = 'rgb(255 255 255 / .12)';
    g.fill();
    g.clip();
    if (img) { // whole width or height, the middle of it
      const side = Math.min(img.naturalWidth, img.naturalHeight);
      g.drawImage(img, (img.naturalWidth - side) / 2, (img.naturalHeight - side) / 2, side, side, x, y, size, size);
    }
    g.restore();
  };

  g.fillStyle = soft;
  type(32, 500);
  text(tr('{year} 年聆聽回顧', { year }), EDGE, 116);
  g.fillStyle = ink;
  const [n, unit] = hours(f.ms);
  type(168, 600);
  const wide = text(n, EDGE - 6, 284);
  type(48, 500);
  text(unit, EDGE + wide + 14, 284);
  g.fillStyle = soft;
  type(30);
  text([tr('{days} 天有聽', { days: f.days }), f.streak > 1 && tr('最長連續 {streak} 天', { streak: f.streak }), f.until].filter(Boolean).join('　·　'), EDGE, 342, W - 2 * EDGE);

  // The months: a column each, the longest bright, and how long it was (said once for several as
  // long: side by side, they would run into each other, review #324).
  const most = Math.max(...f.months, 1), base = 566, tall = 130, step = (W - 2 * EDGE) / 12;
  f.months.forEach((ms, i) => {
    const h = ms ? Math.max(6, (ms / most) * tall) : 3, x = EDGE + i * step + 6, best = ms === most;
    g.fillStyle = best ? ink : ms ? 'rgb(255 255 255 / .46)' : 'rgb(255 255 255 / .2)';
    g.beginPath();
    g.roundRect(x, base - h, step - 12, h, ms ? [6, 6, 0, 0] : 0);
    g.fill();
    g.fillStyle = best ? ink : soft;
    type(24, best ? 600 : 400);
    text(i + 1, x + (step - 12) / 2, base + 34, step, 'center');
    if (i === f.months.indexOf(most)) text((f.months.lastIndexOf(most) > i ? tr('各 ') : '') + inWords(ms), Math.min(Math.max(x + (step - 12) / 2, EDGE + 60), W - EDGE - 60), base - h - 14, 200, 'center');
  });

  const head = (words, x, y) => {
    g.fillStyle = soft;
    type(28, 500);
    text(words, x, y);
  };
  const left = 324, right = EDGE + left + 60, room = W - EDGE - right;
  if (album) {
    head(tr('最常聽的專輯'), EDGE, 682);
    art(cover, EDGE, 706, left, 28);
    g.fillStyle = ink;
    type(34, 600);
    text(album.name, EDGE, 1082, left);
    g.fillStyle = soft;
    type(26);
    text(album.artist || tr('未知歌手'), EDGE, 1120, left);
    text(inWords(album.ms), EDGE, 1156, left);
  }
  if (artists.length) head(tr('最常聽的歌手'), right, 682);
  artists.forEach((a, i) => {
    const y = 728 + i * 46;
    g.fillStyle = soft;
    type(26);
    const w = text(inWords(a.ms), W - EDGE, y, 200, 'right');
    g.fillStyle = ink;
    type(30, i ? 400 : 600);
    text(a.name, right, y, room - w - 24);
  });
  const under = artists.length ? 728 + artists.length * 46 + 24 : 682; // the songs follow, however many artists there are
  if (songs.length) head(tr('最常聽的歌'), right, under);
  songs.forEach((s, i) => {
    const y = under + 22 + i * 58;
    art(pics[i], right, y, 46, 10);
    g.fillStyle = ink;
    type(28, i ? 400 : 600);
    text(s.name, right + 64, y + 33, room - 64);
  });
  g.fillStyle = soft;
  type(26, 500);
  text(siteName(), EDGE, H - 66, left);

  const blob = await new Promise((done) => { canvas.toBlob(done, 'image/png'); });
  if (!blob) throw new Said(() => tr('瀏覽器沒有畫出圖片，請再試一次。'));
  const said = [tr('{year} 年共聽了 {total}，{n} 天有聽。', { year, total: inWords(f.ms), n: f.days }), album && tr('最常聽的專輯：{name}。', { name: album.name }),
    artists.length && tr('最常聽的歌手：{artists}。', { artists: artists.map((a) => a.name).join(tr('、')) }), songs.length && tr('最常聽的歌：{songs}。', { songs: songs.map((s) => s.name).join(tr('、')) })];
  return { file: new File([blob], `${year}.png`, { type: 'image/png' }), said: sentences(...said).join('') };
}

function colours(img) {
  const c = document.createElement('canvas');
  c.width = c.height = 40;
  const g = c.getContext('2d', { willReadFrequently: true });
  g.drawImage(img, 0, 0, 40, 40);
  return coloursOf(g.getImageData(0, 0, 40, 40).data);
}

function YearCard({ year, q, today, onClose }) {
  const [drawn, setDrawn] = useState({});
  const [again, setAgain] = useState(0);
  const language = useLang(); // chosen anew, in another tab say: the picture is drawn anew (review #339)
  useEffect(() => {
    let gone = false, url = '';
    setDrawn({});
    make(year, q, today).then((m) => {
      if (gone) return;
      url = URL.createObjectURL(m.file);
      setDrawn({ ...m, url, language });
    }, (error) => !gone && setDrawn({ error, language }));
    return () => {
      gone = true;
      if (url) URL.revokeObjectURL(url);
    };
  }, [year, q, again, language]);
  const made = drawn.language === language ? drawn : {}; // never one that says it in another language
  const canShare = made.file && navigator.canShare && navigator.canShare({ files: [made.file] });
  const share = () => navigator.share({ files: [made.file] }).catch(() => {}); // closed without sharing, say
  return html`<${Dialog} title=${tr('{year} 年回顧圖卡', { year })} onClose=${onClose} actions=${html`
    <button class="btn text" onClick=${onClose}>${tr('關閉')}</button>
    ${canShare && html`<button class="btn tonal" onClick=${share}>${tr('分享')}</button>`}
    <a class=${'btn filled' + (made.url ? '' : ' disabled')} href=${made.url} download=${`${year}.png`} aria-disabled=${!made.url}><${Icon} name="download" />${tr('下載圖片')}</a>`}>
    <div class="year-card">${made.url ? html`<img src=${made.url} alt=${made.said} />`
      : made.error ? html`<${ErrorBox} error=${made.error} onRetry=${() => setAgain(again + 1)} />` : html`<${Spinner} />`}</div>
  <//>`;
}
