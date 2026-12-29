import { api, coverURL, get, post, streamURL } from './api.js';
import { attach, balanceGain, learn, nextGain, output, wake } from './effects.js';
import { tr } from './i18n.js';
import { driveOnly } from './places.js';
import { createStore } from './store.js';
import { toast } from './ui.js';
import { uuid } from './uuid.js';

// Queue item: { qid, assetId, trackId, title, artist, album, albumId, coverId, durationMs, kind, asset, resumeMs?, added? }
// (added: put in by hand, with "play next" or "add to queue");
// qid tells apart the same song queued twice.
const PREFS = 'kanade.player';

// Shuffle (on, off) and repeat (off, the queue, this song) are two switches (review 2.9). The play
// mode names both in one word, the way it is kept and told to a device controlling this one: in
// order, looping the queue, looping this song, shuffled and looping (going on in a new order after
// the last song: "shuffle", as when the mode was one button, review #40), shuffled once, shuffled
// looping this song.
export const MODES = ['order', 'all', 'one', 'shuffle', 'shuffle-off', 'shuffle-one'];
export const REPEATS = ['off', 'all', 'one'];
export function parseMode(mode) {
  if (!MODES.includes(mode)) mode = 'order';
  const shuffle = mode.startsWith('shuffle');
  return { shuffle, repeat: { order: 'off', all: 'all', one: 'one', shuffle: 'all', 'shuffle-off': 'off', 'shuffle-one': 'one' }[mode] };
}
export const modeOf = (shuffle, repeat) => (shuffle ? { off: 'shuffle-off', all: 'shuffle', one: 'shuffle-one' } : { off: 'order', all: 'all', one: 'one' })[repeat] || 'order';
const modeState = (mode) => ({ mode, ...parseMode(mode) });

// modeFrom reads the saved mode, or the separate shuffle and repeat switches saved before.
export function modeFrom(p) {
  if (MODES.includes(p.mode)) return p.mode;
  if (p.repeat === 'one') return 'one';
  if (p.shuffle) return 'shuffle';
  return p.repeat === 'all' ? 'all' : 'order';
}

// Playback preferences (review #78), kept in this browser with the volume and the mode:
//   autoContinue: when the queue's songs run out, go on with songs from the library (#73);
//   plain: shuffling leaves out instrumentals and shortened versions (TV size), unless they are all
//     there is to shuffle;
//   sung: shuffling the library picks only songs with a singing voice (vocal detection), and with
//     sungMaybe those the model is not sure of, with sungUnknown those not analyzed yet; unless
//     none is left;
//   resume: per kind, whether choosing a song starts it over or where it was left;
//   preload: warm the next song's stream ahead;
//   warm: have the server read ahead the starts of songs about to be chosen (warmStarts);
//   gapless: start the next song the moment this one ends (gapless playback, below);
//   lite: lite mode, songs re-encoded to use less data (below);
//   liteGrow: in lite mode, a song not re-encoded yet starts as it is made rather than once it is.
function loadPrefs() {
  let p = {};
  try {
    p = JSON.parse(localStorage.getItem(PREFS) || '{}') || {};
  } catch { /* storage blocked: defaults */ }
  const r = p.resume || {};
  return {
    volume: typeof p.volume === 'number' ? Math.min(Math.max(p.volume, 0), 1) : 1, muted: !!p.muted,
    ...modeState(modeFrom(p)),
    autoContinue: !!p.autoContinue,
    plain: p.plain !== false,
    sung: !!p.sung, sungMaybe: !!p.sungMaybe, sungUnknown: p.sungUnknown !== false,
    preload: p.preload !== false,
    warm: p.warm !== false,
    gapless: p.gapless !== false,
    lite: !!p.lite,
    liteGrow: p.liteGrow !== false,
    resume: { music: r.music === 'resume' ? 'resume' : 'start', spoken: r.spoken === 'start' ? 'start' : 'resume' },
  };
}

export const player = createStore({
  queue: [],
  index: -1,
  playing: false,
  buffering: false,
  duration: 0, // seconds
  nowPlayingOpen: false,
  original: null, // the queue in its own order while shuffle is on
  from: 0, // the song (qid) a shuffle of the whole library began at, in a queue kept from before review 2.9
  scrub: null, // seconds the seek bar is being dragged to, not yet sought (review #41)
  // The queue goes on by itself with songs from the whole library ({ kind }), a shuffle of the
  // library or "keep playing" once the queue's own songs ran out; songs it adds are marked auto.
  radio: null,
  radioError: null, // why the last pick from the library failed
  sleep: null, // the sleep timer (review #98): { until } (a time, ms) or { endOfTrack: true }; this device only
  blocked: false, // the browser would not start playing without a click on this page (review #138)
  liteLoaded: false, // the song loaded was asked for re-encoded (lite mode)
  liteGot: null, // and came so (true) or as it is (false): null until the server said (review #209)
  liteLater: false, // came as it is this time, re-encoded for the next (long, or played from the middle: #226)
  liteWait: false, // asked for re-encoded, no answer for a moment: being made (review #226)
  liteServer: null, // whether the server re-encodes for lite mode: null until asked
  ...loadPrefs(), // volume 0–1, muted, mode (and from it shuffle and repeat: off | all | one), and the preferences above
});

// clock is where the song is (seconds), apart from the player: it moves four times a second, and
// only what shows it (the seek bar, the time, the lyrics' line) follows it (review #158).
export const clock = createStore({ time: 0 });

// While this tab controls another device's player (review #138), what is asked of the player here
// (playing a list, adding to the queue, pausing, seeking, the volume...) goes there instead: the
// remote hook (remote.js) sends it, and says so by returning true. What another device asks of
// this one is carried out here past the hook. This device's settings (the settings page's play
// mode) stay its own.
// It is { ask(op, args), playing() }, one for each time a device is taken under control: playing says
// whether that device plays, as it last told.
let remote = null, sent = 0; // sent counts the queues asked to play there
export const setRemote = (r) => {
  remote = r;
  if (r) dropAhead(); // nothing plays here meanwhile
};
function routed(op, args) {
  if (!remote) return false;
  const toggles = op === 'toggle', plays = toggles && remote.playing();
  if (!remote.ask(op, args)) return false;
  if (['playQueue', 'shuffle', 'smart', 'album'].includes(op)) sent++;
  if (op === 'pause' || plays) asksPause(); // a pause asked for there holds what was asked to play before it (review #320)
  else if (op === 'play' || toggles) wanted = true;
  return true;
}
export const now = () => clock.get().time;

const OWN = ['volume', 'muted', 'mode']; // each tab's own while it is open; the last one chosen is kept
const PREF_KEYS = [...OWN, 'autoContinue', 'plain', 'sung', 'sungMaybe', 'sungUnknown', 'preload', 'warm', 'gapless', 'lite', 'liteGrow', 'resume'];
const prefsNow = () => Object.fromEntries(PREF_KEYS.map((k) => [k, player.get()[k]]));
let prefs = prefsNow(); // as this tab last read or kept them

// savePrefs keeps what was changed in this tab, and leaves the rest as it is kept: another tab may
// have changed it since.
function savePrefs() {
  const mine = prefsNow();
  try {
    const kept = JSON.parse(localStorage.getItem(PREFS) || '{}') || {};
    const same = (k) => k in kept && JSON.stringify(mine[k]) === JSON.stringify(prefs[k]);
    localStorage.setItem(PREFS, JSON.stringify(Object.fromEntries(PREF_KEYS.map((k) => [k, same(k) ? kept[k] : mine[k]]))));
  } catch { /* private mode: the choice lasts for this page */ }
  prefs = mine;
}

addEventListener('storage', (e) => { // chosen in another tab: this browser's choice, so this tab's too
  if (e.key !== PREFS) return;
  const there = loadPrefs(), was = player.get();
  const patch = Object.fromEntries(PREF_KEYS.filter((k) => !OWN.includes(k) && JSON.stringify(there[k]) !== JSON.stringify(was[k])).map((k) => [k, there[k]]));
  if (!Object.keys(patch).length) return;
  player.set(patch);
  Object.assign(prefs, patch);
  applyPrefs(patch);
});

// setPrefs changes playback preferences (the settings page, the queue's switch). Turning "keep
// playing" off ends the library songs not reached yet.
export function setPrefs(patch) {
  player.set(patch);
  savePrefs();
  applyPrefs(patch);
}

// applyPrefs does what a change of the preferences asks for at once.
function applyPrefs(patch) {
  if (patch.lite) askLite();
  const s = player.get();
  if (patch.autoContinue === false && s.radio && !s.radio.chosen) {
    endRadio();
  }
  if (patch.autoContinue) topUp();
}

// The audio element. The sound effects' graph takes an element for good once it feeds it, so going
// back to the element's own sound means another element (fresh): the listeners are kept here (on) to
// move over with the song.
const newAudio = () => {
  const a = new Audio();
  a.preload = 'auto';
  return a;
};
let audio = newAudio();
// spare is the other element: the next song loads in it ahead, to start the moment the one playing
// ends (gapless playback, below), and then the two change places.
let spare = newAudio();
const elements = () => [audio, spare];
let ahead = null; // { item, again, q, play, armed, timer }: the next song, loaded in spare
let retiring = null; // the element that played the song before, sounding its last samples
const listeners = [];
const on = (type, fn) => {
  listeners.push([type, fn]);
  audio.addEventListener(type, fn);
};
const listen = (el) => listeners.forEach(([type, fn]) => el.addEventListener(type, fn));
const unlisten = (el) => listeners.forEach(([type, fn]) => el.removeEventListener(type, fn));
const SLEEP_FADE_MS = 20_000;
// applyVolume sets the volume chosen, faded out over the last seconds of a sleep timer; the fade
// never touches the setting itself. A song loaded ahead gets its own balance (gapless playback).
const applyVolume = () => {
  const s = player.get();
  const fade = s.sleep && s.sleep.until ? Math.min(1, Math.max(0, (s.sleep.until - Date.now()) / SLEEP_FADE_MS)) : 1;
  output(s.volume * fade, s.muted, balanceGain(s.queue[s.index])); // through the sound effects' graph once there is one
  if (ahead) output(s.volume * fade, s.muted, nextGain(ahead.item), spare);
};
// near are the songs around the one playing: the volume balance learns how loud they are ahead.
const near = () => {
  const s = player.get();
  return s.queue.slice(Math.max(s.index - 1, 0), s.index + 4);
};
// fresh goes on with a new element where the old one was: same song, same place, playing or not.
// The spare is new too (the next song loads ahead again in it).
function fresh() {
  const old = audio, src = old.getAttribute('src'), t = old.currentTime, wasPlaying = !old.paused;
  unlisten(old); // its teardown is no event of ours
  old.pause();
  old.removeAttribute('src');
  old.load();
  quietSpare();
  spare = newAudio();
  unlocked = !iOS;
  audio = newAudio();
  listen(audio);
  attach(audio, elements, applyVolume, near, fresh);
  applyVolume();
  if (!src) return audio;
  if (session) session.last = null; // the jump back to the place is not heard time
  // A place asked for that the old element had not reached yet (a bookmark, resuming, while the song
  // loads) is still the place (review #141).
  if (pendingSeek === null) pendingSeek = Math.round(t * 1000);
  audio.src = src;
  if (wasPlaying) {
    player.set({ buffering: true });
    audio.play().catch(refused);
  }
  return audio;
}
attach(audio, elements, applyVolume, near, fresh);
applyVolume();

// The song changing with the phone locked: Chrome on Android ends the page's media session the
// moment the one song playing reaches its end, and with the phone locked it takes the media
// notification away at once (not half a second later, as unlocked). The browser then loses what kept
// it running and on the network in the background, and the next song, still to be fetched, never
// starts. A silent sound looping beside the songs while they play keeps the session open through
// the change: one song ending is not everything playing ending. It is longer than the 5 s under
// which Chrome takes a sound for a short effect, which holds no session, and it stops when the songs
// are paused or nothing comes next.
const keeper = /Android/i.test(navigator.userAgent) ? new Audio() : null;
if (keeper) keeper.loop = true;
function keep(on) {
  if (!keeper) return;
  if (!on) {
    if (!keeper.paused) keeper.pause();
    return;
  }
  if (!keeper.getAttribute('src')) keeper.src = silentURL();
  if (keeper.paused) keeper.play().catch(() => {});
}
let silent = '';
const silentURL = () => silent || (silent = silence());
// silence makes a WAV file of 6 s without sound (8 kHz, one channel, 8-bit, where 128 is the middle).
function silence() {
  const rate = 8000, n = rate * 6, b = new Uint8Array(44 + n).fill(128, 44), v = new DataView(b.buffer);
  const text = (at, s) => [...s].forEach((c, i) => v.setUint8(at + i, c.charCodeAt(0)));
  text(0, 'RIFF');
  v.setUint32(4, 36 + n, true);
  text(8, 'WAVEfmt ');
  v.setUint32(16, 16, true);
  v.setUint16(20, 1, true); // PCM
  v.setUint16(22, 1, true); // one channel
  v.setUint32(24, rate, true);
  v.setUint32(28, rate, true); // bytes a second
  v.setUint16(32, 1, true); // bytes a sample
  v.setUint16(34, 8, true);
  text(36, 'data');
  v.setUint32(40, n, true);
  return URL.createObjectURL(new Blob([b], { type: 'audio/wav' }));
}

// deferred is the stream of a song brought back paused after a reload, not asked for until it is
// played (review #154): opening the page fetches nothing from Drive, and shows no error.
let deferred = null;
// play starts the element, the sound effects ready first (a play asked for lets the browser start them).
const play = () => {
  wanted = true;
  if (!session && current()) begin(current()); // the song that ended, the queue stopped there: played again
  wake();
  unlockSpare();
  if (deferred) {
    audio.src = deferred;
    deferred = null;
  }
  return audio.play();
};
// Safari on iPhones and iPads lets an element play by itself only once it played on a tap: the spare
// plays a moment of silence with the play that was asked for, so it can start the next song later
// (gapless playback). Where that play was not on a tap, it is tried again with the next one.
const iOS = /iP(hone|ad|od)/.test(navigator.userAgent) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1);
let unlocked = !iOS;
function unlockSpare() {
  if (unlocked || ahead || retiring) return;
  unlocked = true;
  const el = spare;
  el.src = silentURL();
  el.play().then(() => {
    if (spare !== el || ahead || retiring) return; // in use since
    el.pause();
    el.removeAttribute('src');
    el.load();
  }, () => {
    if (spare === el) unlocked = false;
  });
}
// refused: a play the browser turned down, or cut short by another song (which, playing, keeps the
// silent sound).
const refused = (e) => {
  player.set({ playing: false, buffering: false, ...(e && e.name === 'NotAllowedError' && { blocked: true }) });
  if (audio.paused) keep(false);
};

let qseq = 0;
const tag = (items) => items.map((it) => ({ ...it, qid: ++qseq }));

export const current = () => {
  const s = player.get();
  return s.queue[s.index];
};

// From an album entry or a track list item to a queue item.
export function fromEntry(e, album) {
  return {
    assetId: e.asset.id, trackId: e.track_id, title: e.title, artist: e.artist, album: album.title, albumId: album.id,
    coverId: album.cover_id, durationMs: e.asset.duration_ms, asset: e.asset, kind: e.kind, variant: e.variant || '',
  };
}

export function fromTrack(t) {
  return {
    assetId: t.asset.id, trackId: t.id, title: t.title, artist: t.artist, album: t.album, albumId: t.album_id,
    coverId: t.cover_id, durationMs: t.asset.duration_ms, asset: t.asset, kind: t.kind, variant: t.variant || '',
  };
}

// ---- play history (decision D9) ----
// Each playback gets its own session; "heard" adds only normal progress, so seeking does not count.
let session = null;
const begin = (item, last = null) => { session = { id: uuid(), item, heard: 0, last, played: false }; };

function report(finished = false, keepalive = false) {
  // A song loaded but never played (brought back paused after a reload, say) is no playback: the
  // home page keeps what was last heard, here or on another device (review #127).
  if (!session || !session.played) return;
  const p = session;
  const position = Math.round(audio.currentTime * 1000), heard = Math.round(p.heard);
  // Nothing new (say, a paused tab going to the background): stay quiet, or this old playback
  // would become the "latest" one on the home page over what was played since on another device.
  if (!finished && p.sent && p.sent.position === position && p.sent.heard === heard) return;
  p.sent = { position, heard };
  // seq orders this playback's reports and at dates them, so one that arrives late changes nothing
  // newer (review #8).
  post('/plays', {
    session: p.id, asset_id: p.item.assetId, album_id: p.item.albumId || 0,
    position_ms: position, listened_ms: heard, finished, seq: (p.seq = (p.seq || 0) + 1), at: Date.now(),
  }, { keepalive }).catch(() => {});
}

// ---- lite mode ----
// While it is on, songs come re-encoded as Ogg Opus at 128 kbit/s, about a sixth of a FLAC, when
// this browser plays Opus and the server can make it (an FFmpeg with libopus: liteServer, asked
// once; not known yet, the server decides). A song takes it as it is loaded: the one playing goes
// on as it came. Originals of 160 kbit/s or less come as they are: shrinks says which the server
// re-encodes (lite.Shrinks). One may come as it is all the same (not smaller re-encoded, or not
// made): once its stream answered, the server says how it came (liteGot), and the player page shows
// that (review #209, #212).
export const LITE = 'opus128';
export const canOpus = (() => {
  try {
    return new Audio().canPlayType('audio/ogg; codecs=opus') !== '';
  } catch {
    return false; // no media elements
  }
})();
export const shrinks = (a) => !!a && (a.bitrate > 160_000 || (a.format === 'flac' && !(a.bitrate > 0)));
const liteQ = () => {
  const s = player.get();
  return s.lite && canOpus && s.liteServer !== false ? LITE : '';
};
let askingLite = false;
export function askLite() {
  if (askingLite || player.get().liteServer !== null) return;
  askingLite = true;
  get('/status').then((st) => player.set({ liteServer: !!st.lite }), () => {}).finally(() => { askingLite = false; });
}
let loadedURL = ''; // the song loaded's stream as it was asked for, lite or not: asked again the same
// A song loaded in lite mode names its playback (play): every request of it gets the file its first
// got, the original or re-encoded, whatever other players play meanwhile (review #242).
let loadedPlay = '';
// A song not re-encoded yet can come as it is made (grow): it starts in about a second instead of
// once the whole is made, without a length (the library's is shown) or ranges until it is made. Not
// where Safari plays (it asks for ranges first, and every browser on an iPhone is Safari), nor for a
// song started a minute or more in (a drama picked up where it was left), which would wait for the
// making to get there.
const ranged = typeof navigator !== 'undefined' && (/iP(hone|ad|od)/.test(navigator.userAgent) ||
  (/Safari\//.test(navigator.userAgent) && !/Chrome\/|Chromium\/|Android/.test(navigator.userAgent)));
export const canGrow = !ranged;
const growing = (q, fromMs) => !!q && player.get().liteGrow && !ranged && !(fromMs >= 60_000);
const playURL = (assetId, q, play, grow = false) => streamURL(assetId, q) + (play ? '&play=' + play : '') + (grow ? '&grow=1' : '');
// lengthOf is how long the song in element el lasts: as the library says when the element cannot
// tell (a song coming as it is made).
const lengthOf = (el, item) => (isFinite(el.duration) && el.duration > 0 ? el.duration : ((item && item.durationMs) || 0) / 1000);

// A song coming as it is made has no ranges until it is made: the element reads on from the start
// to reach a place, as long as the making and the network take, even once the server has the whole
// (review #289). A place past what came is asked for again without grow: the same playback waits
// for the made file then, which has ranges.
const grown = () => loadedURL.includes('&grow=1');
function came(sec) {
  const b = audio.buffered;
  for (let i = 0; i < b.length; i++) if (sec >= b.start(i) && sec <= b.end(i) + 2) return true; // a moment on comes soon
  return false;
}
function askMade() {
  loadedURL = loadedURL.replace('&grow=1', '');
  if (deferred) deferred = loadedURL;
  else {
    const wanted = !audio.paused;
    audio.src = loadedURL;
    if (wanted) play().catch(refused);
  }
}

let pendingSeek = null; // ms to jump to once the new track can seek
let loads = 0; // counts songs loaded: a wait begun for one song controls nothing once another began (review #125)
let seeks = 0; // counts places asked for (seek, a bookmark): resuming found late gives way to them (review #142)

// load plays the queue item at index. again is a loop coming round (repeat one, or the queue
// starting over): that plays from the start, never from where it was resumed (review #42). lazy,
// with autoplay off, leaves the stream unasked for until the song is played (review #154). ready is
// the song loaded ahead and started already in the element playing now (gapless playback): only
// what goes with a new song is done.
function load(index, autoplay = true, again = false, lazy = false, ready = null) {
  const s = player.get();
  const item = s.queue[index];
  if (!item) return;
  if (session) report(); // close out the track we are leaving
  loads++;
  onward = null;
  probe = null;
  endCut();
  told = null; // the next one is preloaded again for this one, once it plays
  aheadFailed = null;
  tries = 0;
  warm = null;
  // A song loaded ahead starts at its start, heard from there: no update says so first.
  begin(item, ready ? 0 : null);
  // A resume point ("continue" on the home page, a bookmark) is for the play it was asked for only;
  // 0 is a place too, the start, which the settings' resuming does not override (review #106).
  pendingSeek = again ? null : item.resumeMs ?? null;
  delete item.resumeMs;
  // Otherwise as the settings say for its kind: drama and radio pick up where they stopped, music
  // starts over (review #78). A loop coming round always starts over.
  // The answer counts only for this load, and only while no place was asked for since (review #142).
  const resumes = !again && pendingSeek === null && s.resume[item.kind === 'spoken' ? 'spoken' : 'music'] === 'resume';
  if (resumes) {
    const loaded = loads, sought = seeks;
    get(`/assets/${item.assetId}/resume`).then((r) => {
      if (loads === loaded && seeks === sought && r.position_ms && audio.currentTime < 5) seekWhenReady(r.position_ms);
    }, () => {});
  }
  const q = ready ? ready.q : liteQ();
  if (q) askLite();
  loadedPlay = ready ? ready.play : q ? uuid() : '';
  loadedURL = playURL(item.assetId, q, loadedPlay, growing(q, resumes ? Infinity : pendingSeek)); // where it resumes is not known yet
  const d = ready && isFinite(audio.duration) ? audio.duration : (item.durationMs || 0) / 1000;
  player.set({ index, scrub: null, duration: d, buffering: autoplay && !ready, liteLoaded: !!q, liteGot: null, liteLater: false });
  clock.set({ time: (pendingSeek || 0) / 1000 });
  applyVolume(); // this song's balance
  learn(near());
  deferred = null;
  if (ready) {
    waitLite(); // still being made, perhaps
    askGot(); // its stream answered before it was the one playing
  } else if (lazy && !autoplay) {
    audio.removeAttribute('src');
    audio.load();
    deferred = loadedURL;
  } else {
    audio.src = loadedURL;
  }
  if (autoplay && !ready) play().catch(refused);
  else if (!autoplay) { // the element stopped as its song changed, without a pause event (review #328)
    player.set({ playing: false });
    playbackState('paused');
    keep(false);
  }
  updateMediaSession(item);
  savePlace();
}

function seekWhenReady(ms) {
  if (audio.readyState >= 1 && !deferred) {
    audio.currentTime = ms / 1000;
    pendingSeek = null;
  } else pendingSeek = ms;
}

on('loadedmetadata', () => {
  liteAnswered();
  if (pendingSeek !== null) {
    audio.currentTime = pendingSeek / 1000;
    pendingSeek = null;
  }
  askGot();
});

// A song asked for re-encoded waits for it to be made, a few seconds (lite mode, review #226): past a
// moment without an answer, the player says so rather than show a song playing from 0:00.
// A song loaded ahead that has not answered yet when it starts is waited for the same way.
let liteWaitTimer = 0;
on('loadstart', waitLite);
function waitLite() {
  liteAnswered();
  const s = player.get(), item = s.queue[s.index];
  if (!s.liteLoaded || !item || !shrinks(item.asset) || audio.readyState >= 1) return;
  liteWaitTimer = setTimeout(() => {
    if (audio.readyState < 1 && !audio.error) player.set({ liteWait: true });
  }, 800);
}
function liteAnswered() {
  clearTimeout(liteWaitTimer);
  if (player.get().liteWait) player.set({ liteWait: false });
}

// askGot asks the server how the song loaded in lite mode came, once its stream answered.
function askGot() {
  const s = player.get(), item = s.queue[s.index];
  if (!s.liteLoaded || s.liteGot !== null || !item || !shrinks(item.asset)) return;
  const loaded = loads;
  get(`/stream/${item.assetId}/lite${loadedPlay ? '?play=' + loadedPlay : ''}`).then((r) => {
    if (loads === loaded) player.set({ liteGot: !!r.lite, liteLater: !!r.later });
  }, () => {});
}
// heard adds the time played since the last update, up to t (the song's place).
function heard(t) {
  if (session.last !== null && t > session.last && t - session.last < 2) session.heard += (t - session.last) * 1000;
  session.last = t;
}
on('timeupdate', () => {
  if (session && !audio.paused) heard(audio.currentTime);
});
on('seeking', () => session && (session.last = null));
on('playing', () => { // the home page shows the latest playback from its start
  if (session) session.played = true;
  report();
});
setInterval(() => !audio.paused && report(), 15000);
document.addEventListener('visibilitychange', () => document.visibilityState === 'hidden' && report(false, true));
addEventListener('pagehide', () => report(false, true));

// playQueue plays a list from index. With shuffle on, the chosen song plays first and the rest
// follow in random order; turning shuffle off goes back to the list's own order. Shuffling the
// whole library is a source of its own (playLibraryShuffle), not a kind of shuffle (review 2.9).
// playQueue plays items from index, in place of the queue. Songs put in the queue by hand and not
// played yet would be lost: the toast can bring that queue back, where it was (review 2.10).
// playQueue plays items from index; with autoplay false it only puts them in the queue, paused.
export function playQueue(items, index = 0, autoplay = true) {
  if (items.length && !routed('playQueue', { items, index, autoplay })) playHere(items, index, autoplay);
}

function playHere(items, index, autoplay) {
  const s = player.get();
  const was = s.queue.some((q, i) => i > s.index && q.added)
    && { queue: s.queue, index: s.index, original: s.original, radio: s.radio, at: Math.round(now() * 1000) };
  replaceQueue(items, index, autoplay);
  if (was) toast(tr('已換成新的播放佇列，原本手動加入的歌不在了'), 'info', { label: tr('復原'), onClick: () => bringBack(was) });
}

function bringBack(was) {
  if (routed('playQueue', { items: was.queue, index: was.index })) return;
  gen++;
  const queue = was.queue.map((q, i) => (i === was.index ? { ...q, resumeMs: was.at } : q));
  player.set({ queue, index: was.index, original: was.original, radio: was.radio, radioError: null });
  load(was.index);
}

function replaceQueue(items, index, autoplay = true) {
  gen++;
  const list = tag(items);
  const s = player.get();
  if (s.shuffle) {
    const first = list[index];
    player.set({ original: list, queue: [first, ...shuffleRest(list, first)], index: 0, radio: null, radioError: null });
    load(0, autoplay);
    return;
  }
  player.set({ queue: list, index, original: null, radio: null, radioError: null });
  load(index, autoplay);
}

// intent is a request for songs to play begun now (a random album, the whole library at random, a
// smart playlist), asked once they come (review #297): stale, another queue began meanwhile, the
// player was stopped and cleared, or another device began or ceased to be controlled from here
// (review #312: they were for where they were asked to play; they are dropped); held, the listener
// paused meanwhile, here or on the device controlled, and did not play on since (they are queued, not
// played: reviews #320, #328);
// elsewhere, another device is controlled now, or none: what was to be added to that one's queue is
// not for this one's.
export function intent() {
  const my = gen, there = sent, paused = pauses, via = remote, played = !!via && via.playing();
  return { stale: () => my !== gen || there !== sent || via !== remote, elsewhere: () => via !== remote,
    held: () => (pauses !== paused ? !wanted : played && via === remote && !via.playing()) };
}

// randomAlbum plays an album picked at random; with another device controlled, that device is asked
// to pick and play it (review #312: a pause there meanwhile holds it, and it plays there even if
// the control ends here). It is the album ({ id, title, held }: only queued, a pause came), or null
// when asked of another device or dropped (intent).
export async function randomAlbum() {
  if (routed('album')) return null;
  const asked = intent();
  let a;
  try {
    const { id } = await get('/albums/random');
    a = await get('/albums/' + id);
  } catch (e) {
    if (asked.stale()) return null;
    throw e;
  }
  if (asked.stale()) return null;
  const held = asked.held();
  // Here, whatever is controlled from here: asked by another device, it is this one's to play.
  if (a.entries.length) playHere(a.entries.map((e) => fromEntry(e, a)), 0, !held);
  return { id: a.id, title: a.title, held };
}

// ---- songs from the whole library (reviews #72, #73) ----

let gen = 0; // a new queue (or a reset) makes answers for the old one late: they are dropped
// The request for more library songs on its way, shared by everyone who needs songs meanwhile: the
// end of the queue reached before it answers waits for it (review #90). It resolves to 'ok',
// 'failed' (radioError says why) or 'stale' (asked for a queue since replaced).
let topping = null;
// A wait for songs that saw the listener pause (pauses counts them) does not start playing, unless
// they asked to play again since: wanted is their last word (review #328).
let pauses = 0, wanted = false;
const asksPause = () => {
  pauses++;
  wanted = false;
};
const held = (since) => pauses !== since && !wanted;
const kindOf = (item) => (item && item.kind === 'spoken' ? 'spoken' : 'music');

// playLibraryShuffle plays songs picked at random from the whole library, one after another, each
// song as likely as any other; the queue goes on with more as it plays. kind: music (drama and
// radio left out) or spoken. It is whether it began: false when there was nothing to play, or another
// queue was played meanwhile (said here); a device controlled is asked to do it (review #204).
// pickQ is what a pick at random from the library leaves out, as the settings say.
function pickQ(s, kind) {
  let q = s.plain ? '&plain=1' : '';
  if (s.sung && kind === 'music') {
    const classes = ['yes'];
    if (s.sungMaybe) classes.push('maybe');
    if (s.sungUnknown) classes.push(''); // not known
    q += '&vocals=' + classes.join(',');
  }
  return q;
}

export async function playLibraryShuffle(kind = 'music') {
  if (routed('shuffle', { kind })) return true;
  const my = ++gen, paused = pauses;
  const s = player.get();
  try {
    const list = await get(`/tracks/random?n=3&kind=${kind}${pickQ(s, kind)}&not=${recentIds(s).join(',')}`);
    if (my !== gen) return false;
    if (!list.length) {
      toast(kind === 'spoken' ? tr('曲庫沒有可以播放的廣播劇或談話') : tr('曲庫沒有可以播放的歌'), 'error');
      return false;
    }
    player.set({ queue: tag(list.map(fromTrack).map(autoItem)), index: 0, original: null, radio: { kind, chosen: true }, radioError: null });
    load(0, !held(paused)); // paused meanwhile: queued, not played (review #297)
    return true;
  } catch (e) {
    if (my === gen) toast(e.message, 'error');
    return false;
  }
}

// playSmart plays a smart playlist on and on (review #96): every pick asks its rules again,
// leaving out the songs just played. It is whether it began, as playLibraryShuffle.
export async function playSmart(id, name) {
  if (routed('smart', { id, name })) return true;
  const my = ++gen, paused = pauses;
  const s = player.get();
  try {
    const list = await get(`/playlists/${id}/next?n=3&not=${recentIds(s).join(',')}`);
    if (my !== gen) return false;
    if (!list.length) {
      toast(tr('沒有符合條件的歌'), 'error');
      return false;
    }
    player.set({ queue: tag(list.map(fromTrack).map(autoItem)), index: 0, original: null,
      radio: { kind: 'music', playlist: id, name, chosen: true }, radioError: null });
    load(0, !held(paused));
    return true;
  } catch (e) {
    if (my === gen) toast(e.message, 'error');
    return false;
  }
}

const autoItem = (it) => ({ ...it, auto: true });
// recentIds are the songs not to pick again, the latest first: those queued to come, the one
// playing or taken out last (dropped), then the last ones played. With nothing else left the server goes round again from the
// end of the list, so what is queued is not added twice (review #105).
let dropped = null;
const recentIds = (s) => {
  const ahead = s.queue.slice(s.index + 1), played = s.queue.slice(Math.max(s.index - 49, 0), s.index + 1).reverse();
  return [...new Set([...ahead, ...(dropped ? [dropped] : []), ...played].map((q) => q.trackId).filter(Boolean))].slice(0, 200);
};

// topUp keeps library songs ahead while the queue goes on by itself: two ahead with preloading
// (so the next one can be warmed), else one when the queue reaches its end (now), which needs one
// song ahead to go on.
export async function topUp(now = false) {
  for (;;) {
    if (topping) {
      const got = await topping;
      if (got === 'failed') return false;
      continue; // it brought songs (enough now?), or was for an old queue: ask anew
    }
    const s = player.get();
    if (!s.radio) return false;
    const ahead = s.queue.length - 1 - s.index;
    const want = s.preload ? 2 : now ? 1 : 0;
    if (ahead >= (now ? 1 : want)) return true; // at the end, one song ahead is enough to go on
    const asked = fetchMore(s, Math.max(want - ahead, 1));
    topping = asked;
    const got = await asked;
    if (topping === asked) topping = null;
    if (got !== 'stale') return got === 'ok';
  }
}

async function fetchMore(s, n) {
  const my = gen;
  try {
    const list = await get(s.radio.playlist // a smart playlist played on: its rules pick (review #96)
      ? `/playlists/${s.radio.playlist}/next?n=${n}&not=${recentIds(s).join(',')}`
      : `/tracks/random?n=${n}&kind=${s.radio.kind}${pickQ(s, s.radio.kind)}&not=${recentIds(s).join(',')}`);
    if (my !== gen || !player.get().radio) return 'stale'; // another queue began, or it was turned off
    if (!list.length) throw new Error(s.radio.playlist ? tr('沒有其他符合條件的歌') : tr('曲庫沒有可以接續的歌'));
    const q = player.get();
    player.set({ queue: [...q.queue, ...tag(list.map(fromTrack).map(autoItem))], radioError: null });
    return 'ok';
  } catch (e) {
    if (my !== gen) return 'stale';
    player.set({ radioError: e.message });
    return 'failed';
  }
}

// retryRadio picks again after a failure, and plays on when the queue had stopped at its end: only
// the queue it was asked for, as it was, with no pause since (review #104).
export async function retryRadio() {
  const s = player.get();
  const atEnd = s.index === s.queue.length - 1 && audio.paused;
  const my = gen, paused = pauses, loaded = loads, at = s.index, qid = s.queue[at] && s.queue[at].qid;
  if (!(await topUp(true)) || !atEnd) return;
  const q = player.get();
  if (my === gen && !held(paused) && loads === loaded && q.index === at && q.queue[at] && q.queue[at].qid === qid && at + 1 < q.queue.length) {
    load(at + 1);
  }
}

// endRadio stops going on by itself: library songs not reached yet leave the queue.
function endRadio() {
  gen++;
  const s = player.get();
  const queue = s.queue.filter((q, i) => i <= s.index || !q.auto);
  player.set({ queue, radio: null, radioError: null });
  if (onward !== null) stopAtEnd(); // a song had ended, waiting for one of them: nothing comes now
}

// shuffleRest is the rest of a list after first, in random order: without instrumentals and
// shortened versions with the plain preference (a cappellas are kept), unless the list has nothing
// else. The list itself (original) keeps them, for when shuffle is turned off.
const offPlain = (q) => q.variant === 'instrumental' || q.variant === 'short';
function shuffleRest(list, first) {
  const plain = player.get().plain && list.some((q) => !offPlain(q));
  return shuffled(list.filter((q) => q !== first && !(plain && offPlain(q))));
}

export function shuffled(items) {
  const a = [...items];
  for (let i = a.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1));
    [a[i], a[j]] = [a[j], a[i]];
  }
  return a;
}

// enqueue adds one item or a list at the end of the queue: before the songs the queue picked by
// itself from the library, which come after what the user chose (review #73).
export function enqueue(items) {
  const raw = Array.isArray(items) ? items : [items];
  const s = player.get();
  if (!raw.length || routed('enqueue', { items: raw })) return;
  if (s.index < 0) return playQueue(raw);
  const list = tag(raw.map((it) => ({ ...it, added: true })));
  const queue = [...s.queue];
  let at = queue.findIndex((q, i) => i > s.index && q.auto);
  if (at < 0) at = queue.length;
  queue.splice(at, 0, ...list);
  player.set({ queue, original: s.original && [...s.original, ...list] });
  toast(list.length > 1 ? tr('已將 {n} 首加入佇列', { n: list.length }) : tr('已加入佇列：{title}', { title: list[0].title }));
}

// playNext puts items right after the current track.
export function playNext(items) {
  const raw = Array.isArray(items) ? items : [items];
  const s = player.get();
  if (!raw.length || routed('playNext', { items: raw })) return;
  if (s.index < 0) return playQueue(raw);
  const list = tag(raw.map((it) => ({ ...it, added: true })));
  const queue = [...s.queue];
  queue.splice(s.index + 1, 0, ...list);
  let original = s.original;
  if (original) { // also right after the current song in the unshuffled order
    original = [...original];
    original.splice(original.findIndex((q) => q.qid === queue[s.index].qid) + 1, 0, ...list);
  }
  player.set({ queue, original });
  toast(list.length > 1 ? tr('接下來播放 {n} 首', { n: list.length }) : tr('下一首播放：{title}', { title: list[0].title }));
}

// ---- modes and the queue (review #16) ----

export function setVolume(v) {
  if (routed('volume', { v })) return;
  player.set({ volume: Math.min(Math.max(v, 0), 1), muted: v <= 0 });
  applyVolume();
  savePrefs();
}

// toggleMute silences and brings back the volume it had.
export function toggleMute() {
  if (routed('mute')) return;
  const s = player.get();
  player.set({ muted: !s.muted, volume: s.muted && s.volume === 0 ? 0.5 : s.volume });
  applyVolume();
  savePrefs();
}

// toggleShuffle turns shuffle on or off; cycleRepeat goes repeat off → the queue → this song → off
// (the player's buttons). Controlling another device, they switch its.
export function toggleShuffle() {
  if (routed('toggleShuffle')) return;
  const s = player.get();
  setMode(modeOf(!s.shuffle, s.repeat));
}
export function cycleRepeat() {
  if (routed('cycleRepeat')) return;
  const s = player.get();
  setMode(modeOf(s.shuffle, REPEATS[(REPEATS.indexOf(s.repeat) + 1) % REPEATS.length]));
}

// setMode changes the play mode (the player's buttons, the settings page). The current song keeps
// playing: shuffling puts the rest of the queue in random order after it; leaving shuffle puts the
// queue back in its own order around it.
export function setMode(mode) {
  const s = player.get();
  if (mode === s.mode || !MODES.includes(mode)) return;
  const shuffle = parseMode(mode).shuffle;
  const cur = s.queue[s.index];
  let queue = {};
  if (shuffle && !s.shuffle && cur) {
    queue = { original: s.queue, queue: [cur, ...shuffleRest(s.queue, cur)], index: 0 };
  } else if (!shuffle && s.shuffle) {
    let list = s.original || s.queue;
    let index = cur ? list.findIndex((q) => q.qid === cur.qid) : -1;
    if (cur && index < 0) { // a library song: it stays, after the song shuffling the library began at or at the end
      let at = list.findIndex((q) => q.qid === s.from);
      if (at < 0) at = list.length - 1;
      list = [...list.slice(0, at + 1), cur, ...list.slice(at + 1)];
      index = at + 1;
    }
    queue = { original: null, queue: list, index: Math.max(index, cur ? 0 : -1) };
    if (s.radio && !s.radio.chosen) {
      gen++;
      queue.radio = null;
    }
  }
  player.set({ ...modeState(mode), ...queue });
  savePrefs();
  topUp();
}

const without = (list, gone) => list && list.filter((q) => !gone.has(q.qid));

// removeAt takes a song out of the queue. Removing the one playing moves on (paused if it was
// paused) as next does: past the end, to a song from the library when the queue goes on by itself,
// or round to its start, or it stops at the last song there is (review #328). Removing the only one
// left stops and clears the player.
export function removeAt(i) {
  const s = player.get();
  const item = s.queue[i];
  if (!item) return;
  if (s.queue.length === 1) return resetPlayer();
  const gone = new Set([item.qid]);
  const queue = without(s.queue, gone), original = without(s.original, gone);
  if (i !== s.index) {
    player.set({ queue, original, index: i < s.index ? s.index - 1 : s.index });
    return;
  }
  const wasPlaying = onward ?? !audio.paused;
  dropped = item;
  player.set({ queue, original });
  if (i < queue.length) load(i, wasPlaying);
  else if (goesOn(s)) {
    load(queue.length - 1, false, false, true); // what it stops at when there is nothing to go on with
    pickOn(kindOf(item), wasPlaying);
  } else if (s.repeat !== 'off') load(0, wasPlaying);
  else load(queue.length - 1, false);
}

// clearUpcoming keeps the songs up to the current one; library songs on their way are dropped.
export function clearUpcoming() {
  const s = player.get();
  if (s.index < 0) return;
  gen++;
  const gone = new Set(s.queue.slice(s.index + 1).map((q) => q.qid));
  player.set({ queue: s.queue.slice(0, s.index + 1), original: without(s.original, gone) });
}

// moveItem changes the play order; the current song keeps playing wherever it ends up.
export function moveItem(from, to) {
  const s = player.get();
  if (from === to || !s.queue[from] || to < 0 || to >= s.queue.length) return;
  const cur = s.queue[s.index];
  const queue = [...s.queue];
  queue.splice(to, 0, ...queue.splice(from, 1));
  player.set({ queue, index: cur ? queue.findIndex((q) => q.qid === cur.qid) : s.index });
}

// playAfterCurrent moves a queued song to right after the one playing.
export function playAfterCurrent(i) {
  const s = player.get();
  moveItem(i, i < s.index ? s.index : s.index + 1);
}

// ---- this device's playback, kept across reloads ----
// The queue, the song and the place in it are kept in this browser, so reloading the page (or
// opening it again) brings the player back where it was, paused. Logging out forgets them.
// Every tab of the browser shares what is kept (review #126): it is the queue of the tab that did
// something last (changed its queue, played, paused, sought), and the place goes with that queue
// (its id) and song. Tabs hear of each other's writes late, so the two keys can still come from two
// tabs: a place is used only for the queue and entry it was kept for, else the place kept with the
// queue itself; never another queue's. A tab that brought a queue back goes on with that queue
// (and its id) until it changes it.
const SESSION = 'kanade.playback', PLACE = 'kanade.playback.at';
const MAX_SAVED = 500; // songs kept around the one playing
let sid = uuid(); // this tab's queue: a new one once the queue changes
let savedSid = null; // the queue this tab kept last
let restored = false; // nothing is saved before what was saved is brought back (the empty start would erase it)
let owner = false; // what is kept is this tab's
let unsaved = false; // this tab's queue changed and is not kept yet

// place is where in the current song playback is, with the song it is for.
function place() {
  const s = player.get(), item = s.queue[s.index];
  return item && { tab: sid, qid: item.qid, asset: item.assetId, t: pendingSeek !== null ? pendingSeek / 1000 : audio.currentTime || 0,
    d: isFinite(audio.duration) && audio.duration > 0 ? audio.duration : (item.durationMs || 0) / 1000 };
}

function saveSession() {
  if (!restored) return;
  clearTimeout(saveTimer);
  unsaved = false;
  const s = player.get();
  try {
    if (!s.queue.length || s.index < 0) {
      if (owner) forgetSession();
      return;
    }
    const start = Math.max(0, Math.min(s.index - 100, s.queue.length - MAX_SAVED));
    const strip = ({ resumeMs, ...it }) => it;
    localStorage.setItem(SESSION, JSON.stringify({
      tab: sid, queue: s.queue.slice(start, start + MAX_SAVED).map(strip), index: s.index - start,
      original: s.original && s.original.length <= MAX_SAVED ? s.original.map(strip) : null,
      from: s.from, radio: s.radio, at: place(),
    }));
    owner = true;
    savedSid = sid;
  } catch { /* storage full or blocked: kept for this page only */ }
}

// savePlace keeps where in the song playback is (a small key of its own, written often). When
// another tab's queue is kept, or this tab's as it was before a change, the queue is kept first:
// the two go together.
function savePlace() {
  const at = restored && place();
  if (!at) return;
  if (!owner || savedSid !== sid) saveSession();
  if (!owner) return;
  try {
    localStorage.setItem(PLACE, JSON.stringify(at));
  } catch { /* as above */ }
}

let savedShape = null, saveTimer = 0;
player.subscribe((s) => { // the queue changed: saved shortly after (a burst of changes is written once)
  const shape = [s.queue, s.index, s.original, s.from, s.radio];
  if (savedShape && shape.every((v, i) => v === savedShape[i])) return;
  // Other songs in it: another queue, which places kept for the old one do not fit.
  if (savedShape && (s.queue !== savedShape[0] || s.original !== savedShape[2])) sid = uuid();
  savedShape = shape;
  unsaved = true;
  clearTimeout(saveTimer);
  saveTimer = setTimeout(saveSession, 300);
});
setInterval(() => !audio.paused && savePlace(), 5000);
on('pause', savePlace); // seek keeps the place too: not the seeks a loading song makes by itself
const saveOnLeave = () => {
  if (!owner && !unsaved) return;
  saveSession();
  savePlace();
};
addEventListener('pagehide', saveOnLeave);
document.addEventListener('visibilitychange', () => document.visibilityState === 'hidden' && saveOnLeave());
addEventListener('storage', (e) => { // another tab kept its own (or forgot it)
  if (e.key === SESSION || e.key === PLACE || e.key === null) owner = false;
});

// restoreSession brings back this browser's last queue, paused at the place it was left; a song
// played to its end comes back from its start. Called once logged in.
export function restoreSession() {
  if (restored) return;
  restored = true;
  if (player.get().queue.length) return;
  let saved, at;
  try {
    saved = JSON.parse(localStorage.getItem(SESSION) || 'null');
    at = JSON.parse(localStorage.getItem(PLACE) || 'null');
  } catch {
    return;
  }
  const ok = (list) => Array.isArray(list) && list.length > 0 && list.every((q) => q && q.assetId > 0 && q.qid > 0);
  if (!saved || !ok(saved.queue)) return;
  const original = ok(saved.original) ? saved.original : null;
  const index = Math.min(Math.max(Number(saved.index) || 0, 0), saved.queue.length - 1);
  qseq = Math.max(qseq, ...saved.queue.map((q) => q.qid), ...(original || []).map((q) => q.qid));
  const item = saved.queue[index];
  // The place kept most recently, if it is for this queue and song; else the one kept with the queue.
  const mine = (p) => p && p.tab === saved.tab && p.qid === item.qid && (p.asset ?? item.assetId) === item.assetId;
  const p = mine(at) ? at : mine(saved.at) ? saved.at : null;
  let t = p ? Number(p.t) || 0 : 0;
  const d = (p && Number(p.d)) || (item.durationMs || 0) / 1000;
  if (d && t > d - 2) t = 0;
  item.resumeMs = Math.round(t * 1000);
  restored = false; // bringing it back is not a change of this tab's to keep
  player.set({ queue: saved.queue, index, original, from: saved.from || 0, radio: saved.radio || null, radioError: null });
  load(index, false, false, true);
  restored = true;
  clearTimeout(saveTimer);
  unsaved = false;
  sid = saved.tab || sid; // the same queue: what is kept is this tab's, until another tab keeps its own
  savedSid = saved.tab || null;
  owner = true;
}

// ---- another device taking the playback over (review #138) ----

// queueId is this tab's queue: another one at each change of it.
export const queueId = () => sid;
// generation is what plays here: another one once something else is played (a list, another
// queue, cleared), not as the queue goes on by itself or is added to.
export const generation = () => gen;

// snapshot is this tab's playback, for another device to take over: the queue as kept for a reload
// (the songs around the one playing), the place, the play mode and the sleep timer (what is left).
export function snapshot() {
  const s = player.get();
  if (s.index < 0 || !s.queue[s.index]) return null;
  const start = Math.max(0, Math.min(s.index - 100, s.queue.length - MAX_SAVED));
  const strip = ({ resumeMs, ...it }) => it;
  const sleep = s.sleep && (s.sleep.endOfTrack ? { endOfTrack: true } : { leftMs: Math.max(0, s.sleep.until - Date.now()) });
  return {
    sid, queue: s.queue.slice(start, start + MAX_SAVED).map(strip), index: s.index - start,
    original: s.original && s.original.length <= MAX_SAVED ? s.original.map(strip) : null, from: s.from, radio: s.radio,
    mode: s.mode, at: place(), playing: s.playing, sleep: sleep || null, gen,
  };
}

// adopt plays another device's snapshot here: its queue, from its place (only for the song the place
// was kept for; later by since ms when it was playing), in its play mode; with sleep, its sleep
// timer too. It is the queue entry playing (numbered as there), or null when there was nothing.
export function adopt(snap, { sleep = false, since = 0 } = {}) {
  const ok = (list) => Array.isArray(list) && list.length > 0 && list.every((q) => q && q.assetId > 0 && q.qid > 0);
  if (!snap || !ok(snap.queue)) return null;
  const copy = (list) => list.map(({ resumeMs, ...q }) => q);
  const queue = copy(snap.queue), original = ok(snap.original) ? copy(snap.original) : null;
  const index = Math.min(Math.max(Number(snap.index) || 0, 0), queue.length - 1);
  const item = queue[index], at = snap.at;
  qseq = Math.max(qseq, ...queue.map((q) => q.qid), ...(original || []).map((q) => q.qid));
  let t = at && at.qid === item.qid && at.asset === item.assetId ? Number(at.t) || 0 : 0;
  if (t && snap.playing) t += since / 1000;
  const d = (at && Number(at.d)) || (item.durationMs || 0) / 1000;
  item.resumeMs = Math.round(Math.max(0, d ? Math.min(t, d - 1) : t) * 1000);
  if (MODES.includes(snap.mode)) player.set(modeState(snap.mode));
  savePrefs();
  gen++;
  player.set({ queue, index, original, from: snap.from || 0, radio: snap.radio || null, radioError: null });
  if (sleep && snap.sleep) {
    if (snap.sleep.endOfTrack) sleepAfterTrack();
    else setSleep(Math.max(0, Number(snap.sleep.leftMs) || 0) / 60_000);
  }
  load(index);
  return item.qid;
}

function forgetSession() {
  try {
    localStorage.removeItem(SESSION);
    localStorage.removeItem(PLACE);
  } catch { /* nothing kept */ }
}

// resetPlayer stops playback and forgets the queue (clearing the queue; signOut: logging out,
// which also forgets what another tab kept). With report, the playback so far is reported first.
let letGo = null;
// preloadLetGo is the server told to let go of the preload at sign-out: awaited before signing out.
export const preloadLetGo = () => letGo;

export function resetPlayer(withReport = true, signOut = false) {
  if (withReport) report(false, true);
  if (owner || signOut) forgetSession();
  owner = false;
  gen++;
  warm = null;
  if (signOut) { // what the server preloads for this tab is let go of while the login works, if it still does (review #240)
    clearTimeout(retry);
    retry = 0;
    letGo = told !== '' || ahead ? api('DELETE', '/stream/prefetch', undefined, { allow401: true }).catch(() => {}) : null;
    target = told = '';
    signedIn++;
  }
  session = null;
  pendingSeek = null;
  deferred = null;
  onward = null;
  probe = null;
  endCut();
  keep(false);
  quietSpare();
  audio.pause();
  audio.removeAttribute('src');
  audio.load();
  player.set({ queue: [], index: -1, original: null, playing: false, buffering: false, scrub: null, duration: 0, nowPlayingOpen: false,
    radio: null, radioError: null });
  clock.set({ time: 0 });
  clearTimeout(saveTimer); // an empty queue is nothing to keep
  unsaved = false;
  if ('mediaSession' in navigator) navigator.mediaSession.metadata = null;
}

export function toggle() {
  if (routed('toggle') || !current()) return;
  if (probe ? probe.wanted : !stopped() || onward || cut) pause();
  else resume();
}

// resume and pause do one thing each: a "play" from a headset or a car while playing changes
// nothing (review #170). Between two songs, the next still being picked, they say whether it plays
// when it comes: the song that ended does not start again. A song cut off by the network (cut):
// play asks for it at once, pause ends the wait. A song that failed, the server being asked why
// (probe): they say whether it plays on once the answer comes.
export function resume() {
  if (routed('play')) return;
  wanted = true;
  if (probe) {
    probe.wanted = true;
    player.set({ playing: true, buffering: true });
    playbackState('playing');
    keep(true);
  } else if (cut) {
    tryCut(); // asked at once
  } else if (onward !== null) {
    if (!onward) goOn(true);
  } else if (current() && stopped()) play().catch(refused);
}

export function pause() {
  if (!routed('pause')) halt();
}

// halt is a pause here, never sent to a device controlled: the listener's, or the sleep timer's.
// Nothing goes on by itself after it: not a song still being picked while the queue waits at its end
// (review #103), nor one waiting for the network (review #203) or for the server's answer (#202).
function halt() {
  asksPause();
  if (probe) probe.wanted = false;
  if (endCut() || probe) {
    player.set({ playing: false, buffering: false });
    playbackState('paused');
    keep(false);
  }
  if (!audio.paused) audio.pause();
  else if (onward) goOn(false);
}

// onward is whether the next song, picked from the library after one ended, plays when it comes
// (null: no song is being picked so). Meanwhile the player shows what it will do, playing or paused,
// and the silent sound keeps the session while it is to play.
let onward = null;
function goOn(play) {
  onward = play;
  player.set({ playing: play, buffering: play });
  playbackState(play ? 'playing' : 'paused');
  keep(play);
}

// next moves on. Past the end: a queue going on by itself picks from the library; looping the
// queue starts it over; with "keep playing" the queue goes on with library songs, also after a
// round of a shuffled queue; else a shuffled queue starts over in a new order, and in order it
// stops (review #73: looping a song or the list comes first).
export async function next() {
  if (!routed('next')) return advance();
}
async function advance() {
  if (ahead && handoff(!audio.ended)) return; // the next song loaded ahead: at once (gapless playback)
  const s = player.get();
  if (s.index + 1 < s.queue.length) return load(s.index + 1);
  if (!s.queue.length) return;
  if (goesOn(s)) return pickOn(kindOf(s.queue[s.index]), audio.ended || null);
  if (s.repeat !== 'off') {
    if (s.shuffle && s.queue.length > 1) {
      const queue = shuffled(s.queue);
      if (queue[0] === s.queue[s.index]) queue.push(queue.shift()); // not the song that just played
      player.set({ queue });
    }
    load(0, true, true);
  } else {
    stopAtEnd();
  }
}

// goesOn says whether the queue goes on with songs from the library past its end.
const goesOn = (s) => !!s.radio || (s.autoContinue && s.repeat !== 'all');

// pickOn goes on with a song from the library, of a kind, when the queue has none ahead. on says
// whether it plays when it comes, nothing sounding meanwhile (pause and resume change that: goOn);
// null, the song playing goes on until then.
async function pickOn(kind, on) {
  if (!player.get().radio) player.set({ radio: { kind }, radioError: null });
  const my = gen, paused = pauses, loaded = loads;
  if (on !== null) goOn(on);
  const ok = await topUp(true);
  // Another queue, or another song chosen while waiting: this wait has nothing more to do.
  if (my !== gen || loads !== loaded) return;
  const q = player.get();
  // Paused while waiting: the next song waits too.
  if (ok && q.index + 1 < q.queue.length) load(q.index + 1, on !== null ? onward === true : !held(paused));
  else stopAtEnd(); // nothing to go on with: radioError says why
}

function stopAtEnd() {
  onward = null;
  audio.pause();
  keep(false);
  player.set({ playing: false, buffering: false });
  playbackState('paused');
}

export function prev() {
  if (routed('prev')) return;
  const s = player.get();
  if (now() > 3 || (s.index === 0 && s.repeat === 'off')) seek(0);
  else load(s.index > 0 ? s.index - 1 : s.queue.length - 1);
}

// The song after this one, loaded ahead, plays at once (gapless playback).
export const playAt = (i) => (i === player.get().index + 1 && ahead && handoff(true)) || load(i);

// seek jumps there and shows it at once. Dragging the seek bar only previews (scrubTo) and seeks
// once on release, so a drag is one jump, not one per pointer move (review #41).
export const seek = (sec) => {
  if (!isFinite(sec) || routed('seek', { sec }) || !current()) return;
  seeks++;
  // Not loaded yet, or not far enough to seek: it starts there, whatever place was asked for before
  // (0 too). Loaded: there now, and no place asked for before is gone to later (review #174).
  // Coming as it is made, a place past what came is asked for of the made file (review #289).
  if (deferred || audio.readyState < 1) {
    pendingSeek = Math.round(sec * 1000);
    if (grown() && sec >= 60) askMade(); // as a song started there is not grown
  } else if (grown() && !came(sec)) {
    pendingSeek = Math.round(sec * 1000);
    askMade();
  } else {
    audio.currentTime = sec;
    pendingSeek = null;
  }
  player.set({ scrub: null });
  clock.set({ time: sec });
  savePlace();
};
// seekBy moves the place by seconds (the keys, the lock screen's skip buttons), from where the song is.
export function seekBy(by) {
  if (routed('seekBy', { by })) return;
  const s = player.get(), t = (s.scrub ?? now()) + by;
  seek(Math.min(Math.max(t, 0), s.duration || t));
}

// nudgeVolume turns the volume a step up or down; muted, up brings back the volume it had (down:
// silent already).
export function nudgeVolume(up) {
  if (routed('volumeBy', { up })) return;
  const s = player.get();
  if (s.muted) {
    if (up) toggleMute();
    return;
  }
  setVolume(Math.round((s.volume + (up ? 0.05 : -0.05)) * 100) / 100);
}

export const scrubTo = (sec) => isFinite(sec) && player.set({ scrub: sec });
export const endScrub = (commit) => {
  const { scrub } = player.get();
  if (scrub === null) return;
  if (commit) seek(scrub);
  else player.set({ scrub: null });
};

// Warm the server's stream cache for the next track (plan §5: preload at most the next one),
// unless the settings turned it off (review #78). Asked as a preload, not played: the song playing
// keeps its download (review #175). Once the song playing has started, the next one is followed
// as the queue and the modes change (a song moved or put next, the next one removed, repeat): the
// new one is preloaded, and one no longer next is let go of, so its download stops (review #193).
// The queue stopped and cleared lets go of it too (review #198).
// One ask is sent at a time, for what is wanted when it is sent: one wanted no more is never sent
// later. One that fails leaves the server's preload unknown, and is tried again a few times, further
// and further apart (review #199); a change of what is wanted is sent at once.
// The song loaded ahead (gapless playback) is the server's preload from the moment its stream is
// asked for (pre=1), whether preloading is on or not: it is let go of the same way once it is not
// next any more, or the queue is cleared (review #240).
let target = ''; // the preload to ask for: its path, re-encoded in lite mode ('': none)
let told = ''; // what the server was told and took (null: not known)
let sending = false;
let retry = 0; // the timer of the next try
let tries = 0; // failed tries for target
let signedIn = 0; // counts sign-outs: an answer from before one says nothing of the server now
let warm = null; // the queue item that started playing: preloading no longer competes with it
function prefetchNext() {
  const s = player.get();
  const cur = s.queue[s.index];
  if (cur && cur.qid !== warm) return; // another queue, its song not started yet
  const n = !cur || !s.preload || s.repeat === 'one' ? null : s.queue[s.index + 1] || (s.repeat === 'all' && !s.radio ? s.queue[0] : null);
  const want = ahead ? preloadPath(ahead.item, ahead.q) : n ? preloadPath(n, liteQ()) : '';
  if (want !== target) {
    target = want;
    tries = 0;
    clearTimeout(retry);
    retry = 0;
  }
  tell();
}
// ---- starts read ahead ----
// warmStarts has the server read ahead the starts of songs that may be chosen soon (the album or
// playlist on screen, the songs coming up): one chosen then starts without waiting for Drive or the
// bucket to answer first. Talks and dramas are left out (they mostly pick up in the middle), and
// songs asked for in the last ten minutes; the asks of a moment go together.
const warmed = new Map(); // asset → when asked
let warmWanted = [], warmTimer = 0;
export function warmStarts(items) {
  if (!player.get().warm) return;
  const now = Date.now();
  for (const it of items) {
    if (!it || !it.assetId || it.kind === 'spoken' || now - (warmed.get(it.assetId) || -Infinity) < 600_000) continue;
    warmed.set(it.assetId, now);
    warmWanted.push(it.assetId);
  }
  if (!warmWanted.length || warmTimer) return;
  warmTimer = setTimeout(() => {
    const ids = warmWanted.slice(0, 40);
    warmWanted = [];
    warmTimer = 0;
    post('/stream/warm', { ids }).catch(() => ids.forEach((id) => warmed.delete(id)));
  }, 300);
}
// The songs coming up in the queue, as it changes.
let warmedFrom = '';
player.subscribe((s) => {
  const cur = s.queue[s.index], key = cur ? cur.qid + ':' + s.queue.length : '';
  if (key === warmedFrom) return;
  warmedFrom = key;
  if (cur) warmStarts(s.queue.slice(s.index + 1, s.index + 6));
});

const preloadPath = (item, q) => `/stream/${item.assetId}/prefetch${q ? '?q=' + q : ''}`;
function tell() {
  if (sending || retry || target === told || tries > 4) return;
  const want = target, my = signedIn;
  sending = true;
  (want ? post(want) : api('DELETE', '/stream/prefetch')).then(() => {
    if (my !== signedIn) return;
    told = want;
    tries = 0;
  }, () => {
    if (my !== signedIn) return;
    told = null;
    if (want === target && ++tries <= 4) retry = setTimeout(() => { retry = 0; tell(); }, 2000 * 2 ** tries);
  }).finally(() => {
    sending = false;
    tell();
  });
}
player.subscribe(prefetchNext);

let lastTick = 0;
on('timeupdate', () => {
  const t = performance.now();
  if (t - lastTick < 250) return; // 4 updates a second is plenty
  lastTick = t;
  clock.set({ time: audio.currentTime });
  if (player.get().sleep) checkSleep();
});

// ---- sleep timer (review #98) ----
// On this device only: playback pauses at a time (its last 20 s fading out) or when the playing song
// ends. The time is a deadline, checked as the song plays, on a timer and when the page shows again,
// so a page left in the background is not late; changing songs does not reset it. Closing the page
// ends it with the playback.
let sleepTick = 0;
function armSleep() {
  clearInterval(sleepTick);
  sleepTick = setInterval(checkSleep, 1000);
  checkSleep();
}
function endSleep() {
  clearInterval(sleepTick);
  sleepTick = 0;
  player.set({ sleep: null });
  applyVolume();
}
function checkSleep() {
  const s = player.get().sleep;
  if (s && s.until && Date.now() >= s.until) {
    endSleep();
    halt(); // as if the listener paused
    toast(tr('睡眠定時到了，已暫停播放'));
    return;
  }
  applyVolume();
}
export function setSleep(minutes) {
  player.set({ sleep: { until: Date.now() + minutes * 60_000 } });
  armSleep();
}
export function sleepAfterTrack() {
  player.set({ sleep: { endOfTrack: true } });
  armSleep();
}
export function extendSleep(minutes) {
  const s = player.get().sleep;
  if (!s || !s.until) return;
  player.set({ sleep: { until: Math.max(s.until, Date.now()) + minutes * 60_000 } });
  applyVolume();
}
export const cancelSleep = endSleep;
document.addEventListener('visibilitychange', () => player.get().sleep && checkSleep());

// playBookmark plays a bookmark's place on the file it was made on (its asset); one whose file
// changed since plays only when asked (anyway), on the song's file now.
export function playBookmark(b, anyway = false) {
  if (!b.track || (!b.asset && !anyway)) return;
  const item = fromTrack(b.track);
  if (b.asset) Object.assign(item, { asset: b.asset, assetId: b.asset.id, durationMs: b.asset.duration_ms });
  const cur = remote ? null : current(); // controlling a device: it plays the bookmark
  if (cur && cur.assetId === item.assetId) {
    seek(b.position_ms / 1000);
    if (stopped()) play().catch(() => {});
    return;
  }
  playQueue([{ ...item, resumeMs: b.position_ms }], 0);
}
on('seeked', () => {
  clock.set({ time: audio.currentTime });
  positionState();
});
on('durationchange', () => {
  if (isFinite(audio.duration)) player.set({ duration: audio.duration });
  positionState();
});
on('play', () => {
  player.set({ playing: true });
  playbackState('playing');
  keep(true);
});
on('pause', () => { // waiting for nothing any more: an error later is not for a song wanted
  player.set({ playing: false, buffering: false });
  playbackState('paused');
  if (audio.ended) return; // the song's end: what comes next decides
  report();
  keep(false);
});
on('waiting', () => player.set({ buffering: true }));
on('playing', () => {
  const s = player.get();
  warm = s.queue[s.index] ? s.queue[s.index].qid : null;
  player.set({ buffering: false, playing: true, blocked: false });
  topUp();
});
on('ended', () => {
  report(true);
  session = null;
  const sleep = player.get().sleep;
  if (sleep && sleep.endOfTrack) { // before looping the song or the queue, before going on by itself
    endSleep();
    stopAtEnd();
    toast(tr('這首播完了，已依睡眠定時停止'));
    return;
  }
  if (player.get().repeat === 'one') load(player.get().index, true, true);
  else advance();
});
// A song that cannot be played says why (review #167): the server is asked for its first byte,
// and answers with the reason Drive failed. One that can be read now (Drive failed a moment, the
// network back) is tried again from where it was, once, and again each time it got further. One
// cut off by the network while it played waits for it (cut).
// While the server is asked (probe), the song shows as what the listener wants of it, which play
// and pause change: what the answer does is for that, not for what was wanted when the song failed
// (review #202). Another song, the queue cleared or another failure makes the answer late.
let retried = { loaded: 0, at: 0 }; // the last try again: the song loaded, and where
let probe = null; // { wanted }: the song that failed, being asked about
on('error', async () => {
  liteAnswered();
  if (!audio.getAttribute('src')) return; // emptied on purpose
  const item = current(), loaded = loads, sought = seeks, s = player.get();
  const p = probe = item ? { wanted: s.playing || s.buffering } : null;
  const at = audio.currentTime, code = audio.error && audio.error.code;
  player.set({ buffering: !!p && p.wanted, playing: !!p && p.wanted });
  if (!p) return;
  const why = await streamProblem(item);
  if (probe !== p) return;
  probe = null;
  // A place asked for meanwhile is where it goes on from.
  const where = seeks === sought ? at : now();
  if (why === null && (retried.loaded !== loaded || where > retried.at + 5)) {
    retried = { loaded, at: where };
    if (!p.wanted) keep(false);
    if (where > 0) pendingSeek = Math.round(where * 1000);
    if (where > 0 && grown()) loadedURL = loadedURL.replace('&grow=1', ''); // the place, not read on to (review #289)
    audio.src = loadedURL;
    if (p.wanted) play().catch(refused);
    return;
  }
  if (why === 'network' && p.wanted) return waitForNetwork(item, where);
  player.set({ playing: false, buffering: false });
  playbackState('paused');
  keep(false); // nothing plays on
  askAgain(where);
  cantPlay(item, why, code);
});

// askAgain has a song that failed asked for again when played, from where it stopped. The element
// that failed is not paused, but nothing plays: stopped says so (one play plays again).
function askAgain(at) {
  deferred = loadedURL;
  pendingSeek = Math.round(at * 1000);
}
const stopped = () => audio.paused || audio.error !== null;

function cantPlay(item, why, code) {
  const said = {
    not_connected: tr('沒有連線 Google Drive，無法播放。請到「設定」連線。'),
    auth_expired: tr('Google Drive 的授權已過期，無法播放。請到「設定」重新連線。'),
    gone: driveOnly() ? tr('「{title}」的檔案已不在 Google Drive。', { title: item.title }) : tr('「{title}」的檔案已不在原本的位置。', { title: item.title }),
    drive: tr('暫時無法從 Google Drive 讀取「{title}」，請稍後再試。', { title: item.title }),
    offline: tr('「{title}」所在的儲存位置目前無法使用（未掛載或連不上），請稍後再試。', { title: item.title }),
    store_auth: tr('「{title}」所在的儲存位置授權失效，無法播放。請到「設定」的「儲存位置」更新。', { title: item.title }),
    store: tr('暫時無法讀取「{title}」，請稍後再試。', { title: item.title }),
    cache: tr('伺服器的磁碟寫不進去，無法播放「{title}」。請檢查剩餘空間。', { title: item.title }),
    network: tr('連不上伺服器，無法播放「{title}」。', { title: item.title }),
  }[why];
  toast(said || (why === null && (code === 3 || code === 4) ? tr('這個瀏覽器無法播放「{title}」的格式。', { title: item.title }) : tr('無法播放「{title}」', { title: item.title })), 'error');
}

// cut is the song playing when the network went away for longer than the browser keeps trying by
// itself (half a minute or so: a phone in a lift, on a train, between networks, or held off the
// network with its screen off). It goes on where it stopped once the server answers: asked at
// growing intervals, and at once when the device is back online or the page is looked at, for up
// to CUT_WAIT_MS. Meanwhile it shows as playing, and the silent sound keeps the media session, so
// Android keeps the browser running and on the network; a pause ends the wait.
let cut = null; // { since, tries, timer, asking }
const CUT_WAIT_MS = 10 * 60_000;
function waitForNetwork(item, at) {
  askAgain(at);
  cut = { since: Date.now(), tries: 0, timer: 0, asking: false };
  cut.timer = setTimeout(tryCut, 2000);
  player.set({ playing: true, buffering: true });
  playbackState('playing');
  keep(true);
}
async function tryCut() {
  const c = cut;
  if (!c || c.asking) return;
  clearTimeout(c.timer);
  c.asking = true;
  const item = current(), why = await streamProblem(item);
  c.asking = false;
  if (cut !== c) return; // paused, another song, or stopped meanwhile
  if (why === 'network' && Date.now() - c.since < CUT_WAIT_MS) {
    c.timer = setTimeout(tryCut, Math.min(2000 * 2 ** ++c.tries, 15_000));
    return;
  }
  cut = null;
  if (why === null) return play().catch(refused);
  player.set({ playing: false, buffering: false });
  playbackState('paused');
  keep(false);
  cantPlay(item, why, null);
}
// endCut stops the wait: true when there was one.
function endCut() {
  if (!cut) return false;
  clearTimeout(cut.timer);
  cut = null;
  return true;
}
addEventListener('online', () => cut && tryCut());
document.addEventListener('visibilitychange', () => document.visibilityState === 'visible' && cut && tryCut());

// streamProblem is why a song's stream cannot be read: null when it can now, a reason the server
// gave, network (no answer within 10 s too), or another word. The original is asked about, lite
// mode or not: a song re-encoded is made from it, and one being made would answer late.
async function streamProblem(item) {
  try {
    const res = await fetch(streamURL(item.assetId), { headers: { Range: 'bytes=0-0' }, credentials: 'same-origin', signal: AbortSignal.timeout(10_000) });
    if (res.ok) {
      res.body && res.body.cancel().catch(() => {});
      return null;
    }
    const body = await res.json().catch(() => null);
    return (body && body.reason) || `http${res.status}`;
  } catch {
    return 'network';
  }
}

// ---- gapless playback ----
// While the song playing has its last half minute to go, the next one loads in the spare element:
// its stream asked for as loaded ahead (pre=1), so the server keeps the song playing as the one
// played until told the next one plays. It starts the moment this one ends, early by as long as a
// start takes here (lead, learned from each change), so songs that run into each other (a live
// album, a suite, an image cut by its CUE sheet) go on without a gap; the element that played the
// song before sounds its last samples, then is the spare. Not for a song looping, the sleep timer
// stopping at this song's end, a song that would not start at its start (resumed), a shuffled queue
// starting a new round (shuffled again), while this tab controls another device, or with the
// setting off: the next song then loads as before, once this one ended.
const AHEAD_S = 30;
let lead = 0.01; // seconds a start takes here, learned
let aheadFailed = null; // the queue item whose loading ahead failed while this song plays: not tried again

// wantAhead is the song to load ahead, and whether it is the queue starting over; null for none.
function wantAhead() {
  const s = player.get(), cur = s.queue[s.index];
  if (!s.gapless || remote !== null || !cur || cur.qid !== warm || onward !== null || probe || cut || deferred) return null;
  if (s.repeat === 'one' || (s.sleep && s.sleep.endOfTrack)) return null;
  let item = s.queue[s.index + 1], again = false;
  if (!item && s.repeat === 'all' && !s.shuffle && !s.radio) [item, again] = [s.queue[0], true];
  if (!item || item.resumeMs != null || (!again && s.resume[kindOf(item)] === 'resume')) return null;
  return { item, again };
}
const still = (a, w) => !!w && a.item.qid === w.item.qid && a.again === w.again && a.q === liteQ();

// considerAhead loads the next song ahead once the one playing is near its end, and lets go of one
// no longer next (the queue, the modes or lite mode changed).
function considerAhead() {
  const w = wantAhead();
  if (ahead && !still(ahead, w)) dropAhead();
  if (!w || ahead || retiring || audio.paused || w.item.qid === aheadFailed || !(lengthOf(audio, current()) - audio.currentTime <= AHEAD_S)) return;
  const q = liteQ();
  const a = ahead = { item: w.item, again: w.again, q, play: q ? uuid() : '', armed: false, timer: 0 };
  spare.oncanplay = () => ahead === a && arm();
  spare.onerror = () => { // it loads once this one ended, as before
    if (ahead !== a) return;
    aheadFailed = a.item.qid;
    dropAhead();
  };
  applyVolume(); // its own balance
  spare.src = playURL(w.item.assetId, q, a.play, growing(q, 0)) + (q ? '&' : '?') + 'pre=1';
  if (q) askLite();
  told = preloadPath(w.item, q); // its stream made it the server's preload
  prefetchNext();
}

// arm sets the start of the song loaded ahead, once it can play and this one has less than a second
// and a half to go: a timer wakes a moment before the end, reads where the song is again, and starts
// the next one lead early.
function arm() {
  const a = ahead;
  if (!a || a.armed || spare.readyState < 3 || audio.paused) return;
  const left = lengthOf(audio, current()) - audio.currentTime;
  if (!(left < 1.5)) return;
  a.armed = true;
  a.timer = setTimeout(() => {
    if (ahead !== a || audio.paused) return;
    const rest = lengthOf(audio, current()) - audio.currentTime;
    a.timer = setTimeout(() => ahead === a && !audio.paused && handoff(false, true), Math.max(0, (rest - lead) * 1000));
  }, Math.max(0, (left - 0.3) * 1000));
}
// disarm: paused, or sought, the start is set again as the song goes on.
function disarm() {
  if (!ahead || !ahead.armed) return;
  clearTimeout(ahead.timer);
  ahead.armed = false;
}

// handoff makes the song loaded ahead the one playing: started, the elements change places, and
// what goes with a new song is done (load). cut: the song playing stops now (a skip), rather than
// sounding its last samples; timed: started by the timer, a start lead is learned from. It is false
// when the song loaded ahead is not the one next any more.
function handoff(cut = false, timed = false) {
  const a = ahead, w = wantAhead();
  if (!a) return false;
  if (!still(a, w)) {
    dropAhead();
    return false;
  }
  ahead = null;
  clearTimeout(a.timer);
  const old = audio, next = spare, oldLength = lengthOf(old, current());
  const endAt = performance.now() + Math.max(0, oldLength - old.currentTime) * 1000;
  wake();
  next.play().catch(refused);
  // The song leaving: at its end, or skipped. Its last moments are heard time too, as the updates
  // up to its end would have counted them.
  if (session && !old.paused) heard(cut ? old.currentTime : oldLength);
  report(!cut);
  session = null;
  next.oncanplay = next.onerror = null;
  unlisten(old);
  listen(next);
  audio = next;
  spare = old;
  attach(audio, elements, applyVolume, near, fresh);
  retire(old, cut, oldLength);
  load(w.again ? 0 : player.get().index + 1, true, w.again, false, a);
  post(`/stream/${a.item.assetId}/play`).catch(() => {});
  if (timed) learnLead(next, endAt);
  return true;
}

// learnLead learns how long a start takes here from one just made, which the song before ended at
// endAt: where the new song is a moment after it started says when it started.
function learnLead(el, endAt) {
  let seen = 0;
  const check = () => {
    if (++seen < 2) return; // the first update comes as it starts
    el.removeEventListener('timeupdate', check);
    if (audio !== el || el.paused || el.currentTime > 2) return;
    const late = (performance.now() - el.currentTime * 1000 - endAt) / 1000; // > 0: a gap, < 0: both sounded
    lead = Math.min(Math.max(lead + late / 2, 0), 0.2);
  };
  el.addEventListener('timeupdate', check);
}

// retire lets the element that played the song before sound its last samples (or stops it: cut),
// then empties it for the next song to load ahead in. length is how long that song lasts.
function retire(el, cut, length) {
  retiring = el;
  let timer = 0;
  const done = () => {
    clearTimeout(timer);
    el.onended = null;
    if (retiring !== el) return;
    retiring = null;
    el.pause();
    el.removeAttribute('src');
    el.load();
    considerAhead();
  };
  if (cut || el.paused || el.ended) return done();
  el.onended = done;
  timer = setTimeout(done, Math.max(0, length - el.currentTime) * 1000 + 1000);
}

// dropAhead lets go of the song loaded ahead: its download stops.
function dropAhead() {
  const a = ahead;
  if (!a) return;
  ahead = null;
  clearTimeout(a.timer);
  spare.oncanplay = spare.onerror = null;
  spare.removeAttribute('src');
  spare.load();
  prefetchNext(); // the server lets go of it too, unless it is preloaded anyway
}

// quietSpare stops what the spare element does: a song loaded ahead, or the last samples of the one before.
function quietSpare() {
  dropAhead();
  const el = retiring;
  if (!el) return;
  retiring = null;
  el.onended = null;
  el.pause();
  el.removeAttribute('src');
  el.load();
}

on('timeupdate', () => {
  considerAhead();
  arm();
});
on('seeking', disarm);
on('pause', disarm);
player.subscribe(considerAhead);

// Lock screen, notification and headset controls.
function updateMediaSession(item) {
  if (!('mediaSession' in navigator)) return;
  const art = item.coverId ? [96, 256, 512].map((n) => ({ src: coverURL(item.coverId, n), sizes: `${n}x${n}`, type: 'image/jpeg' })) : [];
  navigator.mediaSession.metadata = new MediaMetadata({ title: item.title, artist: item.artist, album: item.album || '', artwork: art });
  playbackState(audio.paused ? 'paused' : 'playing');
}

// The system is told whether something plays and where (review #170), so a lock screen shows the
// progress and its buttons do what they say.
function playbackState(state) {
  if ('mediaSession' in navigator) navigator.mediaSession.playbackState = current() ? state : 'none';
  positionState();
}
function positionState() {
  const ms = 'mediaSession' in navigator && navigator.mediaSession;
  const d = lengthOf(audio, current());
  if (!ms || !ms.setPositionState || !(d > 0)) return;
  try {
    ms.setPositionState({ duration: d, playbackRate: audio.playbackRate || 1, position: Math.min(Math.max(audio.currentTime, 0), d) });
  } catch { /* a value the platform refuses */ }
}

if ('mediaSession' in navigator) {
  const ms = navigator.mediaSession;
  const step = seekBy;
  const actions = [
    ['play', resume], ['pause', pause], ['previoustrack', prev], ['nexttrack', next],
    ['seekto', (d) => seek(d.seekTime)],
    ['seekbackward', (d) => step(-(d.seekOffset || 10))],
    ['seekforward', (d) => step(d.seekOffset || (current() && current().kind === 'spoken' ? 30 : 10))],
  ];
  for (const [action, f] of actions) {
    try {
      ms.setActionHandler(action, f);
    } catch { /* not supported */ }
  }
}
