import { tr } from './i18n.js';
import { createStore, useStore } from './store.js';
import { html } from './ui.js';

// A new release changes the files the page loads, but a page left open (an installed app brought
// back from the background) runs the ones it loaded until it is loaded again, and a tab the phone put
// away comes back as its browser kept it, older than the server. So the page asks which release the
// server is on, and offers to load it: when it starts, when it is looked at again, and when its stream
// is back (remote.js), which is seconds after an update restarted the server.

// mine is the release this page loaded: its files are under /app/v/<version>/.
const mine = (new URL(import.meta.url).pathname.match(/\/app\/(v\/[0-9a-f]+)\//) || [])[1] || '';
const update = createStore({ ready: '', later: '' }); // the release offered, and the one put off
const seen = () => document.visibilityState === 'visible';
let asked = 0, wait = 0, again = 0;

export async function checkUpdate() {
  if (!mine || Date.now() - asked < 2_000) return;
  asked = Date.now();
  clearTimeout(again);
  try {
    const res = await fetch('/app/version', { cache: 'no-store' });
    const now = res.ok ? (await res.text()).trim() : '';
    if (!/^v\/[0-9a-f]+$/.test(now)) throw new Error('no answer');
    wait = 0;
    update.set({ ready: now === mine ? '' : now });
  } catch { // the phone is not on the network yet, or the server is starting: soon again
    asked = 0;
    wait = Math.min(wait * 2 || 5_000, 5 * 60_000);
    again = setTimeout(() => seen() && checkUpdate(), wait);
  }
}

export function watchUpdates() {
  checkUpdate();
  document.addEventListener('visibilitychange', () => seen() && checkUpdate());
  addEventListener('online', checkUpdate);
  setInterval(() => seen() && checkUpdate(), 30 * 60_000);
}

export function UpdateBar() {
  const { ready, later } = useStore(update);
  if (!ready || later === ready) return null;
  return html`<div class="update-bar" role="status">
    <span class="grow">${tr('Kanade 已更新，重新載入就會換成新版。')}</span>
    <button class="btn text" onClick=${() => update.set({ later: ready })}>${tr('稍後')}</button>
    <button class="btn filled" onClick=${() => location.reload()}>${tr('重新載入')}</button>
  </div>`;
}
