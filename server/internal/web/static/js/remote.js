import { ApiError, post } from './api.js';
import { tr, words } from './i18n.js';
import * as P from './player.js';
import { connected, device, deviceName, tab } from './presence.js';
import { go } from './router.js';
import { createStore } from './store.js';
import { toast } from './ui.js';
import { checkUpdate } from './update.js';

// The account's other devices (review #138). Each tab keeps an event stream open: down it come the
// devices as they change, the commands other tabs send this one, and the answers to its own. A
// device can take another's playback over ("continue here": views/remote.js asks for its snapshot,
// plays it, then has it pause), or control it: while this tab controls another, what is asked of
// the player here is sent there (player.js's remote hook), and the player bar shows that device as
// it last told, never what was only asked of it.

// devices is the account's players as the server last listed them (list), when (at, this clock),
// and whether the stream is open.
export const devices = createStore({ list: [], at: 0, connected: false });
// control is the player this tab controls (target), its device's name, and the commands not yet
// answered (busy).
export const control = createStore({ target: null, name: '', busy: 0 });

export class RemoteError extends Error {
  constructor(code) {
    super(code);
    this.code = code;
  }
}

const reasons = words({
  offline: '「{name}」目前沒有連線',
  timeout: '「{name}」沒有回應',
  blocked: '「{name}」的瀏覽器要先在那台裝置上點一下頁面才能播放',
  stale: '「{name}」的佇列已經變了',
  changed: '「{name}」播放的內容已經變了',
  empty: '「{name}」沒有在播放',
  none: '「{name}」沒有找到可以播放的歌',
  bad: '「{name}」看不懂這個要求',
  failed: '「{name}」沒能完成',
});

// whyNot says why the device called name did not do what it was asked.
export const whyNot = (e, name) => (e instanceof RemoteError ? (reasons[e.code] || reasons.failed).replace('{name}', () => name) : e.message);

// ---- the stream ----

let source = null;
let on = false;
let again = 0, wait = 1000;
let offset = 0; // the server's clock less this one (ms)
let lastSeq = 0; // the last command carried out

export function startRemote() {
  if (on) return;
  on = true;
  connect();
}

// stopRemote closes the stream: logged out.
export function stopRemote() {
  on = false;
  clearTimeout(again);
  if (source) source.close();
  source = null;
  endControl();
  devices.set({ list: [], at: 0, connected: false });
}

function connect() {
  if (!on || source) return;
  const es = source = new EventSource(`/api/v1/players/${tab}/events?device=${device}&name=${encodeURIComponent(deviceName())}`);
  es.addEventListener('hello', (e) => {
    offset = JSON.parse(e.data).now - Date.now();
    wait = 1000;
    devices.set({ connected: true });
    checkUpdate(); // back after a restart, which an update does
    connected();
  });
  es.addEventListener('players', (e) => devices.set({ list: JSON.parse(e.data), at: Date.now() }));
  es.addEventListener('command', (e) => {
    used = true;
    run(JSON.parse(e.data));
  });
  es.addEventListener('ack', (e) => answered(JSON.parse(e.data)));
  es.onerror = () => {
    devices.set({ connected: false });
    if (es.readyState !== EventSource.CLOSED) return; // the browser tries again by itself
    // Refused (logged out, say): tried again a while later, while still logged in.
    es.close();
    if (source === es) source = null;
    clearTimeout(again);
    again = setTimeout(connect, wait);
    wait = Math.min(wait * 2, 60_000);
  };
}

// Without HTTP/2 (the server's own address, no proxy before it) a browser has six connections to a
// site for all its tabs, and each tab's stream holds one: a seventh tab would load nothing. So with
// more than a few open, those out of view that never played let theirs go until they are looked at
// again, but for two, which other devices still reach. One that played, or was asked something by
// another device, is one that may be controlled from there now: it stays.
const KEPT = 2;
let used = false;
P.player.subscribe((s) => { if (s.playing) used = true; });
const few = location.protocol === 'http:' || performance.getEntriesByType('navigation')[0]?.nextHopProtocol === 'http/1.1';
let restTimer = 0;
function considerRest() {
  if (!on || !few) return;
  if (document.visibilityState === 'visible') return connect();
  if (!restTimer) restTimer = setTimeout(() => {
    restTimer = 0;
    const tabs = devices.get().list.filter((d) => d.device === device && d.online && d.player).map((d) => d.player).sort();
    if (!source || document.visibilityState === 'visible' || used || control.get().target || tabs.indexOf(tab) < KEPT) return;
    source.close();
    source = null;
    devices.set({ connected: false });
  }, 3000);
}
document.addEventListener('visibilitychange', considerRest);
devices.subscribe(() => document.visibilityState === 'hidden' && considerRest());

// ---- asking another device ----

const waiting = new Map(); // command ID -> what to do with its answer
const early = new Map(); // answers that came before the command's ID did

// send asks player target to do op; it is what the answer carries once done there, or fails with
// why (a RemoteError: offline, timeout, or the target's reason).
export async function send(target, op, args) {
  let r;
  try {
    r = await post(`/players/${target}/commands`, { from: tab, op, args });
  } catch (e) {
    throw e instanceof ApiError && e.status === 409 ? new RemoteError('offline') : e;
  }
  return new Promise((resolve, reject) => {
    const done = (a) => (a.ok ? resolve(a.data) : reject(new RemoteError(a.error || 'failed')));
    if (early.has(r.id)) {
      done(early.get(r.id));
      early.delete(r.id);
      return;
    }
    const timer = setTimeout(() => {
      waiting.delete(r.id);
      reject(new RemoteError('timeout'));
    }, 11_000);
    waiting.set(r.id, { done, timer });
  });
}

function answered(a) {
  const w = waiting.get(a.id);
  if (!w) {
    early.set(a.id, a);
    setTimeout(() => early.delete(a.id), 15_000);
    return;
  }
  waiting.delete(a.id);
  clearTimeout(w.timer);
  w.done(a);
}

// ---- asked by another device ----

let executing = false; // carrying out a command: the player here, past the remote hook
function local(f) {
  executing = true;
  try {
    return f();
  } finally {
    executing = false;
  }
}
const fail = (code) => {
  throw new RemoteError(code);
};

// started waits a few seconds for this tab to play: refused by the browser (it wants a click
// here first), it says so; still loading, it is taken as playing.
function started() {
  return new Promise((resolve, reject) => {
    const settled = (s) => s.blocked || (s.playing && !s.buffering);
    const end = (s) => (s.blocked ? reject(new RemoteError('blocked', reasons.blocked)) : resolve());
    if (settled(P.player.get())) return end(P.player.get());
    const unsubscribe = P.player.subscribe((s) => {
      if (!settled(s)) return;
      unsubscribe();
      clearTimeout(timer);
      end(s);
    });
    const timer = setTimeout(() => {
      unsubscribe();
      resolve();
    }, 4000);
  });
}
const playing = () => {
  P.player.set({ blocked: false });
  return started();
};

// clean keeps the songs of a list sent here (as queue entries: this queue numbers them anew).
function clean(items) {
  const list = Array.isArray(items) ? items.filter((it) => it && typeof it === 'object' && Number(it.assetId) > 0).slice(0, 1000) : [];
  if (!list.length) fail('bad');
  return list.map(({ qid, auto, ...it }) => it);
}

const ops = {
  toggle: async () => {
    const was = P.player.get().playing;
    local(P.toggle);
    if (!was && P.current()) await playing();
  },
  play: async () => {
    if (!P.current()) fail('empty');
    local(P.resume);
    await playing();
  },
  pause: () => local(P.pause),
  next: () => { local(P.next); },
  prev: () => local(P.prev),
  seek: ({ sec }) => {
    if (!(Number(sec) >= 0)) fail('bad');
    local(() => P.seek(Number(sec)));
  },
  seekBy: ({ by }) => {
    if (!Number.isFinite(Number(by))) fail('bad');
    local(() => P.seekBy(Number(by)));
  },
  volume: ({ v }) => local(() => P.setVolume(Number(v) || 0)),
  volumeBy: ({ up }) => local(() => P.nudgeVolume(!!up)),
  mute: ({ on: muted }) => {
    if (!!P.player.get().muted !== !!muted) local(P.toggleMute);
  },
  mode: ({ mode }) => {
    if (!P.MODES.includes(mode)) fail('bad');
    local(() => P.setMode(mode));
  },
  jump: async ({ qid }) => {
    const i = P.player.get().queue.findIndex((q) => q.qid === qid);
    if (i < 0) fail('stale');
    local(() => P.playAt(i));
    await playing();
  },
  enqueue: ({ items }) => local(() => P.enqueue(clean(items))),
  playNext: ({ items }) => local(() => P.playNext(clean(items))),
  playQueue: async ({ items, index, autoplay }) => { // autoplay false: only queued, paused (review #320)
    const list = clean(items);
    local(() => P.playQueue(list, Math.min(Math.max(Math.floor(Number(index)) || 0, 0), list.length - 1), autoplay !== false));
    if (autoplay !== false) await playing();
  },
  // The whole library or a smart playlist played on and on: picked here, as it goes (review #204).
  shuffle: async ({ kind }) => {
    if (!(await local(() => P.playLibraryShuffle(kind === 'spoken' ? 'spoken' : 'music')))) fail('none');
    await playing();
  },
  smart: async ({ id, name }) => {
    if (!(Number(id) > 0)) fail('bad');
    if (!(await local(() => P.playSmart(Number(id), String(name || ''))))) fail('none');
    await playing();
  },
  // An album at random, picked here too (review #312): a pause here while it is picked holds it.
  album: async () => {
    const a = await local(() => P.randomAlbum()).catch((e) => fail(e.status === 404 ? 'none' : 'failed'));
    if (!a) fail('stale');
    if (!a.held) await playing();
    return a;
  },
  snapshot: () => P.snapshot(),
  // release pauses this tab for the device that took its playback over: only while it still plays
  // the queue taken (nothing else played here since) at the song taken or the one after. Its sleep
  // timer ends with it: the other device asked whether to take it.
  release: ({ gen, qids }) => {
    const cur = P.current();
    if (P.generation() !== gen || !cur || !Array.isArray(qids) || !qids.includes(cur.qid)) fail('changed');
    local(P.pause);
    if (P.player.get().sleep) P.cancelSleep();
  },
};

async function run(cmd) {
  if (cmd.seq <= lastSeq) return;
  lastSeq = cmd.seq;
  // Late (from a tab woken in the background, say): its sender gave up on it, and it is not done.
  if (Date.now() + offset > cmd.expires) return;
  let ok = true, error = '', data = null;
  try {
    if (!Object.hasOwn(ops, cmd.op)) fail('bad');
    data = (await ops[cmd.op](cmd.args || {})) ?? null;
  } catch (e) {
    ok = false;
    error = e.code || 'failed';
  }
  post(`/players/${tab}/acks`, { seq: cmd.seq, ok, error, data }).catch(() => {});
}

// ---- controlling another device ----

// target is the device this tab controls, as last listed (null: none, or not listed now).
export function target() {
  const t = control.get().target;
  return (t && devices.get().list.find((d) => d.player === t)) || null;
}

// controlDevice controls device d from here: this tab pauses, one device playing at a time.
export function controlDevice(d) {
  if (!d || !d.player || d.player === tab) return;
  local(P.pause);
  dropVolume();
  const same = control.get().target === d.player;
  control.set({ target: d.player, name: d.device_name || tr('另一台裝置'), busy: 0 });
  // One of its own each time: what was asked to play on the device controlled before is not this one's
  // (review #320).
  if (!same) P.setRemote({ ask: route, playing: () => target()?.state === 'playing' });
  P.player.set({ nowPlayingOpen: false });
}

export function endControl() {
  dropVolume();
  if (!control.get().target) return;
  P.setRemote(null);
  control.set({ target: null, name: '', busy: 0 });
}

// Something starting to play here (asked by a third device, say) ends the control: the player bar
// shows, and its buttons work, what plays (review #204).
let wasPlaying = false;
P.player.subscribe((s) => {
  if (s.playing && !wasPlaying && control.get().target) {
    toast(tr('這裡開始播放了，已結束控制「{name}」', { name: control.get().name }));
    endControl();
  }
  wasPlaying = s.playing;
});

// command sends the device controlled op, saying when it is done (said) or why not.
export function command(op, args, said) {
  const { target: to, name } = control.get();
  if (!to) return Promise.resolve();
  control.set((c) => ({ busy: c.busy + 1 }));
  return send(to, op, args).then(
    (data) => {
      if (said) toast(said);
      return data;
    },
    (e) => {
      toast(whyNot(e, name), 'error');
      throw e;
    },
  ).finally(() => control.set((c) => ({ busy: Math.max(0, c.busy - 1) })));
}
const quietly = (p) => p.catch(() => {});

// around keeps at most 500 songs of a list, around the one at index.
function around(items, index) {
  const start = Math.max(0, Math.min(index - 100, items.length - 500));
  return { items: items.slice(start, start + 500), index: index - start };
}

// A volume dragged is sent a few times a second, its latest value; it is for the device it was
// dragged for, and not sent once another is controlled (review #206).
let volumeTimer = 0, volumeTo = 0;
function dropVolume() {
  clearTimeout(volumeTimer);
  volumeTimer = 0;
}

// route sends what is asked of the player here to the device controlled (player.js's remote hook).
function route(op, args = {}) {
  if (executing || !control.get().target) return false;
  const d = target(), name = control.get().name;
  switch (op) {
    case 'toggle': // what the button shows is meant: that device may have been paused there since
      quietly(command(d && d.state === 'playing' ? 'pause' : 'play'));
      break;
    case 'toggleShuffle':
    case 'cycleRepeat': {
      const m = P.parseMode(d && d.mode);
      const mode = op === 'toggleShuffle' ? P.modeOf(!m.shuffle, m.repeat) : P.modeOf(m.shuffle, P.REPEATS[(P.REPEATS.indexOf(m.repeat) + 1) % P.REPEATS.length]);
      quietly(command('mode', { mode }));
      break;
    }
    case 'mute':
      quietly(command('mute', { on: !(d && d.muted) }));
      break;
    case 'volume':
      volumeTo = args.v;
      if (!volumeTimer) volumeTimer = setTimeout(() => { volumeTimer = 0; quietly(command('volume', { v: volumeTo })); }, 200);
      break;
    case 'playQueue':
      quietly(command('playQueue', { ...around(args.items, args.index), autoplay: args.autoplay !== false },
        args.autoplay === false ? tr('「{name}」已排入 {n} 首，按播放開始', { name, n: args.items.length }) : ''));
      break;
    case 'album':
      quietly(command('album', {}).then((a) => a && toast(a.held ? tr('「{name}」已排入「{title}」，按播放開始', { name, title: a.title }) : tr('「{name}」正在播放：{title}', { name, title: a.title }),
        'info', { label: tr('前往專輯'), onClick: () => go('album/' + a.id) })));
      break;
    case 'enqueue':
    case 'playNext': {
      const n = args.items.length, first = args.items[0].title;
      quietly(command(op, { items: args.items.slice(0, 500) }, op === 'enqueue'
        ? (n > 1 ? tr('已將 {n} 首加入「{name}」的佇列', { n, name }) : tr('已加入「{name}」的佇列：{first}', { name, first }))
        : (n > 1 ? tr('「{name}」接下來播放 {n} 首', { name, n }) : tr('「{name}」下一首播放：{first}', { name, first }))));
      break;
    }
    default:
      quietly(command(op, args));
  }
  return true;
}

// positionOf is where device d is in its song now (ms), from where it last said it was.
export function positionOf(d, now = Date.now()) {
  if (!d) return 0;
  let p = d.position_ms || 0;
  if (d.state === 'playing') p += now - devices.get().at;
  return d.duration_ms ? Math.min(p, d.duration_ms) : p;
}
