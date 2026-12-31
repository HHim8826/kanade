// The web client in a browser. Builds Kanade, makes a demo library of generated tones (FFmpeg),
// starts the server on it, and checks the pages in Chrome: no script errors, no axe-core
// violations in a light and a dark theme of each interface style, the keyboard, the credits pages working end to end, and a
// page left open offering a new release.
//
//   cd server/scripts/webtest && npm ci && node run.mjs [part]
//
// The checks are in parts (parts, at the end), each with a server, a library and a browser of its
// own: without a part named, all of them run, side by side; CI runs each as a job.
// Needs Go, FFmpeg (FFMPEG, or on the PATH) and Chrome or Chromium (CHROME, or found). Exits 1 on a
// failed check; KEEP=1 leaves the server's files behind, in WORKDIR (else the temporary directory).
import { spawn, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import { createRequire } from 'node:module';
import os from 'node:os';
import path from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { fileURLToPath } from 'node:url';
import puppeteer from 'puppeteer-core';

const here = path.dirname(fileURLToPath(import.meta.url));
const serverDir = path.resolve(here, '../..');
const axeSrc = fs.readFileSync(createRequire(import.meta.url).resolve('axe-core/axe.min.js'), 'utf8');
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const tmp = process.argv[2] && process.argv[2] !== 'parts' ? fs.mkdtempSync(path.join(process.env.WORKDIR || os.tmpdir(), 'kanade-webtest-')) : ''; // a part's
const data = path.join(tmp, 'data');
const ffmpeg = process.env.FFMPEG || 'ffmpeg';
const port = 18000 + (process.pid % 1000); // parts started together have each their own
const base = `http://127.0.0.1:${port}`;
const password = 'webtest-password-0';

let fails = 0;
const ok = (c, m) => {
  console.log((c ? 'ok   ' : 'FAIL ') + m);
  if (!c) fails++;
};

function run(cmd, args, opts = {}) {
  const r = spawnSync(cmd, args, { stdio: ['pipe', 'pipe', 'inherit'], encoding: 'utf8', ...opts });
  if (r.status !== 0) throw new Error(`${cmd} ${args.slice(0, 3).join(' ')}… exited ${r.status}${r.error ? ': ' + r.error.message : ''}`);
  return r.stdout;
}

function chrome() {
  if (process.env.CHROME) return process.env.CHROME;
  for (const p of ['/usr/bin/google-chrome', '/usr/bin/google-chrome-stable', '/usr/bin/chromium', '/usr/bin/chromium-browser']) {
    if (fs.existsSync(p)) return p;
  }
  throw new Error('no Chrome or Chromium: set CHROME');
}

// ---- the demo library: made up, as the README's screenshots are ----

const duet = 'Mika (CV: Aoi Hoshino) & Rin (CV: Sora Kudo)';
const albums = [
  { folder: 'Harbor Lights', album: 'Harbor Lights', albumArtist: 'Harbor Unit', cover: '0x5a4fcf', tracks: [
    { title: 'Morning Tide', artist: duet, composer: 'Ken Arai', lyricist: 'Yui Mori', freq: 440 },
    { title: 'Lantern Road', artist: 'Mika (CV: Aoi Hoshino)', composer: 'Ken Arai', freq: 494 },
    { title: 'Morning Tide (Instrumental)', artist: 'Harbor Unit', composer: 'Ken Arai', freq: 523 },
  ] },
  { folder: 'Quiet Rooms', album: 'Quiet Rooms', albumArtist: 'Nao Ito', tracks: [
    { title: 'Paper Window', artist: 'Nao Ito', freq: 330, lrc: true },
    { title: 'Stairwell', artist: 'Nao Ito', freq: 392 },
  ] },
];

function makeLibrary() {
  const src = path.join(data, 'imports', 'Demo');
  for (const a of albums) {
    const dir = path.join(src, a.folder);
    fs.mkdirSync(dir, { recursive: true });
    let cover = null;
    if (a.cover) {
      cover = path.join(tmp, a.folder + '.png');
      run(ffmpeg, ['-v', 'error', '-f', 'lavfi', '-i', `color=c=${a.cover}:s=600x600`, '-frames:v', '1', cover]);
    }
    a.tracks.forEach((t, i) => {
      const file = path.join(dir, `${String(i + 1).padStart(2, '0')} ${t.title}.flac`);
      const meta = { title: t.title, artist: t.artist, album: a.album, album_artist: a.albumArtist, track: String(i + 1),
        composer: t.composer, lyricist: t.lyricist, date: '2026' };
      const args = ['-v', 'error', '-f', 'lavfi', '-i', `sine=frequency=${t.freq}:duration=4`];
      if (cover) args.push('-i', cover, '-map', '0', '-map', '1', '-c:v', 'png', '-disposition:v', 'attached_pic');
      for (const [k, v] of Object.entries(meta)) if (v) args.push('-metadata', `${k}=${v}`);
      run(ffmpeg, [...args, '-c:a', 'flac', file]);
      if (t.lrc) fs.writeFileSync(file.replace(/\.flac$/, '.lrc'), '[00:00.00]Light through paper\n[00:02.00]A window of rain\n');
    });
  }
}

// ---- the server ----

const env = { ...process.env, KANADE_DATA: data, KANADE_FFMPEG: process.env.FFMPEG || '' };
let server;

async function api(method, p, body, token) {
  const r = await fetch(base + '/api/v1' + p, { method, headers: { 'Content-Type': 'application/json', ...(token ? { Authorization: 'Bearer ' + token } : {}) },
    body: body === undefined ? undefined : JSON.stringify(body) });
  const text = await r.text();
  if (!r.ok) throw new Error(`${method} ${p}: ${r.status} ${text}`);
  return text ? JSON.parse(text) : null;
}

let demoBatch = 0;

async function start() {
  const bin = path.join(tmp, 'kanade');
  run('go', ['build', '-o', bin, './cmd/kanade'], { cwd: serverDir, env: { ...process.env, CGO_ENABLED: '0' } });
  run(bin, ['user', 'add', 'demo'], { env, input: password + '\n' });
  makeLibrary();
  const log = fs.openSync(path.join(tmp, 'server.log'), 'a');
  server = spawn(bin, ['serve', '-listen', `127.0.0.1:${port}`, '-aria2', ''], { env, stdio: ['ignore', log, log] });
  for (let i = 0; ; i++) {
    try {
      if ((await fetch(base + '/app/')).ok) break;
    } catch { /* not yet */ }
    if (i > 100) throw new Error('the server did not start; see ' + path.join(tmp, 'server.log'));
    await sleep(200);
  }
  const { token } = await api('POST', '/login', { username: 'demo', password });
  fs.mkdirSync(path.join(tmp, 'store'));
  await api('POST', '/storage', { kind: 'local', name: 'Library', mode: 'managed', config: { root: path.join(tmp, 'store') } }, token);
  await api('PUT', '/storage/default', { id: '1' }, token);
  const { id } = await api('POST', '/imports', { path: 'Demo' }, token);
  demoBatch = id;
  for (let i = 0; ; i++) {
    const b = await api('GET', '/imports/' + id, undefined, token);
    if (b.state === 'done') {
      const published = (b.counts.published || 0) + (b.counts.duplicate || 0);
      if (published !== 5) throw new Error('import: ' + JSON.stringify(b.counts));
      break;
    }
    if (i > 300) throw new Error('import did not finish: ' + JSON.stringify(b));
    await sleep(200);
  }
  return token;
}

// ---- in the browser ----

const errors = [];
// Answers a test asks for on purpose (a 404, a 409, a 503, none at all): Chrome says them in the console.
const expected = [];
const meant = (m) => /status of (4\d\d|503)|net::ERR_CONNECTION_RESET/.test(m.text()) && expected.some((re) => re.test(m.location()?.url || ''));

async function open() {
  const browser = await puppeteer.launch({ executablePath: chrome(), headless: true, args: ['--no-sandbox', '--autoplay-policy=no-user-gesture-required'] });
  const page = await browser.newPage();
  await page.setViewport({ width: 1280, height: 900 });
  await page.goto(base + '/app/'); // the login page: its 401 for the status is expected
  const status = await page.evaluate(async (password) => (await fetch('/api/v1/login', { method: 'POST',
    headers: { 'Content-Type': 'application/json', 'X-Requested-With': 'kanade' },
    body: JSON.stringify({ username: 'demo', password, device: 'webtest', cookie: true }) })).status, password);
  if (status !== 200) throw new Error('login in the browser: ' + status);
  await page.evaluate(() => localStorage.setItem('kanade.theme', '{"look":"classic"}')); // a new browser has Neural Expressive (styles)
  page.on('pageerror', (e) => errors.push(`${page.url()}: ${e.message}`));
  page.on('console', async (m) => {
    if (m.type() !== 'error' || meant(m)) return;
    const at = page.url();
    const said = await m.args()[0]?.evaluate((e) => e?.stack || '').catch(() => ''); // an error the client caught and said
    errors.push(`${at}: ${said || m.text()} ${m.location()?.url || ''}`);
  });
  return { browser, page };
}

const look = (page, theme, mode, style = 'classic') => page.evaluate((t) => localStorage.setItem('kanade.theme', JSON.stringify(t)), { look: style, theme, mode });

// picture keeps what the page shows now, where pictures are asked for (PICTURES, a directory).
async function picture(page, name) {
  if (!process.env.PICTURES) return;
  fs.mkdirSync(process.env.PICTURES, { recursive: true });
  await page.screenshot({ path: path.join(process.env.PICTURES, name + '.png') });
}

async function at(page, route) {
  await page.goto(base + '/app/#/' + route);
  await page.reload();
  await page.waitForSelector('main .page > *', { timeout: 10000 });
  await sleep(1200);
}

// divide says how the two credited names of the library divide, as credits does by its pages.
async function divide(token) {
  const { proposals } = await api('GET', '/artists/splits', undefined, token);
  if (proposals.length) await api('POST', '/artists/splits', { items: proposals.map((p) => ({ name: p.name, parts: p.parts })) }, token);
}

// alike gives a song's artist the name it has in another script: one artist under two names.
async function alike(token) {
  const stair = (await api('GET', '/tracks?limit=10', undefined, token)).find((t) => t.title === 'Stairwell');
  await api('PATCH', '/tracks/' + stair.id, { artist: 'イトウナオ' }, token);
  return stair;
}

const texts = (page, sel) => page.$$eval(sel, (els) => els.map((e) => e.textContent.trim()));

// The credits (D13): the names that look like several artists are proposed, divided as confirmed,
// and each has a page; a character and its voice link to each other.
async function credits(page, token) {
  await at(page, 'library/artists');
  ok((await texts(page, '.summary-card .title')).some((t) => /個歌手名稱看起來是幾位歌手/.test(t)), 'the artists tab asks about names to divide');
  await at(page, 'splits');
  const items = await texts(page, '.split-item .split-head .title');
  ok(items.includes(duet) && items.includes('Mika (CV: Aoi Hoshino)'), 'proposed: ' + items.join(' | '));
  const parts = await page.$$eval('.split-item', (els, duet) => {
    const li = els.find((e) => e.querySelector('.split-head .title').textContent.trim() === duet);
    return [...li.querySelectorAll('.split-parts input')].map((i) => i.value);
  }, duet);
  ok(parts.join(',') === 'Mika,Aoi Hoshino,Rin,Sora Kudo', 'the duet divides into ' + parts.join(','));
  await page.$$eval('.split-item', (els, duet) => {
    const li = els.find((e) => e.querySelector('.split-head .title').textContent.trim() === duet);
    [...li.querySelectorAll('button')].find((b) => b.textContent.trim() === '拆分').click();
  }, duet);
  await sleep(1200);
  const track = (await api('GET', '/tracks?limit=50', undefined, token)).find((t) => t.title === 'Morning Tide');
  const detail = await api('GET', '/tracks/' + track.id, undefined, token);
  ok(detail.composer === 'Ken Arai' && detail.lyricist === 'Yui Mori', `the tags' composer and lyricist: ${detail.composer} / ${detail.lyricist}`);
  const said = detail.credits.map((c) => c.role + ':' + c.name + (c.credited_as ? '@' + c.credited_as : '')).join(' ');
  ok(said === 'artist:Mika artist:Rin voice:Aoi Hoshino@Mika voice:Sora Kudo@Rin composer:Ken Arai lyricist:Yui Mori', 'credits: ' + said);
  await at(page, 'splits');
  const left = await texts(page, '.split-item .split-head .title');
  ok(left.length === 1 && left[0] === 'Mika (CV: Aoi Hoshino)', 'left to confirm: ' + left.join(' | '));
  ok((await texts(page, '.seg button')).some((t) => t === '已確認（1）'), 'one confirmed');
  // Only one name left: nothing to divide at once.
  ok(!(await texts(page, 'main button')).includes('全部照建議拆分'), 'no "divide all" for one name');
  await page.evaluate(() => [...document.querySelectorAll('.split-item button')].find((b) => b.textContent.trim() === '拆分').click());
  await sleep(1200);
  ok((await texts(page, '.empty, .split-item .title')).some((t) => t.includes('沒有看起來是多位歌手的名稱')), 'nothing left to confirm');
  const artists = await api('GET', '/artists?limit=50', undefined, token);
  const byName = Object.fromEntries(artists.map((a) => [a.name, a]));
  ok(byName.Mika && byName.Mika.kind === 'character' && byName.Mika.tracks === 2 && !byName['Mika (CV: Aoi Hoshino)'],
    'artists: ' + artists.map((a) => `${a.name}/${a.kind || '-'}/${a.tracks}`).join(', '));

  await at(page, `artist/${byName['Aoi Hoshino'].id}`);
  const heads = (await texts(page, 'main .section-title')).filter((t) => t !== '專輯'); // the albums sung on, when several
  const tags = await texts(page, 'main .track-tag');
  ok(heads.join(',') === '配音演唱' && tags.length === 2 && tags.every((t) => t === 'Mika'), `voice page: ${heads} / ${tags}`);
  ok((await texts(page, '.alias-line')).some((t) => t === '飾演：Mika'), 'voice page links the character');
  await at(page, `artist/${byName.Mika.id}`);
  ok((await texts(page, '.alias-line')).includes('角色 · 聲優：Aoi Hoshino'), 'character page');
  const composer = (await api('GET', '/search?q=Ken', undefined, token)).artists[0];
  await at(page, `artist/${composer.id}`);
  ok((await texts(page, 'main .section-title')).filter((t) => t !== '專輯').join(',') === '作曲' && (await page.$$('main .tracks li')).length === 3,
    'composer page: three songs composed');
}

// Shuffling leaves the instrumental out by default (review: variants).
async function shuffle(page, token) {
  const picks = await api('GET', '/tracks/random?n=50&kind=all&plain=1', undefined, token);
  ok(picks.length === 4 && !picks.some((t) => t.title.includes('Instrumental')), 'plain shuffle: ' + picks.map((t) => t.title).join(', '));
  await at(page, 'settings?s=playback');
  const on = await page.evaluate(() => {
    const l = [...document.querySelectorAll('label')].find((x) => x.textContent.includes('隨機播放時略過伴奏與短版'));
    return l && l.querySelector('input').checked;
  });
  ok(on === true, 'settings: shuffling skips instrumentals, on by default');
}

// Tips (Leo, 2026-12-12): a setting shows its title only. Its description shows when asked, over
// what follows so nothing moves: from the keyboard with the switch's focus, on a touch screen (as
// here: headless, no mouse) with the ⓘ by the title, which does not turn the switch. Screen readers
// have it as the switch's description; the switch's name is its title.
async function tips(page) {
  await at(page, 'settings?s=playback');
  const look = () => page.evaluate(() => {
    const row = [...document.querySelectorAll('label.toggle-row')].find((l) => l.textContent.includes('無縫播放'));
    const input = row.querySelector('input');
    const tip = document.getElementById(input.getAttribute('aria-describedby') || '-');
    const name = document.getElementById(input.getAttribute('aria-labelledby') || '-');
    return {
      shown: [...document.querySelectorAll('.tip')].filter((t) => getComputedStyle(t).display !== 'none').map((t) => t.textContent.slice(0, 6)),
      described: !!tip && tip.textContent.includes('最後半分鐘'), name: name && name.textContent,
      next: Math.round(row.nextElementSibling.getBoundingClientRect().top), checked: input.checked,
      focused: document.activeElement === input,
    };
  });
  const first = await look();
  ok(!first.shown.length && first.described && first.name === '無縫播放', 'settings show titles only, each its description for screen readers: ' + JSON.stringify(first));
  await page.evaluate(() => [...document.querySelectorAll('label.toggle-row')].find((l) => l.textContent.includes('預先讀取歌曲開頭')).querySelector('input').focus());
  await page.keyboard.press('Tab');
  await sleep(200);
  const keyed = await look();
  ok(keyed.focused && keyed.shown.length === 1 && keyed.shown[0].startsWith('每首歌') && keyed.next === first.next,
    'from the keyboard, the switch focused shows its description, over what follows: ' + JSON.stringify(keyed));
  await page.keyboard.press('Escape');
  await sleep(100);
  const hushed = await look();
  await page.evaluate(() => document.activeElement.blur());
  await page.click('label.toggle-row:nth-of-type(1) .tip-mark'); // the ⓘ, as tapped
  await sleep(100);
  await page.evaluate(() => [...document.querySelectorAll('label.toggle-row')].find((l) => l.textContent.includes('無縫播放')).querySelector('.tip-mark').click());
  await sleep(200);
  const tapped = await look();
  await page.click('.page-title');
  await sleep(200);
  const away = await look();
  ok(!hushed.shown.length && tapped.shown.length === 1 && tapped.shown[0].startsWith('每首歌') && tapped.checked === first.checked && tapped.next === first.next && !away.shown.length,
    'Esc hides it; a tap on the ⓘ shows it alone and leaves the switch, a tap elsewhere hides it: ' + JSON.stringify({ hushed: hushed.shown, tapped, away: away.shown }));
  // #304: a click on a title is a click on its switch, or puts the cursor in its field.
  const title = await page.evaluateHandle(() => [...document.querySelectorAll('label.toggle-row')].find((l) => l.textContent.includes('無縫播放')).querySelector('.title'));
  await title.click();
  await sleep(200);
  const clicked = await look();
  await title.click();
  await sleep(200);
  const back = await look();
  const field = await page.evaluateHandle(() => [...document.querySelectorAll('label.num-field')].find((l) => l.textContent.includes('判定為有人聲')).querySelector('.tip-line'));
  await field.click();
  await sleep(200);
  const focused = await page.evaluate(() => document.activeElement?.matches('input[type=number]') && document.activeElement.closest('label').textContent.includes('判定為有人聲'));
  ok(clicked.checked !== first.checked && back.checked === first.checked && focused,
    `a click on a title turns its switch, or puts the cursor in its field: ${JSON.stringify({ clicked: clicked.checked, back: back.checked, focused })} (#304)`);
}

// Vocal detection (v0.3.7): its card in the settings, off; a song said to be talk from its menu
// is not shuffled among the sung ones.
async function vocals(page, token) {
  await at(page, 'settings?s=playback');
  const card = await page.evaluate(() => {
    const h = [...document.querySelectorAll('.section-title')].find((x) => x.firstChild.textContent.trim() === '人聲偵測');
    const c = h && h.nextElementSibling;
    return c && { text: c.textContent, on: c.querySelector('input[role=switch]').checked, fields: c.querySelectorAll('input[type=number]').length };
  });
  ok(card && !card.on && card.fields === 4 && card.text.includes('說話 0'), 'settings: vocal detection, off, with its thresholds: ' + JSON.stringify(card && { ...card, text: card.text.slice(0, 80) }));
  const sungOnly = await page.evaluate(() => {
    const l = [...document.querySelectorAll('label')].find((x) => x.textContent.includes('全曲庫隨機播放只放有人聲的歌'));
    return l && l.querySelector('input').checked;
  });
  ok(sungOnly === false, 'settings: shuffling only sung songs, off by default');
  const album = (await api('GET', '/albums?limit=10', undefined, token)).find((a) => a.title === 'Quiet Rooms');
  await at(page, 'album/' + album.id);
  const rows = await page.$$('main .tracks .track-main');
  const box = await rows.at(-1).boundingBox();
  await page.mouse.click(box.x + 60, box.y + 10, { button: 'right' });
  await sleep(300);
  await page.evaluate(() => [...document.querySelectorAll('.menu [role=menuitem]')].find((b) => b.textContent.includes('人聲判定')).click());
  await page.waitForSelector('[role=dialog] .choices', { timeout: 5000 });
  const said = await page.evaluate(() => document.querySelector('[role=dialog]').textContent);
  ok(said.includes('還沒分析') && said.includes('說話'), 'the song menu tells what a song is: ' + said.slice(0, 60));
  await page.evaluate(() => {
    const d = document.querySelector('[role=dialog]');
    [...d.querySelectorAll('[role=radio]')].find((b) => b.textContent.trim() === '說話').click();
  });
  await sleep(100);
  await page.evaluate(() => [...document.querySelectorAll('[role=dialog] button')].find((b) => b.textContent.trim() === '儲存').click());
  await sleep(800);
  const stairwell = (await api('GET', '/tracks?limit=50', undefined, token)).find((t) => t.title === 'Stairwell');
  const v = await api('GET', `/tracks/${stairwell.id}/vocals`, undefined, token);
  ok(v.set === 'talk' && v.class === 'talk', 'marked as talk: ' + JSON.stringify(v));
  const picks = await api('GET', '/tracks/random?n=50&kind=all&vocals=yes,maybe,', undefined, token);
  ok(picks.length > 0 && !picks.some((t) => t.title === 'Stairwell'), 'talk is not shuffled among sung songs: ' + picks.map((t) => t.title).join(', '));
  await api('PUT', `/tracks/${stairwell.id}/vocals`, { vocals: '' }, token);
  // The album's menu says its songs together (v0.3.9): none is analyzed here, so all of them.
  await page.evaluate(() => document.querySelector('.album-info .actions [aria-label="更多"]').click());
  await sleep(300);
  await page.evaluate(() => [...document.querySelectorAll('.menu [role=menuitem]')].find((b) => b.textContent.includes('人聲判定')).click());
  await page.waitForSelector('[role=dialog] .choices', { timeout: 5000 });
  const told = await page.evaluate(() => document.querySelector('[role=dialog]').textContent);
  ok(told.includes('2 首歌') && told.includes('還沒分析 2') && !told.includes('只改目前不確定'), 'the album menu tells its songs: ' + told.slice(0, 80));
  await page.evaluate(() => [...document.querySelectorAll('[role=dialog] button')].find((b) => b.textContent.trim() === '儲存').click());
  await sleep(800);
  const paper = (await api('GET', '/tracks?limit=50', undefined, token)).find((t) => t.title === 'Paper Window');
  const both = await Promise.all([paper, stairwell].map((t) => api('GET', `/tracks/${t.id}/vocals`, undefined, token)));
  ok(both.every((x) => x.set === 'no' && x.class === 'no'), 'the album marked instrumental: ' + JSON.stringify(both.map((x) => x.set)));
  await api('POST', '/tracks/vocals', { tracks: [paper.id, stairwell.id], vocals: '' }, token);
}

// A song's info card (v0.3.10), from a song's menu and from the player's.
async function songInfo(page, token) {
  const album = (await api('GET', '/albums?limit=10', undefined, token)).find((a) => a.title === 'Quiet Rooms');
  await at(page, 'album/' + album.id);
  const rows = await page.$$('main .tracks .track-main');
  const box = await rows[0].boundingBox();
  await page.mouse.click(box.x + 60, box.y + 10, { button: 'right' });
  await sleep(300);
  await page.evaluate(() => [...document.querySelectorAll('.menu [role=menuitem]')].find((b) => b.textContent.includes('歌曲資訊')).click());
  await page.waitForSelector('[role=dialog] .song-info dl', { timeout: 5000 });
  const said = await page.evaluate(() => document.querySelector('[role=dialog] .song-info').textContent);
  ok(['人聲', '還沒分析', '曲目', 'Quiet Rooms', '播放', '響度', '檔案', 'SHA-256', '你的紀錄', '播放次數'].every((w) => said.includes(w)),
    'the song menu shows its info: ' + said.slice(0, 120));
  await page.evaluate(() => [...document.querySelectorAll('[role=dialog] button')].find((b) => b.textContent.trim() === '關閉').click());
  await sleep(300);
  await page.evaluate(() => [...document.querySelectorAll('.album-info .actions button')].find((b) => b.textContent.includes('播放')).click());
  await sleep(1200);
  await page.evaluate(() => document.querySelector('.player-bar .now')?.click());
  await page.waitForSelector('.now-playing .np-cover', { timeout: 5000 });
  // paused: the demo songs last 4 s
  await page.evaluate(() => document.querySelector('.now-playing [aria-label="暫停"]')?.click());
  await sleep(300);
  const over = await page.evaluate(() => { // the buttons laid over the cover
    const c = document.querySelector('.now-playing .np-cover').getBoundingClientRect();
    return [...document.querySelectorAll('.now-playing button')].filter((b) => {
      const r = b.getBoundingClientRect();
      return r.left < c.right && r.right > c.left && r.top < c.bottom && r.bottom > c.top;
    }).map((b) => b.getAttribute('aria-label'));
  });
  ok(over.every((l) => l === '檢視封面'), `nothing is laid over the player's cover but its own button: ${over}`);
  await page.evaluate(() => document.querySelector('.now-playing .np-top [aria-label="更多"]').click());
  await sleep(300);
  await page.evaluate(() => [...document.querySelectorAll('.menu [role=menuitem]')].find((b) => b.textContent.includes('歌曲資訊')).click());
  await page.waitForSelector('[role=dialog] .song-info dl', { timeout: 5000 });
  await page.evaluate(axeSrc);
  const res = await page.evaluate(async () => (await axe.run(document.querySelector('.dialog'), { runOnly: { type: 'tag',
    values: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa', 'best-practice'] } })).violations.map((v) => `${v.id} (${v.nodes[0].target.join(' ')}: ${v.nodes[0].any.map((a) => a.message).join(' ')})`));
  ok(res.length === 0, 'the player\'s menu shows the info, axe-core on it: ' + res.join('; '));
  await page.keyboard.press('Escape');
  await sleep(300);
}

// holding keeps the requests take says to until let go: their answers come late, as on a slow
// network. Let go, it says how many it held.
async function holding(page, take) {
  const held = [];
  const on = (req) => {
    if (req.isInterceptResolutionHandled()) return;
    if (take(req)) held.push(req);
    else req.continue();
  };
  await page.setRequestInterception(true);
  page.on('request', on);
  return async () => {
    page.off('request', on);
    for (const r of held) await r.continue();
    await sleep(300);
    await page.setRequestInterception(false);
    return held.length;
  };
}

// answers answers some of the requests itself: how(req) says with what ([status, body], and after how
// many ms), or nothing for the server to. It returns what ends that.
async function answers(page, how) {
  const on = async (req) => {
    if (req.isInterceptResolutionHandled()) return;
    const [status, body, after] = how(req) || [];
    if (after) await sleep(after);
    if (status) req.respond({ status, contentType: 'application/json', body: JSON.stringify(body) }).catch(() => {}); // the page is gone
    else req.continue();
  };
  await page.setRequestInterception(true);
  page.on('request', on);
  return async () => {
    page.off('request', on);
    await page.setRequestInterception(false);
  };
}

// module runs code with one of the client's modules, as m.
const module = (page, name, code) => page.evaluate(`import(new URL('${name}', document.querySelector('script[type=module]').src).href).then(async (m) => { ${code} })`);

// What the player shows, does and tells is one thing (review #328): a song loaded without playing, in
// place of one that played, is paused everywhere; a pause taken back while songs are picked does not
// hold them; removing the last song goes on as "next" does.
async function lastWord(page, token) {
  await page.evaluateOnNewDocument(() => {
    window.sounds = new Set();
    const { play } = HTMLMediaElement.prototype;
    HTMLMediaElement.prototype.play = function () { // eslint-disable-line func-names
      window.sounds.add(this);
      return play.call(this);
    };
  });
  await at(page, '');
  const tab = await module(page, 'presence.js', 'return m.tab');
  const state = async () => {
    await sleep(1300); // told a moment later
    const here = await module(page, 'player.js', `const s = m.player.get();
      return { sounds: [...window.sounds].some((a) => !a.paused && !a.src.startsWith('blob:')), index: s.index, count: s.queue.length, auto: !!s.queue[s.index]?.auto, title: s.queue[s.index]?.title,
        button: document.querySelector('.player-bar [aria-label="暫停"]') ? 'playing' : document.querySelector('.player-bar [aria-label="播放"]') ? 'paused' : '' }`);
    const there = (await api('GET', '/players', undefined, token)).find((p) => p.player === tab);
    return { ...here, told: there && there.state };
  };
  const agree = (s, playing) => s.sounds === playing && s.button === (playing ? 'playing' : 'paused') && s.told === s.button;
  const album = (await api('GET', '/albums?limit=10', undefined, token)).find((a) => a.title === 'Harbor Lights');
  const start = (index) => module(page, 'player.js', `const a = await (await fetch('/api/v1/albums/${album.id}')).json();
    m.playQueue(a.entries.map((e) => m.fromEntry(e, a)), ${index}); await new Promise((r) => setTimeout(r, 700))`);
  await module(page, 'player.js', "m.setMode('order'); m.setPrefs({ autoContinue: false })");

  await start(2);
  await module(page, 'player.js', 'm.removeAt(2)');
  const a = await state();
  await page.evaluate(() => document.querySelector('.player-bar [aria-label="播放"]')?.click());
  await sleep(300);
  const again = await module(page, 'player.js', 'return [...window.sounds].some((x) => !x.paused)');
  ok(agree(a, false) && a.index === 1 && a.count === 2 && again, `the last song taken out as it plays: the one before, paused here and for the others, and one press plays it: ${JSON.stringify(a)}, ${again} (#328)`);

  await start(0);
  let letGo = await holding(page, (r) => r.url().includes('/tracks/random'));
  await module(page, 'player.js', "m.playLibraryShuffle(); await new Promise((r) => setTimeout(r, 300)); m.pause(); await new Promise((r) => setTimeout(r, 300)); m.resume(); await new Promise((r) => setTimeout(r, 300))");
  await letGo();
  const b = await state();
  ok(agree(b, true) && b.auto, `paused and played again while songs are picked: they play: ${JSON.stringify(b)} (#328)`);

  await module(page, 'player.js', 'm.setPrefs({ autoContinue: true })');
  await start(2);
  letGo = await holding(page, (r) => r.url().includes('/tracks/random'));
  await module(page, 'player.js', 'm.removeAt(m.player.get().index)');
  await sleep(400);
  await letGo();
  const c = await state();
  ok(agree(c, true) && c.auto && c.index === 2, `the last song taken out with "keep playing": a song from the library follows, as with next: ${JSON.stringify(c)} (#328)`);

  expected.push(/\/tracks\/random/);
  const stop = await answers(page, (r) => (r.url().includes('/tracks/random') ? [418, { error: 'not now' }] : null));
  await start(2);
  await module(page, 'player.js', 'm.player.set({ queue: m.player.get().queue.slice(0, 3) }); m.removeAt(2)');
  const d = await state();
  await stop();
  expected.length = 0;
  ok(agree(d, false) && d.index === 1, `and none to be had: it stops at the last one there is: ${JSON.stringify(d)} (#328)`);
  await module(page, 'player.js', 'm.setPrefs({ autoContinue: false }); m.resetPlayer()');

  // A song waited for as its stream stands still, paused: an error of the element later is not for a
  // song wanted, and nothing plays. The song that ended the queue, played again, is a listen too.
  await start(0);
  const stalled = await module(page, 'player.js', `const a = [...window.sounds].find((x) => !x.paused && !x.src.startsWith('blob:'));
    a.dispatchEvent(new Event('waiting'));
    const before = m.player.get().buffering;
    m.pause();
    await new Promise((r) => setTimeout(r, 300));
    const paused = m.player.get().buffering;
    a.dispatchEvent(new Event('error'));
    await new Promise((r) => setTimeout(r, 1200));
    const s = m.player.get();
    return { before, paused, playing: s.playing, buffering: s.buffering }`);
  const e = await state();
  ok(stalled.before && !stalled.paused && !stalled.playing && !stalled.buffering && agree(e, false), `paused while its stream stands still, an error later plays nothing: ${JSON.stringify({ stalled, e })}`);

  await start(2);
  await module(page, 'player.js', 'm.seek(m.player.get().duration - 1)');
  await sleep(2500);
  const f = await state();
  const plays = [];
  const heard = (r) => r.method() === 'POST' && new URL(r.url()).pathname === '/api/v1/plays' && plays.push(JSON.parse(r.postData()));
  page.on('request', heard);
  await page.evaluate(() => document.querySelector('.player-bar [aria-label="播放"]')?.click());
  await sleep(2500);
  await module(page, 'player.js', 'm.pause()');
  await sleep(500);
  page.off('request', heard);
  ok(agree(f, false) && plays.length >= 2 && new Set(plays.map((p) => p.session)).size === 1 && plays.at(-1).listened_ms > 1000,
    `the last song played again once it ended is a listen too: ${JSON.stringify(plays.map((p) => [p.position_ms, p.listened_ms]))}`);
  await module(page, 'player.js', 'm.resetPlayer()');
}

// A list of 3,000 songs (review #332): the rows near are drawn, a song starting draws only its own
// again, and playing, selecting and dragging are for the whole list; back to it, it is where it was.
// And an address with a lone % opens a page (review #334).
async function longLists(page, token) {
  const songs = await api('GET', '/tracks?limit=5', undefined, token);
  const many = Array.from({ length: 3000 }, (_, i) => { // the first ones can play
    const t = songs[i % songs.length];
    return { ...t, id: 100000 + i, title: 'Song ' + (i + 1), asset: { ...t.asset, id: i < songs.length ? t.asset.id : 900000 + i } };
  });
  const stop = await answers(page, (r) => {
    const p = new URL(r.url()).pathname;
    if (p === '/api/v1/favorites') return [200, { tracks: many, albums: [] }];
    return p === '/api/v1/favorites/ids' ? [200, { tracks: many.map((t) => t.id), albums: [] }] : null;
  });
  expected.push(/\/(stream|assets|tracks)\/\d+/);
  await at(page, 'me/favorites');
  const rows = () => page.evaluate(() => document.querySelectorAll('main .track').length);
  const drawn = await rows();
  await page.evaluate(() => {
    window.changed = new Set();
    new MutationObserver((ms) => ms.forEach((m) => window.changed.add(m.target))).observe(document.querySelector('main .tracks'), { subtree: true, attributes: true, childList: true });
    document.querySelectorAll('main .track-main')[2].click();
  });
  await sleep(700);
  const played = await page.evaluate(() => ({ changed: window.changed.size, current: [...document.querySelectorAll('main .track.current .title')].map((t) => t.textContent) }));
  const queue = () => module(page, 'player.js', 'const s = m.player.get(); return { n: s.queue.length, index: s.index }');
  const q = await queue();
  await module(page, 'player.js', 'm.pause()');
  ok(drawn === 100 && played.changed <= 2 && played.current.join() === 'Song 3' && q.n === 3000 && q.index === 2,
    `3,000 favourites: ${drawn} rows drawn, a song played changes ${played.changed} of them and queues them all: ${JSON.stringify({ ...played, ...q })} (#332)`);

  const click = (sel, text) => page.evaluate((s, t) => [...document.querySelectorAll(s)].find((x) => x.textContent.includes(t)).click(), sel, text);
  await click('main .btn', '選取');
  await sleep(300);
  await click('.select-bar .btn', '全選');
  await sleep(300);
  const selected = await page.evaluate(() => document.querySelector('.select-info b').textContent);
  await click('main .btn', '完成');
  ok(selected.includes('3000'), `all of them selected: ${selected} (#332)`);

  const top = () => page.evaluate(() => Math.round(document.getElementById('content').scrollTop));
  for (let i = 0; i < 6; i++) {
    await page.evaluate(() => document.getElementById('content').scrollBy(0, 4000));
    await sleep(300);
  }
  const was = await top(), more = await rows();
  await page.evaluate(() => { location.hash = '#/library/albums'; });
  await sleep(1200);
  await page.goBack();
  let back = 0;
  for (let i = 0; i < 80 && (back = await top()) !== was; i++) await sleep(100);
  ok(was > 15000 && more > 300 && back === was, `scrolled down it goes on, and back to it is where it was: ${back} of ${was}, ${more} rows (#332)`);

  // The queue, from a song far into it; a song dragged there moves where it was dropped.
  await module(page, 'player.js', 'const s = m.player.get(); m.player.set({ index: 1499 })');
  await page.setViewport({ width: 1280, height: 1500 });
  await page.click('.player-bar .now');
  await sleep(900);
  const shown = () => page.evaluate(() => [...document.querySelectorAll('.queue-list .title')].map((t) => t.textContent));
  const near = await shown();
  const cur = await page.evaluate(() => document.querySelector('.queue-list .current .title')?.textContent);
  const at3 = await page.evaluate(() => [3, 5].map((i) => {
    const r = document.querySelectorAll('.queue-list .drag-handle')[i].getBoundingClientRect();
    return [r.x + r.width / 2, r.y + r.height / 2];
  }));
  await page.mouse.move(...at3[0]);
  await page.mouse.down();
  await page.mouse.move(at3[1][0], at3[1][1] + 4, { steps: 6 });
  await page.mouse.up();
  await sleep(300);
  const dragged = await shown();
  await page.evaluate(() => [...document.querySelectorAll('.queue button')].find((b) => b.textContent.includes('前面還有')).click());
  await sleep(400);
  const before = await shown();
  ok(near.length === 100 && near[0] === 'Song 1490' && cur === 'Song 1500' && dragged.slice(2, 6).join() === 'Song 1492,Song 1494,Song 1495,Song 1493'
    && before[0] === 'Song 1390' && before.length >= 200, `the queue of 3,000 begins near the song playing: ${near[0]}, ${cur}; dragged: ${dragged.slice(2, 6)}; those before on asking: ${before[0]}, ${before.length} (#332)`);
  await page.keyboard.press('Escape');
  await page.setViewport({ width: 1280, height: 900 });
  await module(page, 'player.js', 'm.resetPlayer()');
  await stop();

  // The library's own lists, all their pages loaded: back to one, it is drawn in parts, where it was.
  const covers = await api('GET', '/albums?limit=5', undefined, token);
  const lists = { albums: Array.from({ length: 2000 }, (_, i) => ({ ...covers[i % covers.length], id: 5000 + i, title: 'Album ' + (i + 1) })),
    artists: Array.from({ length: 2000 }, (_, i) => ({ id: 7000 + i, name: 'Artist ' + (i + 1), tracks: 3, kind: 'person' })), tracks: many.slice(0, 2000) };
  const stop2 = await answers(page, (r) => {
    const u = new URL(r.url()), list = r.method() === 'GET' && lists[u.pathname.replace('/api/v1/', '')], from = Number(u.searchParams.get('offset')) || 0;
    return list ? [200, list.slice(from, from + Number(u.searchParams.get('limit')))] : null;
  });
  const came = {};
  for (const [name, one] of [['albums', '.album-card'], ['artists', '.list .row'], ['tracks', '.track']]) {
    await at(page, 'library/' + name);
    const n = () => page.evaluate((s) => document.querySelectorAll('main ' + s).length, one);
    const end = () => page.evaluate(() => { const c = document.getElementById('content'); c.scrollTop = c.scrollHeight; });
    for (let i = 0; i < 60 && await n() < 2000; i++) {
      await end();
      await sleep(150);
    }
    await end();
    await sleep(500);
    const place = await top();
    await page.evaluate(() => { location.hash = '#/settings'; });
    await sleep(800);
    await page.evaluate((s) => {
      window.steps = [];
      new MutationObserver(() => {
        const k = document.querySelectorAll('main ' + s).length;
        if (k && k !== window.steps.at(-1)) window.steps.push(k);
      }).observe(document.body, { subtree: true, childList: true });
      history.back();
    }, one);
    let now = 0;
    for (let i = 0; i < 80 && ((now = await top()) !== place || await n() < 2000); i++) await sleep(100);
    const steps = await page.evaluate(() => window.steps);
    came[name] = { place, back: now, n: await n(), most: Math.max(...steps.map((k, i) => k - (steps[i - 1] || 0))) };
  }
  await stop2();
  ok(Object.values(came).every((c) => c.place > 5000 && c.back === c.place && c.n === 2000 && c.most <= 200), `back to 2,000 of the library, drawn in parts, where they were: ${JSON.stringify(came)}`);
  await at(page, 'library/%');
  ok(await page.evaluate(() => !!document.querySelector('main .page')), 'an address with a lone % opens a page (#334)');
  expected.length = 0;
}

// An album's collection in Bangumi, which takes seconds to answer: what is known shows at once and is
// asked again once, for the chip and the dialog alike; what was changed in the form stays; saving
// closes the dialog, sends what was changed, and one that failed opens again as it was filled in.
async function slowBangumi(page, token) {
  const album = (await api('GET', '/albums?limit=10', undefined, token)).find((a) => a.title === 'Quiet Rooms');
  const whole = await api('GET', '/albums/' + album.id, undefined, token);
  const subject = { id: 7, source_id: '700', name: 'Quiet Rooms', name_cn: '', date: '2026-01-01', score: 7.5, kind: 'album', image: false };
  let saved = { type: 2, rate: 0, comment: '', private: false, tags: ['OST'] };
  const now = { ...saved, type: 3, comment: 'said elsewhere' };
  const answer = (collection, stale) => ({ linked: true, username: 'demo', known: true, read_at: Date.now(), stale, collection, subject_tags: ['OST'], my_tags: [], subject });
  let fresh = 0, plain = 0, refuse = 0, old = null;
  const puts = [];
  const stop = await answers(page, (r) => {
    const u = new URL(r.url());
    if (u.pathname === `/api/v1/albums/${album.id}`) return [200, { ...whole, subject }];
    if (u.pathname === '/api/v1/bangumi/tags') return [200, { tags: ['Live'], subject_tags: ['OST', 'Vocal'], pending: false }, 600];
    if (u.pathname !== `/api/v1/albums/${album.id}/collection`) return null;
    if (r.method() === 'PUT') {
      const body = JSON.parse(r.postData());
      puts.push(body);
      if (refuse) return [418, { error: 'not now' }, refuse];
      saved = { ...now, ...body };
      setTimeout(() => { old = null; }, 850); // read from then on, it is as saved
      return [200, { collection: saved, read_at: Date.now() }, 900];
    }
    if (old) return u.searchParams.has('fresh') ? [200, answer(old, false), 1500] : [200, answer(old, true)]; // as before the save
    if (!u.searchParams.has('fresh')) return plain++, [200, answer(saved, true)];
    fresh++;
    return [200, answer(fresh === 1 ? now : saved, false), 2500];
  });
  expected.push(/\/collection$/);
  await page.goto(base + '/app/#/album/' + album.id);
  await page.reload();
  const chip = () => page.evaluate(() => document.querySelector('button.work-chip, .work-chip + button')?.textContent || '');
  await page.waitForFunction(() => document.querySelector('.work-chip + button')?.textContent.includes('聽過'), { timeout: 2000 });
  await page.evaluate(() => document.querySelector('.work-chip + button').click());
  await sleep(300);
  const form = () => page.evaluate(() => {
    const d = document.querySelector('[role=dialog]');
    return d && { type: d.querySelector('.collection-type .on')?.textContent, rate: d.querySelectorAll('.star.on').length, comment: d.querySelector('textarea')?.value,
      note: d.querySelector('.collection-as')?.textContent, tags: [...d.querySelectorAll('.tag-picks button')].map((b) => b.textContent), h: d.querySelector('.collection-type')?.getBoundingClientRect().top };
  });
  const press = (label) => page.evaluate((l) => [...document.querySelectorAll('[role=dialog] button')].find((b) => b.textContent.trim() === l || b.getAttribute('aria-label') === l).click(), label);
  const first = await form();
  await press('8 分');
  await sleep(3200);
  const later = await form();
  await picture(page, 'bangumi-collection');
  ok(first?.type === '聽過' && first.note.includes('正在向 Bangumi') && later.type === '在聽' && later.comment === 'said elsewhere' && later.rate === 8 && later.h === first.h
    && later.tags.includes('Vocal') && fresh === 1 && plain === 1, `a slow Bangumi: the form at once, then as it is now, but for what was changed, asked once: ${JSON.stringify({ first, later, fresh, plain })}`);
  await press('儲存到 Bangumi');
  await sleep(300);
  const saving = { open: !!(await form()), chip: await chip() };
  await sleep(1300);
  ok(!saving.open && saving.chip.includes('儲存中') && (await chip()).includes('在聽 ★8') && JSON.stringify(puts) === '[{"type":3,"rate":8}]',
    `saving closes the dialog and sends what was changed: ${JSON.stringify({ saving, puts })}, then ${await chip()}`);
  refuse = 300;
  await page.evaluate(() => document.querySelector('.work-chip + button').click());
  await sleep(2900);
  await press('5 分');
  await press('儲存到 Bangumi');
  await sleep(900);
  const back = await chip();
  await page.evaluate(() => [...document.querySelectorAll('.toast button')].find((b) => b.textContent.includes('重新開啟')).click());
  await sleep(500);
  const reopened = await form();
  ok(back.includes('★8') && reopened?.rate === 5, `one that failed: as before on the page, and opens again as filled in: ${back}, ${JSON.stringify(reopened)}`);
  // Failed again, and opened by the button of the page, the toast long gone; let go of, it opens as it is.
  await sleep(2600); // asked again after the failure
  await press('儲存到 Bangumi');
  await sleep(9000);
  const openForm = async () => {
    await page.evaluate(() => document.querySelector('.work-chip + button').click());
    await sleep(400);
    return form();
  };
  const toastLeft = await page.evaluate(() => [...document.querySelectorAll('.toast button')].some((b) => b.textContent.includes('重新開啟')));
  const unsaved = await openForm();
  await press('取消');
  await sleep(300);
  const letGo = await openForm();
  ok(!toastLeft && unsaved?.rate === 5 && unsaved.note.includes('沒能儲存') && letGo?.rate === 8 && !letGo.note.includes('沒能儲存'),
    `and later, from the page's button, until let go of: ${JSON.stringify({ toastLeft, unsaved, letGo })}`);
  // The page left and come back to while a change is being saved: what is read then may be from before
  // it, and does not take its place.
  refuse = 0;
  await press('9 分');
  await sleep(2600);
  old = { ...saved };
  await press('儲存到 Bangumi');
  await sleep(200);
  await page.evaluate(() => { location.hash = '#/settings'; });
  await sleep(200);
  await page.goBack();
  await sleep(5000);
  ok((await chip()).includes('★9'), `read while it was being saved, it stays as saved: ${await chip()}`);
  // Opened again while a change is being saved that then fails: the change comes back to it.
  refuse = 1500;
  await openForm();
  await sleep(2600);
  await press('3 分');
  await press('儲存到 Bangumi');
  await sleep(300);
  const meanwhile = await openForm();
  await sleep(4500);
  const given = await form();
  ok(given?.rate === 3, `one that failed with the form open again: what was filled in is back in it: ${JSON.stringify({ meanwhile, given })}`);
  await press('取消');
  await stop();
  expected.length = 0;
  await at(page, '');
}

// Answers that come late, and choices made with buttons (reviews #295, #296, #297, #299): a dialog
// changed with its buttons is kept from a tap outside; a save answered after its dialog was left,
// or that dialog's "discard" toast, does not close the next one; the vocals settings read once,
// and two changes saved one after the other both hold; songs picked while the player was paused
// do not play, nor once it was stopped and cleared.
async function lateAnswers(page, token) {
  const album = (await api('GET', '/albums?limit=10', undefined, token)).find((a) => a.title === 'Quiet Rooms');
  await at(page, 'album/' + album.id);
  const choose = (label) => page.evaluate((l) => [...document.querySelectorAll('[role=dialog] [role=radio]')].find((b) => b.textContent.trim() === l).click(), label);
  const chosen = (label) => page.evaluate((l) => [...document.querySelectorAll('[role=dialog] [role=radio]')].find((b) => b.textContent.trim() === l)?.getAttribute('aria-checked'), label);
  const button = (label) => page.evaluate((l) => [...document.querySelectorAll('[role=dialog] button')].find((b) => b.textContent.trim() === l).click(), label);
  const outside = async () => {
    await page.mouse.click(4, 450);
    await sleep(300);
  };
  const menuItem = async (text) => {
    await page.evaluate((t) => [...document.querySelectorAll('.menu [role=menuitem]')].find((b) => b.textContent.includes(t)).click(), text);
    await page.waitForSelector('[role=dialog] .choices', { timeout: 5000 });
  };
  const songVocals = async (i) => {
    const box = await (await page.$$('main .tracks .track-main'))[i].boundingBox();
    await page.mouse.click(box.x + 60, box.y + 10, { button: 'right' });
    await sleep(300);
    await menuItem('人聲判定');
  };
  const escape = async () => {
    await page.keyboard.press('Escape');
    await sleep(300);
  };

  // #295: the album's songs said sung, then a tap outside: kept, the choice too.
  await page.evaluate(() => document.querySelector('.album-info .actions [aria-label="更多"]').click());
  await sleep(300);
  await menuItem('人聲判定');
  await choose('有人聲');
  await outside();
  ok(!!(await page.$('[role=dialog] .choices')) && (await chosen('有人聲')) === 'true', 'the album\'s songs said sung stay chosen on a tap outside (#295)');
  await escape();

  // #299: one song's dialog changed and left, its "discard" toast up; another song's opened.
  await songVocals(0);
  await choose('有人聲');
  await outside();
  const toastUp = !!(await page.$('.toast-action'));
  await button('取消');
  await sleep(300);
  await songVocals(1);
  await choose('說話');
  const discard = await page.evaluate(() => {
    const b = [...document.querySelectorAll('.toast-action')].find((x) => x.textContent.includes('捨棄'));
    b?.click();
    return !!b;
  });
  await sleep(300);
  ok(toastUp && !discard && (await chosen('說話')) === 'true', `the first dialog's "discard" goes with it: up ${toastUp}, still there ${discard} (#299)`);
  await escape();
  // ... and its save answered once the other is open.
  await songVocals(0);
  await choose('有人聲');
  const letSave = await holding(page, (r) => r.method() === 'PUT' && /\/api\/v1\/tracks\/\d+\/vocals$/.test(r.url()));
  await button('儲存');
  await sleep(300);
  await escape();
  await songVocals(1);
  await choose('說話');
  const saved = await letSave();
  await sleep(500);
  ok(saved === 1 && (await chosen('說話')) === 'true', `a save answered late does not close the next dialog: held ${saved} (#299)`);
  await escape();
  const songs = (await api('GET', '/tracks?limit=50', undefined, token)).filter((t) => ['Paper Window', 'Stairwell'].includes(t.title));
  await api('POST', '/tracks/vocals', { tracks: songs.map((t) => t.id), vocals: '' }, token);

  // #296: the settings read once; the album switch saved, and before its answer the threshold.
  let reads = 0;
  const count = (r) => { if (r.method() === 'GET' && /\/api\/v1\/vocals$/.test(r.url())) reads++; };
  await page.evaluate(() => { location.hash = '#/settings?s=playback'; });
  await sleep(1500); // its reads done: the page reloaded is counted
  page.on('request', count);
  await page.reload();
  await page.waitForSelector('main .page > *', { timeout: 10000 });
  await sleep(1500);
  const opened = reads; // reads after the writes: one more, as they were answered out of turn
  const letAlbum = await holding(page, (r) => r.method() === 'PUT' && /\/api\/v1\/vocals$/.test(r.url()) && (r.postData() || '').includes('album'));
  await page.evaluate(() => {
    const c = [...document.querySelectorAll('.section-title')].find((x) => x.firstChild.textContent.trim() === '人聲偵測').nextElementSibling;
    [...c.querySelectorAll('label.toggle-row')].find((l) => l.textContent.includes('跟著同一張專輯')).querySelector('input').click();
    const i = [...c.querySelectorAll('label.num-field')].find((l) => l.textContent.includes('判定為有人聲')).querySelector('input');
    i.value = '95';
    i.dispatchEvent(new Event('input', { bubbles: true }));
  });
  await sleep(300);
  await page.evaluate(() => {
    const c = [...document.querySelectorAll('.section-title')].find((x) => x.firstChild.textContent.trim() === '人聲偵測').nextElementSibling;
    [...c.querySelectorAll('.actions button')].find((b) => b.textContent.trim() === '儲存').click();
  });
  await sleep(800);
  const albumHeld = await letAlbum();
  await sleep(500);
  page.off('request', count);
  const cfg = (await api('GET', '/vocals', undefined, token)).config;
  const shown = await page.evaluate(() => {
    const c = [...document.querySelectorAll('.section-title')].find((x) => x.firstChild.textContent.trim() === '人聲偵測').nextElementSibling;
    return [...c.querySelectorAll('label.toggle-row')].find((l) => l.textContent.includes('跟著同一張專輯')).querySelector('input').checked;
  });
  ok(opened === 1 && albumHeld === 1 && cfg.album === true && cfg.hi === 0.95 && shown,
    `the vocals settings: read ${opened} time(s) on opening, album answered late ${albumHeld}, then ${JSON.stringify({ album: cfg.album, hi: cfg.hi, shown })} (#296)`);
  await api('PUT', '/vocals', { album: false, hi: 0.92 }, token);

  // #297: an album picked at random while the player was paused is queued, not played; picked while
  // it was stopped and cleared, dropped.
  await at(page, '');
  const home = (text) => page.evaluate((t) => [...document.querySelectorAll('main button')].find((b) => b.textContent.includes(t)).click(), text);
  await home('全曲庫隨機播放'); // plays on and on
  await sleep(1500);
  const barNow = () => page.evaluate(() => ({ play: !!document.querySelector('.player-bar [aria-label="播放"]'), pause: !!document.querySelector('.player-bar [aria-label="暫停"]'),
    toast: [...document.querySelectorAll('.toast')].map((t) => t.textContent).join(' ') }));
  const pauseBar = () => page.evaluate(() => {
    const b = document.querySelector('.player-bar [aria-label="暫停"]');
    b?.click();
    return !!b;
  });
  const letShuffle = await holding(page, (r) => r.url().includes('/api/v1/tracks/random'));
  await home('全曲庫隨機播放');
  await sleep(300);
  const pausedFirst = await pauseBar();
  await sleep(300);
  const shuffled = await letShuffle();
  await sleep(1500);
  const afterShuffle = await barNow();
  ok(pausedFirst && shuffled >= 1 && afterShuffle.play && !afterShuffle.pause, `the whole library picked while paused: not played: ${JSON.stringify({ ...afterShuffle, toast: undefined })} (#297)`);
  await page.evaluate(() => document.querySelector('.player-bar [aria-label="播放"]').click());
  await sleep(1500);
  let letPick = await holding(page, (r) => r.url().includes('/api/v1/albums/random'));
  await home('隨便聽一張');
  await sleep(300);
  const paused = await pauseBar();
  await sleep(300);
  let picked = await letPick();
  await sleep(1500);
  const bar = await barNow();
  ok(paused && picked === 1 && bar.play && !bar.pause && bar.toast.includes('已排入'), `picked while paused: queued, not played: ${JSON.stringify(bar)} (#297)`);
  letPick = await holding(page, (r) => r.url().includes('/api/v1/albums/random'));
  await home('隨便聽一張');
  await sleep(300);
  await page.evaluate(() => document.querySelector('.player-bar [aria-label="播放佇列"]').click());
  await sleep(800);
  await page.evaluate(() => [...document.querySelectorAll('button')].find((b) => b.textContent.trim() === '停止並清空').click());
  await sleep(500);
  picked = await letPick();
  await sleep(1500);
  ok(picked === 1 && !(await page.$('.player-bar:not(.elsewhere)')), 'picked while stopped and cleared: dropped (#297)');
}

// Links on a slow network, and going back: the artist of a song, answered once the user went on to
// another page or is filling a dialog in, leads nowhere; from now playing, one step back is the page
// under it; the favourites not answered are asked for again; and a playlist is deleted once.
async function lateLinks(page, token) {
  const albums = await api('GET', '/albums?limit=10', undefined, token);
  const [one, two] = ['Quiet Rooms', 'Harbor Lights'].map((t) => albums.find((a) => a.title === t));
  const press = (sel, text) => page.evaluate((s, t) => {
    const e = [...document.querySelectorAll(s)].find((x) => x.textContent.includes(t) || x.getAttribute('aria-label') === t);
    if (!e) throw new Error(`no ${s} "${t}"`);
    e.click();
  }, sel, text);
  const hash = () => page.evaluate(() => location.hash);
  const said = () => page.evaluate(() => [...document.querySelectorAll('.toast')].map((t) => t.textContent).join(' '));
  const artist = async () => {
    await press('main .row-more', '更多');
    await sleep(300);
    await press('.menu [role=menuitem]', '前往歌手');
    await sleep(900);
  };
  const track = (r) => r.method() === 'GET' && /\/api\/v1\/tracks\/\d+$/.test(r.url());
  await at(page, 'album/' + one.id);
  let letGo = await holding(page, track);
  await artist();
  const waiting = await said();
  await page.evaluate((id) => { location.hash = '#/album/' + id; }, two.id);
  await sleep(500);
  const held = await letGo();
  await sleep(700);
  const page1 = await hash();
  letGo = await holding(page, track);
  await artist();
  await press('main .row-more', '更多');
  await sleep(300);
  await press('.menu [role=menuitem]', '加入歌單');
  await sleep(600);
  await page.type('[role=dialog] input', 'Evening walk');
  await letGo();
  await sleep(700);
  const typed = await page.evaluate(() => document.querySelector('[role=dialog] input')?.value);
  await page.keyboard.press('Escape');
  await sleep(400);
  await artist();
  const led = (await hash()).startsWith('#/artist/') || !!(await page.$('.menu')); // or which of them, when it has several
  ok(led && held === 1 && waiting.includes('正在讀取歌手') && page1 === '#/album/' + two.id && typed === 'Evening walk',
    `the artist answered once the user went on leads nowhere: ${JSON.stringify({ held, waiting, page1, typed, led })}`);

  await at(page, 'album/' + one.id);
  await press('.album-info .actions button', '播放');
  await sleep(800);
  await page.evaluate(() => { location.hash = '#/settings'; });
  await sleep(500);
  await page.click('.player-bar .now');
  await sleep(700);
  await page.evaluate(() => document.querySelector('.np-info a.link').click());
  await sleep(700);
  const there = { at: await hash(), open: await page.evaluate(() => !!document.querySelector('.now-playing:not(.leaving *)')) };
  await page.goBack();
  await sleep(500);
  const back = await hash();
  await page.goForward();
  await sleep(500);
  const forward = await hash();
  await page.click('.player-bar .now'); // the page under it is the one it leads to
  await sleep(700);
  await page.evaluate(() => document.querySelector('.np-info a.link').click());
  await sleep(700);
  const same = { at: await hash(), open: await page.evaluate(() => !!document.querySelector('.now-playing:not(.leaving *)')) };
  await page.goBack();
  await sleep(500);
  const backAgain = await hash();
  await module(page, 'player.js', 'm.resetPlayer()');
  ok(there.at === '#/album/' + one.id && !there.open && back === '#/settings' && forward === there.at, `a link of now playing, and one step back: ${JSON.stringify({ there, back, forward })}`);
  ok(same.at === there.at && !same.open && backAgain === '#/settings', `and one to the page under it closes now playing: ${JSON.stringify({ same, backAgain })}`);

  // Saved twice before the first answer, the second refused: what was typed last stays in the form.
  expected.push(/\/settings\/resources$/);
  const settings = await api('GET', '/settings', undefined, token), res = settings.resources.saved;
  let puts = 0;
  const stopSaving = await answers(page, (r) => {
    if (r.method() !== 'PUT' || !r.url().endsWith('/settings/resources')) return null;
    return ++puts === 1 ? [200, { ...settings, resources: { ...settings.resources, saved: { ...res, cache_mib: 2200 } } }, 900] : [418, { error: 'not now' }, 1800];
  });
  await at(page, 'settings?s=service');
  const field = '.settings-form input[type=number]';
  const fill = async (value) => {
    await page.evaluate((s, was, v) => {
      const e = [...document.querySelectorAll(s)].find((x) => was.includes(x.value));
      e.id = 'cache-size';
      e.value = v;
      e.dispatchEvent(new Event('input', { bubbles: true }));
    }, field, [String(res.cache_mib), '2200'], value);
    await sleep(100);
    await page.evaluate(() => [...document.querySelector('#cache-size').closest('.settings-form').querySelectorAll('button')].find((b) => b.textContent.trim() === '儲存').click());
    await sleep(100);
  };
  await fill('2200');
  await fill('2300');
  await sleep(3500);
  const kept = await page.evaluate(() => document.querySelector('#cache-size').value);
  await stopSaving();
  expected.length = 0;
  ok(puts === 2 && kept === '2300', `saved twice, the second time refused: the form says ${kept} (${puts} saves)`);

  await api('PUT', '/favorites/tracks/' + (await api('GET', '/albums/' + one.id, undefined, token)).entries[0].track_id, undefined, token);
  expected.push(/\/favorites\/ids$/);
  let asked = 0;
  const stop = await answers(page, (r) => (r.url().endsWith('/favorites/ids') && !asked++ ? [418, { error: 'not now' }] : null));
  await at(page, 'album/' + one.id);
  const hearts = () => page.evaluate(() => document.querySelectorAll('.fav-mark').length);
  const none = await hearts();
  await sleep(2000);
  const some = await hearts();
  await stop();
  expected.length = 0;
  await api('DELETE', '/favorites/tracks/' + (await api('GET', '/albums/' + one.id, undefined, token)).entries[0].track_id, undefined, token);
  ok(none === 0 && some === 1 && asked === 2, `the favourites not answered are asked for again: ${none}, then ${some}`);

  const list = await api('POST', '/playlists', { name: 'Evening walk' }, token);
  await at(page, 'playlist/' + list.id);
  await press('.album-head [aria-label]', '更多');
  await sleep(300);
  await press('.menu [role=menuitem]', '刪除歌單');
  await sleep(400);
  letGo = await holding(page, (r) => r.method() === 'DELETE');
  const del = () => page.evaluate(() => {
    const b = document.querySelector('[role=dialog] .btn.danger');
    b.click();
    return b.disabled;
  });
  await del();
  await sleep(300);
  const off = await del();
  await sleep(200);
  const n = await letGo();
  await sleep(700);
  const last = await said();
  ok(off && n === 1 && last.includes('已刪除「Evening walk」') && !last.includes('不在了') && (await hash()) === '#/me/playlists', `a playlist deleted by two presses, once: ${JSON.stringify({ off, n, last })}`);
}

// A browser with more tabs than connections (HTTP/1.1: six a site): each still opens its page.
async function manyTabs(browser) {
  const tabs = [];
  const shown = [];
  for (let i = 0; i < 8; i++) {
    const p = await browser.newPage();
    tabs.push(p);
    await p.bringToFront();
    p.goto(base + '/app/#/library/albums').catch(() => {});
    const by = Date.now() + 15000;
    let there = false;
    while (!there && Date.now() < by) {
      await sleep(300);
      there = await Promise.race([p.evaluate(() => !!document.querySelector('main .album-card')).catch(() => false), sleep(1000).then(() => false)]);
    }
    shown.push(there);
    if (!there) break;
    await sleep(1000);
  }
  await tabs[0].bringToFront();
  await sleep(5000);
  const again = await module(tabs[0], 'remote.js', 'return m.devices.get().connected').catch(() => null);
  const kept = await Promise.all(tabs.map((p) => Promise.race([module(p, 'remote.js', 'return m.devices.get().connected').catch(() => null), sleep(2000).then(() => null)])));
  for (const p of tabs) await p.close();
  ok(shown.length === 8 && shown.every(Boolean) && again === true && kept.filter(Boolean).length <= 4, `eight tabs each open their page: ${JSON.stringify({ shown, again, kept })}`);
}

// Pages left open on what changed since, and answers slower than asked for (reviews #303, #305,
// #309, #312): a dialog left open on an RSS source deleted since, and one added, deletes nothing; on
// an album whose songs changed since, removes nothing; the vocals settings asked every 3 seconds and
// answered in 4.4 show what they answer; an album picked at random by a device controlled from
// here, paused meanwhile, is queued there, not played, nor played here once the control ends.
async function staleAndRemote(page, token, browser) {
  const button = (label) => page.evaluate((l) => [...document.querySelectorAll('[role=dialog] button')].find((b) => b.textContent.trim() === l).click(), label);
  const toasts = () => page.evaluate(() => [...document.querySelectorAll('.toast')].map((t) => t.textContent).join(' '));
  expected.push(/\/api\/v1\/rss\/sources\/\d+$/, /\/api\/v1\/albums\/\d+\?members=/);
  // #303
  const old = await api('POST', '/rss/sources', { name: 'OldFeed', url: 'https://feeds.example/old', enabled: false }, token);
  await at(page, 'feeds?tab=sources');
  await page.evaluate(() => [...document.querySelectorAll('.source-list .task')].find((t) => t.textContent.includes('OldFeed')).querySelector('[aria-label="更多"]').click());
  await sleep(300);
  await page.evaluate(() => [...document.querySelectorAll('.menu [role=menuitem]')].find((b) => b.textContent.includes('刪除')).click());
  await sleep(300);
  await api('DELETE', '/rss/sources/' + old.id, undefined, token);
  const added = await api('POST', '/rss/sources', { name: 'NewFeed', url: 'https://feeds.example/new', enabled: false }, token);
  await button('刪除');
  await sleep(800);
  const said = await toasts();
  const left = (await api('GET', '/rss/sources', undefined, token)).map((x) => x.name);
  ok(added.id !== old.id && left.includes('NewFeed') && said.includes('已經不在了'), `a dialog left open on a source deleted since: ${JSON.stringify({ old: old.id, added: added.id, left, said })} (#303)`);
  await api('DELETE', '/rss/sources/' + added.id, undefined, token);

  // #305
  const album = (await api('GET', '/albums?limit=10', undefined, token)).find((a) => a.title === 'Quiet Rooms');
  const before = (await api('GET', '/albums/' + album.id, undefined, token)).entries;
  await at(page, 'album/' + album.id);
  await page.evaluate(() => document.querySelector('.album-info .actions [aria-label="更多"]').click());
  await sleep(300);
  await page.evaluate(() => [...document.querySelectorAll('.menu [role=menuitem]')].find((b) => b.textContent.includes('移除專輯')).click());
  await sleep(300);
  const elsewhere = await api('POST', `/albums/${album.id}/remove`, { entries: [before[0].entry_id] }, token); // another page takes a song off it
  await button('移除');
  await sleep(800);
  const told = await toasts();
  const after = (await api('GET', '/albums/' + album.id, undefined, token)).entries;
  await api('POST', `/edits/${elsewhere.group}/undo`, undefined, token);
  ok(after.length === before.length - 1 && told.includes('在別處有了變動'), `removing an album whose songs changed since: ${after.length} of ${before.length} left, ${JSON.stringify(told)} (#305)`);
  expected.length = 0;

  // #309: the first answer at once, a scan running; then each in 4.4 seconds, the scan done.
  const real = await api('GET', '/vocals', undefined, token);
  let asked = 0, out = 0, most = 0;
  const slow = async (req) => {
    if (req.isInterceptResolutionHandled()) return;
    if (req.method() !== 'GET' || !req.url().endsWith('/api/v1/vocals')) return req.continue();
    const n = ++asked;
    most = Math.max(most, ++out);
    const body = JSON.stringify({ ...real, available: true, model: true, config: { ...real.config, on: true },
      counts: { ...real.counts, unknown: 0, pending: n === 1 ? 2 : 0 }, scan: n === 1 ? { running: true, done: 0 } : { running: false, done: 2 } });
    if (n > 1) await sleep(4400);
    out--;
    req.respond({ status: 200, contentType: 'application/json', body }).catch(() => {});
  };
  await page.goto(base + '/app/#/settings?s=playback');
  await sleep(1000);
  await page.setRequestInterception(true);
  page.on('request', slow);
  await page.reload();
  await page.waitForSelector('main .page > *', { timeout: 10000 });
  const card = () => page.evaluate(() => {
    const c = [...document.querySelectorAll('.section-title')].find((x) => x.firstChild.textContent.trim() === '人聲偵測')?.nextElementSibling;
    return c ? { running: c.textContent.includes('正在分析'), stop: [...c.querySelectorAll('button')].some((b) => b.textContent.trim() === '停止') } : null;
  });
  await sleep(1500);
  const running = await card();
  await sleep(14500);
  const done = await card();
  page.off('request', slow);
  await page.setRequestInterception(false);
  ok(running?.running && running.stop && done && !done.running && !done.stop && asked >= 2 && most === 1,
    `the vocals settings answered slower than asked, one read at a time: ${JSON.stringify({ running, done, asked, most })} (#309)`);

  // #312: B plays; A controls it.
  const b = await browser.newPage();
  await b.setViewport({ width: 1280, height: 900 });
  b.on('pageerror', (e) => errors.push(`B ${b.url()}: ${e.message}`));
  b.on('console', (m) => m.type() === 'error' && !meant(m) && errors.push(`B ${b.url()}: ${m.text()}`));
  const home = (p, t) => p.evaluate((t) => [...document.querySelectorAll('main button')].find((x) => x.textContent.includes(t)).click(), t);
  const bar = (p) => p.evaluate(() => ({ play: !!document.querySelector('.player-bar [aria-label="播放"]'), pause: !!document.querySelector('.player-bar [aria-label="暫停"]') }));
  const mod = (p, name) => `import(new URL('${name}', document.querySelector('script[type=module]').src).href)`;
  await at(b, '');
  await home(b, '隨便聽一張');
  await sleep(2500);
  const bTab = await b.evaluate(`${mod(b, 'presence.js')}.then((m) => m.tab)`);
  await at(page, '');
  await page.evaluate(`(async () => {
    const R = await ${mod(page, 'remote.js')};
    for (let i = 0; i < 50 && !R.devices.get().list.some((d) => d.player === '${bTab}'); i++) await new Promise((r) => setTimeout(r, 100));
    R.controlDevice(R.devices.get().list.find((d) => d.player === '${bTab}'));
  })()`);
  await sleep(1500);
  const playingB = await bar(b);
  const round = async (end) => {
    const letB = await holding(b, (r) => r.url().includes('/api/v1/albums/random'));
    await home(page, '隨便聽一張'); // asked of B
    await sleep(800);
    const paused = await page.evaluate(() => {
      const x = document.querySelector('.player-bar [aria-label="暫停"]');
      x?.click();
      return !!x;
    });
    await sleep(1200);
    if (end) await page.evaluate(`${mod(page, 'remote.js')}.then((R) => R.endControl())`);
    await sleep(300);
    const picked = await letB();
    await sleep(2500);
    return { paused, picked, a: await bar(page), aPlaying: await page.evaluate(`${mod(page, 'player.js')}.then((P) => P.player.get().playing)`), b: await bar(b),
      bQueued: await b.evaluate(`${mod(b, 'player.js')}.then((P) => P.player.get().queue.length)`), said: await toasts() };
  };
  const kept = await round(false);
  await page.evaluate(() => document.querySelector('.player-bar [aria-label="播放"]')?.click()); // B plays again
  await sleep(1500);
  const ended = await round(true);
  ok(playingB.pause && kept.paused && kept.picked === 1 && kept.b.play && !kept.b.pause && kept.a.play && !kept.aPlaying && kept.said.includes('已排入'),
    `an album picked by a device controlled, paused meanwhile: queued there, not played: ${JSON.stringify({ playingB, kept })} (#312)`);
  ok(ended.paused && ended.picked === 1 && ended.b.play && !ended.b.pause && !ended.aPlaying,
    `and the control ended meanwhile: nothing plays, there or here: ${JSON.stringify(ended)} (#312)`);

  // Paused there, which this page has not heard of yet (its stream held up): its button still says
  // pause, and pressing it does not have B play.
  await b.evaluate(`${mod(b, 'player.js')}.then((P) => P.resume())`);
  await page.evaluate(`(async () => {
    const R = await ${mod(page, 'remote.js')};
    R.controlDevice(R.devices.get().list.find((d) => d.player === '${bTab}'));
  })()`);
  await sleep(1500);
  const shows = (await bar(page)).pause;
  await page.evaluate(`${mod(page, 'remote.js')}.then((R) => { // as last heard, whatever comes
    const was = R.devices.get().list;
    window.unhear = R.devices.subscribe((s) => { if (s.list !== was) R.devices.set({ list: was }); });
  })`);
  await b.evaluate(`${mod(b, 'player.js')}.then((P) => P.pause())`);
  await sleep(1000);
  const stillShows = (await bar(page)).pause;
  await page.evaluate(() => document.querySelector('.player-bar [aria-label="暫停"]').click());
  await sleep(1500);
  const bAfter = await bar(b);
  await page.evaluate(`window.unhear(); ${mod(page, 'remote.js')}.then((R) => R.endControl())`);
  ok(shows && stillShows && bAfter.play && !bAfter.pause, `pause pressed for a device paused there meanwhile leaves it paused: ${JSON.stringify({ shows, stillShows, bAfter })}`);

  // #320: albums selected here to be played on B, still being read while C is controlled instead, are
  // not played on C, which is paused; nor added to its queue. Paused there while they are read, they are
  // queued there, not played.
  const c = await browser.newPage();
  await c.setViewport({ width: 1280, height: 900 });
  c.on('pageerror', (e) => errors.push(`C ${c.url()}: ${e.message}`));
  await at(c, '');
  await home(c, '隨便聽一張');
  await sleep(2000);
  await c.evaluate(`${mod(c, 'player.js')}.then((P) => P.pause())`);
  const cTab = await c.evaluate(`${mod(c, 'presence.js')}.then((m) => m.tab)`);
  const state = (p) => p.evaluate(`${mod(p, 'player.js')}.then((P) => { const s = P.player.get(); return { playing: s.playing, queue: s.queue.map((q) => q.title) }; })`);
  const control = (to) => page.evaluate(`(async () => {
    const R = await ${mod(page, 'remote.js')};
    for (let i = 0; i < 50 && !R.devices.get().list.some((d) => d.player === '${to}'); i++) await new Promise((r) => setTimeout(r, 100));
    R.controlDevice(R.devices.get().list.find((d) => d.player === '${to}'));
  })()`);
  const press = (sel, text) => page.evaluate((s, t) => [...document.querySelectorAll(s)].find((x) => x.textContent.trim() === t).click(), sel, text);
  await at(page, 'library/albums');
  await press('main button', '選取');
  await sleep(300);
  await page.evaluate(() => [...document.querySelectorAll('main .album-card')].forEach((a) => a.click()));
  await sleep(300);
  const album2 = (r) => /\/api\/v1\/albums\/\d+$/.test(r.url());
  const was = await state(c);
  const moved = {};
  for (const what of ['播放', '加入佇列']) {
    await control(bTab);
    await sleep(500);
    const let1 = await holding(page, album2);
    await press('.select-actions button', what);
    await sleep(300);
    await control(cTab);
    await sleep(500);
    const n = await let1();
    await sleep(1500);
    moved[what] = { n, c: await state(c), said: await toasts() };
  }
  ok(!was.playing && was.queue.length > 0 && Object.values(moved).every((m) => m.n >= 2 && !m.c.playing && m.c.queue.join() === was.queue.join()) && moved['加入佇列'].said.includes('裝置換了'),
    `albums asked of one device while another is controlled since: ${JSON.stringify({ was, moved })} (#320)`);
  await b.evaluate(`${mod(b, 'player.js')}.then((P) => P.resume())`);
  await sleep(1000);
  await control(bTab);
  await sleep(1000);
  const let2 = await holding(page, album2);
  await press('.select-actions button', '播放');
  await sleep(300);
  const stopped = await page.evaluate(() => {
    const x = document.querySelector('.player-bar [aria-label="暫停"]');
    x?.click();
    return !!x;
  });
  await sleep(1000);
  await let2();
  await sleep(1500);
  const heldB = await state(b), saidB = await toasts();
  ok(stopped && !heldB.playing && heldB.queue.length === 5 && saidB.includes('已排入'), `albums asked of a device paused since are queued there, not played: ${JSON.stringify({ stopped, heldB, saidB })} (#320)`);
  await page.evaluate(`${mod(page, 'remote.js')}.then((R) => R.endControl())`);
  await b.evaluate(`${mod(b, 'player.js')}.then((P) => P.pause())`);
  await b.close();
  await c.close();
  await at(page, '');
}

// A page offers a release newer than its own when it starts (a tab the browser brought back from what it
// kept), though the network was not there at first, and when its stream is back after the server's
// restart; one put off is not offered again, the next one is. A backup place the server refuses is not
// shown as chosen.
async function leftOpen(page) {
  await at(page, 'library/albums');
  await sleep(1000);
  ok(!(await page.$('.update-bar')), 'the release the page runs is not offered');
  const fake = await page.evaluateOnNewDocument(() => {
    const real = window.fetch, Stream = window.EventSource;
    window.release = { now: 'v/000000000000', asked: 0 };
    window.fetch = (u, o) => (!String(u).endsWith('/app/version') ? real(u, o)
      : ++window.release.asked === 1 ? Promise.reject(new TypeError('not on the network yet')) : Promise.resolve(new Response(window.release.now)));
    window.EventSource = class extends Stream { constructor(...a) { super(...a); window.release.stream = this; } };
  });
  await at(page, 'library/albums');
  await page.waitForSelector('.update-bar', { timeout: 9000 }).catch(() => {});
  ok((await texts(page, '.update-bar span')).some((t) => t.includes('Kanade 已更新')), 'a new release is offered to a page as it starts, at the second try');
  await page.evaluate(axeSrc);
  const v = await page.evaluate(async () => (await axe.run('.update-bar', { runOnly: { type: 'tag', values: ['wcag2a', 'wcag2aa'] } })).violations.map((x) => x.id));
  ok(v.length === 0, 'the offer passes axe-core ' + v.join(','));
  const backAgain = async (now) => { // the stream says hello, as after a restart
    await sleep(2100); // asked at most every 2 seconds
    const before = await page.evaluate((n) => { const { asked } = window.release; window.release.now = n; window.release.stream.dispatchEvent(new MessageEvent('hello', { data: JSON.stringify({ now: Date.now() }) })); return asked; }, now);
    await sleep(500);
    return page.evaluate((n) => [window.release.asked > n, !!document.querySelector('.update-bar')].join(), before);
  };
  await page.evaluate(() => [...document.querySelectorAll('.update-bar button')].find((b) => b.textContent === '稍後').click());
  const offers = [await backAgain('v/000000000000'), await backAgain('v/111111111111')];
  ok(offers.join(' ') === 'true,false true,true', `put off, the same release is not offered again, the next one is as soon as the stream is back: ${offers.join(' ')}`);
  await page.removeScriptToEvaluateOnNewDocument(fake.identifier);

  await at(page, 'settings?s=storage');
  const backupTo = () => page.evaluate(() => {
    const s = [...document.querySelectorAll('label.field')].find((l) => l.textContent.includes('備份存到'))?.querySelector('select');
    return s ? { value: s.value, options: [...s.options].map((o) => o.value), disabled: s.disabled } : null;
  });
  const before = await backupTo();
  ok(before && before.value === 'drive' && before.options.length === 2, 'backups to Drive, or the managed location: ' + JSON.stringify(before));
  await page.evaluate((to) => {
    const real = window.fetch;
    window.fetch = (u, o) => (String(u).endsWith('/backup/place') ? Promise.resolve(new Response(JSON.stringify({ error: 'refused for the test' }),
      { status: 400, headers: { 'Content-Type': 'application/json' } })) : real(u, o));
    const s = [...document.querySelectorAll('label.field')].find((l) => l.textContent.includes('備份存到')).querySelector('select');
    s.value = to;
    s.dispatchEvent(new Event('change', { bubbles: true }));
  }, before.options[1]);
  await sleep(800);
  const after = await backupTo();
  ok(after.value === 'drive' && !after.disabled, 'a refused place goes back to Drive: ' + JSON.stringify(after));
  ok((await texts(page, '.toast')).some((t) => t.includes('refused for the test')), 'and says why');
}

// A song found by a line of its lyrics, and played from there; the words marked in it.
async function byLyrics(page, token) {
  await look(page, 'violet', 'dark', 'neural');
  const found = async (q) => {
    await at(page, 'search?q=' + encodeURIComponent(q));
    return page.evaluate(() => [...document.querySelectorAll('.lyric-hit')].map((b) => [b.querySelector('mark')?.textContent, b.querySelector('.title').textContent,
      b.querySelector('.track-text .sub').textContent, b.querySelector('.lyric-at')?.textContent].join('|')));
  };
  const none = await found('wi');
  ok(none.length === 0, 'two Latin letters are not looked for in lyrics: ' + JSON.stringify(none));
  const hits = await found('ＷＩＮＤＯＷ of');
  ok(hits.length === 1 && hits[0] === 'window of|A window of rain|Paper Window · Nao Ito|0:02', 'a song is found by a line of its lyrics: ' + JSON.stringify(hits));
  await picture(page, 'neural-search-lyrics');
  const played = await page.evaluate(async () => {
    document.querySelector('.lyric-hit').click();
    const t0 = performance.now();
    let title = '', first = 0, reached = 0; // the line before is there for a moment: it starts a little early
    while (!reached && performance.now() - t0 < 6000) {
      await new Promise((r) => requestAnimationFrame(r));
      if (!document.querySelector('.player-bar.playing')) continue;
      title = document.querySelector('.now-playing .np-title')?.textContent;
      first ||= performance.now();
      if (document.querySelector('.now-playing .lyrics li.now')?.textContent.trim() === 'A window of rain') reached = Math.round(performance.now() - first) || 1;
    }
    return { title, reached };
  });
  ok(played.title === 'Paper Window' && played.reached && played.reached < 1500, 'and plays from that line, the lyrics open: ' + JSON.stringify(played));
  await page.keyboard.press('Escape');
  await sleep(500);

  // Words typed otherwise than the line has them are marked in it (review #321): kana of half width
  // with a voiced mark, an accent written after its letter. One without times plays from the start,
  // as it says, though it was left halfway (review #317).
  const song = (await api('GET', '/tracks?limit=50', undefined, token)).find((t) => t.title === 'Stairwell');
  await api('PUT', `/tracks/${song.id}/lyrics`, { text: 'the \uff76\uff9e\uff97\uff7d stairs\nCafe\u0301 at noon' }, token);
  const kana = await found('\u30ac\u30e9\u30b9'), accent = await found('caf\u00e9');
  ok(kana.length === 1 && kana[0].startsWith('\uff76\uff9e\uff97\uff7d|') && accent.length === 1 && accent[0].startsWith('Cafe\u0301|'),
    'words found are marked however they are written: ' + JSON.stringify({ kana, accent }) + ' (#321)');
  const label = await page.evaluate(() => document.querySelector('.lyric-hit').getAttribute('aria-label'));
  const asked = [];
  const on = (r) => /\/assets\/\d+\/resume/.test(r.url()) && asked.push(r.url());
  page.on('request', on);
  const start = await page.evaluate(async () => {
    const P = await import(new URL('player.js', document.querySelector('script[type=module]').src).href);
    P.player.set((s) => ({ resume: { ...s.resume, music: 'resume' } })); // the setting
    document.querySelector('.lyric-hit').click();
    const t0 = performance.now();
    while (!P.player.get().playing && performance.now() - t0 < 6000) await new Promise((r) => requestAnimationFrame(r));
    return { at: P.now(), title: P.current()?.title };
  });
  page.off('request', on);
  ok(label.includes('從頭播放') && start.title === 'Stairwell' && start.at < 0.5 && !asked.length,
    `a line without times plays from the start: ${JSON.stringify({ label, start, asked })} (#317)`);
  await page.evaluate(() => import(new URL('player.js', document.querySelector('script[type=module]').src).href).then((P) => {
    P.pause();
    P.player.set((s) => ({ resume: { ...s.resume, music: 'start' } }));
  }));
  await page.keyboard.press('Escape');
  await sleep(300);
}

// The picture of a year: a year of listening, put into the server's own database, as an image to
// download; one that could not be made says so and is made on a second try.
async function yearPicture(page, token) {
  const year = new Date().getFullYear() - 1;
  const songs = await api('GET', '/tracks?limit=50', undefined, token);
  const list = await api('GET', '/albums?limit=50', undefined, token);
  const song = (title) => songs.find((t) => t.title === title).id, album = (title) => list.find((a) => a.title === title).id;
  const db = new DatabaseSync(path.join(data, 'db.sqlite'));
  db.exec('PRAGMA busy_timeout = 5000');
  const add = db.prepare("INSERT INTO listening (bucket, track_id, album_id, kind, ms, counted) VALUES (?, ?, ?, 'music', ?, ?)");
  const plays = [['Morning Tide', 'Harbor Lights', 5], ['Lantern Road', 'Harbor Lights', 4], ['Paper Window', 'Quiet Rooms', 3], ['Stairwell', 'Quiet Rooms', 1]];
  for (let day = 0; day < 365; day++) {
    if (day % 7 === 3) continue; // no run longer than six days
    const noon = Date.UTC(year, 0, 1 + day, 12);
    plays.forEach(([t, a, n], i) => (day * 5 + i) % 6 < n && add.run(noon + i * 900_000, song(t), album(a), Math.round(900_000 * (0.4 + 0.6 * Math.abs(Math.sin(day / 40)))), 1));
  }
  db.close();
  const open = () => page.evaluate(() => [...document.querySelectorAll('.heat-line .btn')].at(-1).click());
  const made = () => page.waitForSelector('.year-card img', { timeout: 10000 }).then(() => page.evaluate(async () => {
    const i = document.querySelector('.year-card img'), a = document.querySelector('.dialog a[download]');
    await i.decode();
    const c = document.createElement('canvas'); // the page may not fetch a blob
    c.width = i.naturalWidth;
    c.height = i.naturalHeight;
    c.getContext('2d').drawImage(i, 0, 0);
    return { size: `${i.naturalWidth}x${i.naturalHeight}`, alt: i.alt, name: a.download, same: a.href === i.src, png: c.toDataURL('image/png').split(',')[1] };
  }));
  for (const style of ['classic', 'material', 'neural']) {
    await look(page, 'violet', 'dark', style);
    await at(page, 'me/stats');
    await picture(page, `${style}-stats-year`);
    await page.click('.stats-section .icon-btn[aria-label="前一年"]');
    await sleep(800);
    await open();
    const { png, ...m } = await made();
    ok(m.size === '1080x1350' && m.name === `${year}.png` && m.same && m.alt.startsWith(`${year} 年共聽了 `) && m.alt.includes('最常聽的專輯：Harbor Lights。')
      && m.alt.includes('最常聽的歌：Morning Tide、Lantern Road、Paper Window、Stairwell。'), `${style}: a picture of ${year}: ${JSON.stringify(m)}`);
    await sleep(500);
    await picture(page, `${style}-year-dialog`);
    if (style === 'neural' && process.env.PICTURES) fs.writeFileSync(path.join(process.env.PICTURES, 'year-card.png'), Buffer.from(png, 'base64'));
    await page.evaluate(axeSrc);
    const v = await page.evaluate(async () => (await axe.run('[role=dialog]', { runOnly: { type: 'tag', values: ['wcag2a', 'wcag2aa'] } })).violations.map((x) => x.id));
    ok(v.length === 0, `${style}: its dialog passes axe-core ${v.join(',')}`);
    await page.keyboard.press('Escape');
    await sleep(500);
  }
  await page.evaluate(() => {
    const real = window.fetch;
    let once = true;
    window.fetch = (u, o) => {
      if (!once || !String(u).includes('/stats/top')) return real(u, o);
      once = false;
      return Promise.resolve(new Response('{"error":"not now"}', { status: 500, headers: { 'Content-Type': 'application/json' } }));
    };
  });
  await open();
  await page.waitForSelector('.year-card .error-box');
  const wrong = await page.evaluate(() => ({ said: document.querySelector('.year-card').textContent, off: document.querySelector('.dialog a[download]').classList.contains('disabled') }));
  await page.evaluate(() => document.querySelector('.year-card .error-box button').click());
  const again = await made();
  ok(wrong.off && wrong.said.includes('not now') && again.size === '1080x1350', `a picture that could not be made says so, and is on a second try: ${wrong.said}`);
  await page.keyboard.press('Escape');

  // Opened again as the one before goes, whose entry of the history is still being taken back, it
  // stays open. Another language chosen, in another tab say: the picture is made anew, and what it says
  // goes by its numbers (review #339, #340).
  await open();
  const chinese = await made();
  const otherTab = (to) => page.evaluate((v) => { // as the storage event of another tab
    localStorage.setItem('kanade.locale', v);
    dispatchEvent(new StorageEvent('storage', { key: 'kanade.locale', newValue: v }));
  }, to);
  await otherTab('en');
  const anew = await page.waitForFunction((y) => document.querySelector('.year-card img')?.alt.includes(` in ${y}`), { timeout: 10000 }, year).then(() => true, () => false);
  const english = await made();
  ok(anew && english.png !== chinese.png && !/[\u3400-\u9fff]/.test(english.alt) && !/[.!?][A-Z]/.test(english.alt), `the picture is made anew in the language chosen: ${english.alt} (#339, #340)`);
  const units = await module(page, 'views/yearcard.js', 'return [60_000, 120_000, 3_600_000, 7_200_000, 3_600_000 * 1234].map((ms) => m.hours(ms).join(" "))');
  ok(units.join() === '1 minute,2 minutes,1 hour,2 hours,1,234 hours', `one minute, two minutes: ${units} (#340)`);
  await otherTab('zh-Hant');
  await page.waitForFunction(() => document.documentElement.lang === 'zh-Hant');
  await page.keyboard.press('Escape');
  await sleep(300);

  // The year before: six songs heard longer than any other and deleted since, and two months side by
  // side heard as long. The songs still there are named (review #316), and what is written over the
  // columns of the months does not run into itself (review #324).
  const old = new DatabaseSync(path.join(data, 'db.sqlite'));
  old.exec('PRAGMA busy_timeout = 5000');
  const put = old.prepare("INSERT INTO listening (bucket, track_id, album_id, kind, ms, counted) VALUES (?, ?, ?, 'music', 900000, 1)");
  const quarter = (month, n) => Date.UTC(year - 1, month, 10, 12) + n * 900_000;
  for (const month of [2, 3]) {
    for (let i = 0; i < 6; i++) for (let k = 0; k < 2; k++) put.run(quarter(month, 2 * i + k), 900_001 + i, null);
    put.run(quarter(month, 12), song('Stairwell'), album('Quiet Rooms'));
  }
  old.close();
  await at(page, 'me/stats');
  for (let i = 0; i < 2; i++) {
    await page.click('.stats-section .icon-btn[aria-label="前一年"]');
    await sleep(800);
  }
  await page.evaluate(() => { // what is written on the picture, and where
    const real = CanvasRenderingContext2D.prototype.fillText;
    window.written = [];
    CanvasRenderingContext2D.prototype.fillText = function (t, x, y) {
      const w = this.measureText(t).width, from = this.textAlign === 'center' ? x - w / 2 : this.textAlign === 'right' ? x - w : x;
      window.written.push({ t, y, from, to: from + w });
      return real.call(this, t, x, y);
    };
  });
  await open();
  const { png: tied, ...tie } = await made();
  if (process.env.PICTURES) fs.writeFileSync(path.join(process.env.PICTURES, 'year-card-tied.png'), Buffer.from(tied, 'base64'));
  const over = (await page.evaluate(() => window.written)).filter((w) => w.y > 380 && w.y < 566);
  const clash = over.some((a, i) => over.some((b, j) => i < j && Math.abs(a.y - b.y) < 24 && a.from < b.to && b.from < a.to));
  ok(tie.alt.includes('最常聽的歌：Stairwell。'), `the songs named are those still in the library: ${tie.alt} (#316)`);
  ok(over.length === 1 && over[0].t.startsWith('各 ') && !clash, `two months as long are said once: ${JSON.stringify(over)} (#324)`);
  await page.keyboard.press('Escape');
  await page.setViewport({ width: 390, height: 844 });
  await at(page, 'me/stats');
  await page.click('.stats-section .icon-btn[aria-label="前一年"]');
  await sleep(800);
  await page.evaluate(() => document.querySelector('.heat-line').scrollIntoView({ block: 'center' }));
  await picture(page, 'neural-stats-phone');
  await open();
  await made();
  await sleep(500);
  await picture(page, 'neural-year-phone');
  await page.setViewport({ width: 1280, height: 900 });
}

// Playlists changed in two places, or twice in a row: the order last made is the one kept, however
// the requests go, and what was changed since it was shown is not deleted. A song's plays follow it
// into the album it was merged into. A long name is read whole.
async function changedElsewhere(page, token) {
  const songs = await api('GET', '/tracks?limit=50', undefined, token);
  const pl = await api('POST', '/playlists', { name: 'Evening', items: songs.map((t) => ({ track_id: t.id })) }, token);
  const kept = async () => (await api('GET', '/playlists/' + pl.id, undefined, token)).items.map((i) => i.title);
  await at(page, 'playlist/' + pl.id);
  const rows = () => page.$$eval('main .tracks > li .title', (els) => els.map((e) => e.textContent.trim()));
  const before = await rows();
  const choose = async (row, label) => {
    await page.evaluate((n) => document.querySelectorAll('main .tracks > li')[n].querySelector('.row-more').click(), row);
    await page.waitForSelector('.menu:not(.leaving *)');
    await page.evaluate((l) => [...document.querySelectorAll('.menu:not(.leaving *) button')].find((b) => b.textContent.trim() === l).click(), label);
    await sleep(150);
  };

  // The first order held back on its way: the second one waits for it, and is the last word (#342).
  let letGo = await holding(page, (r) => r.method() === 'PUT' && r.url().endsWith('/order'));
  await choose(0, '下移');
  await choose(1, '下移');
  const made = await rows();
  const held = await letGo();
  await sleep(1200);
  const after = { shown: await rows(), kept: await kept() };
  ok(held === 1 && made[2] === before[0] && after.shown.join() === made.join() && after.kept.join() === made.join(), `two moves in a row, the first one late: ${JSON.stringify({ held, before, made, ...after })} (#342)`);

  // One removed while an order is on its way is not named by the next one.
  letGo = await holding(page, (r) => r.method() === 'PUT' && r.url().endsWith('/order'));
  await choose(0, '下移');
  const second = (await rows())[1];
  await choose(1, '從歌單移除');
  await choose(0, '下移');
  await letGo();
  await sleep(1500);
  const less = { shown: await rows(), kept: await kept(), toast: await texts(page, '.toast.error') };
  ok(less.kept.length === before.length - 1 && !less.kept.includes(second) && less.shown.join() === less.kept.join() && !less.toast.length, `one removed in between: ${JSON.stringify(less)} (#342)`);

  // Changed on another device while the question is open: it stays, and is shown as it is (#343).
  const del = async () => {
    await page.evaluate(() => document.querySelector('.album-info .actions [aria-label="更多"]').click());
    await page.waitForSelector('.menu:not(.leaving *)');
    await page.evaluate(() => [...document.querySelectorAll('.menu:not(.leaving *) button')].find((b) => b.textContent.trim() === '刪除歌單').click());
    await page.waitForSelector('.dialog:not(.leaving *)');
  };
  const sure = () => page.evaluate(() => document.querySelector('.dialog:not(.leaving *) .dialog-actions .btn.danger').click());
  expected.push(/\/playlists\/\d+\?updated_at=/);
  await del();
  await api('PATCH', '/playlists/' + pl.id, { name: 'Morning', description: '' }, token);
  await sure();
  await page.waitForSelector('.toast.error');
  await sleep(800);
  const stays = await page.evaluate(() => ({ at: location.hash, title: document.querySelector('main h1').textContent, said: document.querySelector('.toast.error').textContent }));
  ok(stays.at.endsWith('playlist/' + pl.id) && stays.title.includes('Morning') && stays.said.includes('Morning') && (await kept()).length === less.kept.length, `a playlist changed meanwhile is not deleted: ${JSON.stringify(stays)} (#343)`);
  await del();
  await sure();
  await sleep(800);
  const left = (await api('GET', '/playlists', undefined, token)).some((p) => p.id === pl.id);
  ok(!left && (await page.evaluate(() => location.hash)).endsWith('me/playlists'), 'asked again as it is, it is deleted');

  // A long name without a space: read whole in the question, on a phone too, by the keys too (#347).
  const long = await api('POST', '/playlists', { name: 'EveningWalk'.repeat(18), items: [] }, token);
  for (const [width, height] of [[1280, 900], [320, 480]]) {
    await page.setViewport({ width, height });
    await at(page, 'playlist/' + long.id);
    const wide = await page.evaluate(() => { const h = document.querySelector('.album-info h1'); return { h: h.scrollWidth - h.clientWidth, page: document.documentElement.scrollWidth - innerWidth }; });
    await del();
    await sleep(400);
    await picture(page, `long-name-${width}`);
    const box = await page.evaluate(() => {
      const b = document.querySelector('.dialog-body');
      return { wide: b.scrollWidth - b.clientWidth, high: b.scrollHeight - b.clientHeight, tab: b.tabIndex };
    });
    let end = box.high <= 1;
    if (!end) {
      await page.focus('.dialog-body');
      await page.keyboard.press('End');
      await sleep(400);
      end = await page.evaluate(() => { const b = document.querySelector('.dialog-body'); return b.scrollTop + b.clientHeight >= b.scrollHeight - 2; });
    }
    ok(wide.h <= 0 && wide.page <= 0 && box.wide <= 0 && end, `${width} px: a long name is read whole: ${JSON.stringify({ wide, box, end })} (#347)`);
    await page.keyboard.press('Escape');
  }
  await page.setViewport({ width: 1280, height: 900 });
  await api('DELETE', '/playlists/' + long.id, undefined, token);
}

// Several downloads at once: added together, from links or a feed, and what of each is fetched and how
// its songs go into albums chosen for all of them in one dialog. What is refused stays, with why.
async function severalAtOnce(page, token) {
  const db = new DatabaseSync(path.join(data, 'db.sqlite'));
  db.exec('PRAGMA busy_timeout = 5000');
  const files = (dir, folders) => JSON.stringify([...folders.flatMap((f) => [1, 2].map((n) => `${dir}/${f}/0${n} Song.flac`)), `${dir}/PV.mkv`]
    .map((p, i) => ({ index: i + 1, path: p, length: 10 << 20, selected: false, suggested: !p.endsWith('.mkv') })));
  const insert = db.prepare("INSERT INTO downloads (source, name, state, dir, files, created_at, updated_at) VALUES ('magnet:?xt=urn:btih:made-up', ?, ?, '', ?, 0, 0)");
  const add = (name, state, folders) => Number(insert.run(name, state, folders ? files(name, folders) : '[]').lastInsertRowid);
  const kept = (id) => { const d = db.prepare('SELECT state, grouping, files FROM downloads WHERE id = ?').get(id); return { state: d.state, mode: d.grouping && JSON.parse(d.grouping).mode, title: d.grouping && JSON.parse(d.grouping).title, files: JSON.parse(d.files).filter((f) => f.selected).length }; };
  const [box, single, discs, other, late] = [add('Harbor Box', 'selecting', ['Episode 1', 'Episode 2', 'Episode 10']), add('Paper Lantern', 'selecting', ['FLAC']),
    add('Two Discs', 'selecting', ['Album/CD1', 'Album/CD2']), add('Elsewhere', 'selecting', ['FLAC']), add('Late One', 'metadata')];
  const rows = () => page.evaluate(() => [...document.querySelectorAll('.dialog .choose-list > li')].map((li) => ({ name: li.querySelector('.title').textContent, on: li.querySelector('.row-check')?.checked,
    sub: li.querySelector('.sub')?.textContent, mode: li.querySelector('select')?.value, error: li.querySelector('.task-error')?.textContent })));
  const row = (list, name) => list.find((x) => x.name === name) || {};
  const press = (label, within = '.dialog') => page.evaluate((l, w) => { const b = [...document.querySelectorAll(`${w} button`)].find((x) => x.textContent.trim() === l || x.getAttribute('aria-label') === l); if (!b) throw new Error('no button ' + l); b.click(); }, label, within);
  const go = () => page.$eval('.dialog .dialog-actions .btn.filled', (b) => ({ label: b.textContent, off: b.disabled }));
  expected.push(/\/downloads\/\d+\/select/, /\/api\/v1\/downloads$/, /\/rss\/items\/\d+\/download/);

  // On a phone, in the look whose page is masked: the dialog is over the navigation, its button in reach.
  await look(page, 'violet', 'dark', 'neural');
  await page.setViewport({ width: 390, height: 844 });
  await at(page, 'tasks');
  await press('一起確認', 'main');
  await page.waitForFunction(() => document.querySelectorAll('.dialog .choose-list .row-check').length === 4);
  await sleep(500);
  await picture(page, 'several-phone');
  const reach = await page.evaluate(() => { const r = document.querySelector('.dialog .dialog-actions .btn.filled').getBoundingClientRect(); const e = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2); return { on: !!e.closest('.dialog-actions'), wide: document.querySelector('.dialog-body').scrollWidth - document.querySelector('.dialog-body').clientWidth }; });
  ok(reach.on && reach.wide <= 0, `the button of a dialog of the task page is in reach on a phone: ${JSON.stringify(reach)}`);
  await page.keyboard.press('Escape');
  await look(page, 'violet', 'light');
  await page.setViewport({ width: 1280, height: 900 });
  await at(page, 'tasks');
  await press('一起確認', 'main');
  await page.waitForFunction(() => document.querySelectorAll('.dialog .choose-list .row-check').length === 4);

  // One way for all, another for one of them; each says what it comes to.
  await page.evaluate(() => document.querySelectorAll('.dialog .choice-list input')[1].click());
  await sleep(200);
  const folders = await rows();
  ok(folders.every((x) => x.on && x.mode === 'folders') && row(folders, 'Harbor Box').sub.includes('3 張專輯') && row(folders, 'Two Discs').sub.includes('1 張專輯') && row(folders, 'Harbor Box').sub.includes('6 個檔案'),
    `one grouping for all of them: ${JSON.stringify(folders.map((x) => x.name + ': ' + x.sub))}`);
  await page.select('.dialog select[aria-label*="Harbor Box"]', 'collection');
  await press('「Harbor Box」的檔案');
  await page.waitForSelector('.dialog .choose-more .files');
  const field = '.dialog .choose-more .field input';
  const type = async (v) => { await page.click(field, { clickCount: 3 }); await page.keyboard.press('Backspace'); await page.keyboard.type(v); await sleep(200); };
  await type(' ');
  const blank = { ...await go(), said: row(await rows(), 'Harbor Box').error };
  await type('Harbor Stories');
  await page.evaluate(() => document.querySelector('.dialog .choose-more .files li input').click());
  await sleep(200);
  const named = row(await rows(), 'Harbor Box');
  ok(blank.off && /名稱/.test(blank.said) && named.sub.includes('Harbor Stories') && named.sub.includes('3 個分區') && named.sub.includes('5 個檔案') && !(await go()).off
    && await page.evaluate(() => ![...document.querySelectorAll('.dialog .choice-list input')].some((i) => i.checked)), `one of them a collection: ${JSON.stringify({ blank, named })}`);

  await page.evaluate(axeSrc);
  const faults = await page.evaluate(async () => (await axe.run(document, { runOnly: { type: 'tag', values: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa', 'best-practice'] } })).violations.map((v) => `${v.id}: ${v.nodes[0].target.join(' ')}`));
  ok(!faults.length, `axe-core on the dialog for several downloads${faults.map((x) => '\n       ' + x).join('')}`);

  // One chosen for on another page leaves; one whose list comes meanwhile joins, as the others are.
  await api('POST', `/downloads/${other}/select`, {}, token);
  db.prepare("UPDATE downloads SET state = 'selecting', files = ? WHERE id = ?").run(files('Late One', ['A', 'B']), late);
  await page.waitForFunction(() => { const t = [...document.querySelectorAll('.dialog .choose-list .title')].map((e) => e.textContent); return t.includes('Late One') && !t.includes('Elsewhere') && document.querySelectorAll('.dialog .choose-list .row-check').length === 4; }, { timeout: 8000 });
  const joined = row(await rows(), 'Late One');
  ok(joined.on && joined.mode === 'folders' && joined.sub.includes('2 張專輯'), `one whose file list came meanwhile joins: ${JSON.stringify(joined)}`);

  // One refused stays with why, and what was chosen for it; the others go.
  await page.evaluate(() => [...document.querySelectorAll('.dialog .choose-list > li')].find((li) => li.querySelector('.title').textContent === 'Two Discs').querySelector('.row-check').click());
  let open = await answers(page, (req) => (req.url().endsWith(`/downloads/${single}/select`) ? [503, { error: 'the disk is nearly full; new downloads wait until space is freed' }] : null));
  await press('下載 3 個');
  await page.waitForFunction(() => document.querySelectorAll('.dialog .choose-list > li').length === 2 && document.querySelector('.dialog .choose-list .task-error'));
  await open();
  const left = await rows();
  ok(row(left, 'Paper Lantern').error && row(left, 'Paper Lantern').on && !row(left, 'Two Discs').on && kept(single).state === 'selecting', `one refused stays, with why: ${JSON.stringify(left)}`);
  const got = { box: kept(box), late: kept(late), discs: kept(discs), other: kept(other) };
  ok(got.box.state === 'queued' && got.box.mode === 'collection' && got.box.title === 'Harbor Stories' && got.box.files === 5 && got.late.mode === 'folders' && got.late.files === 4 && got.discs.state === 'selecting' && got.other.mode === '',
    `each as it was chosen: ${JSON.stringify(got)}`);
  await press('全選');
  await press('下載 2 個');
  await page.waitForFunction(() => !document.querySelector('.dialog:not(.leaving *)'));
  ok(kept(single).mode === 'folders' && kept(discs).state === 'queued', 'asked again, it goes, and the dialog closes');

  // Canceled while they are sent, the others wait as they did.
  const waiting = ['First', 'Second', 'Third'].map((n) => add(n, 'selecting', ['FLAC']));
  let sent = 0;
  open = await answers(page, (req) => (/\/downloads\/\d+\/select$/.test(req.url()) ? (sent++, [200, {}, 500]) : null));
  await at(page, 'tasks');
  await press('一起確認', 'main');
  await page.waitForFunction(() => document.querySelectorAll('.dialog .choose-list .row-check').length === 3);
  await press('下載 3 個');
  await sleep(150);
  await press('取消');
  await sleep(1500);
  await open();
  ok(sent === 1, `canceled while several are sent: ${sent} of 3 sent`);
  for (const id of waiting) db.prepare('DELETE FROM downloads WHERE id = ?').run(id);

  // Links, one a line: what was not added stays in the field.
  let uris = [];
  open = await answers(page, (req) => {
    if (req.method() !== 'POST' || !req.url().endsWith('/api/v1/downloads')) return null;
    uris.push(JSON.parse(req.postData()).uri);
    return uris.length === 2 ? [400, { error: 'made up: no such link' }] : [201, { id: 900 + uris.length, kind: 'bt' }];
  });
  await press('新增下載', 'main');
  await page.waitForSelector('.dialog textarea');
  await page.type('.dialog textarea', 'magnet:?xt=urn:btih:aaa&dn=One Name\nhttps://example.org/two.torrent\n\n  magnet:?xt=urn:btih:ccc \nmagnet:?xt=urn:btih:ccc');
  await sleep(100);
  const adds = await go();
  await press(adds.label);
  await page.waitForSelector('.dialog .failed-list');
  const stays = await page.evaluate(() => ({ field: document.querySelector('.dialog textarea').value, said: document.querySelector('.dialog .error-box').textContent }));
  ok(adds.label === '加入 3 個' && uris.join('|') === 'magnet:?xt=urn:btih:aaa&dn=One Name|https://example.org/two.torrent|magnet:?xt=urn:btih:ccc' && stays.field === 'https://example.org/two.torrent' && stays.said.includes('no such link'),
    `links added together, the one refused stays: ${JSON.stringify({ adds, uris, stays })}`);
  await press('加入');
  await page.waitForFunction(() => !document.querySelector('.dialog:not(.leaving *)'));
  await open();

  // A feed's items, selected and downloaded together.
  const source = Number(db.prepare("INSERT INTO rss_sources (name, url, enabled, created_at, updated_at) VALUES ('Made-up feed', 'https://feed.example.org/rss', 0, 0, 0)").run().lastInsertRowid);
  const item = db.prepare('INSERT INTO rss_items (source_id, guid, title, download, first_seen_at) VALUES (?, ?, ?, ?, 0)');
  for (const n of [1, 2, 3, 4]) item.run(source, 'g' + n, 'Single No. ' + n, n === 3 ? '' : `https://feed.example.org/${n}.torrent`);
  let asked = 0;
  open = await answers(page, (req) => (/\/rss\/items\/\d+\/download$/.test(req.url()) ? (++asked === 2 ? [503, { error: 'made up: the site does not answer' }] : [201, { id: 950 + asked }]) : null));
  await at(page, 'feeds');
  await press('選取', 'main');
  await press('全選已載入的 3 個', 'main');
  await press('下載 3 個', 'main');
  await page.waitForSelector('.feed-item .task-error');
  await page.waitForFunction(() => /已選 1 個/.test(document.querySelector('.select-bar')?.textContent || ''));
  const feed = await page.evaluate(() => [...document.querySelectorAll('.feed-item')].map((li) => [li.querySelector('.title').textContent, li.querySelector('.row-check').checked, li.querySelector('.row-check').disabled, !!li.querySelector('.task-error')].join()));
  ok(asked === 3 && feed.join('|') === 'Single No. 4,false,true,false|Single No. 3,false,true,false|Single No. 2,true,false,true|Single No. 1,false,true,false', `a feed's items downloaded together, the one refused still selected: ${feed.join(' | ')}`);
  await press('下載 1 個', 'main');
  await page.waitForFunction(() => !document.querySelector('.select-bar'));
  await open();

  // What is selected while others are added stays selected.
  for (const n of [5, 6, 7]) item.run(source, 'g' + n, 'Single No. ' + n, `https://feed.example.org/${n}.torrent`);
  asked = 0;
  open = await answers(page, (req) => (/\/rss\/items\/\d+\/download$/.test(req.url()) ? [201, { id: 960 + ++asked }, 400] : null));
  await at(page, 'feeds');
  await press('選取', 'main');
  const check = (title) => page.evaluate((t) => [...document.querySelectorAll('.feed-item')].find((li) => li.querySelector('.title').textContent === t).querySelector('.row-check').click(), title);
  await check('Single No. 5');
  await check('Single No. 6');
  await sleep(100);
  await press('下載 2 個', 'main');
  await sleep(100);
  await check('Single No. 7');
  await page.waitForFunction(() => [...document.querySelectorAll('.toast, [role=status]')].some((e) => /已加入 2 個下載/.test(e.textContent)), { timeout: 8000 });
  await sleep(200);
  const meanwhile = await page.evaluate(() => ({ bar: document.querySelector('.select-bar')?.textContent || '', on: [...document.querySelectorAll('.feed-item')].filter((li) => li.querySelector('.row-check')?.checked).map((li) => li.querySelector('.title').textContent) }));
  ok(asked === 2 && /已選 1 個/.test(meanwhile.bar) && meanwhile.on.join() === 'Single No. 7', `selected while others are added: ${JSON.stringify({ asked, ...meanwhile })}`);
  await open();

  // The next page goes on after an item that is gone by then.
  const dated = db.prepare('INSERT INTO rss_items (source_id, guid, title, download, published_at, first_seen_at) VALUES (?, ?, ?, ?, ?, ?)');
  for (let n = 1; n <= 60; n++) dated.run(source, 'd' + n, 'Dated No. ' + n, '', n * 1000, Date.now());
  await at(page, 'feeds');
  await page.waitForFunction(() => document.querySelectorAll('.feed-item').length === 50);
  db.prepare("DELETE FROM rss_items WHERE guid = 'd11'").run(); // the last one shown
  await press('載入更多', 'main');
  await page.waitForFunction(() => document.querySelectorAll('.feed-item').length > 50, { timeout: 5000 }).catch(() => {});
  const paged = await page.evaluate(() => [...document.querySelectorAll('.feed-item .title')].map((e) => e.textContent));
  ok(paged[49] === 'Dated No. 11' && paged[50] === 'Dated No. 10' && paged.length === 67, `the page after an item that is gone: ${paged.length}, ${paged.slice(49, 51).join(', ')}`);
  db.prepare("DELETE FROM rss_items WHERE guid LIKE 'd%'").run();

  // A site is searched by what its address calls the words, or at the address set for it.
  db.prepare("UPDATE rss_sources SET url = 'https://feed.example.org/rss.xml?keyword=' WHERE id = ?").run(source);
  db.prepare("INSERT INTO rss_sources (name, url, enabled, created_at, updated_at) VALUES ('Other feed', 'https://other.example.org/rss', 0, 0, 0)").run();
  await at(page, 'feeds?tab=sources');
  const card = (name) => page.evaluate((n) => [...document.querySelectorAll('.source-list .task')].find((t) => t.textContent.includes(n)).textContent.includes('可站內搜尋'), name);
  const cards = [await card('Made-up feed'), await card('Other feed')];
  await page.evaluate(() => [...document.querySelectorAll('.source-list .task')].find((t) => t.textContent.includes('Other feed')).querySelector('[aria-label="更多"]').click());
  await page.waitForSelector('.menu [role=menuitem]');
  await page.evaluate(() => { // a key pressed as the menu goes, before what listened for it is gone, is not the menu's
    const gone = new MutationObserver(() => {
      if (document.querySelector('.menu')) return;
      gone.disconnect();
      document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'a', bubbles: true }));
    });
    gone.observe(document.body, { childList: true, subtree: true });
    [...document.querySelectorAll('.menu [role=menuitem]')].find((b) => b.textContent.includes('編輯')).click();
  });
  await page.waitForSelector('#source-form');
  const where = await page.evaluateHandle(() => [...document.querySelectorAll('#source-form .field')].find((l) => l.textContent.includes('站內搜尋網址')).querySelector('input'));
  await where.type('https://other.example.org/find/{keyword}/rss');
  await press('儲存');
  await page.waitForFunction(() => !document.querySelector('#source-form'));
  await page.waitForFunction(() => [...document.querySelectorAll('.source-list .task')].every((t) => t.textContent.includes('可站內搜尋')), { timeout: 5000 }).catch(() => {});
  cards.push(await card('Other feed'), db.prepare("SELECT search_url FROM rss_sources WHERE name = 'Other feed'").get().search_url);
  ok(cards.join() === 'true,false,true,https://other.example.org/find/{keyword}/rss', `a source with ?keyword= can be searched, another once it is told where: ${cards.join()}`);
  const terms = [];
  open = await answers(page, (req) => { const m = /\/rss\/sources\/\d+\/search\?q=(.*)$/.exec(req.url()); return m && (terms.push(decodeURIComponent(m[1])), [200, [{ title: 'Found ' + terms.length, guid: 'f' + terms.length, download: 'magnet:?xt=urn:btih:' + String(terms.length).repeat(40), source: 'x', size: 0, seeders: -1 }]]); });
  await at(page, 'feeds?q=' + encodeURIComponent('夜 song'));
  for (const name of ['Made-up feed', 'Other feed']) {
    await press(`在「${name}」站內搜尋「夜 song」`, 'main');
    await page.waitForFunction((n) => document.querySelector('.live-results .section-title')?.textContent.includes(n), {}, name);
  }
  ok(terms.join() === '夜 song,夜 song', `both are asked for the words: ${terms.join()}`);
  await open();
  db.exec('DELETE FROM rss_sources; DELETE FROM downloads');
  db.close();
}

// What stands in a box a look paints (a row, a card, a button) stands inside it: its icons and
// pictures neither past its edge nor at it, nor in a corner cut round.
async function inside(page, style) {
  const db = new DatabaseSync(path.join(data, 'db.sqlite'));
  db.exec('PRAGMA busy_timeout = 5000');
  db.prepare("INSERT OR IGNORE INTO passkeys (user_id, credential_id, public_key, name, created_at) SELECT id, x'01', x'01', 'Laptop', 0 FROM users").run();
  db.close();
  const bad = new Map();
  for (const width of [390, 1280]) {
    await page.setViewport({ width, height: 900 });
    for (const r of ['', 'library/artists', 'library/tracks', 'me/playlists', 'me/history', 'organize', 'tasks', 'settings', 'settings?s=look', 'settings?s=playback', 'settings?s=linked', 'settings?s=account', 'settings?s=storage', 'settings?s=service']) {
      await page.evaluate((h) => { location.hash = '#/' + h; }, r);
      await sleep(700);
      for (const x of await page.evaluate(() => {
        const name = (e) => e.tagName.toLowerCase() + '.' + String(e.className.baseVal ?? e.className).trim().split(/\s+/).slice(0, 2).join('.');
        const painted = (e) => { const c = getComputedStyle(e).backgroundColor; return e.matches('.row, .track') || !(c === 'transparent' || /^rgba\(.*, 0\)$|\/ 0\)$/.test(c)); };
        const out = [];
        for (const e of document.querySelectorAll('main :is(svg.icon, img, .avatar)')) {
          const r = e.getBoundingClientRect();
          let b = e.parentElement;
          while (b && !b.matches('main') && !painted(b)) b = b.parentElement;
          if (!b || b.matches('main') || !r.width) continue;
          const q = b.getBoundingClientRect(), radius = Math.min(parseFloat(getComputedStyle(b).borderTopLeftRadius) || 0, q.height / 2, q.width / 2);
          if (r.width >= q.width - 3 && r.height >= q.height - 3) continue; // it fills the box
          const side = Math.min(r.left - q.left, q.right - r.right), end = Math.min(r.top - q.top, q.bottom - r.bottom);
          const least = q.width < 60 || q.height < 32 ? 0 : 4;
          const dx = radius - side - 2, dy = radius - end - 2;
          if (side < least || end < -1 || (dx > 0 && dy > 0 && Math.hypot(dx, dy) > radius)) out.push(`${name(e)} in ${name(b)}: ${side.toFixed(1)}px from its side, ${end.toFixed(1)}px from its end`);
        }
        return out;
      })) if (!bad.has(x)) bad.set(x, `${r || 'home'} at ${width}px`);
    }
  }
  ok(!bad.size, `icons and pictures stand inside the boxes behind them (${style})` + [...bad].slice(0, 12).map(([x, w]) => `\n       ${x} on ${w}`).join(''));
}

// The flows of the UI review (2026-11-16): back to a page where it was left, a phone's album page
// and player bar, a dialog with something typed in it, the menus, and a finished import.
async function flows(page, token) {
  const content = () => page.evaluate(() => document.getElementById('content').scrollTop);
  await page.setViewport({ width: 390, height: 700, isMobile: true, hasTouch: true });
  await at(page, 'settings?s=playback');
  await page.evaluate(() => document.getElementById('content').scrollTo(0, 1500));
  await sleep(500);
  const y0 = await content();
  await page.evaluate(() => { location.hash = '#/tasks'; });
  await sleep(800);
  ok(await content() === 0, 'another page starts at the top');
  await page.evaluate(() => history.back());
  await sleep(2000);
  const y1 = await content();
  // Sections that load late above it move it a little (the browser keeps what was in view).
  ok(y0 >= 1000 && Math.abs(y1 - y0) <= 80, `back to settings: where it was (${y0} → ${y1})`);
  ok((await page.$$eval('.nav a', (as) => as.filter((a) => a.offsetParent !== null).length)) === 5, 'five places at the bottom of a phone');

  const album = (await api('GET', '/albums?limit=10', undefined, token)).find((a) => a.title === 'Quiet Rooms');
  await at(page, 'album/' + album.id);
  const first = await page.$eval('main .tracks li', (li) => li.getBoundingClientRect().top);
  ok(first < 360, 'the first song of an album on a phone is at ' + Math.round(first));
  const title = await page.evaluate(() => document.title);
  ok(title.startsWith('Quiet Rooms · '), 'the tab names the album: ' + title);
  await page.evaluate(() => [...document.querySelectorAll('.album-info .actions button')].find((b) => b.textContent.includes('播放')).click());
  await sleep(1200);
  const room = await page.$eval('.player-bar .now', (n) => n.getBoundingClientRect().width);
  ok(room >= 200, 'the player bar on a phone leaves the title ' + Math.round(room) + 'px');
  // Songs put in by hand, and another list played: the queue can come back (review 2.10).
  await page.evaluate(() => document.querySelectorAll('main .tracks .row-more')[1].click());
  await sleep(300);
  await page.evaluate(() => [...document.querySelectorAll('.menu button')].find((b) => b.textContent.includes('加入佇列')).click());
  await sleep(300);
  await page.evaluate(() => document.querySelectorAll('main .tracks .track-main')[0].click());
  await sleep(800);
  ok((await texts(page, '.toast')).some((t) => t.includes('復原')), 'playing over songs put in by hand offers to undo');

  // A dialog: tapped around with nothing typed it closes; with something typed it stays (also on a
  // back gesture, or an Esc that ends a composed word), and Esc closes it.
  await at(page, 'me/playlists');
  const newList = () => page.evaluate(() => [...document.querySelectorAll('main button')].find((b) => b.textContent.includes('新增歌單')).click());
  await newList();
  await page.waitForSelector('.dialog input');
  await page.mouse.click(5, 5);
  await sleep(400);
  ok(!(await page.$('.dialog')), 'a dialog with nothing typed closes when tapped around');
  await newList();
  await page.waitForSelector('.dialog input');
  await page.type('.dialog input', 'Rainy');
  await page.mouse.click(5, 5);
  await sleep(400);
  ok(await page.$('.dialog') && (await page.$eval('.dialog input', (i) => i.value)) === 'Rainy', 'with something typed it stays');
  ok((await texts(page, '.toast')).some((t) => t.includes('沒有關閉')), 'and says why');
  await page.evaluate(() => document.querySelector('.dialog input').dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', isComposing: true, bubbles: true })));
  await page.evaluate(() => history.back());
  await sleep(500);
  ok(!!(await page.$('.dialog')), 'nor does Esc ending a composed word or going back close it');
  await page.keyboard.press('Escape');
  await sleep(400);
  ok(!(await page.$('.dialog')), 'Esc closes it');
  // Rules changed with a smart playlist's own buttons, nothing typed: it stays too (#281).
  const newSmart = async () => {
    await page.evaluate(() => [...document.querySelectorAll('main button')].find((b) => b.textContent.includes('新增智慧歌單')).click());
    await page.waitForSelector('.dialog .rule-match');
  };
  await newSmart();
  await page.mouse.click(5, 5);
  await sleep(400);
  ok(!(await page.$('.dialog')), 'a smart playlist left as it opened closes when tapped around');
  await newSmart();
  await page.evaluate(() => [...document.querySelectorAll('.dialog button')].find((b) => b.textContent.includes('新增條件')).click());
  await sleep(100);
  await page.evaluate(() => [...document.querySelectorAll('.dialog .rule-match button')].find((b) => b.textContent.includes('任一條件')).click());
  await sleep(200);
  await page.mouse.click(5, 5);
  await sleep(400);
  await page.evaluate(() => history.back());
  await sleep(500);
  ok(await page.$('.dialog') && (await page.$$('.dialog .rules li')).length === 2 && (await texts(page, '.dialog .rule-match .on')).join() === '任一條件',
    'its rules changed with buttons only, it stays when tapped around or gone back from');
  await page.keyboard.press('Escape');
  await sleep(400);

  await at(page, 'import/' + demoBatch);
  const said = await texts(page, '.summary-line');
  ok(said.some((t) => t.startsWith('已入庫 5 首')), 'a finished import says what it did: ' + said.join(' | '));

  await page.setViewport({ width: 1280, height: 900 });
  await at(page, 'album/' + album.id);
  ok((await page.$$eval('.nav a', (as) => as.filter((a) => a.offsetParent !== null).length)) === 6, 'settings is on the rail of a wide screen');
  const box = await (await page.$('main .tracks .track-main')).boundingBox();
  await page.mouse.click(box.x + 60, box.y + 10, { button: 'right' });
  await sleep(300);
  const items = await texts(page, '.menu [role=menuitem]');
  ok(items.includes('前往歌手') && (await page.$$('.menu .menu-line')).length > 0, 'a right click opens the song menu: ' + items.join(','));
  await page.keyboard.press('Escape');
  await page.evaluate(() => document.querySelector('.album-info .actions [aria-label="更多"]').click());
  await sleep(300);
  const last = await page.$$eval('.menu [role=menuitem]', (b) => ({ text: b.at(-1).textContent.trim(), danger: b.at(-1).classList.contains('danger') }));
  ok(last.text === '移除專輯…' && last.danger, 'the album menu ends with removing it, marked: ' + JSON.stringify(last));
  await page.keyboard.press('Escape');
}

// The second round of the UI review (2.2, 2.8, 2.9, 2.11) and one artist under two names (D13).
async function second(page, token) {
  await page.setViewport({ width: 1280, height: 900 });
  // Settings: the sections, one's own and the server's.
  await at(page, 'settings');
  ok((await texts(page, 'main .section-title')).join(',') === '我的偏好,伺服器管理' && (await page.$$('.settings-list a')).length === 6,
    'settings lists its sections: ' + (await texts(page, 'main .section-title')).join(','));
  await page.evaluate(() => [...document.querySelectorAll('.settings-list a')].find((a) => a.textContent.includes('播放')).click());
  await sleep(1500);
  ok((await page.evaluate(() => location.hash)) === '#/settings?s=playback' && (await texts(page, 'main h1')).includes('播放'), 'a section is a page of its own');

  // The library: an order kept for the tab, and finding in the list.
  await at(page, 'library/albums');
  const titles = () => texts(page, 'main .album-card .title');
  const recent = (await api('GET', '/albums?limit=50&sort=recent', undefined, token)).map((a) => a.title);
  await page.select('.library-tools select', 'recent');
  await sleep(1200);
  ok((await titles()).join() === recent.join(), 'albums, the latest first: ' + (await titles()).join(', '));
  await at(page, 'library/albums');
  ok((await page.$eval('.library-tools select', (x) => x.value)) === 'recent' && (await titles()).join() === recent.join(), 'the order is kept');
  await page.select('.library-tools select', 'artist');
  await page.type('.library-tools input', 'quiet');
  await sleep(1200);
  ok((await titles()).join() === 'Quiet Rooms' && (await page.evaluate(() => location.hash)).includes('q=quiet'), 'finding in the list: ' + (await titles()).join(', '));

  // Search: / goes there, the best result first, the arrows and Enter, the searches made.
  await at(page, 'library/tracks');
  await page.evaluate(() => localStorage.removeItem('kanade.searches'));
  await page.keyboard.press('/');
  await sleep(800);
  ok((await page.evaluate(() => [location.hash, document.activeElement.type])).join() === '#/search,search', '/ goes to the search, ready to type');
  await page.keyboard.type('Nao Ito');
  await sleep(1200);
  ok((await texts(page, '.best-result .title')).join() === 'Nao Ito', 'the best result is the artist named so');
  ok((await texts(page, '.search-results .section-title')).join(',') === '最佳結果,歌曲,歌手,專輯', 'results in kinds: ' + (await texts(page, '.search-results .section-title')).join(','));
  await page.keyboard.press('ArrowDown');
  ok(await page.evaluate(() => document.activeElement.classList.contains('best-result')), '↓ goes to the first result');
  await page.keyboard.press('ArrowUp');
  ok(await page.evaluate(() => document.activeElement.type === 'search'), '↑ goes back to the box');
  await page.keyboard.press('Enter');
  await sleep(1200);
  ok((await page.evaluate(() => location.hash)).startsWith('#/artist/'), 'Enter opens the first result');
  await at(page, 'search');
  ok((await texts(page, '.past-search .grow')).join() === 'Nao Ito', 'the search made is offered again');

  // Shuffle and repeat are two switches.
  const tracks = await api('GET', '/tracks?limit=10', undefined, token);
  await page.evaluate(() => [...document.querySelectorAll('.past-search .row')][0].click());
  await sleep(1200);
  await page.evaluate(() => document.querySelector('.search-results .track-main').click());
  await sleep(1200);
  const mode = () => page.evaluate(() => JSON.parse(localStorage.getItem('kanade.player')).mode);
  const bar = (label) => page.evaluate((l) => document.querySelector(`.player-bar [aria-label^="${l}"]`).click(), label);
  await bar('隨機播放');
  await sleep(300);
  const shuffleOnly = await mode();
  await bar('循環');
  await sleep(300);
  const both = await mode();
  const pressed = await page.$eval('.player-bar [aria-label="隨機播放"]', (b) => b.getAttribute('aria-pressed'));
  await bar('隨機播放');
  await bar('循環');
  await bar('循環');
  await sleep(300);
  ok([shuffleOnly, both, pressed, await mode()].join() === 'shuffle-off,shuffle,true,order', 'shuffle and repeat: ' + [shuffleOnly, both, pressed, await mode()].join());

  // One artist under two names: proposed, merged, the song's tag as it was, found by either name.
  const stair = await alike(token);
  const same = await api('GET', '/artists/same', undefined, token);
  ok(same.pairs.length === 1 && same.pairs[0].reason === 'reading' && [same.pairs[0].a.name, same.pairs[0].b.name].sort().join() === 'Nao Ito,イトウナオ',
    'names read alike are proposed: ' + JSON.stringify(same.pairs));
  await at(page, 'organize');
  ok((await texts(page, '.summary-card .title')).some((t) => t.includes('組歌手看起來是同一位')), 'the page to sort out says so');
  await steady(page, token);
  await at(page, 'same');
  await page.evaluate(() => [...document.querySelectorAll('.same-pair button')].find((b) => b.textContent.includes('保留「Nao Ito」')).click());
  await sleep(1500);
  const after = await api('GET', '/artists?limit=50', undefined, token);
  const nao = after.find((a) => a.name === 'Nao Ito');
  ok(nao && nao.tracks === 2 && !after.some((a) => a.name === 'イトウナオ'), 'merged: ' + after.map((a) => a.name + '/' + a.tracks).join(', '));
  ok((await api('GET', '/tracks/' + stair.id, undefined, token)).artist === 'イトウナオ', 'the song says what it said');
  ok((await api('GET', '/search?q=' + encodeURIComponent('イトウ'), undefined, token)).artists.map((a) => a.name).join() === 'Nao Ito', 'and either name finds the artist');
  ok((await texts(page, '.toast')).some((t) => t.includes('已合併')), 'the merge can be undone from its note');

  // Finding the other name: the answer to a search typed before, coming in late, is not shown nor
  // offered to merge (#280).
  await at(page, `artist/${nao.id}`);
  await page.evaluate(() => document.querySelector('main [aria-label="更多"]').click());
  await sleep(300);
  await page.evaluate(() => [...document.querySelectorAll('.menu [role=menuitem]')].find((b) => b.textContent.includes('和其他歌手合併')).click());
  await page.waitForSelector('.dialog input[type=search]');
  await page.evaluate(() => {
    const f = window.fetch;
    window.fetch = (u, o) => (String(u).includes('q=Aoi') ? new Promise((r) => setTimeout(r, 1500)).then(() => f(u, o)) : f(u, o));
    window.fetchAsWas = () => { window.fetch = f; };
  });
  await page.type('.dialog input[type=search]', 'Aoi Hoshino');
  await sleep(500);
  await page.click('.dialog input[type=search]', { clickCount: 3 });
  await page.type('.dialog input[type=search]', 'Nobody Here');
  await page.waitForFunction(() => document.querySelector('.dialog').textContent.includes('找不到這個名字'), { timeout: 5000 });
  await sleep(1800);
  const offered = await texts(page, '.dialog .list .title');
  ok(!offered.length && (await texts(page, '.dialog .hint')).some((t) => t.includes('找不到這個名字')), 'a late answer to an earlier search is not shown: ' + offered.join());
  await page.evaluate(() => window.fetchAsWas());
  await page.keyboard.press('Escape');
  await sleep(300);
}

// Pages that do not jump: every title where the others are, a page under another naming it on the
// title's line where that page has its title, and the pages read in parts or polled showing once,
// whole, or what they showed last time (review 3.1).
async function steady(page, token) {
  const cdp = await page.target().createCDPSession();
  const slow = (latency) => cdp.send('Network.emulateNetworkConditions', { offline: false, latency, downloadThroughput: -1, uploadThroughput: -1 });
  await cdp.send('Network.enable');
  // What the page shows, frame by frame, from going to it (in the app, as a link does) until it settles.
  const watch = (route) => page.evaluate(async (h) => {
    const seen = [];
    location.hash = '#/' + h;
    for (let i = 0; i < 50; i++) {
      await new Promise((r) => requestAnimationFrame(r));
      const s = document.querySelector('main section');
      seen.push(s ? `${s.querySelector('h1')?.textContent}|${[...s.children].map((e) => e.className || e.tagName).join()}|${s.textContent.length}` : '');
      await new Promise((r) => setTimeout(r, 30));
    }
    return seen;
  }, route);
  await at(page, ''); // the home page's answer is kept: the page to sort out has it at once, and waits for the rest
  await slow(300);
  const parts = (await watch('organize')).filter((x) => x.startsWith('待整理|') && (x.includes('summary-card') || x.includes('hint')));
  ok(parts.length > 0 && parts.every((x) => x === parts[0]), 'the page to sort out shows once, whole: ' + [...new Set(parts)].join(' → '));
  await watch('library/albums');
  const back = (await watch('organize')).filter((x) => x.startsWith('待整理|'));
  ok(back[0] === back[back.length - 1] && back[0].includes('summary-card'), 'and at once when gone back to');
  await slow(0);
  await watch('tasks');
  await watch('library/albums');
  await slow(300);
  const tasks = (await watch('tasks')).filter((x) => x.startsWith('任務|'));
  ok(tasks.length > 0 && !tasks[0].includes('spinner') && tasks[0].includes('section-title'), 'the task page shows its list at once when gone back to');
  await slow(0);
  await titles(page, token);
}

// Every title where the others are, at both widths.
async function titles(page, token) {
  const where = async (route) => {
    await page.evaluate((h) => { location.hash = '#/' + h; }, route);
    await sleep(700);
    return page.evaluate(() => {
      const top = document.querySelector('.content').getBoundingClientRect().top;
      const h1 = document.querySelector('main h1');
      const up = document.querySelector('main .title-path .up');
      return { y: Math.round(h1.getBoundingClientRect().top - top), x: Math.round((up || h1).getBoundingClientRect().left) };
    });
  };
  const mika = (await api('GET', '/search?q=Mika', undefined, token)).artists[0];
  const routes = ['', 'library/albums', 'library/categories', 'me/playlists', 'settings', 'settings?s=playback', 'settings?s=storage', 'organize',
    'same', 'splits', 'edits', 'missing', 'tasks', 'upload', 'feeds', 'artist/' + mika.id];
  for (const width of [1280, 400]) {
    await page.setViewport({ width, height: 900 });
    const at0 = await where('');
    const off = [];
    for (const r of routes) {
      const w = await where(r);
      if (w.y !== at0.y || w.x !== at0.x) off.push(`${r || 'home'} ${w.x},${w.y}`);
    }
    ok(off.length === 0, `every title at ${at0.x},${at0.y} (${width}px)` + (off.length ? ': ' + off.join('; ') : ''));
  }

  await page.setViewport({ width: 1280, height: 900 });
}

// Every page, the first time and again: nothing it shows moves when the rest comes in (the layout
// shifts the browser counts), and no spinner for a wait it would only flicker in (review 3.2).
async function still(page, token, width, style = 'classic') {
  await divide(token);
  await alike(token);
  const cdp = await page.target().createCDPSession();
  const slow = (latency) => cdp.send('Network.emulateNetworkConditions', { offline: false, latency, downloadThroughput: -1, uploadThroughput: -1 });
  await cdp.send('Network.enable');
  const mika = (await api('GET', '/search?q=Mika', undefined, token)).artists[0];
  const tracks = await api('GET', '/tracks?limit=50', undefined, token);
  const albums = await api('GET', '/albums?limit=50', undefined, token);
  const pl = await api('POST', '/playlists', { name: 'Steady', items: tracks.map((t) => ({ track_id: t.id })) }, token);
  const cat = await api('POST', '/categories', { name: 'Steady' }, token);
  await api('POST', '/albums/categorize', { albums: albums.map((a) => a.id), add: [cat.id] }, token);
  const watch = (route) => page.evaluate(async (h) => {
    const moved = [];
    const take = (list) => {
      for (const e of list) {
        if (e.hadRecentInput || e.value < 0.0005) continue;
        moved.push(`${e.value.toFixed(3)} ` + e.sources.map((x) => `${x.node ? (x.node.className || x.node.tagName) : '?'} ${Math.round(x.previousRect.y)}→${Math.round(x.currentRect.y)}`).join(', '));
      }
    };
    const po = new PerformanceObserver((l) => take(l.getEntries()));
    po.observe({ type: 'layout-shift' });
    let spun = false;
    const t0 = performance.now();
    location.hash = '#/' + h;
    while (performance.now() - t0 < 1500) {
      await new Promise((r) => requestAnimationFrame(r));
      if (performance.now() - t0 < 350 && [...document.querySelectorAll('main .spinner')].some((x) => getComputedStyle(x).visibility !== 'hidden')) spun = true;
    }
    take(po.takeRecords());
    po.disconnect();
    return { moved, spun };
  }, route);
  const sweep = ['', 'library/albums', 'library/artists', 'library/tracks', 'search?q=Tide', 'search?q=window', 'album/' + albums[0].id, 'artist/' + mika.id,
    'playlist/' + pl.id, 'category/' + cat.id, 'me/history', 'me/stats', 'organize', 'splits', 'same', 'missing', 'edits', 'tasks', 'feeds',
    'settings?s=linked', 'settings?s=playback'];
  await page.setViewport({ width, height: 900 });
  await look(page, 'violet', 'light', style);
  await at(page, 'settings'); // nothing kept: the first time
  await slow(300);
  const bad = [];
  for (const r of sweep) {
    for (const time of ['first', 'again']) {
      const v = await watch(r);
      if (v.moved.length || v.spun) bad.push(`${r || 'home'} ${time}:${v.spun ? ' a spinner flickers' : ''} ${v.moved.join('; ')}`);
      await page.evaluate(() => { location.hash = '#/settings'; });
      await sleep(400);
    }
  }
  await slow(0);
  ok(bad.length === 0, `${sweep.length} pages hold still, the first time and again (${width}px, ${style})` + bad.map((x) => '\n       ' + x).join(''));
  if (style !== 'classic') await titles(page, token);
  if (style !== 'classic' || width === 400) await inside(page, style);
  if (style !== 'classic' || width === 400) await fits(page, token, style);
  await page.setViewport({ width: 1280, height: 900 });
}

// What a window of any size must show whole (the UI review of v0.3.17): the player bar's buttons, none
// over another and the song's name beside them, a sleep timer on too; the navigation, above the bar;
// now playing's buttons, on the first screen; and a menu, to its last item. And with motion turned
// down nothing moves, what is drawn by ::before and ::after included.
async function fits(page, token, style) {
  const album = (await api('GET', '/albums?limit=50', undefined, token)).find((a) => a.title === 'Quiet Rooms');
  await page.setViewport({ width: 1280, height: 800 });
  await at(page, 'album/' + album.id);
  await page.evaluate(() => [...document.querySelectorAll('.album-head .btn')].find((b) => b.textContent.includes('播放')).click());
  await page.waitForSelector('.player-bar.playing');
  await page.evaluate(`import(new URL('player.js', document.querySelector('script[type=module]').src).href).then((m) => m.setSleep(30))`);
  if (style !== 'classic') {
    const bad = [];
    for (const width of [845, 1000, 1290]) {
      await page.setViewport({ width, height: 800 });
      await sleep(200);
      bad.push(...await page.evaluate((w) => {
        const seen = [...document.querySelectorAll('.player-bar button, .player-bar input')].map((e) => [e.getAttribute('aria-label') || e.textContent, e.getBoundingClientRect()]).filter(([, r]) => r.width > 0);
        const out = [];
        seen.forEach(([a, r], i) => seen.slice(i + 1).forEach(([b, q]) => {
          if (Math.min(r.right, q.right) - Math.max(r.left, q.left) > 1 && Math.min(r.bottom, q.bottom) - Math.max(r.top, q.top) > 1) out.push(`${a} on ${b} (${w}px)`);
        }));
        const name = Math.round(document.querySelector('.player-bar .track-text').getBoundingClientRect().width);
        if (name < 72) out.push(`the name has ${name}px (${w}px)`);
        return out;
      }, width));
    }
    for (const [width, height] of [[1360, 500], [844, 390]]) {
      await page.setViewport({ width, height });
      await sleep(200);
      const [last, bar] = await page.evaluate(() => [document.querySelector('.nav .nav-settings'), document.querySelector('.player-bar')].map((e) => e.getBoundingClientRect()).map((r, i) => Math.round(i ? r.top : r.bottom)));
      if (last > bar) bad.push(`the navigation ends at ${last}, the bar starts at ${bar} (${width}×${height})`);
    }
    ok(bad.length === 0, `the player bar and the navigation fit windows from 845 to 1360px (${style})` + bad.map((x) => '\n       ' + x).join(''));
  }
  const low = [];
  for (const [width, height] of style === 'classic' ? [[360, 640]] : [[360, 640], [844, 390]]) {
    await page.setViewport({ width, height });
    await sleep(200);
    await page.click('.player-bar .now');
    await sleep(600);
    const r = await page.evaluate(() => ['.np-cover', '.np-controls'].map((s) => document.querySelector(s).getBoundingClientRect()).map((q) => [q.left, q.right, q.bottom].map(Math.round)));
    if (r.some(([a, b, c]) => a < 0 || b > width || c > height)) low.push(`${width}×${height}: ${JSON.stringify(r)}`);
    await page.keyboard.press('Escape');
    await sleep(300);
  }
  ok(low.length === 0, `now playing shows its cover and buttons on the first screen of a small phone (${style})` + low.map((x) => '\n       ' + x).join(''));
  await page.setViewport({ width: 390, height: 844 });
  await sleep(200);
  await page.click('main .row-more');
  await sleep(400);
  const menu = await page.evaluate(() => [...document.querySelectorAll('.menu [role=menuitem]')].map((e) => e.getBoundingClientRect()).every((r) => r.top >= 0 && r.bottom <= innerHeight) && document.querySelector('.menu').scrollHeight <= document.querySelector('.menu').clientHeight);
  ok(menu, `a song's menu shows every item on a phone (${style})`);
  await page.keyboard.press('Escape');
  await page.emulateMediaFeatures([{ name: 'prefers-reduced-motion', value: 'reduce' }]);
  await sleep(300);
  const moving = await page.evaluate(() => document.getAnimations().filter((a) => a.playState === 'running').map((a) => a.animationName || a.transitionProperty));
  ok(moving.length === 0, `with motion turned down nothing moves while a song plays (${style})` + (moving.length ? ': ' + moving : ''));
  await page.emulateMediaFeatures([]);
  await page.setViewport({ width: 1280, height: 900 });
}

// The interface style (D16) is chosen in the settings: it changes at once, one style's sheets on and
// the others' off, and lasts over a reload. A new browser has Neural Expressive; one used before, the classic one.
async function styles(page) {
  const state = () => page.evaluate(() => ({ look: document.documentElement.dataset.look,
    on: [...document.querySelectorAll('link[data-looks]')].filter((l) => matchMedia(l.media || 'all').matches).map((l) => /looks\/(\w+)/.exec(l.href)[1]).join(),
    bar: !!document.querySelector('.bar-line'), light: !!document.querySelector('.shell-light'), themes: !!document.querySelector('[aria-label="配色"]') }));
  const choose = async (label) => {
    await page.evaluate((l) => [...document.querySelectorAll('.look-choice')].find((b) => b.textContent === l).click(), label);
    await sleep(200);
    return state();
  };
  const said = (s) => `${s.look}: ${s.on}`;
  const kept = await page.evaluate(() => JSON.stringify(localStorage));
  const start = async (used) => {
    await page.evaluate((k) => { localStorage.clear(); if (k) localStorage.setItem(k, 'webtest'); }, used);
    await at(page, 'settings?s=look');
    const now = await state();
    await at(page, 'settings?s=look'); // and by now the app has kept things of its own
    return [now, await state()];
  };
  const fresh = await start('');
  ok(fresh.every((s) => s.look === 'neural' && s.on === 'new,neural' && s.light), `a new browser has Neural Expressive, and still on the next visit (${fresh.map(said).join(' → ')})`);
  const used = await start('kanade.device');
  ok(used.every((s) => s.look === 'classic' && s.on === 'classic' && s.themes && !s.light), `a browser used before keeps the classic look (${used.map(said).join(' → ')})`);
  await page.evaluate((all) => { localStorage.clear(); for (const [k, v] of Object.entries(JSON.parse(all))) localStorage.setItem(k, v); }, kept);
  await at(page, 'settings?s=look');
  const m = await choose('Material 3 Expressive');
  ok(m.look === 'material' && m.on === 'new,material' && m.themes && !m.light, `Material 3 Expressive, at once (${said(m)})`);
  const n = await choose('Neural Expressive');
  ok(n.look === 'neural' && n.on === 'new,neural' && !n.themes && n.light, `Neural Expressive, at once, with light and colors of its own (${said(n)})`);
  await page.reload();
  await sleep(600);
  const again = await state();
  ok(again.look === 'neural' && again.on === 'new,neural', 'the choice lasts over a reload');
  const c = await choose('經典');
  ok(c.look === 'classic' && c.on === 'classic' && c.themes && !c.light, `and back to the classic one (${said(c)})`);
}

// What moves (D16). Neural Expressive: the dots of the home page's card and the light behind the page
// flow while a song plays, stop with it, and stand still where less motion is asked for; the pill of
// what is chosen glides from where it was. In both new looks a page's parts come in while its title
// stays, and now playing goes as it came, the keys working at once.
// In every look a page of settings is blocks with a gap, no lines between them.
async function motion(page, token) {
  await page.setViewport({ width: 1280, height: 900 }); // what is out of sight does not move
  const album = (await api('GET', '/albums?limit=50', undefined, token)).find((a) => a.title === 'Quiet Rooms');
  const press = (label) => page.evaluate((l) => document.querySelector(`.player-bar .controls [aria-label="${l}"]`).click(), label);
  const flow = async () => {
    const seen = () => page.evaluate(() => {
      const c = document.querySelector('.resume-card canvas.dots');
      const { data } = c.getContext('2d').getImageData(0, 0, c.width, c.height), k = c.width / c.clientWidth;
      let near = Infinity; // how near the card's edge a dot is
      for (let i = 3; i < data.length; i += 4) {
        const x = ((i >> 2) % c.width) / k, y = Math.floor((i >> 2) / c.width) / k;
        if (data[i]) near = Math.min(near, x, y, c.clientWidth - x, c.clientHeight - y);
      }
      return { dots: c.toDataURL(), drawn: near < Infinity, near, light: [...document.querySelectorAll('.shell-light i')].map((i) => new DOMMatrix(getComputedStyle(i).transform).e) };
    });
    const a = await seen();
    await sleep(1000);
    const b = await seen();
    return { drawn: a.drawn, near: Math.min(a.near, b.near), dots: a.dots !== b.dots, light: Math.max(...a.light.map((x, i) => Math.abs(x - b.light[i]))) };
  };
  await look(page, 'violet', 'dark', 'neural');
  await at(page, 'album/' + album.id);
  await page.evaluate(() => [...document.querySelectorAll('.album-head .btn')].find((b) => b.textContent.includes('播放')).click());
  await page.waitForSelector('.player-bar.playing');
  await page.evaluate(() => { location.hash = '#/'; });
  await page.waitForSelector('.resume-card canvas.dots');
  await sleep(800);
  const on = await flow();
  ok(on.drawn && on.dots && on.light > 4, `the dots and the light flow while a song plays (light ${on.light.toFixed(1)}px in a second)`);
  ok(on.near >= 3, `no dot is cut by the card's edge (the nearest ${on.near.toFixed(1)}px from it)`);
  await page.emulateMediaFeatures([{ name: 'prefers-reduced-motion', value: 'reduce' }]);
  await sleep(300);
  const calm = await flow();
  ok(calm.drawn && !calm.dots && !calm.light, 'they stand still where less motion is asked for');
  await page.emulateMediaFeatures([]);
  await sleep(300);
  await press('暫停');
  await sleep(1800); // they come to rest softly
  const off = await flow();
  ok(off.drawn && !off.dots && !off.light, 'and with the song paused');

  const covered = (await api('GET', '/albums?limit=50', undefined, token)).find((a) => a.title === 'Harbor Lights');
  for (const style of ['material', 'neural']) {
    await look(page, 'violet', 'dark', style);
    await at(page, 'library/albums');
    const came = await page.evaluate(async (id) => {
      const tops = new Set();
      let moving = 0, flew = false, what = '', frames = 0, slowest = 0, last = performance.now();
      document.querySelector(`main a[href$="album/${id}"]`).click();
      const t0 = performance.now();
      while (performance.now() - t0 < 1500) {
        await new Promise((r) => requestAnimationFrame(r));
        const parts = document.getAnimations().filter((a) => a.effect.target.closest('main .page') && !a.animationName && !a.transitionProperty);
        frames++;
        slowest = Math.max(slowest, performance.now() - last);
        last = performance.now();
        if (parts.length > moving) what = parts.map((a) => `${a.effect.target.className || a.effect.target.tagName} ${Math.round(a.effect.target.getBoundingClientRect().top)}`).join(', ');
        moving = Math.max(moving, parts.length);
        flew ||= !!document.querySelector('.album-head img.flying');
      }
      document.querySelector('.nav a[href$="settings"]').click();
      const t1 = performance.now();
      while (performance.now() - t1 < 1500) {
        await new Promise((r) => requestAnimationFrame(r));
        const h = document.querySelector('main h1.page-title');
        if (h) tops.add(Math.round(h.getBoundingClientRect().top));
      }
      return { moving, flew, what: `${what}; ${document.querySelectorAll('main .tracks > li').length} rows left, ${frames} frames, the slowest ${Math.round(slowest)} ms`, tops: [...tops], left: document.getAnimations().filter((a) => a.effect.target.closest('main .page') && !a.animationName && !a.transitionProperty && a.playState === 'running').length };
    }, covered.id);
    ok(came.flew && came.moving >= 5 && came.tops.length === 1 && came.left === 0, `${style}: a page's parts come in one after another, the cover from where it was, the title in place (${came.moving} at once, ${came.flew ? 'the cover flew' : 'no cover flew'}, title at ${came.tops}): ${came.what}`);
    await page.click('.player-bar .now');
    await page.waitForSelector('.now-playing');
    await sleep(700);
    // Watched from before the key: it is over in 220 ms, less than a busy machine takes to ask (#350).
    await page.evaluate(() => {
      window.went = { left: 0, moved: false };
      window.watching = new MutationObserver((list) => {
        for (const m of list) {
          for (const el of m.addedNodes) {
            const panel = el instanceof Element && el.matches('.leaving') && el.querySelector('.now-playing');
            if (!panel) continue;
            window.went.left++;
            queueMicrotask(() => { window.went.moved ||= panel.getAnimations().length > 0; });
          }
        }
      });
      window.watching.observe(document.body, { childList: true });
    });
    await page.keyboard.press('Escape');
    const gone = await page.waitForFunction(() => window.went.left && !document.querySelector('.leaving, .now-playing'), { timeout: 5000 }).then(() => true, () => false);
    const went = await page.evaluate(() => { window.watching.disconnect(); return window.went; });
    ok(gone && went.left === 1 && went.moved, `${style}: now playing goes as it came, and is gone: ${JSON.stringify({ gone, ...went })}`);
  }
  await at(page, 'library/albums');
  const pill = await page.evaluate(async () => {
    const seen = { tabs: [], nav: [] };
    const watch = async (group, tap) => {
      tap.click();
      const t0 = performance.now();
      while (performance.now() - t0 < 900) {
        await new Promise((r) => requestAnimationFrame(r));
        for (const a of document.getAnimations()) {
          const { target, pseudoElement } = a.effect;
          if (pseudoElement !== '::before' || a.animationName || a.transitionProperty || !target.closest(`.${group} .active`)) continue;
          const m = new DOMMatrix(getComputedStyle(target, '::before').transform);
          seen[group].push(Math.round(group === 'nav' ? m.f : m.e));
        }
      }
    };
    await watch('tabs', [...document.querySelectorAll('.tabs a')].find((a) => a.textContent === '歌曲'));
    await watch('nav', document.querySelector('.nav a[href$="#/"], .nav a')); // home, above the library
    return { ...seen, words: document.querySelector('.nav .active').textContent };
  });
  const glid = (l) => l.length > 4 && Math.abs(l[0]) > 60 && Math.abs(l.at(-1)) < 4 && l.every((x, i) => !i || Math.abs(x) <= Math.abs(l[i - 1]));
  ok(glid(pill.tabs) && pill.tabs[0] < 0 && glid(pill.nav) && pill.nav[0] > 0, `the pill of what is chosen glides from where it was: ${JSON.stringify(pill)}`);

  const lines = [];
  for (const style of ['classic', 'material', 'neural']) {
    await look(page, 'violet', 'dark', style);
    for (const s of ['playback', 'look', 'linked', 'storage', 'service']) {
      await at(page, 'settings?s=' + s);
      lines.push(...await page.evaluate((what) => [...document.querySelectorAll('.settings .card.pad:not(.store-row) > *, .settings .effects > *, .settings .sub-toggles > *, .settings .discord-link > *')]
        .filter((e) => { const c = getComputedStyle(e); return e.getClientRects().length && ['Top', 'Bottom'].some((x) => parseFloat(c[`border${x}Width`]) > 0 && c[`border${x}Style`] !== 'none') && !e.matches('button, input, select'); })
        .map((e) => `${what}: ${e.className}`), `${style} ${s}`));
    }
  }
  ok(lines.length === 0, 'settings are blocks, without lines between them' + lines.slice(0, 6).map((x) => '\n       ' + x).join(''));
  await look(page, 'violet', 'light');
  await at(page, '');
}

// With PICTURES set to a folder, what the looks are like: the home page as it flows, the settings, and
// pages of the two new ones halfway in. CI keeps them with the run, to look at.
async function pictures(page, token) {
  if (!process.env.PICTURES) return;
  const take = (name) => picture(page, name);
  const album = (await api('GET', '/albums?limit=50', undefined, token)).find((a) => a.title === 'Harbor Lights');
  const play = async () => {
    await at(page, 'album/' + album.id);
    await page.evaluate(() => [...document.querySelectorAll('.album-head .btn')].find((b) => b.textContent.includes('播放')).click());
    await page.waitForSelector('.player-bar.playing');
    await page.evaluate(() => { location.hash = '#/'; });
    await sleep(1200);
  };
  for (const mode of ['dark', 'light']) {
    await look(page, 'violet', mode, 'neural');
    await play();
    for (const n of [1, 2, 3]) {
      await take(`neural-home-${mode}-${n}`);
      await sleep(1500);
    }
  }
  for (const style of ['classic', 'material', 'neural']) {
    await look(page, 'violet', 'dark', style);
    for (const s of ['', '?s=look', '?s=playback', '?s=linked', '?s=service', '?s=storage']) {
      await at(page, 'settings' + s);
      await take(`${style}-settings${s.replace('?s=', '-')}`);
    }
  }
  await page.setViewport({ width: 390, height: 844 });
  for (const style of ['material', 'neural']) {
    await look(page, 'violet', 'light', style);
    await at(page, 'settings?s=playback');
    await take(`${style}-settings-phone`);
  }
  await page.setViewport({ width: 1280, height: 900 });
  for (const style of ['material', 'neural']) {
    await look(page, 'violet', 'dark', style);
    await at(page, '');
    await page.evaluate(() => { document.querySelector('.player-bar .controls [aria-label="播放"]')?.click(); });
    await page.click('.player-bar .now');
    await sleep(1600);
    await take(`${style}-playing`);
    await page.keyboard.press('Escape');
    await sleep(500);
  }
  const coming = ['material', 'neural'].flatMap((style) => [['album', 'library/albums', 'album/' + album.id], ['settings', 'settings', 'settings?s=playback'], ['stats', 'me/playlists', 'me/stats']].map((x) => [style, ...x]));
  for (const [style, name, from, to] of coming) {
    await look(page, 'violet', 'dark', style);
    await at(page, from);
    await page.evaluate(async (h) => {
      const link = document.querySelector(`main a[href="#/${h}"]`);
      if (link) link.click();
      else location.hash = '#/' + h;
      const moving = () => document.getAnimations().filter((a) => a.effect.target.closest('main .page') && !a.animationName && !a.transitionProperty);
      const t0 = performance.now();
      while (moving().length < 3 && performance.now() - t0 < 2000) await new Promise((r) => requestAnimationFrame(r));
      for (const a of moving()) {
        a.pause();
        a.currentTime = 110;
      }
    }, to);
    await take(`${style}-${name}-coming`);
    await page.evaluate(() => document.getAnimations().filter((a) => a.effect.target.closest('main .page') && !a.animationName).forEach((a) => a.play()));
    await sleep(1200);
    await take(`${style}-${name}`);
  }
  await look(page, 'violet', 'light');
  await at(page, '');
}

// The colours read from a cover (js/tint.js): none from black, white or gray; from any other, however
// strong or mixed, numbers in range, with the play button's going the way the cover goes.
async function covers(page) {
  const got = await page.evaluate(async () => {
    const { coloursOf } = await import(performance.getEntriesByType('resource').find((e) => /js\/tint\.js$/.test(e.name)).name);
    const of = (...parts) => coloursOf(new Uint8ClampedArray(parts.flatMap(([n, r, g, b]) => Array.from({ length: n }, () => [r, g, b, 255]).flat())));
    let seed = 7;
    const any = () => (seed = (seed * 16807) % 2147483647) % 256;
    return { none: [of([1600, 0, 0, 0]), of([1600, 255, 255, 255]), of([1600, 128, 128, 128]), of([800, 12, 12, 12], [800, 240, 240, 240])],
      strong: [of([1600, 255, 0, 0]), of([1600, 0, 255, 0]), of([1600, 0, 0, 255]), of([1600, 255, 255, 0]), of(...Array.from({ length: 1600 }, () => [1, any(), any(), any()]))],
      spot: of([1580, 8, 8, 8], [20, 230, 30, 60]), pale: of([1500, 212, 230, 234], [100, 210, 55, 65]),
      pink: of([1200, 140, 90, 240], [400, 250, 160, 190]), blue: of([1200, 140, 90, 240], [400, 70, 140, 250]) };
  });
  const turn = (a, b) => ((b - a + 540) % 360) - 180;
  const fine = (t) => t && ['h', 'h2', 'k', 'a', 'a2', 'ka'].every((k) => Number.isFinite(t[k])) && t.k >= 0.4 && t.k <= 1 && t.ka >= 0.7 && t.ka <= 1;
  ok(got.none.every((t) => t === null), 'a black, white or gray cover has no colors to take');
  ok([...got.strong, got.spot, got.pale, got.pink, got.blue].every(fine), 'a loud, a mixed or a nearly black one has colors in range');
  ok(Math.abs(turn(got.pale.h, got.pale.a)) > 90, `a pale cover with a bright spot has the one behind and the other on the play button (${got.pale.h}, ${got.pale.a})`);
  ok(turn(got.pink.a, got.pink.a2) > 0 && turn(got.blue.a, got.blue.a2) < 0, `a violet cover's play button goes to pink or to blue as the cover does (${got.pink.a2}, ${got.blue.a2})`);
}

// The artists' cards (names to divide, the same artist twice) stay where they are while the list under
// them is still on its way. (Before credits: it divides the names.)
async function lateArtists(page) {
  const letList = await holding(page, (r) => /\/api\/v1\/artists\?/.test(r.url()));
  const card = () => page.evaluate(() => { const c = document.querySelector('main .summary-card'); return c ? Math.round(c.getBoundingClientRect().top) : null; });
  await page.goto(base + '/app/#/library/artists');
  await page.reload();
  await page.waitForSelector('main .summary-card', { timeout: 10000 });
  const before = await card(), waiting = await page.evaluate(() => !!document.querySelector('main .spinner'));
  await letList();
  await page.waitForSelector('main .list .row', { timeout: 10000 });
  await sleep(300);
  ok(waiting && before !== null && before === await card(), `the artists' cards do not move when the list comes late (${before} → ${await card()})`);
}

// The review of v0.3.16: what happens when an answer does not come, when a page is left, and when two
// things lie over each other. A page of a list that could not be read is not asked for again and
// again; lyrics that could not be read are not written over; a menu over a dialog takes the keys and
// the way back; a smart playlist renamed says so; a folder is made in the picker; the queue going on
// by itself switched off while its next song is picked stops; an upload left goes on and leaves the
// page it finds alone, the empty file in it left out.
async function leftAndLate(page, token) {
  const album = (await api('GET', '/albums?limit=10', undefined, token)).find((a) => a.title === 'Quiet Rooms');
  const songs = await api('GET', '/tracks?limit=50', undefined, token);
  const click = (sel, text) => page.evaluate((s, t) => {
    const e = [...document.querySelectorAll(s)].find((x) => x.textContent.includes(t) || x.getAttribute('aria-label') === t);
    if (!e) throw new Error(`no ${s} "${t}"`);
    e.click();
  }, sel, text);
  const mod = (name, use) => page.evaluate(`import(new URL('${name}', document.querySelector('script[type=module]').src).href).then((m) => (${use})(m))`);
  const answering = (how) => answers(page, how);
  const dialog = () => page.evaluate(() => document.querySelector('[role=dialog]')?.getAttribute('aria-label') || '');

  expected.push(/\/api\/v1\/tracks\?/, /\/lyrics$/); // the 418s given below
  let more = 0;
  let stop = await answering((r) => {
    const u = new URL(r.url());
    if (u.pathname !== '/api/v1/tracks') return null;
    if (!Number(u.searchParams.get('offset'))) {
      return [200, Array.from({ length: Number(u.searchParams.get('limit')) }, (_, i) => ({ ...songs[0], id: 100000 + i, title: 'Song ' + i }))];
    }
    more++;
    return [418, { error: 'not now' }];
  });
  await at(page, 'library/tracks');
  await page.evaluate(() => { const c = document.querySelector('.content'); c.scrollTop = c.scrollHeight; });
  await sleep(2500);
  const once = more;
  await click('main .actions button', '再試一次').catch(() => {});
  await sleep(800);
  ok(once === 1 && more === 2, `a page of the list that failed is asked for again by its button only: ${once}, then ${more}`);
  await stop();

  const words = await api('GET', `/tracks/${songs.find((t) => t.title === 'Paper Window').id}/lyrics`, undefined, token);
  await at(page, 'album/' + album.id);
  await click('.album-info .actions button', '播放');
  await sleep(800);
  await mod('player.js', '(P) => P.pause()');
  await page.click('.player-bar .now');
  await sleep(800);
  stop = await answering((r) => (r.method() === 'GET' && /\/tracks\/\d+\/lyrics$/.test(r.url()) ? [418, { error: 'not now' }] : null));
  await click('.now-playing .np-top [aria-label]', '更多');
  await sleep(300);
  await click('.menu [role=menuitem]', '編輯歌詞');
  await sleep(800);
  const unread = await page.evaluate(() => {
    const d = document.querySelector('.dialog');
    return { error: !!d.querySelector('.error-box'), box: !!d.querySelector('textarea'), save: [...d.querySelectorAll('button')].find((b) => b.textContent.trim() === '儲存').disabled };
  });
  await stop();
  await click('.dialog .error-box button', '重試');
  await sleep(800);
  const read = await page.evaluate(() => document.querySelector('.dialog textarea')?.value || '');
  ok(unread.error && !unread.box && unread.save && read === words.text, `lyrics that could not be read are not written over: ${JSON.stringify(unread)}, then ${JSON.stringify(read.slice(0, 20))}`);
  await page.keyboard.press('Escape');
  await sleep(300);

  // A menu over now playing: going back closes it alone; over a dialog, Esc does.
  await click('.now-playing .np-top [aria-label]', '更多');
  await sleep(300);
  await page.goBack();
  await sleep(400);
  const under = await page.evaluate(() => ({ menu: !!document.querySelector('.menu'), playing: !!document.querySelector('.now-playing') }));
  ok(!under.menu && under.playing, `going back closes the menu over now playing, not both: ${JSON.stringify(under)}`);
  await at(page, 'me');
  await mod('views/remote.js', '(m) => m.showDevices()');
  await sleep(500);
  await click('[role=dialog] [aria-label]', '這個裝置的選項');
  await sleep(300);
  const menu = !!(await page.$('.menu'));
  await page.keyboard.press('Escape');
  await sleep(300);
  ok(menu && !(await page.$('.menu')) && (await dialog()) === '播放裝置', `Esc closes the menu over a dialog, not both: "${await dialog()}"`);
  await page.keyboard.press('Escape');
  await sleep(300);

  const smart = await api('POST', '/playlists', { name: 'Rainy', rules: { match: 'all', conditions: [] } }, token);
  await at(page, 'playlist/' + smart.id);
  await click('main [aria-label]', '更多');
  await sleep(300);
  await click('.menu [role=menuitem]', '重新命名');
  await sleep(400);
  await page.$eval('[role=dialog] input', (i) => i.select());
  await page.keyboard.type('Rainy evenings');
  await page.keyboard.press('Enter');
  await sleep(1500);
  const named = (await texts(page, 'main h1'))[0];
  ok(named === 'Rainy evenings', `a smart playlist renamed shows its new name: ${named}`);
  await api('DELETE', '/playlists/' + smart.id, undefined, token);

  const made = [];
  stop = await answering((r) => {
    const u = new URL(r.url());
    if (!u.pathname.endsWith('/storage/77/folders')) return null;
    if (r.method() === 'POST') {
      made.push(JSON.parse(r.postData()).name);
      return [200, { id: 'NEW', name: made[0] }];
    }
    const parent = u.searchParams.get('parent');
    return [200, { here: { id: parent || 'ROOT', path: parent ? '/' + made[0] : '/' }, folders: [] }];
  });
  await mod('views/storage.js', "(m) => m.chooseFolder({ id: 77, kind: 'onedrive', mode: 'managed', name: 'Cloud', signed_in: true, config: {} }, () => {})");
  await sleep(600);
  await click('[role=dialog] button', '新增資料夾');
  await sleep(300);
  await page.keyboard.type('Music');
  await page.keyboard.press('Enter');
  await sleep(800);
  const inside = (await texts(page, '[role=dialog] .crumbs .here'))[0];
  ok(made[0] === 'Music' && inside === 'Music', `a folder made in the picker is the one shown: made ${JSON.stringify(made)}, at "${inside}"`);
  await stop();

  // The last song over, the next one still being picked, and going on switched off.
  await at(page, 'album/' + album.id);
  await mod('player.js', "(P) => P.setPrefs({ autoContinue: true, repeat: 'off', shuffle: false })");
  const letPick = await holding(page, (r) => r.url().includes('/tracks/random'));
  await click('main .tracks .track-main', 'Stairwell');
  await sleep(6500);
  const waiting = await mod('player.js', '(P) => P.player.get().playing');
  await mod('player.js', '(P) => P.setPrefs({ autoContinue: false })');
  await sleep(300);
  const off = await mod('player.js', '(P) => P.player.get().playing');
  const picks = await letPick();
  await sleep(800);
  const after = await mod('player.js', '(P) => ({ playing: P.player.get().playing, title: P.player.get().queue[P.player.get().index].title })');
  ok(picks > 0 && waiting && !off && !after.playing && after.title === 'Stairwell',
    `going on by itself switched off at the queue's end stops: held ${picks}, playing ${waiting}, then ${off}, ${JSON.stringify(after)}`);

  // The upload.
  const file = path.join(tmp, 'Evening Walk.flac'), empty = path.join(tmp, 'nothing.flac');
  run(ffmpeg, ['-v', 'error', '-f', 'lavfi', '-i', 'sine=frequency=777:duration=3', '-metadata', 'title=Evening Walk', '-metadata', 'artist=Nao Ito', '-metadata', 'album=Evening Walk', file]);
  fs.writeFileSync(empty, '');
  await at(page, 'upload');
  const letSend = await holding(page, (r) => r.method() === 'PUT' && r.url().includes('/uploads/'));
  await (await page.$('main input[type=file]')).uploadFile(file, empty);
  await sleep(500);
  const left = (await texts(page, 'main .sub')).some((t) => t.includes('略過 1 個空的檔案'));
  await click('main button', '開始上傳');
  await sleep(800);
  await page.evaluate(() => { location.hash = '#/me/playlists'; });
  await sleep(800);
  await page.evaluate(() => { location.hash = '#/upload'; });
  await sleep(800);
  const going = await page.evaluate(() => ({ bar: !!document.querySelector('.upload-progress'), unfinished: [...document.querySelectorAll('main h2')].some((h) => h.textContent === '未完成的上傳') }));
  await page.evaluate(() => { location.hash = '#/me/playlists'; });
  await sleep(800);
  await click('main button', '新增歌單');
  await sleep(300);
  await page.keyboard.type('Walks');
  const sent = await letSend();
  await page.waitForFunction(() => [...document.querySelectorAll('.toast')].some((t) => t.textContent.includes('前往確認')), { timeout: 10000 }).catch(() => {});
  const there = await page.evaluate(() => ({ at: location.hash, typed: document.querySelector('.dialog input')?.value, toast: [...document.querySelectorAll('.toast')].map((t) => t.textContent).join('|') }));
  ok(left && sent === 1 && going.bar && !going.unfinished && there.at === '#/me/playlists' && there.typed === 'Walks' && there.toast.includes('前往確認'),
    `an upload left goes on, and leaves the page it finds alone: ${JSON.stringify({ left, sent, going, there })}`);
  // Pressed as the dialog goes, its entry of the history still to be taken back (review #325).
  await page.keyboard.press('Escape');
  await click('.toast button', '前往確認');
  await page.waitForFunction(() => /^#\/import\/[1-9]\d*$/.test(location.hash), { timeout: 10000 }).catch(() => {});
  await sleep(500);
  const led = await page.evaluate(() => ({ at: location.hash, state: history.state, dialog: !!document.querySelector('.dialog') }));
  const batch = Number(led.at.match(/^#\/import\/([1-9]\d*)$/)?.[1] || 0);
  ok(batch > 0 && !led.dialog, `its toast leads to the import to be confirmed: ${JSON.stringify(led)}`);
  if (batch > 0) await api('POST', `/imports/${batch}/cancel`, undefined, token);
  // The same at every moment of it: at once, while the browser goes back, and after.
  const lost = [];
  for (const wait of [0, 1, 4, 10, 30, 200]) {
    await at(page, 'me/playlists');
    await click('main button', '新增歌單');
    await sleep(300);
    const went = await page.evaluate(async (wait) => {
      const { go } = await import(new URL('router.js', document.querySelector('script[type=module]').src).href);
      document.querySelector('[role=dialog]').dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
      if (wait) await new Promise((r) => setTimeout(r, wait));
      else await Promise.resolve();
      go('me/stats');
      await new Promise((r) => setTimeout(r, 800));
      return { at: location.hash, state: history.state, dialog: !!document.querySelector('[role=dialog]') };
    }, wait);
    if (went.at !== '#/me/stats' || went.dialog || went.state?.kanadeLayer) lost.push({ wait, ...went });
  }
  ok(!lost.length, `a page asked for as a dialog closes is gone to: ${JSON.stringify(lost)} (#325)`);

  // Two files of one name and size, chosen together from folders apart: both are sent, whichever is
  // first; with lyrics that could be either's, it is said instead (review #315).
  const twins = ['one', 'two'].map((d, i) => {
    const f = path.join(tmp, d, 'Same.wav');
    fs.mkdirSync(path.dirname(f), { recursive: true });
    run(ffmpeg, ['-v', 'error', '-f', 'lavfi', '-i', `sine=frequency=${600 + 100 * i}:duration=1`, '-bitexact', f]);
    fs.utimesSync(f, 1_700_000_000, 1_700_000_000);
    return f;
  });
  const alike = fs.statSync(twins[0]).size === fs.statSync(twins[1]).size;
  const words2 = path.join(tmp, 'one', 'Same.lrc');
  fs.writeFileSync(words2, '[00:00.00]Which one\n');
  const chosen = async (...files) => {
    await at(page, 'upload');
    await (await page.$('main input[type=file]')).uploadFile(...files);
    await sleep(500);
    return page.evaluate(() => ({ list: [...document.querySelectorAll('main .items .path')].map((p) => p.textContent), said: document.querySelector('main .error-box')?.textContent || '' }));
  };
  const both = await chosen(twins[1], twins[0]), unclear = await chosen(...twins, words2);
  await chosen(...twins);
  const begun = page.waitForResponse((r) => r.request().method() === 'POST' && r.url().endsWith('/api/v1/imports'), { timeout: 15000 }).then((r) => r.json());
  await click('main button', '開始上傳');
  const { id: twinBatch } = await begun;
  let twin = {};
  for (let i = 0; i < 50; i++) {
    twin = await api('GET', '/imports/' + twinBatch, undefined, token);
    if (twin.state === 'review') break;
    await sleep(200);
  }
  await api('POST', `/imports/${twinBatch}/cancel`, undefined, token);
  ok(alike && both.list.length === 2 && both.list.includes('Same.wav') && both.list.includes('Same (2).wav') && !both.said, `two files of one name: ${JSON.stringify(both)} (#315)`);
  ok(!unclear.list.length && unclear.said.includes('Same.wav') && unclear.said.includes('選擇資料夾'), `and with lyrics that could be either's: ${JSON.stringify(unclear)} (#315)`);
  ok(Object.values(twin.counts || {}).reduce((a, b) => a + b, 0) === 2, `both are there to import: ${JSON.stringify({ state: twin.state, counts: twin.counts })} (#315)`);
}

// Keyboard and focus (review #265–#271).
async function keyboard(page) {
  await look(page, 'violet', 'light');
  await at(page, 'settings?s=look');
  const g = await page.$$eval('[role=radiogroup][aria-label="配色"] [role=radio]', (r) => r.map((b) => [b.tabIndex, b.getAttribute('aria-checked')]));
  ok(g.length > 1 && g.filter((x) => x[0] === 0).length === 1 && g.find((x) => x[0] === 0)[1] === 'true', '配色: one tab stop, on the chosen one');
  await page.focus('[role=radiogroup][aria-label="配色"] [role=radio][tabindex="0"]');
  const before = await page.evaluate(() => document.activeElement.textContent.trim());
  await page.keyboard.press('ArrowRight');
  await sleep(200);
  const after = await page.evaluate(() => [document.activeElement.textContent.trim(), document.activeElement.getAttribute('aria-checked')]);
  ok(after[0] !== before && after[1] === 'true', `ArrowRight chooses the next: ${before} → ${after[0]}`);
  await page.keyboard.press('Tab');
  await sleep(100);
  ok(await page.evaluate(() => document.activeElement.closest('[role=radiogroup]')?.getAttribute('aria-label') === '明暗'), 'Tab goes on to 明暗');
  const stops = await page.evaluate(() => [...document.querySelectorAll('[role=radiogroup]')].filter((x) => x.querySelector('button[role=radio]'))
    .map((x) => x.querySelectorAll('[role=radio][tabindex="0"]').length));
  ok(stops.length > 0 && stops.every((n) => n === 1), 'each radio group is one tab stop: ' + stops.join(','));
  await at(page, 'settings?s=service'); // the link to the releases
  const deco = await page.$$eval('.link', (l) => l.map((a) => getComputedStyle(a).textDecorationLine));
  ok(deco.length > 0 && deco.every((d) => d === 'underline'), 'links in sentences are underlined');
  await look(page, 'violet', 'light');

  await at(page, 'search');
  await page.focus('.search-field input');
  await sleep(100);
  ok(await page.evaluate(() => getComputedStyle(document.querySelector('.search-field')).outlineStyle === 'solid'), 'the search field shows focus');

  await at(page, 'me/history');
  const tabs = await page.evaluate(() => { const n = document.querySelector('nav.tabs'); return [n.getAttribute('role'), [...n.querySelectorAll('a')].filter((a) => a.getAttribute('aria-current') === 'page').length]; });
  ok(tabs[0] === null && tabs[1] === 1, 'my tabs are links, the current one marked');

  await at(page, 'me/stats');
  const heat = await page.evaluate(() => { const h = document.querySelector('.heat'); return h && [h.getAttribute('role'), h.querySelectorAll('button[tabindex="0"]').length]; });
  ok(heat && heat[0] === 'group' && heat[1] === 1, 'the heat map is one tab stop');
  await page.focus('.heat button[tabindex="0"]');
  const d0 = await page.evaluate(() => document.activeElement.dataset.date);
  await page.keyboard.press('ArrowUp');
  await sleep(200);
  const d1 = await page.evaluate(() => document.activeElement.dataset.date);
  ok(d0 && d1 && d1 < d0, `ArrowUp in the heat map: ${d0} → ${d1}`);

  await at(page, 'library/albums');
  const ph = await page.$$eval('.cover.placeholder', (p) => p.map((x) => x.getAttribute('aria-hidden')));
  ok(ph.length > 0 && ph.every((x) => x === 'true'), 'cover placeholders are hidden from screen readers');
}

const routes = ['@np', '', 'library/albums', 'library/artists', 'library/tracks', '@album', '@artist', 'splits', 'same', 'search?q=Tide', 'search?q=window', 'search',
  'me/playlists', 'me/stats', 'me/history', 'settings', 'settings?s=playback', 'settings?s=storage', 'settings?s=look', 'feeds', 'works', 'edits',
  'organize', 'tasks']; // the player first: the history and the statistics have its song

// Edits, uploads and lists, each where something came in between: another device or tab changed it,
// an answer was late or lost, or the keyboard is what is used.
async function edits(page, token, browser) {
  const press = (sel, text, nth = 0) => page.evaluate((s, t, n) => {
    const e = [...document.querySelectorAll(s)].filter((x) => x.textContent.trim().includes(t) || (x.getAttribute('aria-label') || '').includes(t))[n];
    if (!e) throw new Error(`no ${s} "${t}"`);
    e.focus();
    e.click();
  }, sel, text, nth);
  const said = () => page.evaluate(() => [...document.querySelectorAll('.toast')].map((t) => t.textContent).join(' '));
  const focus = () => page.evaluate(() => {
    const a = document.activeElement, li = a.closest('li');
    return li ? `${[...li.parentElement.children].indexOf(li)} ${a.getAttribute('aria-label') || ''}` : a.tagName;
  });
  const quiet = (await api('GET', '/albums?limit=10', undefined, token)).find((a) => a.title === 'Quiet Rooms');
  const { entries } = await api('GET', '/albums/' + quiet.id, undefined, token);
  const words = `/tracks/${entries[0].track_id}/lyrics`;

  // Lyrics changed on another device since this page read them: the editor opens with those.
  await at(page, 'album/' + quiet.id);
  await page.click('main .track-main');
  await sleep(900);
  await module(page, 'player.js', 'm.pause(); m.player.set({ nowPlayingOpen: true })');
  await sleep(600);
  await press('.np-panel .tabs button', '歌詞');
  await sleep(800);
  await api('PUT', words, { text: 'Written elsewhere' }, token);
  const before = await page.evaluate(() => document.querySelector('.now-playing').textContent.includes('Light through paper'));
  await press('.now-playing button', '編輯');
  await sleep(900);
  const typed = await page.evaluate(() => document.querySelector('[role=dialog] textarea')?.value);
  await page.keyboard.press('Escape');
  await sleep(500);
  const after = await page.evaluate(() => document.querySelector('.now-playing').textContent.includes('Written elsewhere'));
  ok(before && typed === 'Written elsewhere' && after, `lyrics changed elsewhere are the ones to edit: ${JSON.stringify({ before, typed, after })}`);

  // The queue from the keyboard, and Escape while a song of it is dragged.
  await module(page, 'player.js', `const q = m.player.get().queue[0]; m.playQueue([0, 1, 2, 3].map((n) => ({ ...q, qid: undefined, title: 'Song ' + n })), 0); m.pause();`);
  await press('.np-panel .tabs button', '佇列');
  await sleep(600);
  const queue = () => page.evaluate(() => [...document.querySelectorAll('.queue-list .title')].map((t) => t.textContent.trim().replace('Song ', '')).join(''));
  const steps = [];
  for (const [open, item] of [[0, '下移'], [2, '上移'], [1, '從佇列移除'], [2, '從佇列移除']]) {
    await press('.queue-list .row-more', '佇列選項', open);
    await sleep(250);
    await press('.menu [role=menuitem]', item);
    await sleep(400);
    steps.push(`${await queue()}@${await focus()}`);
  }
  await press('.queue-list .row-more', '從佇列移除', 0);
  await sleep(400);
  steps.push(`${await queue()}@${await focus()}`);
  ok(/^1023@1 .*佇列選項,1203@1 .*佇列選項,103@1 .*佇列選項,10@1 .*佇列選項,0@0 從佇列移除/.test(steps.join(',')), `the keyboard stays in the queue where a song was moved or removed: ${steps.join(', ')}`);
  await module(page, 'player.js', `const q = m.player.get().queue[0]; m.playQueue([0, 1, 2, 3].map((n) => ({ ...q, qid: undefined, title: 'Song ' + n })), 0); m.pause();`);
  await sleep(500);
  const handle = async (i) => {
    const h = (await page.$$('.queue-list .drag-handle'))[i];
    await h.evaluate((e) => e.scrollIntoView({ block: 'center' }));
    const b = await h.boundingBox();
    return [b.x + b.width / 2, b.y + b.height / 2];
  };
  await handle(1);
  const [x, y] = await handle(1);
  await page.mouse.move(x, y);
  await page.mouse.down();
  await page.mouse.move(x, y + 90, { steps: 6 });
  const dragged = await page.evaluate(() => !!document.querySelector('.queue-list.dragging'));
  await page.keyboard.press('Escape');
  await sleep(200);
  await page.mouse.up();
  const open1 = await module(page, 'player.js', 'return m.player.get().nowPlayingOpen'), order = await queue();
  await page.keyboard.press('Escape');
  await sleep(300);
  const open2 = await module(page, 'player.js', 'return m.player.get().nowPlayingOpen');
  ok(dragged && open1 && order === '0123' && !open2, `Escape ends a drag, the next one closes the page: ${JSON.stringify({ dragged, open1, order, open2 })}`);
  await module(page, 'player.js', 'm.resetPlayer()');

  const list = await api('POST', '/playlists', { name: 'Evening walk' }, token);
  await api('POST', `/playlists/${list.id}/items`, { items: [0, 1, 0].map((n) => ({ track_id: entries[n].track_id })) }, token);
  await at(page, 'playlist/' + list.id);
  const moved = [];
  for (const [open, item] of [[0, '下移'], [1, '從歌單移除']]) {
    await press('main .row-more', '更多', open);
    await sleep(250);
    await press('.menu [role=menuitem]', item);
    await sleep(1000);
    moved.push(await focus());
  }
  const rows = (await page.$$('main .tracks li')).length;
  ok(moved.join(',') === '1 更多,1 更多' && rows === 2, `and in a playlist: ${moved.join(', ')}, ${rows} left`);
  await api('DELETE', '/playlists/' + list.id, undefined, token);

  // Two tabs: a change made in one is not undone by one made in the other.
  const two = await browser.newPage();
  await at(page, 'settings?s=playback');
  await two.goto(base + '/app/#/settings?s=playback');
  await two.waitForSelector('main .page > *');
  await sleep(800);
  await module(two, 'player.js', 'm.setPrefs({ autoContinue: true, sung: true })');
  await module(two, 'effects.js', "m.setEffects({ customs: { 'My speakers': [3, 2, 1, 0, 0, 0, 0, 1, 2, 3] } })");
  await sleep(300);
  const heard = await page.evaluate(() => [...document.querySelectorAll('label.toggle-row')].find((l) => l.textContent.includes('全曲庫隨機播放只放有人聲的歌')).querySelector('input').checked);
  await module(page, 'player.js', 'm.setVolume(0.55)');
  await module(page, 'effects.js', "m.setEffects({ target: 'x' })");
  const kept = await page.evaluate(() => [JSON.parse(localStorage.getItem('kanade.player')), Object.keys(JSON.parse(localStorage.getItem('kanade.effects')).customs)]);
  const others = await module(two, 'player.js', 'return m.player.get().volume');
  ok(heard && kept[0].autoContinue && kept[0].sung && kept[0].volume === 0.55 && kept[1].join() === 'My speakers' && others !== 0.55,
    `two tabs' settings are kept together: ${JSON.stringify({ heard, kept, others })}`);
  await page.evaluate(() => ['kanade.player', 'kanade.effects'].forEach((k) => localStorage.removeItem(k)));

  await page.bringToFront();

  // Typed into a form while its other field is being saved.
  await at(page, 'settings?s=service');
  const field = async (label, v) => {
    const el = (await page.evaluateHandle((t) => [...document.querySelectorAll('main label.num-field')].find((l) => l.textContent.includes(t)).querySelector('input'), label)).asElement();
    if (v) {
      await el.click({ clickCount: 3 });
      await el.type(v);
    }
    return el.evaluate((e) => e.value);
  };
  const letSave = await holding(page, (r) => r.method() === 'PUT' && r.url().includes('/settings/resources'));
  await field('播放快取上限', '2111');
  await page.evaluate(() => {
    const card = [...document.querySelectorAll('main .card')].find((c) => c.textContent.includes('播放快取上限'));
    [...card.querySelectorAll('button')].find((b) => b.textContent.trim() === '儲存').click();
  });
  await sleep(200);
  await field('暫存空間上限', '9000');
  await letSave();
  await sleep(600);
  const form = [await field('播放快取上限'), await field('暫存空間上限')];
  ok(form.join() === '2111,9000', `what is typed while a form is saved stays: ${form}`);

  // An upload whose answers are lost: the file's, then the import's. And the same upload seen from
  // another tab while it is under way.
  expected.push(/\/api\/v1\/uploads$/, /\/api\/v1\/imports$/, /\/api\/v1\/imports\/\d+\/preview$/);
  const lose = async (take) => { // the server does it; the page is not told
    let n = 0;
    const on = async (r) => {
      if (r.isInterceptResolutionHandled()) return;
      if (!take(r)) return void r.continue();
      n++;
      await fetch(r.url(), { method: r.method(), headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + token }, body: r.postData() }).then((a) => a.text());
      r.abort('connectionreset');
    };
    await page.setRequestInterception(true);
    page.on('request', on);
    return async () => {
      page.off('request', on);
      await page.setRequestInterception(false);
      return n;
    };
  };
  const files = ['Slow Rain', 'Long Hall'].map((title, i) => {
    const f = path.join(tmp, title + '.flac');
    run(ffmpeg, ['-v', 'error', '-f', 'lavfi', '-i', `sine=frequency=${810 + 30 * i}:duration=2`, '-metadata', 'title=' + title, '-metadata', 'artist=Nao Ito', '-metadata', 'album=Rainy Days', '-metadata', `track=${i + 1}`, f]);
    return f;
  });
  await at(page, 'upload');
  await (await page.$('main input[type=file]')).uploadFile(...files);
  await sleep(400);
  const letSend = await holding(page, (r) => r.method() === 'PUT' && r.url().includes('/uploads/'));
  await press('main button', '開始上傳');
  await sleep(500);
  await two.bringToFront();
  await two.goto(base + '/app/#/upload');
  await two.reload();
  await sleep(1500);
  const seen = await two.evaluate(() => [...document.querySelectorAll('main .items li')].map((li) => li.textContent).join('|'));
  await two.close();
  await page.bringToFront();
  const lost = { file: 0, batch: 0 };
  await letSend();
  const found = await lose((r) => r.method() === 'POST' && ((/\/uploads$/.test(r.url()) && !lost.file++) || (/\/imports$/.test(r.url()) && !lost.batch++)));
  await page.waitForFunction(() => /^#\/import\/\d+$/.test(location.hash), { timeout: 20000 }).catch(() => {});
  const nLost = await found();
  const batch = Number((await page.evaluate(() => location.hash)).match(/^#\/import\/(\d+)$/)?.[1] || 0);
  const batches = (await api('GET', '/tasks', undefined, token)).imports.filter((b) => b.state === 'review' || b.state === 'analyzing');
  ok(seen.includes('正在另一個分頁上傳') && !seen.includes('取消上傳') && nLost === 2 && lost.batch === 2 && batch > 0 && batches.length === 1,
    `an upload whose answers are lost goes on, once: ${JSON.stringify({ seen, nLost, lost, batch, batches: batches.length, said: await said() })}`);

  // The import's preview: a read that fails while it is analyzed, numbers that are none, and two
  // changes made one right after the other.
  let reads = 0;
  const failing = await answers(page, (r) => {
    if (!r.url().endsWith('/preview')) return undefined;
    reads++;
    if (reads === 1) return [200, { id: batch, state: 'analyzing', kind: 'upload', groups: [], standalone: [], other: [] }];
    return reads === 2 ? [503, { error: 'not now' }] : undefined;
  });
  expected.push(/\/preview$/);
  await at(page, 'import/' + batch);
  await page.waitForSelector('.import-group', { timeout: 12000 }).catch(() => {});
  await failing();
  const groups = (await page.$$('.import-group')).length;
  ok(groups === 1 && reads >= 3, `a preview goes on after a read that failed: ${groups} group, ${reads} reads`);
  await press('.import-group .group-head button', '');
  await sleep(300);
  await press('.menu [role=menuitem]', '編輯');
  await sleep(400);
  const cell = (await page.$$('[role=dialog] input[aria-label=曲序]'))[1];
  await cell.click({ clickCount: 3 });
  await cell.type('9/12');
  await press('[role=dialog] button', '套用');
  await sleep(500);
  const bad = { open: !!(await page.$('[role=dialog]')), said: await said() };
  await cell.click({ clickCount: 3 });
  await cell.type('9');
  await press('[role=dialog] button', '套用');
  await sleep(800);
  const plan = await api('GET', `/imports/${batch}/preview`, undefined, token);
  const numbers = plan.groups[0].items.map((i) => i.plan.track).join();
  ok(bad.open && bad.said.includes('第 2 列的曲序不是有效的數字') && numbers === '2,9' && !(await page.$('[role=dialog]')), `"9/12" is no track number: ${JSON.stringify({ bad, numbers })}`);
  let nth = 0;
  const late = await answers(page, (r) => (r.url().endsWith('/plan') && !nth++ ? [0, null, 900] : undefined));
  await page.evaluate(() => { // both menus' choices, before the first is answered
    window.menus = [...document.querySelectorAll('.import-group .items button, .import-group .tracks button, .import-group li button')].filter((b) => b.getAttribute('aria-label') === '更多' || b.classList.contains('row-more'));
  });
  const out = () => page.evaluate(() => [...document.querySelectorAll('.menu [role=menuitem]')].find((b) => b.textContent.includes('不匯入')).click());
  for (const i of [0, 1]) {
    await page.evaluate((n) => window.menus[n].click(), i);
    await sleep(200);
    await out();
  }
  await sleep(2500);
  await late();
  const start2 = await page.evaluate(() => [...document.querySelectorAll('main button')].find((b) => b.textContent.includes('開始匯入')).textContent.trim());
  const there = await api('GET', `/imports/${batch}/preview`, undefined, token);
  ok(start2 === '開始匯入 0 首' && !there.groups.length, `two changes at once: "${start2}", ${there.groups.length} groups on the server`);
  await api('POST', `/imports/${batch}/cancel`, undefined, token);

  // The focus ring inside what clips it, the album's editor for a screen reader, and what a search
  // found said to one.
  const clipped = [], bad2 = [];
  for (const style of ['classic', 'material', 'neural']) {
    await look(page, 'violet', 'light', style);
    for (const [route, sel] of [['library/albums', '.tabs'], ['splits', '.seg']]) {
      await at(page, route);
      await page.focus(`main ${sel} :is(a, button)`);
      await page.keyboard.press('Tab'); // a key: the ring shows
      await page.keyboard.down('Shift');
      await page.keyboard.press('Tab');
      await page.keyboard.up('Shift');
      const ring = await page.evaluate((s) => {
        const a = document.activeElement, box = a.closest(s), c = getComputedStyle(a), out = parseFloat(c.outlineOffset) + parseFloat(c.outlineWidth);
        if (!box) return 'not in it: ' + a.outerHTML.slice(0, 80);
        const r = a.getBoundingClientRect(), b = box.getBoundingClientRect();
        if (c.outlineStyle !== 'none' && getComputedStyle(box).overflow === 'visible') return '';
        return c.outlineStyle !== 'none' && r.top - out >= b.top - 0.5 && r.bottom + out <= b.bottom + 0.5 && r.left - out >= b.left - 0.5 ? '' : JSON.stringify({ out, style: c.outlineStyle, r, b });
      }, sel);
      if (ring) clipped.push(`${style} ${sel} ${ring}`);
    }
    await at(page, 'album/' + quiet.id);
    await press('.album-info .actions button', '更多');
    await sleep(300);
    await press('.menu [role=menuitem]', '編輯專輯資訊');
    await sleep(500);
    await page.evaluate(axeSrc);
    bad2.push(...await page.evaluate(async () => (await axe.run('[role=dialog]', { runOnly: { type: 'tag', values: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'] } })).violations.map((v) => v.id + ' ' + v.nodes[0].target.join(' '))));
    await page.keyboard.press('Escape');
    await sleep(300);
  }
  ok(!clipped.length, `the focus ring is whole on tabs and choices: ${clipped.join('; ')}`);
  ok(!bad2.length, `the album's editor passes axe-core: ${bad2.join('; ')}`);
  await look(page, 'violet', 'light');
  await at(page, 'search');
  await page.type('main input[type=search]', 'Paper');
  await sleep(1200);
  const found2 = await page.evaluate(() => document.querySelector('.search-page [role=status]').textContent);
  ok(/^找到歌曲 1 筆/.test(found2), `what a search found is said: ${found2}`);
}

async function accessibility(page, token, style = 'classic') {
  await divide(token);
  const firstAlbum = (await api('GET', '/albums?limit=10', undefined, token)).find((a) => a.title === 'Quiet Rooms');
  const voice = (await api('GET', '/artists?limit=50', undefined, token)).find((a) => a.name === 'Aoi Hoshino');
  const found = {};
  for (const [theme, mode] of [['violet', 'light'], ['rose', 'dark']]) {
    await look(page, theme, mode, style);
    for (const r of routes) {
      if (r === '@np') { // the full-screen player, on the lyrics
        await at(page, 'album/' + firstAlbum.id);
        await page.evaluate(() => [...document.querySelectorAll('.album-info .actions button')].find((b) => b.textContent.includes('播放')).click());
        await sleep(1200);
        await page.evaluate(() => document.querySelector('.player-bar .now')?.click());
        await sleep(800);
        await page.evaluate(() => [...document.querySelectorAll('.np-panel .tabs button')].find((b) => b.textContent === '歌詞')?.click());
        await sleep(1200);
      } else {
        await at(page, r === '@album' ? 'album/' + firstAlbum.id : r === '@artist' ? 'artist/' + voice.id : r);
      }
      await page.evaluate(axeSrc);
      const res = await page.evaluate(async () => (await axe.run(document, { runOnly: { type: 'tag',
        values: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa', 'best-practice'] } }))
        .violations.map((v) => ({ id: v.id, n: v.nodes.length, eg: v.nodes[0].target.join(' ') })));
      for (const v of res) (found[v.id] ||= []).push(`${theme}-${mode} ${r || 'home'} (${v.n}, e.g. ${v.eg})`);
    }
  }
  const ids = Object.keys(found);
  ok(ids.length === 0, `axe-core on ${routes.length} pages, light and dark (${style})` + ids.map((k) => `\n       ${k}: ${found[k].slice(0, 4).join('; ')}`).join(''));
}

// The interface's languages (D17): chosen on the login page and in the settings, each under its own
// name, at once and without what is under way being lost. Every page is said in it, but for what is
// the user's or the server's own, and fits a small phone.
async function languages(page, token, browser) {
  await divide(token);
  const tag = () => page.evaluate(() => document.documentElement.lang);
  const kept = () => page.evaluate(() => localStorage.getItem('kanade.locale'));
  const pick = (to, p = page) => p.evaluate((v) => {
    const s = document.querySelector('.language select');
    s.focus();
    s.value = v;
    s.dispatchEvent(new Event('change', { bubbles: true }));
  }, to);
  const until = (what, ...args) => page.waitForFunction(what, { timeout: 10000 }, ...args).then(() => true, () => false);
  const shown = (l) => until((x) => document.documentElement.lang === x, l);

  // Someone who never chose: the first one, whatever the browser asks for.
  await look(page, 'violet', 'light');
  await at(page, 'settings?s=look');
  const first = { lang: await tag(), kept: await kept(), names: await page.evaluate(() => [...document.querySelectorAll('.language option')].map((o) => o.textContent)) };
  ok(first.lang === 'zh-Hant' && first.kept === null && ['繁體中文', '简体中文', 'English', '日本語'].every((n, i) => first.names[i] === n) && first.names.length === 5,
    `never chosen, it is Traditional Chinese: ${JSON.stringify(first)}`);

  // On the login page, with what was typed left as it is.
  const out = await browser.createBrowserContext();
  const login = await out.newPage();
  await login.goto(base + '/app/');
  await login.waitForSelector('input[type=password]');
  await login.type('input[autocomplete~=username]', 'demo');
  await login.type('input[type=password]', 'half a pass');
  await login.evaluate(() => { window.mark = 1; });
  await pick('en', login);
  await login.waitForFunction(() => document.documentElement.lang === 'en', { timeout: 10000 });
  await sleep(200);
  const typed = await login.evaluate(() => ({ mark: window.mark, user: document.querySelector('input[autocomplete~=username]').value, pass: document.querySelector('input[type=password]').value,
    button: document.querySelector('form button[type=submit], form .btn').textContent, on: document.activeElement.tagName, kept: localStorage.getItem('kanade.locale') }));
  ok(typed.mark === 1 && typed.user === 'demo' && typed.pass === 'half a pass' && /sign in|log in/i.test(typed.button) && typed.on === 'SELECT' && typed.kept === 'en',
    `the login page changes with what was typed left: ${JSON.stringify(typed)}`);
  // What went wrong is said in the language shown, also after another is chosen (review #335).
  expected.push(/\/login$/);
  let answer = 401;
  const stopRefusing = await answers(login, (r) => (r.url().endsWith('/api/v1/login') ? [answer, { error: 'no' }] : null));
  const wrong = {};
  for (const status of [401, 429]) {
    answer = status;
    await login.evaluate(() => document.querySelector('form').requestSubmit());
    await login.waitForSelector('form .error-box');
    wrong[status] = [];
    for (const l of ['ja', 'en']) {
      await pick(l, login);
      await login.waitForFunction((x) => document.documentElement.lang === x, { timeout: 10000 }, l);
      await sleep(100);
      wrong[status].push(await login.evaluate(() => document.querySelector('form .error-box').textContent.trim()));
    }
  }
  await stopRefusing();
  ok(Object.values(wrong).every(([ja, en]) => /[\u3040-\u30ff]/.test(ja) && /^[\x20-\x7e’“”–—…]+$/.test(en)) && wrong[401][1] !== wrong[429][1], `an error on the login page changes with it: ${JSON.stringify(wrong)} (#335)`);
  await out.close();

  // While a song plays and a form is open.
  const album = (await api('GET', '/albums?limit=50', undefined, token)).find((a) => a.title === 'Harbor Lights');
  await at(page, 'album/' + album.id);
  await page.evaluate(() => { window.mark = 1; [...document.querySelectorAll('.album-info .actions button')].find((b) => b.textContent.includes('播放')).click(); });
  await page.waitForSelector('.player-bar.playing');
  await page.evaluate(() => { location.hash = '#/settings?s=look'; });
  await page.waitForSelector('.language select');
  const playing = () => page.evaluate(`import(new URL('player.js', document.querySelector('script[type=module]').src).href).then((m) => { const s = m.player.get(); return { title: s.queue[s.index]?.title, songs: s.queue.length, playing: s.playing, at: m.position ? m.position() : 0 }; })`);
  const was = await playing();
  await page.evaluate(() => {
    const i = [...document.querySelectorAll('main input')].find((x) => !['checkbox', 'radio', 'range', 'file'].includes(x.type));
    if (i) {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(i, 'Half a name');
      i.dispatchEvent(new Event('input', { bubbles: true }));
    }
    window.heard = [];
    for (const type of ['pause', 'emptied', 'loadstart']) document.addEventListener(type, (e) => window.heard.push(type + ' ' + (e.target.currentSrc || '')), true);
  });
  await pick('en');
  const en = await shown('en');
  await sleep(400);
  const now = { ...await playing(), ...await page.evaluate(() => ({ mark: window.mark, heard: window.heard, name: [...document.querySelectorAll('main input')].some((x) => x.value === 'Half a name') })) };
  ok(en && now.mark === 1 && now.title === was.title && now.songs === was.songs && now.playing && !now.heard.length && now.name,
    `a song plays on and what was typed stays: ${JSON.stringify({ was, now })}`);
  await page.reload();
  await page.waitForSelector('main .page > *');
  ok(await tag() === 'en' && await kept() === 'en', 'and it is kept');

  // Not to be had: as it was, with another try. Then two chosen at once: the last.
  const jas = (r) => r.url().endsWith('/locales/ja.json');
  const zhs = (r) => r.url().endsWith('/locales/zh-Hans.json');
  let end = await answers(page, (r) => (jas(r) ? [503, {}] : null));
  expected.push(/locales/);
  await at(page, 'settings?s=look');
  await pick('ja');
  const told = await until(() => /could not|not be loaded/i.test(document.querySelector('.toast')?.textContent || ''));
  const stays = { lang: await tag(), kept: await kept(), select: await page.evaluate(() => document.querySelector('.language select').value) };
  await end();
  await page.evaluate(() => [...document.querySelectorAll('.toast button')].find((b) => /again|retry/i.test(b.textContent)).click());
  const second = await shown('ja');
  ok(told && stays.lang === 'en' && stays.kept === 'en' && stays.select === 'en' && second && await kept() === 'ja', `one that cannot be loaded leaves it as it was: ${JSON.stringify({ told, stays, second })}`);
  await pick('en');
  await shown('en');
  await at(page, 'settings?s=look');
  const letGo = await holding(page, (r) => zhs(r) || jas(r));
  await pick('zh-Hans');
  await sleep(100);
  await pick('ja');
  await sleep(100);
  await letGo();
  await sleep(500);
  const last = { lang: await tag(), kept: await kept() };
  ok(last.lang === 'ja' && last.kept === 'ja', `of two chosen in a row it is the last: ${JSON.stringify(last)}`);

  // One that fails after another was chosen says nothing of it.
  await page.evaluate(() => localStorage.setItem('kanade.locale', 'en'));
  await page.reload();
  await page.waitForSelector('.language select');
  await page.evaluate(() => {
    const get = window.fetch;
    window.fetch = (u, ...x) => (String(u).endsWith('/ja.json') ? new Promise((_, no) => { setTimeout(() => no(new TypeError('gone')), 500); }) : get(u, ...x));
  });
  await pick('ja');
  await sleep(100);
  await pick('zh-Hans');
  await sleep(900);
  const late = { lang: await tag(), kept: await kept(), toast: await page.evaluate(() => document.querySelector('.toast')?.textContent || '') };
  ok(late.lang === 'zh-Hans' && late.kept === 'zh-Hans' && !late.toast, `one that fails after another was chosen is no matter: ${JSON.stringify(late)}`);

  // The one kept cannot be loaded as the page opens: what is shown is what the page and the picker
  // say, and it can be chosen again.
  await page.evaluate(() => localStorage.setItem('kanade.locale', 'ja'));
  end = await answers(page, (r) => (jas(r) ? [503, {}] : null));
  await page.reload();
  await page.waitForSelector('.language select');
  const without = { lang: await tag(), kept: await kept(), ...await page.evaluate(() => ({ select: document.querySelector('.language select').value, title: document.querySelector('main h1').textContent })) };
  await end();
  await pick('ja');
  const back = await until(() => document.querySelector('main h1').textContent !== '外觀' && document.documentElement.lang === 'ja' && document.querySelector('.language select').value === 'ja');
  ok(without.lang === 'zh-Hant' && without.select === 'zh-Hant' && without.kept === 'ja' && without.title.includes('外觀') && back, `the one kept, not to be had when the page opens: ${JSON.stringify({ without, back })}`);

  // Another tab follows; "as the browser" is the browser's.
  const other = await browser.newPage();
  await other.goto(base + '/app/#/settings?s=look');
  await other.waitForSelector('.language select');
  await pick('en');
  const follows = await other.waitForFunction(() => document.documentElement.lang === 'en', { timeout: 10000 }).then(() => true, () => false);
  await other.close();
  ok(follows, 'another tab follows');

  // The language kept not to be had as the page opens, and another chosen in another tab before it is
  // asked for again: the later choice stays (review #336).
  await page.evaluate(() => localStorage.setItem('kanade.locale', 'ja'));
  const tab = await browser.newPage();
  await tab.evaluateOnNewDocument(() => { // ten seconds to the next try are half a second here
    const real = window.setTimeout;
    window.setTimeout = (f, ms, ...x) => real(f, ms === 10_000 ? 500 : ms, ...x);
  });
  let down = true;
  await tab.setRequestInterception(true);
  tab.on('request', (r) => (down && jas(r) ? r.respond({ status: 503, body: '' }) : r.continue()));
  await tab.goto(base + '/app/#/settings?s=look');
  await tab.waitForSelector('.language select');
  await pick('en');
  await tab.waitForFunction(() => document.documentElement.lang === 'en', { timeout: 10000 });
  down = false;
  await sleep(1500);
  const chose = await tab.evaluate(() => ({ lang: document.documentElement.lang, kept: localStorage.getItem('kanade.locale') }));
  await tab.close();
  ok(chose.lang === 'en' && chose.kept === 'en', `a language asked for again does not undo a later choice: ${JSON.stringify(chose)} (#336)`);

  // A question open while another language is chosen in another tab: all of it changes (review #338).
  const asked = await api('POST', '/playlists', { name: 'Evening', items: [] }, token);
  await at(page, 'playlist/' + asked.id);
  await page.evaluate(() => document.querySelector('.album-info .actions [aria-label="More"]').click());
  await page.waitForSelector('.menu');
  await page.evaluate(() => [...document.querySelectorAll('.menu button')].find((b) => /delete/i.test(b.textContent)).click());
  await page.waitForSelector('.dialog');
  const question = async (l) => {
    await page.evaluate((v) => {
      localStorage.setItem('kanade.locale', v);
      dispatchEvent(new StorageEvent('storage', { key: 'kanade.locale', newValue: v }));
    }, l);
    await shown(l);
    await sleep(150);
    return page.evaluate(() => ({ title: document.querySelector('.dialog h2, .dialog h1, .dialog .dialog-title').textContent, text: document.querySelector('.dialog-body').textContent, buttons: [...document.querySelectorAll('.dialog-actions button')].map((b) => b.textContent.trim()) }));
  };
  const questions = { ja: await question('ja'), en: await question('en') };
  await page.keyboard.press('Escape');
  await api('DELETE', '/playlists/' + asked.id, undefined, token);
  ok(/[\u3040-\u30ff]/.test(questions.ja.title + questions.ja.text) && /[\u3040-\u30ff]/.test(questions.ja.text) && !/[\u3040-\u30ff\u3400-\u9fff]/.test(JSON.stringify(questions.en)),
    `a question changes with it, all of it: ${JSON.stringify(questions)} (#338)`);
  const auto = {};
  for (const [tags, want] of [[['de-DE', 'ja-JP', 'en'], 'ja'], [['zh-CN', 'en'], 'zh-Hans'], [['zh-HK'], 'zh-Hant'], [['en-GB'], 'en'], [['fr'], 'zh-Hant']]) {
    auto[tags] = await module(page, 'i18n.js', `return m.browserLocale(${JSON.stringify(tags)}).code === '${want}'`);
  }
  ok(Object.values(auto).every(Boolean), `the browser's languages lead to ours: ${JSON.stringify(auto)}`);

  // Every page, on a small phone: nothing left in Chinese, and nothing wider than the screen.
  const artist = (await api('GET', '/artists?limit=50', undefined, token)).find((a) => a.name === 'Aoi Hoshino');
  const pl = await api('POST', '/playlists', { name: 'Evening walk', items: [] }, token);
  const pages = ['', 'library/albums', 'library/artists', 'library/tracks', 'library/categories', 'library/works', 'album/' + album.id, 'artist/' + artist.id, 'playlist/' + pl.id, 'search', 'search?q=Tide',
    'search?q=nothing at all', 'me/playlists', 'me/favorites', 'me/bookmarks', 'me/history', 'me/stats', 'organize', 'splits', 'same', 'missing', 'edits', 'tasks', 'upload', 'feeds', 'feeds?tab=sources',
    'settings', 'settings?s=playback', 'settings?s=look', 'settings?s=linked', 'settings?s=account', 'settings?s=storage', 'settings?s=service', 'nowhere/1'];
  const press = (sel, n = 0) => page.evaluate((s, i) => { const e = [...document.querySelectorAll(s)].at(i); if (!e) throw new Error('no ' + s); e.click(); }, sel, n);
  const go = async (r) => {
    await page.evaluate((h) => { location.hash = '#/' + h; }, r);
    await sleep(450);
    await page.waitForFunction(() => document.querySelector('main .page > *') && !document.querySelector('main .spinner'), { timeout: 5000 }).catch(() => {});
  };
  // named presses the button or the menu's item that says text (the source's), in the language shown.
  const named = async (text) => {
    const said = await module(page, 'i18n.js', `return m.tr(${JSON.stringify(text)});`);
    await page.evaluate((t) => {
      const e = [...document.querySelectorAll('button, [role=menuitem]')].filter((x) => x.checkVisibility() && x.textContent.trim().endsWith(t)).at(-1);
      if (!e) throw new Error('no ' + t);
      e.click();
    }, said);
  };
  const songMenu = async (item) => { await go('album/' + album.id); await press('main .row-more'); await sleep(300); if (item) await named(item); };
  const albumMenu = async (item) => { await go('album/' + album.id); await press('.album-info .actions button', -1); await sleep(300); if (item) await named(item); };
  const open = { // what is opened on a page
    '@song': () => songMenu(),
    '@song-edit': () => songMenu('編輯資訊…'),
    '@song-info': () => songMenu('歌曲資訊…'),
    '@album': () => albumMenu(),
    '@album-edit': () => albumMenu('編輯專輯資訊…'),
    '@sections': () => albumMenu('區段名稱…'),
    '@vgmdb': () => albumMenu('從 VGMdb 匯入…'),
    '@merge': () => albumMenu('合併到其他專輯…'),
    '@remove': () => albumMenu('移除專輯…'),
    '@select': async () => {
      if (!await page.$('.select-bar')) await albumMenu('選取歌曲');
      await sleep(200);
      await press('main .tracks input[type=checkbox]:not(:checked)');
    },
    '@smart': async () => { await go('me/playlists'); await named('新增智慧歌單'); },
    '@feed': async () => { await go('feeds?tab=sources'); await named('新增來源'); },
    '@store': async () => { await go('settings?s=storage'); await named('新增儲存位置'); },
    '@log': async () => { await go('edits'); await page.evaluate(() => document.querySelector('main .edit-title[aria-expanded=false]')?.click()); },
    '@np': async () => { await go('album/' + album.id); await press('.album-info .actions button'); await page.waitForSelector('.player-bar.playing'); await press('.player-bar .now'); },
  };
  pages.push(...Object.keys(open));
  // A OneDrive whose sign-in is refused says what to press: the error names the location first.
  const stores = await api('GET', '/storage', undefined, token);
  end = await answers(page, (r) => (/\/api\/v1\/storage$/.test(r.url()) && r.method() === 'GET' ? [200, { ...stores, stores: [...stores.stores, { ...stores.stores[0], id: 99, kind: 'onedrive', name: 'Family drive',
    config: { folder: 'x', account: 'Ann' }, signed_in: true, state: 'error', error: 'Family drive: the client secret expired', error_is: { reason: 'of', params: { what: 'Family drive' }, detail: { reason: 'onedrive_secret' } } }] }] : null));
  await page.reload();
  await at(page, 'settings?s=storage');
  await page.evaluate(() => [...document.querySelectorAll('.store-head')].find((b) => b.textContent.includes('Family drive'))?.click());
  const refused = await until(() => document.querySelector('.store-row.open')?.textContent.includes('Microsoft no longer accepts'));
  await end();
  ok(refused, 'a OneDrive whose sign-in is refused says what to press');

  // The time heard is in minutes: 分 is a point of a rating too, which other languages say apart.
  const minutes = {};
  for (const l of ['en', 'ja']) {
    await page.evaluate((x) => localStorage.setItem('kanade.locale', x), l);
    await at(page, 'me/stats');
    minutes[l] = await until(() => document.querySelector('.period-card, .stats-section')) && await page.evaluate(() => document.querySelector('main').textContent.match(/\d+ ?(min|分|points?|点)/)?.[1]);
  }
  ok(minutes.en === 'min' && minutes.ja === '分', `the time heard is said in minutes: ${JSON.stringify(minutes)}`);
  for (const l of ['en', 'ja', 'zh-Hans']) {
    await page.setViewport({ width: 375, height: 700 });
    await at(page, 'settings?s=look');
    await pick(l);
    await shown(l);
    const left = {}, wide = [], cut = {};
    for (const r of pages) {
      if (open[r]) await open[r]().then(() => sleep(600));
      else await go(r);
      const texts = await page.evaluate(() => {
        const out = [];
        const walk = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
        for (let n; (n = walk.nextNode());) if (n.data.trim() && n.parentElement.checkVisibility() && !n.parentElement.closest('.language, script, style, noscript')) out.push(n.data.trim());
        for (const e of document.querySelectorAll('[aria-label], [title], [placeholder], [alt]')) {
          if (e.checkVisibility() && !e.closest('.language')) for (const a of ['aria-label', 'title', 'placeholder', 'alt']) if (e.getAttribute(a)) out.push(e.getAttribute(a));
        }
        return out;
      });
      // In English nothing is in Chinese or Japanese; in the others, nothing is a text of the source
      // that they say in another way.
      const others = await module(page, 'i18n.js', `
        const { texts, code } = m.lang.get(), said = new Set(Object.values(texts));
        const from = Object.keys(texts).filter((t) => texts[t] !== t.replace(/##.*/, '') && !said.has(t) && /[\u3400-\u9fff]{2}/.test(t)).map((t) => t.replace(/##.*/, '').split(/\{\w+\}/).sort((a, b) => b.length - a.length)[0].trim()).filter((t) => t.length > 5);
        return ${JSON.stringify(texts)}.filter((t) => code === 'en' ? /[\u3040-\u30ff\u3400-\u9fff]/.test(t) : t in texts && texts[t] !== t && !said.has(t) || from.some((x) => t.includes(x)));
      `);
      for (const t of others) (left[t] ||= []).push(r || 'home');
      for (const width of [375, 320]) {
        if (width !== 375) {
          if (open[r]) await page.keyboard.press('Escape');
          await page.setViewport({ width, height: 700 });
          await sleep(open[r] ? 300 : 120);
          if (open[r]) await open[r]().then(() => sleep(600)); // a menu goes when the window changes
        }
        await picture(page, `${l}-${width}-${(r || 'home').replace(/[^\w]+/g, '_')}`);
        const v = await page.evaluate(() => {
          const cut = [];
          for (const e of document.querySelectorAll('button, a, h1, h2, h3, label, .badge, .pill')) { // a text that ends outside of what it is on, and is not made to be cut (…)
            if (!e.checkVisibility() || getComputedStyle(e).display === 'inline') continue;
            const box = e.getBoundingClientRect(), walk = document.createTreeWalker(e, NodeFilter.SHOW_TEXT);
            for (let n; (n = walk.nextNode());) {
              if (!n.data.trim() || !n.parentElement.checkVisibility() || n.parentElement.closest('.tip, option')) continue;
              let short = false;
              for (let x = n.parentElement; x !== e.parentElement; x = x.parentElement) short ||= getComputedStyle(x).overflowX !== 'visible';
              const text = document.createRange();
              text.selectNodeContents(n);
              const r = text.getBoundingClientRect();
              if (!short && (r.right > box.right + 1 || r.left < box.left - 1)) cut.push(`${e.className || e.tagName}: ${n.data.trim().slice(0, 50)}`);
            }
          }
          const at = document.scrollingElement;
          const far = at.scrollWidth > at.clientWidth + 1 && [...document.querySelectorAll('main *')].filter((e) => e.getBoundingClientRect().right > innerWidth + 1).at(-1);
          for (const e of document.querySelectorAll('.select-info b')) if (e.getBoundingClientRect().right > e.parentElement.getBoundingClientRect().right + 1) cut.push(`how many are picked: ${e.textContent}`);
          for (const e of document.querySelectorAll('.dialog-body, .dialog-actions, .menu')) if (e.scrollWidth > e.clientWidth + 1) cut.push(`${e.className} is ${e.scrollWidth} of ${e.clientWidth} wide: ${[...e.querySelectorAll('*')].filter((x) => x.getBoundingClientRect().right > e.getBoundingClientRect().right - parseFloat(getComputedStyle(e).paddingRight) + 1).map((x) => x.className || x.tagName).join(' ')}`);
          return { cut, widest: at.scrollWidth > at.clientWidth + 1 ? `${at.scrollWidth} of ${at.clientWidth}: ${far?.className || far?.tagName} ${far?.textContent.slice(0, 40)}` : '' };
        });
        if (v.widest) wide.push(`${r || 'home'} (${width}px) ${v.widest}`);
        for (const c of v.cut) (cut[c] ||= []).push(`${r || 'home'} ${width}`);
      }
      if (open[r]) {
        await page.keyboard.press('Escape');
        await sleep(300);
      }
      await page.setViewport({ width: 375, height: 700 });
    }
    ok(!Object.keys(left).length, `every page is said in ${l}` + Object.entries(left).map(([t, w]) => `\n       "${t.slice(0, 90)}" on ${[...new Set(w)].slice(0, 3)}`).join(''));
    ok(!wide.length, `no page is wider than a small phone in ${l}` + wide.map((x) => '\n       ' + x).join(''));
    ok(!Object.keys(cut).length, `no button or heading is cut off in ${l}` + Object.entries(cut).map(([t, w]) => `\n       ${t} on ${[...new Set(w)].slice(0, 3)}`).join(''));
  }
  await page.setViewport({ width: 1280, height: 900 });
}

// ---- the parts ----
// Each is as long as the others, or so (a minute and a half on CI). ci.yml names them too.

const parts = {
  basics: async ({ page }, token) => {
    await lateArtists(page);
    await credits(page, token);
    await shuffle(page, token);
    await vocals(page, token);
    await tips(page);
    await styles(page);
    await motion(page, token);
    await pictures(page, token);
    await covers(page);
    await songInfo(page, token);
    await lateAnswers(page, token);
    await leftOpen(page);
    await byLyrics(page, token);
    await yearPicture(page, token);
  },
  flows: async ({ page, browser }, token) => {
    await divide(token);
    await staleAndRemote(page, token, browser);
    await flows(page, token);
    await keyboard(page);
    await severalAtOnce(page, token);
  },
  pages: async ({ page }, token) => {
    await divide(token);
    await second(page, token);
    await leftAndLate(page, token);
    await lateLinks(page, token);
    await changedElsewhere(page, token);
  },
  lists: async ({ page, browser }, token) => {
    await lastWord(page, token);
    await longLists(page, token);
    await slowBangumi(page, token);
    await manyTabs(browser);
  },
  edits: ({ page, browser }, token) => edits(page, token, browser),
  languages: ({ page, browser }, token) => languages(page, token, browser),
  'still-wide': ({ page }, token) => still(page, token, 1280),
  'still-narrow': ({ page }, token) => still(page, token, 400),
  'still-material': ({ page }, token) => still(page, token, 400, 'material'),
  'still-neural': ({ page }, token) => still(page, token, 1280, 'neural'),
  axe: ({ page }, token) => accessibility(page, token),
  'axe-material': ({ page }, token) => accessibility(page, token, 'material'),
  'axe-neural': ({ page }, token) => accessibility(page, token, 'neural'),
};

// runAll runs every part in a process of its own, and shows what each said once it is done.
async function runAll() {
  const failed = [];
  await Promise.all(Object.keys(parts).map((name) => new Promise((resolve) => {
    const began = Date.now();
    const child = spawn(process.execPath, [fileURLToPath(import.meta.url), name], { stdio: ['ignore', 'pipe', 'pipe'] });
    let said = '';
    for (const out of [child.stdout, child.stderr]) out.on('data', (b) => { said += b; });
    child.on('close', (code) => {
      console.log(`---- ${name} (${Math.round((Date.now() - began) / 1000)} s)\n${said}`);
      if (code) failed.push(name);
      resolve();
    });
  })));
  console.log(failed.length ? 'failed: ' + failed.join(', ') : 'every part ok');
  process.exit(failed.length ? 1 : 0);
}

const part = process.argv[2];
if (part === 'parts') { // their names, for ci.yml to have them all
  console.log(Object.keys(parts).join('\n'));
  process.exit(0);
}
if (!part) await runAll();
if (!parts[part]) throw new Error(`no part "${part}": ${Object.keys(parts).join(', ')}`);

let browser;
try {
  const token = await start();
  const o = await open();
  browser = o.browser;
  await parts[part](o, token);
  const seen = [...new Set(errors)];
  ok(seen.length === 0, 'no script errors' + seen.slice(0, 10).map((e) => '\n       ' + e).join(''));
} catch (e) {
  console.error(e);
  fails++;
} finally {
  if (browser) await browser.close();
  if (server) server.kill();
  if (fails && fs.existsSync(path.join(tmp, 'server.log'))) console.log('server log: ' + path.join(tmp, 'server.log'));
  if (!process.env.KEEP && !fails) fs.rmSync(tmp, { recursive: true, force: true });
}
console.log(fails ? `${fails} failed` : 'all ok');
process.exit(fails ? 1 : 0);
