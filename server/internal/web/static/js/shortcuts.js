import { tr, words } from './i18n.js';
import { current, next, nudgeVolume, player, prev, seekBy, toggle, toggleMute } from './player.js';
import { control } from './remote.js';
import { Dialog, html, showDialog } from './ui.js';
import { openSearch } from './views/library.js';

// ---- keyboard shortcuts ----
// Anywhere in the app, for a keyboard: not while typing, while a dialog, a menu or a cover is open
// (they have keys of their own), nor for the keys the focused control uses itself — Space and Enter
// press a button, arrows move a slider. Space and the arrows scroll the page: they work the player
// only in the player bar or now playing (review #156); elsewhere the letters and Shift with an
// arrow do.

// Each: the key combinations (keys pressed together), and what they do; then those of the player.
export const SHORTCUTS = words([
  [[['K']], '播放／暫停'],
  [[['J'], ['L']], '倒退／快轉 5 秒'],
  [[['Shift', '←'], ['Shift', '→']], '上一首／下一首'],
  [[['Shift', '↑'], ['Shift', '↓']], '音量增減 5%'],
  [[['M']], '靜音／取消靜音'],
  [[['Esc']], '收起正在播放'],
  [[['/'], ['Ctrl', 'K']], '搜尋'],
  [[['?']], '顯示這些快捷鍵'],
]);
export const PLAYER_SHORTCUTS = words([
  [[['空白鍵']], '播放／暫停'],
  [[['←'], ['→']], '倒退／快轉 5 秒'],
  [[['↑'], ['↓']], '音量增減 5%'],
]);

const combo = (keys) => keys.map((k, i) => html`${i > 0 && ' + '}<kbd>${k}</kbd>`);

const list = (items) => html`<dl class="shortcuts">${items.map(([combos, what]) => html`<div key=${what}>
  <dt>${combos.map((c, i) => html`${i > 0 && html`<span class="sub">${tr('或')}</span>`}<span>${combo(c)}</span>`)}</dt><dd>${what}</dd></div>`)}</dl>`;

export function showShortcuts() {
  showDialog((close) => html`<${Dialog} title=${tr('鍵盤快捷鍵')} onClose=${close}
      actions=${html`<button class="btn filled" onClick=${close}>${tr('知道了')}</button>`}>
    ${list(SHORTCUTS)}
    <h3 class="shortcuts-sub">${tr('在播放列或「正在播放」上')}</h3>
    ${list(PLAYER_SHORTCUTS)}
    <p class="hint">${tr('其他地方的空白鍵和方向鍵照常捲動頁面。輸入文字時，或有對話框、選單、封面開著時，快捷鍵都不會作用。')}</p>
  <//>`);
}

// inPlayer: the keys go to the player bar or now playing (focused there, or now playing is open
// over the page).
const inPlayer = (el, s) => (el && el !== document.body && !!el.closest('.player-bar, .now-playing')) ||
  (s.nowPlayingOpen && (!el || el === document.body));

const TEXT = /^(text|search|email|password|url|tel|number|date|time|datetime-local|month|week)$/;

// What the focused element does with a key itself.
function ownKey(el, key) {
  if (!el || el === document.body) return false;
  if (el.isContentEditable || el.tagName === 'TEXTAREA' || el.tagName === 'SELECT') return true;
  if (el.tagName === 'INPUT') {
    if (TEXT.test(el.type) || !el.type) return true;
    if (el.type === 'range') return /^(Arrow|Home|End|Page)/.test(key);
    return key === ' ' || key === 'Enter'; // checkboxes, radios, buttons
  }
  if (el.closest('button, a[href], summary, [role=button], [role=tab], [role=menuitem]')) return key === ' ' || key === 'Enter';
  return false;
}

// A dialog, a menu or a cover is open (one on its way out, js/arrive.js, is not).
const layerOpen = () => !!document.querySelector(':is(.scrim, .menu-scrim, .cover-view):not(.leaving *)');

addEventListener('keydown', (e) => {
  // / and Ctrl+K (⌘K) go to the search, from anywhere; Ctrl+K also while typing (review 2.8).
  const ctrlK = (e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'k';
  if (ctrlK || (e.key === '/' && !e.ctrlKey && !e.metaKey && !e.altKey)) {
    if (e.defaultPrevented || e.isComposing || layerOpen()) return;
    if (!ctrlK && ownKey(document.activeElement, e.key)) return;
    e.preventDefault();
    if (player.get().nowPlayingOpen) player.set({ nowPlayingOpen: false });
    openSearch();
    return;
  }
  if (e.defaultPrevented || e.ctrlKey || e.metaKey || e.altKey || e.isComposing) return;
  if (layerOpen()) return;
  if (ownKey(document.activeElement, e.key)) return;
  // Controlling another device (review #138), the keys control it.
  const s = player.get(), playing = !!current() || !!control.get().target, here = inPlayer(document.activeElement, s);
  const key = e.key.length === 1 ? e.key.toLowerCase() : e.key;
  const arrow = key === 'ArrowLeft' || key === 'ArrowRight', upDown = key === 'ArrowUp' || key === 'ArrowDown';
  const step = seekBy;
  const volume = nudgeVolume;
  switch (true) {
    case key === '?':
      showShortcuts();
      break;
    case key === 'Escape' && s.nowPlayingOpen:
      player.set({ nowPlayingOpen: false });
      break;
    case !playing:
      return;
    case key === 'k' || (key === ' ' && here):
      toggle();
      break;
    case arrow && e.shiftKey:
      (key === 'ArrowLeft' ? prev : next)();
      break;
    case key === 'j' || key === 'l':
      step(key === 'j' ? -5 : 5);
      break;
    case arrow && here:
      step(key === 'ArrowLeft' ? -5 : 5);
      break;
    case upDown && (e.shiftKey || here):
      volume(key === 'ArrowUp');
      break;
    case key === 'm':
      toggleMute();
      break;
    default:
      return;
  }
  e.preventDefault();
});
