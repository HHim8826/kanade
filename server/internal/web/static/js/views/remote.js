import { useEffect, useRef, useState } from '../../vendor/hooks.module.js';
import { api, get } from '../api.js';
import { tr, words } from '../i18n.js';
import {
  adopt, cycleRepeat, fromEntry, generation, next, parseMode, player, playQueue, prev, seek, setVolume, toggle, toggleMute, toggleShuffle,
} from '../player.js';
import { device, deviceName, tab } from '../presence.js';
import { command, control, controlDevice, devices, endControl, positionOf, send, target, whyNot } from '../remote.js';
import { useStore } from '../store.js';
import { useLook } from '../theme.js';
import { useScreenTint, useTint } from '../tint.js';
import { Ambient, Cover, Dialog, Empty, Icon, IconButton, PlayButton, SeekLine, Shape, Spinner, Tip, fmtTime, html, openMenu, showDialog, toast, useLayer } from '../ui.js';
import { confirmDialog, textDialog } from './organize.js';

// The account's other devices (review #138): the devices dialog lists them, to continue here what
// one plays or to control it; the player bar shows the device controlled; with nothing playing
// here, the bar offers what another device plays.

const nameOf = (d) => d.device_name || tr('另一台裝置');
const hasSong = (d) => d.state === 'playing' || d.state === 'paused';

function ago(ms) {
  const min = Math.floor((Date.now() - ms) / 60_000);
  if (min < 1) return tr('剛剛');
  if (min < 60) return tr('{n} 分鐘前', { n: min });
  return tr('{n} 小時前', { n: Math.floor(min / 60) });
}

// useTick re-renders every second while on (a time that moves by itself).
function useTick(on) {
  const [, set] = useState(0);
  useEffect(() => {
    if (!on) return;
    const t = setInterval(() => set((n) => n + 1), 1000);
    return () => clearInterval(t);
  }, [on]);
}

// others are the devices but this tab: playing first, then paused, connected, idle, and what
// browsers no longer here played last, the latest first.
function others(list) {
  const rank = (d) => (d.gone ? 5 : d.state === 'playing' ? 0 : d.state === 'paused' ? (d.online ? 1 : 2) : 3);
  return list.filter((d) => d.player !== tab)
    .sort((a, b) => rank(a) - rank(b) || (b.seen || b.changed) - (a.seen || a.changed) || (a.player < b.player ? -1 : 1));
}

function status(d) {
  if (d.gone) return tr('已離開 · 最後播放《{title}》，{ago}', { title: d.title, ago: ago(d.seen) });
  if (d.state === 'idle') return tr('閒置');
  const what = tr('{x}：{title}{artist}', { x: d.state === 'playing' ? tr('播放中') : tr('已暫停'), title: d.title, artist: d.artist ? ' — ' + d.artist : '' });
  return d.online ? what : tr('{what}（目前收不到遙控）', { what });
}

export const showDevices = () => showDialog((close) => html`<${DevicesDialog} close=${close} />`);

// DevicesButton opens the devices; it says how many others play.
export function DevicesButton({ size }) {
  const n = useStore(devices, (s) => s.list.filter((d) => d.player !== tab && d.state === 'playing').length);
  return html`<span class="devices-button"><${IconButton} icon="devices" size=${size}
    label=${n ? tr('播放裝置（另有 {n} 台在播放）', { n }) : tr('播放裝置')} onClick=${showDevices} />${n > 0 && html`<span class="badge" aria-hidden="true">${n}</span>`}</span>`;
}

function rename(d) {
  textDialog(() => ({
    title: tr('裝置名稱'), label: tr('名稱'), action: tr('儲存'), maxLength: 40, initial: nameOf(d),
    hint: tr('這個帳號的所有裝置都會用這個名稱稱呼它。'),
    onSubmit: (name) => api('PUT', '/devices/' + d.device, { name }).then(() => toast(tr('已更改裝置名稱'))),
  }));
}
const unname = (d) => api('PUT', '/devices/' + d.device, { name: '' }).then(() => toast(tr('已改回瀏覽器的名稱')), (e) => toast(e.message, 'error'));

function DevicesDialog({ close }) {
  return html`<${Dialog} title=${tr('播放裝置')} onClose=${close} actions=${html`<button class="btn text" onClick=${close}>${tr('關閉')}</button>`}>
    <${DeviceList} done=${close} />
  <//>`;
}

// DevicesSettings is the devices on the settings page: there with nothing playing anywhere too, to
// name them or have one play.
const devicesTip = () => tr('「在這裡接續」把那台裝置的佇列與播放位置接過來，在這裡開始播放後那台會暫停；「控制」讓這裡的播放列操作那台裝置。手機的瀏覽器在背景或鎖定時，可能收不到遙控。');

export function DevicesSettings() {
  return html`<${Tip} as="h2" className="section-title" tip=${devicesTip()}>${tr('播放裝置')}<//><div class="card pad"><${DeviceList} tipped /></div>`;
}

// DeviceList lists this tab and the account's other devices, to continue here what one plays or
// control it (done: when something was chosen).
function DeviceList({ done = () => {}, tipped }) {
  const { list, connected } = useStore(devices);
  const controlled = useStore(control, (c) => c.target);
  useTick(true);
  const me = list.find((d) => d.player === tab) || { device, device_name: deviceName(), state: 'idle' };
  const rest = others(list);
  const act = (f) => () => {
    done();
    f();
  };
  const menu = (e, d) => openMenu(e, [
    { icon: 'edit', label: tr('改名…'), onClick: () => rename(d) },
    { icon: 'undo', label: tr('改回瀏覽器的名稱'), onClick: () => unname(d) },
  ]);
  return html`${!connected && html`<p class="hint">${tr('還沒連上伺服器的即時通道，清單可能不是最新的。')}</p>`}
    <ul class="devices">
      <li class="device this">
        <span class="device-icon"><${Icon} name="devices" /></span>
        <span class="grow"><span class="title">${tr('{name}（這個分頁）', { name: nameOf(me) })}</span>
          <span class="sub">${controlled ? tr('正在控制「{name}」', { name: control.get().name }) : status(me)}</span></span>
        <${IconButton} icon="more" label=${tr('這個裝置的選項')} onClick=${(e) => menu(e, me)} />
      </li>
      ${rest.map((d) => html`<li key=${d.player || 'gone-' + d.device} class=${'device' + (d.player && d.player === controlled ? ' on' : '')}>
        ${hasSong(d) && d.cover_id ? html`<${Cover} id=${d.cover_id} size=${96} className="thumb" />`
          : html`<span class="device-icon"><${Icon} name="devices" /></span>`}
        <span class="grow"><span class="title">${nameOf(d)}${d.device === me.device && !d.gone ? tr('（這個瀏覽器的另一個分頁）') : ''}</span>
          <span class="sub">${status(d)}</span></span>
        <span class="device-actions">
          ${d.online && hasSong(d) && html`<${IconButton} icon=${d.state === 'playing' ? 'pause' : 'play'}
            label=${d.state === 'playing' ? tr('暫停「{name}」', { name: nameOf(d) }) : tr('播放「{name}」', { name: nameOf(d) })} onClick=${() => send(d.player, d.state === 'playing' ? 'pause' : 'play').catch((e) => toast(whyNot(e, nameOf(d)), 'error'))} />`}
          ${(hasSong(d) || d.gone) && html`<button class="btn tonal" onClick=${act(() => takeOver(d))}>${tr('在這裡接續')}</button>`}
          ${d.online && d.player && (d.player === controlled
            ? html`<button class="btn text" onClick=${act(endControl)}>${tr('結束控制')}</button>`
            : html`<button class="btn text" onClick=${act(() => controlDevice(d))}>${tr('控制')}</button>`)}
          ${d.device && html`<${IconButton} icon="more" label=${tr('「{name}」的選項', { name: nameOf(d) })} onClick=${(e) => menu(e, d)} />`}
        </span>
      </li>`)}
    </ul>
    ${!rest.length && html`<${Empty} icon="devices">${tr('還沒有其他裝置。用同一個帳號在手機或另一台電腦登入，就會列在這裡。')}<//>`}
    ${!tipped && html`<p class="hint">${devicesTip()}</p>`}`;
}

// ---- continue here ----

let taking = 0; // the latest take-over: an older one's answer arriving late does nothing

// takeOver continues here what device d plays: its queue, place, play mode and (if wanted) sleep
// timer; once this tab really plays, d pauses, only if it still plays what was taken. Not answering,
// only its last song can be continued here.
export async function takeOver(d) {
  const my = ++taking, name = nameOf(d), began = generation();
  if (!d.online || !d.player) return fallback(d, () => (d.gone ? tr('「{name}」已經離開', { name }) : tr('「{name}」目前收不到要求', { name })));
  toast(tr('正在接手「{name}」的播放…', { name }));
  let snap;
  try {
    snap = await send(d.player, 'snapshot');
  } catch (e) {
    if (my === taking) fallback(d, () => whyNot(e, nameOf(d)));
    return;
  }
  const got = Date.now();
  if (my !== taking) return;
  if (!snap) return toast(tr('「{name}」沒有在播放', { name }), 'error');
  // Something was played here meanwhile: that stays, the older snapshot does not override it.
  if (generation() !== began) return toast(tr('這裡已經在播別的了，沒有接手「{name}」', { name }), 'error');
  let sleep = false;
  if (snap.sleep) {
    sleep = await askSleep(snap.sleep, name);
    if (sleep === null || my !== taking || generation() !== began) return;
  }
  endControl();
  if (!adopt(snap, { sleep, since: Date.now() - got })) return toast(tr('沒能接手：「{name}」的佇列是空的', { name }), 'error');
  // The other device pauses once this one is heard: not while the browser here wants a click first.
  if (!(await heard(generation())) || my !== taking) return;
  const qids = [snap.queue[snap.index], snap.queue[snap.index + 1]].filter(Boolean).map((q) => q.qid);
  try {
    await send(d.player, 'release', { gen: snap.gen, qids });
    toast(tr('已在這裡接續，「{name}」已暫停', { name }));
  } catch (e) {
    toast(e.code === 'changed' ? tr('已在這裡接續；「{name}」之後播了別的，沒有暫停它', { name }) : tr('已在這裡接續，但沒能暫停那台：{why}', { why: whyNot(e, name) }),
      e.code === 'changed' ? 'info' : 'error');
  }
}

// heard is whether this tab plays what gen began, before anything else is played here.
function heard(gen) {
  return new Promise((resolve) => {
    const check = (s) => {
      const done = generation() !== gen ? false : s.playing && !s.buffering ? true : null;
      if (done === null) return;
      unsubscribe();
      resolve(done);
    };
    const unsubscribe = player.subscribe(check);
    check(player.get());
  });
}

// askSleep asks whether the other device's sleep timer comes along: true, false, or null (closed).
function askSleep(sleep, name) {
  const left = sleep.endOfTrack ? tr('播完這首後停止') : tr('{max} 分鐘後停止', { max: Math.max(1, Math.round(sleep.leftMs / 60_000)) });
  return new Promise((resolve) => {
    showDialog((close) => {
      const done = (v) => () => {
        close();
        resolve(v);
      };
      return html`<${Dialog} title=${tr('睡眠定時')} onClose=${done(null)} actions=${html`
        <button class="btn text" onClick=${done(false)}>${tr('在這裡取消')}</button>
        <button class="btn filled" onClick=${done(true)}>${tr('帶過來')}</button>`}>
        <p>${tr('「{name}」設了睡眠定時（{left}）。要在這裡繼續這個定時嗎？', { name, left })}</p>
      <//>`;
    });
  });
}

// fallback offers what device d played last, from where it was, with its album after it: the
// queue cannot come along. Like taking it over, it plays here, a device controlled or not (review
// #205), unless something else was taken over or played here meanwhile.
function fallback(d, why) {
  if (!(d.asset_id > 0 && d.album_id > 0)) {
    return toast(tr('沒辦法接續：{why}，也沒有說最後播的是曲庫的哪首歌', { why: why() }), 'error');
  }
  const at = positionOf(d);
  confirmDialog(() => ({
    title: tr('只能從最後的歌接續'), action: tr('從這首開始'),
    onConfirm: async () => {
      const my = ++taking, began = generation();
      const a = await get('/albums/' + d.album_id);
      if (my !== taking || generation() !== began) return;
      const items = a.entries.map((e) => fromEntry(e, a));
      const i = items.findIndex((q) => q.assetId === d.asset_id);
      if (i < 0) return toast(tr('曲庫裡找不到《{title}》了', { title: d.title }), 'error');
      items[i] = { ...items[i], resumeMs: at };
      endControl();
      playQueue(items, i);
    },
    children: html`<p>${tr('{why}，它的佇列帶不過來。', { why: why() })}</p>
      <p>${tr('可以從它最後播放的《{title}》{at} 開始，接著播同一張專輯。', { title: d.title, at: fmtTime(at) })}</p>`,
  }));
}

// ---- the device controlled ----

// RemoteSeek is the controlled device's place in its song; dragging shows where, and seeks there
// once let go.
function RemoteSeek({ d, className }) {
  const [drag, setDrag] = useState(null);
  const total = (d.duration_ms || 0) / 1000;
  const t = drag ?? positionOf(d) / 1000;
  const pct = total ? Math.min(t / total, 1) * 100 : 0;
  return html`<${SeekLine} pct=${pct} on=${d.online && d.state === 'playing'}><input class=${'seek ' + className} type="range" min="0" max=${total} step="0.1" value=${t} disabled=${!d.online || !total}
    onInput=${(e) => setDrag(parseFloat(e.target.value))}
    onChange=${(e) => { setDrag(null); seek(parseFloat(e.target.value)); }} aria-label=${tr('播放位置')}
    aria-valuetext=${`${fmtTime(t * 1000)} / ${fmtTime(total * 1000)}`} /><//>`;
}

function RemoteVolume({ d }) {
  const [drag, setDrag] = useState(null);
  const level = drag ?? (d.muted ? 0 : d.volume);
  useEffect(() => { // the device said where it is now: that shows
    setDrag(null);
  }, [d.volume, d.muted]);
  return html`<div class="volume">
    <${IconButton} icon=${level === 0 ? 'volumeOff' : 'volume'} label=${d.muted ? tr('取消靜音') : tr('靜音')} pressed=${!!d.muted} onClick=${toggleMute} />
    <input type="range" min="0" max="1" step="0.01" value=${level} style=${{ '--p': level * 100 + '%' }} aria-label=${tr('音量')}
      aria-valuetext=${Math.round(level * 100) + '%'} onInput=${(e) => { const v = parseFloat(e.target.value); setDrag(v); setVolume(v); }} />
  </div>`;
}

const repeatLook = words({ off: ['repeat', '不循環'], all: ['repeat', '列表循環'], one: ['repeatOne', '單曲循環'] });

// RemoteShuffle and RemoteRepeat are the device's play mode switches (review 2.9).
function RemoteShuffle({ d, size }) {
  const on = parseMode(d.mode).shuffle;
  return html`<${IconButton} icon="shuffle" label=${tr('隨機播放')} pressed=${on} size=${size}
    className=${'mode' + (on ? ' on' : '')} onClick=${toggleShuffle} />`;
}
function RemoteRepeat({ d, size }) {
  const { repeat } = parseMode(d.mode);
  const [icon, label] = repeatLook[repeat];
  return html`<${IconButton} icon=${icon} label=${tr('循環：{label}（按一下切換）', { label })} size=${size}
    className=${'mode' + (repeat !== 'off' ? ' on' : '')} onClick=${cycleRepeat} />`;
}

// useTarget is the device controlled, as last listed: or, gone from the list, how it was with
// online off.
function useTarget() {
  useStore(devices);
  const { target: id, name } = useStore(control);
  const last = useRef(null);
  const d = target();
  if (d) last.current = d;
  useTick(!!d && d.state === 'playing');
  if (!id) return null;
  return d || { ...(last.current || { state: 'idle', device_name: name }), online: false };
}

// RemoteBar is the player bar while controlling another device: what it plays, as it said, and
// controls that ask it to do things.
export function RemoteBar() {
  const d = useTarget();
  const { name, busy } = useStore(control);
  const classic = useLook() === 'classic'; // as in PlayerBar
  if (!d) return null;
  const song = hasSong(d);
  const on = d.state === 'playing';
  const now = html`<button class="now" onClick=${() => control.set({ open: true })} aria-label=${tr('開啟「{name}」的播放', { name })}>
      <${Cover} id=${song ? d.cover_id : 0} size=${96} className="thumb" />
      <span class="track-text"><span class="title">${song ? d.title : tr('沒有在播放')}</span>
        <span class="sub remote-label"><${Icon} name="devices" size=${16} /><span>${tr('正在控制「{name}」{x}', { name, x: d.online ? '' : tr('（離線）') })}</span></span></span>
    </button>`;
  return html`<section class=${'player-bar remote-bar' + (on ? ' playing' : '')} aria-label=${tr('遙控播放器')}>
    ${classic ? html`<${RemoteSeek} d=${d} className="bar-seek" />${now}` : html`
      <div class="bar-line"><span class="bar-time">${fmtTime(positionOf(d))}</span><${RemoteSeek} d=${d} className="bar-seek" /><span class="bar-time">${fmtTime(d.duration_ms || 0)}</span></div>
      <div class="bar-song">${now}</div>`}
    <div class="controls">
      <span class="wide-only"><${RemoteShuffle} d=${d} />${classic && html`<${RemoteRepeat} d=${d} />`}</span>
      <span class="roomy"><${IconButton} icon="prev" label=${tr('上一首')} onClick=${prev} /></span>
      <span class="remote-play">
        <${PlayButton} on=${on} onClick=${toggle} />
        ${busy > 0 && html`<div class="spinner" role="status" aria-label=${tr('等待回應')}></div>`}
      </span>
      <${IconButton} icon="next" label=${tr('下一首')} onClick=${next} />
      ${!classic && html`<span class="wide-only"><${RemoteRepeat} d=${d} /></span>`}
    </div>
    <div class="bar-extra">
      ${classic && html`<span class="bar-time wide-only">${fmtTime(positionOf(d))} / ${fmtTime(d.duration_ms || 0)}</span>`}
      <span class="wide-only"><${RemoteVolume} d=${d} /></span>
      <${DevicesButton} />
      <${IconButton} icon="close" label=${tr('結束控制「{name}」', { name })} onClick=${endControl} />
    </div>
  </section>`;
}

// RemoteNowPlaying is the device controlled, full screen: its song, controls and queue.
export function RemoteNowPlaying() {
  const open = useStore(control, (c) => !!c.target && !!c.open);
  useEffect(() => {
    document.body.classList.toggle('locked', open);
  }, [open]);
  return open ? html`<${RemoteView} />` : null;
}

function RemoteView() {
  const d = useTarget();
  const { name } = useStore(control);
  const root = useRef(null);
  const close = () => control.set({ open: false });
  useLayer(root, close);
  const tint = useTint(useLook() !== 'classic' && d && hasSong(d) ? d.cover_id : 0);
  useScreenTint(tint.style);
  if (!d) return null;
  const song = hasSong(d);
  const on = d.state === 'playing';
  return html`<div class=${'now-playing remote-view' + tint.class + (on ? ' playing' : '')} style=${tint.style} role="dialog" aria-modal="true" aria-label=${tr('「{name}」正在播放', { name })} ref=${root}>
    <${Ambient} />
    <div class="np-top">
      <${IconButton} icon="expand" label=${tr('收起')} onClick=${close} />
      <span class="remote-label grow"><${Icon} name="devices" size=${18} /><span>${tr('正在控制「{name}」{x}', { name, x: d.online ? '' : tr('（離線）') })}</span></span>
      <${DevicesButton} />
      <button class="btn text" onClick=${() => { close(); endControl(); }}>${tr('結束控制')}</button>
    </div>
    <div class="np-main">
      <div class="np-art"><${Shape} className="turning" /><${Shape} lobes=${4} depth=${0.1} className="turning back" />
        <${Cover} id=${song ? d.cover_id : 0} size=${600} alt=${d.album || d.title || ''} className="np-cover" /></div>
      <div class="np-info">
        <div class="np-title" title=${d.title}>${song ? d.title : tr('沒有在播放')}</div>
        ${song && html`<div class="sub">${d.artist || tr('未知歌手')}</div>${d.album && html`<div class="sub">${d.album}</div>`}`}
        <${RemoteSeek} d=${d} className="np-seek" />
        <div class="times"><span>${fmtTime(positionOf(d))}</span><span>${d.blocked ? tr('那台裝置要先點一下頁面才能播放') : ''}</span>
          <span>${fmtTime(d.duration_ms || 0)}</span></div>
        <div class="np-controls">
          <${RemoteShuffle} d=${d} />
          <${IconButton} icon="prev" label=${tr('上一首')} onClick=${prev} size=${32} className="skip" />
          <${PlayButton} on=${on} onClick=${toggle} size=${40} />
          <${IconButton} icon="next" label=${tr('下一首')} onClick=${next} size=${32} className="skip" />
          <${RemoteRepeat} d=${d} />
        </div>
        <${RemoteVolume} d=${d} />
      </div>
    </div>
    <div class="np-panel"><${RemoteQueue} d=${d} /></div>
  </div>`;
}

// RemoteQueue is the controlled device's queue, asked of it again whenever it changed there.
function RemoteQueue({ d }) {
  const [snap, setSnap] = useState(null);
  const [error, setError] = useState(null);
  const [n, again] = useState(0);
  useEffect(() => {
    if (!d.online || !d.player) return;
    let live = true;
    send(d.player, 'snapshot').then((s) => { if (live) { setSnap(s); setError(null); } }, (e) => live && setError(e));
    return () => { live = false; };
  }, [d.player, d.queue, d.online, n]);
  const jump = (q) => command('jump', { qid: q.qid }).catch((e) => e.code === 'stale' && again((x) => x + 1));
  if (!d.online) return html`<${Empty} icon="devices">${tr('那台裝置目前沒有連線，看不到它的佇列。')}<//>`;
  if (error && !snap) return html`<div class="error-box" role="alert"><span>${tr('沒能讀到佇列：{why}', { why: whyNot(error, nameOf(d)) })}</span>
    <button class="btn text" onClick=${() => again((x) => x + 1)}>${tr('重試')}</button></div>`;
  if (!snap) return d.state === 'idle' ? html`<${Empty} icon="queue">${tr('那台裝置的佇列是空的。在這裡選歌播放，就會在那台播放。')}<//>` : html`<${Spinner} />`;
  return html`<div class="queue">
    <div class="queue-head"><span class="sub grow">${tr('「{name}」的佇列 · {n} 首', { name: nameOf(d), n: snap.queue.length })}</span></div>
    <ol class="tracks queue-list">${snap.queue.map((q, i) => html`<li key=${q.qid}>
      <div class=${'track' + (q.qid === d.qid ? ' current' : '')}>
        <button class="track-main" onClick=${() => jump(q)} aria-current=${q.qid === d.qid ? 'true' : undefined}>
          <span class="num">${i + 1}</span>
          <span class="track-text"><span class="title">${q.title}</span><span class="sub">${q.artist}</span></span>
          <span class="meta">${fmtTime(q.durationMs)}</span>
        </button>
      </div>
    </li>`)}</ol>
  </div>`;
}

// Elsewhere is the player bar with nothing playing here: what another device plays, to continue
// here or control.
export function Elsewhere() {
  const list = useStore(devices, (s) => s.list);
  const d = others(list).find((x) => x.online && x.player && hasSong(x));
  if (!d) return null;
  return html`<section class="player-bar elsewhere" aria-label=${tr('其他裝置的播放')}>
    <${Cover} id=${d.cover_id} size=${96} className="thumb" />
    <span class="track-text grow"><span class="title">${d.title}</span>
      <span class="sub remote-label"><${Icon} name="devices" size=${16} /><span>${d.state === 'playing' ? tr('「{name}」播放中', { name: nameOf(d) }) : tr('「{name}」已暫停', { name: nameOf(d) })}</span></span></span>
    <button class="btn tonal" onClick=${() => takeOver(d)}>${tr('在這裡接續')}</button>
    <span class="wide-only"><button class="btn text" onClick=${() => controlDevice(d)}>${tr('控制')}</button></span>
    <${DevicesButton} />
  </section>`;
}
