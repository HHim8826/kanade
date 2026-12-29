import { get, post } from './api.js';
import { words } from './i18n.js';
import { createStore } from './store.js';

// ---- sound effects: the equalizer, and the volume balance (reviews #139, #136) ----
// Kept per device, for its own headphones or speakers. The audio element plays as it is — the
// browser's own way, with the phone's sound settings — unless the equalizer has a curve to apply (on,
// and not flat): only then does its sound go through Web Audio, in a graph made for playback
// (latencyHint 'playback'; on Android the low-latency path leaves the system's sound effects out).
// An element that fed a graph cannot leave it, so going back to its own sound takes a fresh element
// where the old one was (the player's fresh), and the graph is closed. In the graph the volume, mute,
// the sleep timer's fade and the balance are applied by a gain of its own (Safari ignores an
// element's volume there), then a pre-gain takes back the curve's largest boost (the bands added up
// as they overlap) before the bands, so nothing clips.

const KEY = 'kanade.effects';
export const BANDS = [31, 62, 125, 250, 500, 1000, 2000, 4000, 8000, 16000];
export const MAX_DB = 12;
// Built-in curves (dB per band).
export const PRESETS = words([
  ['flat', '平直', [0, 0, 0, 0, 0, 0, 0, 0, 0, 0]],
  ['bass', '低音增強', [6, 5, 4, 2, 0, 0, 0, 0, 0, 0]],
  ['vocal', '人聲', [-2, -2, -1, 0, 2, 4, 4, 2, 0, -1]],
  ['treble', '高音增強', [0, 0, 0, 0, 0, 0, 1, 3, 5, 6]],
  ['soft', '柔和', [0, 0, 0, 0, 0, 0, -1, -2, -3, -4]],
  ['loud', '響度', [4, 3, 1, 0, -1, -1, 0, 1, 3, 4]],
]);

// Loudness the volume balance brings every song to (LUFS): ReplayGain's, or louder.
export const TARGETS = words([[-18, '標準（−18 LUFS）'], [-14, '較大聲（−14 LUFS）']]);

const clamp = (v, lo, hi) => Math.min(Math.max(v, lo), hi);
const curve = (g) => (Array.isArray(g) && g.length === BANDS.length && g.every((x) => typeof x === 'number' && isFinite(x))
  ? g.map((x) => clamp(Math.round(x * 2) / 2, -MAX_DB, MAX_DB)) : null);

function load() {
  let p = {};
  try {
    p = JSON.parse(localStorage.getItem(KEY) || '{}') || {};
  } catch { /* storage blocked: defaults */ }
  const customs = {};
  for (const [name, g] of Object.entries(p.customs || {})) {
    if (curve(g)) customs[name] = curve(g);
  }
  return {
    eq: p.eq === true,
    preset: typeof p.preset === 'string' ? p.preset : 'flat', // a built-in key, 'custom:<name>', or '' (changed by hand)
    gains: curve(p.gains) || PRESETS[0][2].slice(),
    customs,
    balance: ['track', 'album'].includes(p.balance) ? p.balance : 'off',
    target: TARGETS.some(([t]) => t === p.target) ? p.target : TARGETS[0][0],
  };
}

// effects holds the settings, and whether this browser can apply them (unsupported) or the graph
// is stopped (suspended: it waits for a tap or a key to sound).
export const effects = createStore({ ...load(), unsupported: false, suspended: false });

export function setEffects(patch) {
  effects.set(patch);
  const { eq, preset, gains, customs, balance, target } = effects.get();
  try {
    localStorage.setItem(KEY, JSON.stringify({ eq, preset, gains, customs, balance, target }));
  } catch { /* this page only */ }
  applied('balance' in patch || 'target' in patch);
  if (('balance' in patch || 'target' in patch) && balance !== 'off') scanWhenOn();
}

// applied puts the settings as they are now into effect; loudness: the balance's too.
function applied(loudness) {
  settle();
  if (!loudness) return;
  held = null; // a choice made now applies now
  learn(around());
  reapply();
}

// Settings changed in another tab are this browser's: kept here too, or the next change made in this
// tab would write the old ones back, a curve saved there among them.
addEventListener('storage', (e) => {
  if (e.key !== KEY) return;
  const was = effects.get(), now = load();
  effects.set(now);
  applied(now.balance !== was.balance || now.target !== was.target);
});

// scanWhenOn has the server measure the library by itself once the balance is on (review #155):
// unless someone turned that off there, it is turned on (and starts) the first time.
let scanAsked = false;
function scanWhenOn() {
  if (scanAsked) return;
  scanAsked = true;
  get('/loudness/scan').then((st) => {
    if (st.available && st.auto === '') return post('/loudness/scan', { auto: true });
  }).catch(() => { scanAsked = false; });
}

// headroom is the curve's largest band.
export const headroom = (gains) => Math.max(0, ...gains);
const flat = (gains) => gains.every((g) => g === 0);
// wanted: the equalizer has something to do.
const wanted = () => {
  const { eq, gains, unsupported } = effects.get();
  return eq && !flat(gains) && !unsupported;
};

// element is the player's element playing; elements, every element it has: that one, and the one the
// next song loads in ahead (gapless playback), each with a volume of its own.
let element = null, elements = () => [], reapply = () => {}, around = () => [], renew = null;
// wants holds the volume last asked for each element (output's), which a new graph starts it at
// (review #140).
const wants = new WeakMap();
const level = (el) => {
  const w = wants.get(el) || wants.get(element) || { level: 1, muted: false, gain: 1 };
  return w.muted ? 0 : w.level * w.gain;
};
// The graph, while the equalizer has a curve: each element's source → its gain (volume) → pre →
// bands → speakers.
let ctx = null, pre = null, filters = [];
const feeds = new Map(); // element -> its gain in the graph

// attach gives the player's audio element playing, all its elements, how to apply its volume again
// (once the graph takes the volume over, or gives it back, or a song's loudness is known), the
// queue's songs around the one playing, and how to go on with fresh elements.
export function attach(audio, all, apply, near, fresh) {
  element = audio;
  elements = all;
  reapply = apply;
  around = near;
  renew = fresh;
  if (ctx) {
    try {
      for (const el of elements()) feed(ctx, el);
    } catch (e) { // an element that would not join it plays without the effects: start again fresh
      console.warn('sound effects unavailable', e);
      effects.set({ unsupported: true });
      teardown();
    }
  }
}

// feed sends an element's sound through the graph c, at its volume from the first sample.
function feed(c, el) {
  if (feeds.has(el)) return;
  const src = c.createMediaElementSource(el);
  const g = c.createGain();
  g.gain.value = level(el);
  src.connect(g).connect(pre);
  feeds.set(el, g);
  el.volume = 1;
  el.muted = false;
}

function build() {
  if (ctx || !element) return !!ctx;
  const AC = window.AudioContext || window.webkitAudioContext;
  if (!AC) {
    effects.set({ unsupported: true });
    return false;
  }
  let c;
  try {
    c = new AC({ latencyHint: 'playback' });
    pre = c.createGain();
    filters = BANDS.map((f) => {
      const b = c.createBiquadFilter();
      b.type = 'peaking';
      b.frequency.value = f;
      b.Q.value = Q;
      return b;
    });
    [pre, ...filters, c.destination].reduce((a, b) => (a.connect(b), b));
    for (const el of elements()) feed(c, el);
  } catch (e) {
    console.warn('sound effects unavailable', e);
    const fed = feeds.size > 0; // an element that joined it cannot leave: the player starts again fresh
    feeds.clear();
    if (c) c.close().catch(() => {});
    pre = null;
    filters = [];
    effects.set({ unsupported: true });
    if (fed && renew) renew();
    return false;
  }
  ctx = c;
  ctx.onstatechange = () => effects.set({ suspended: !!ctx && ctx.state !== 'running' && !element.paused });
  tune(true);
  reapply(); // the volume moves into the graph
  wake();
  return true;
}

// teardown closes the graph: the song goes on in a fresh element, with its own sound.
function teardown() {
  if (!ctx) return;
  const c = ctx;
  ctx = pre = null;
  filters = [];
  feeds.clear();
  effects.set({ suspended: false });
  if (renew) renew(); // applies the volume there, on the element again
  c.close().catch(() => {});
}

// settle builds or closes the graph as the settings need it, and sets the curve.
function settle() {
  if (wanted()) {
    if (!ctx) build();
    tune();
  } else {
    teardown();
  }
}

// tune sets the curve, gliding to it so a change makes no click (at once when the graph is new).
function tune(now = false) {
  if (!ctx) return;
  const { gains } = effects.get();
  const at = ctx.currentTime, set = (p, v) => (now ? (p.value = v) : p.setTargetAtTime(v, at, 0.03));
  filters.forEach((f, i) => set(f.gain, gains[i]));
  set(pre.gain, 10 ** (-boostOf(gains) / 20));
}

const Q = 1.41; // about an octave each
let probe = null; // an offline context the curve's response is worked out on

// boostOf is the most the curve raises any frequency, the bands added up as they overlap, from the
// filters' own response.
function boostOf(gains) {
  if (flat(gains)) return 0;
  try {
    probe = probe || new OfflineAudioContext(1, 1, 48000);
  } catch {
    return headroom(gains);
  }
  const n = 256, hz = new Float32Array(n), mag = new Float32Array(n), phase = new Float32Array(n), total = new Float32Array(n);
  for (let i = 0; i < n; i++) hz[i] = 20 * 1000 ** (i / (n - 1)); // 20 Hz to 20 kHz
  BANDS.forEach((f, b) => {
    const filter = probe.createBiquadFilter();
    filter.type = 'peaking';
    filter.frequency.value = f;
    filter.Q.value = Q;
    filter.gain.value = gains[b];
    filter.getFrequencyResponse(hz, mag, phase);
    for (let i = 0; i < n; i++) total[i] += 20 * Math.log10(mag[i]);
  });
  return Math.max(0, ...total);
}

// The boost a curve is taken back by, to show.
export const boost = (gains) => Math.round(boostOf(gains) * 10) / 10;

// wake gets the graph ready before playing: built if the equalizer has a curve, running again if the
// browser stopped it. Called on every play; a play the listener asked for (a tap, a key) lets the
// browser start it.
export function wake() {
  if (wanted() && !ctx) build();
  if (ctx && ctx.state !== 'running') ctx.resume().catch(() => {});
}

// output applies the volume to an element (the one playing unless said): level (the volume chosen,
// faded by the sleep timer), muted, and gain (the balance, linear; it can raise the level only
// through the graph, else up to the element's 1).
export function output(volume, muted, gain = 1, el = element) {
  if (!el) return;
  wants.set(el, { level: volume, muted, gain });
  const g = feeds.get(el);
  if (!g) {
    el.volume = clamp(volume * Math.min(gain, 1), 0, 1);
    el.muted = muted;
    return;
  }
  el.volume = 1;
  el.muted = false;
  g.gain.setTargetAtTime(level(el), ctx.currentTime, 0.015);
}

// A graph the browser stopped while something plays is started again by the next tap or key.
for (const ev of ['pointerdown', 'keydown']) {
  addEventListener(ev, () => {
    if (ctx && ctx.state !== 'running' && element && !element.paused) ctx.resume().catch(() => {});
  }, true);
}

// presetOf names the preset a curve matches (built-in or saved), '' when it matches none.
export function presetOf(gains, customs) {
  const same = (g) => g.every((x, i) => x === gains[i]);
  const built = PRESETS.find(([, , g]) => same(g));
  if (built) return built[0];
  const name = Object.keys(customs).find((n) => same(customs[n]));
  return name ? 'custom:' + name : '';
}

// ---- the volume balance (review #136) ----
// Every song (with 'album', every album) brought to the target loudness: the target less how loud
// the server measured it, never so far up that its peaks pass −1 dBFS. Through the graph a quiet
// song is raised too; without it only the louder ones are brought down (an element's volume stops at
// 1). A song not measured yet is taken to be as loud as the library's median.

const ASK_AGAIN = 5 * 60_000; // a song or album not (wholly) measured is asked about again after this (a scan may be on it)
const known = { assets: new Map(), albums: new Map(), median: null }; // id -> { v: loudness or null, t }
const asking = { assets: new Set(), albums: new Set() };

// An album some of whose songs are not measured yet is asked about again too (review #143).
const unsure = (v) => v === null || (v.songs !== undefined && v.measured < v.songs);
const stale = (map, id) => {
  const k = map.get(id);
  return !k || (unsure(k.v) && Date.now() - k.t > ASK_AGAIN);
};

// forgetAlbums drops what is known of albums: the library changed (a merge, a split, songs added or
// taken out), and an album's loudness is its songs' (review #143).
export function forgetAlbums() {
  known.albums.clear();
}

// learn asks the server how loud the songs (and their albums) are, those it was not asked about;
// the volume is applied again once it answers.
export function learn(items) {
  const { balance } = effects.get();
  if (balance === 'off') return;
  const pick = (kind, key) => [...new Set(items.map((q) => q && q[key]))].filter((id) => id > 0 && !asking[kind].has(id) && stale(known[kind], id));
  const assets = pick('assets', 'assetId'), albums = balance === 'album' ? pick('albums', 'albumId') : [];
  if (!assets.length && !albums.length && known.median !== null) return;
  assets.forEach((id) => asking.assets.add(id));
  albums.forEach((id) => asking.albums.add(id));
  get(`/loudness?assets=${assets.join(',')}&albums=${albums.join(',')}`).then((r) => {
    const t = Date.now();
    assets.forEach((id) => known.assets.set(id, { v: r.assets[id] || null, t }));
    albums.forEach((id) => known.albums.set(id, { v: r.albums[id] || null, t }));
    known.median = r.median ?? null;
    reapply();
  }, () => {}).finally(() => {
    assets.forEach((id) => asking.assets.delete(id));
    albums.forEach((id) => asking.albums.delete(id));
  });
}

// balanceGain is the linear gain that brings item to the target loudness (1 with the balance off,
// or with nothing known yet). Once the song playing has a gain from its own measurement, it keeps
// it until another song: an album measured further meanwhile changes the next one, not this one
// halfway (review #143).
let held = null; // { item, gain }
export function balanceGain(item) {
  const { balance } = effects.get();
  if (balance === 'off' || !item) return 1;
  if (held && held.item === item) return held.gain;
  const { gain, measured } = gainOf(item);
  held = measured ? { item, gain } : null; // a guess (the median) gives way to the measurement
  return gain;
}

// nextGain is the gain of a song loaded ahead to play next (gapless playback): the song playing
// keeps its own held.
export function nextGain(item) {
  const { balance } = effects.get();
  if (balance === 'off' || !item) return 1;
  return held && held.item === item ? held.gain : gainOf(item).gain;
}

// balanceDb is how far the balance moves a song (or album) of loudness l, in dB: to the target,
// its peaks staying under −1 dBFS.
export const balanceDb = (l, target) => Math.min(target - l.lufs, -1 - l.peak);

function gainOf(item) {
  const { balance, target } = effects.get();
  const album = balance === 'album' && item.albumId ? known.albums.get(item.albumId) : null;
  const own = known.assets.get(item.assetId);
  const l = (album && album.v) || (own && own.v);
  const lufs = l ? l.lufs : known.median;
  if (lufs === null || lufs === undefined) return { gain: 1, measured: false };
  const db = l ? balanceDb(l, target) : target - lufs;
  return { gain: 10 ** (db / 20), measured: !!l };
}

// The balance was on before this page: the server measures the library by itself.
if (effects.get().balance !== 'off') setTimeout(scanWhenOn, 3000);
