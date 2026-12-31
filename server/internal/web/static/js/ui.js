import { Fragment, h } from '../vendor/preact.module.js';
import { useEffect, useErrorBoundary, useId, useLayoutEffect, useRef, useState } from '../vendor/hooks.module.js';
import htm from '../vendor/htm.module.js';
import { coverURL } from './api.js';
import { lang, tr } from './i18n.js';
import { href, takeBack, takingBack } from './router.js';
import { createStore, useStore } from './store.js';
import { useLook } from './theme.js';

export const html = htm.bind(h);

const alike = (a, b) => {
  const k = Object.keys(a);
  return k.length === Object.keys(b).length && k.every((x) => Object.is(a[x], b[x]));
};
// memo draws a component again only when a prop of it changed (as preact/compat's), or, for a prop
// named it (a list's item, made anew each time the list is), something in that did; or the language.
export function memo(C) {
  return function Memo(props) {
    const drawn = lang.get().code; // in this language
    this.shouldComponentUpdate = (next) => drawn !== lang.get().code || !alike({ ...this.props, it: 0 }, { ...next, it: 0 }) || !alike(this.props.it || {}, next.it || {});
    return h(C, props);
  };
}

// Material Icons paths (Apache-2.0), 24×24 viewBox.
const icons = {
  home: 'M10 20v-6h4v6h5v-8h3L12 3 2 12h3v8z',
  search: 'M15.5 14h-.79l-.28-.27A6.47 6.47 0 0 0 16 9.5 6.5 6.5 0 1 0 9.5 16c1.61 0 3.09-.59 4.23-1.57l.27.28v.79l5 4.99L20.49 19l-4.99-5zm-6 0C7.01 14 5 11.99 5 9.5S7.01 5 9.5 5 14 7.01 14 9.5 11.99 14 9.5 14z',
  library: 'M20 2H8c-1.1 0-2 .9-2 2v12c0 1.1.9 2 2 2h12c1.1 0 2-.9 2-2V4c0-1.1-.9-2-2-2zm-2 5h-3v5.5a2.5 2.5 0 0 1-5 0 2.5 2.5 0 0 1 2.5-2.5c.57 0 1.08.19 1.5.51V5h4v2zM4 6H2v14c0 1.1.9 2 2 2h14v-2H4V6z',
  tasks: 'M3 13h2v-2H3v2zm0 4h2v-2H3v2zm0-8h2V7H3v2zm4 4h14v-2H7v2zm0 4h14v-2H7v2zM7 7v2h14V7H7z',
  settings: 'M3 17v2h6v-2H3zM3 5v2h10V5H3zm10 16v-2h8v-2h-8v-2h-2v6h2zM7 9v2H3v2h4v2h2V9H7zm14 4v-2H11v2h10zm-6-4h2V7h4V5h-4V3h-2v6z',
  play: 'M8 5v14l11-7z',
  pause: 'M6 19h4V5H6v14zm8-14v14h4V5h-4z',
  next: 'M6 18l8.5-6L6 6v12zM16 6v12h2V6h-2z',
  prev: 'M6 6h2v12H6zm3.5 6l8.5 6V6z',
  shuffle: 'M10.59 9.17L5.41 4 4 5.41l5.17 5.17 1.42-1.41zM14.5 4l2.04 2.04L4 18.59 5.41 20 17.96 7.46 20 9.5V4h-5.5zm.33 9.41l-1.41 1.41 3.13 3.13L14.5 20H20v-5.5l-2.04 2.04-3.13-3.13z',
  queue: 'M15 6H3v2h12V6zm0 4H3v2h12v-2zM3 16h8v-2H3v2zM17 6v8.18A3 3 0 0 0 16 14a3 3 0 1 0 3 3V8h3V6h-5z',
  close: 'M19 6.41L17.59 5 12 10.59 6.41 5 5 6.41 10.59 12 5 17.59 6.41 19 12 13.41 17.59 19 19 17.59 13.41 12z',
  bookmark: 'M17 3H7c-1.1 0-1.99.9-1.99 2L5 21l7-3 7 3V5c0-1.1-.9-2-2-2z',
  bookmarkAdd: 'M17 11v6.97l-5-2.14-5 2.14V5h6V3H7c-1.1 0-2 .9-2 2v16l7-3 7 3V11h-2zm4-4h-2v2h-2V7h-2V5h2V3h2v2h2v2z',
  bedtime: 'M12.34 2.02C6.59 1.82 2 6.42 2 12c0 5.52 4.48 10 10 10 3.71 0 6.93-2.02 8.66-5.02-7.51-.25-12.09-8.43-8.32-14.96z',
  folder: 'M10 4H4c-1.1 0-1.99.9-1.99 2L2 18c0 1.1.9 2 2 2h16c1.1 0 2-.9 2-2V8c0-1.1-.9-2-2-2h-8l-2-2z',
  move: 'M20 6h-8l-2-2H4c-1.1 0-1.99.9-1.99 2L2 18c0 1.1.9 2 2 2h16c1.1 0 2-.9 2-2V8c0-1.1-.9-2-2-2zm-6 12v-3h-4v-4h4V8l5 5-5 5z',
  cloud: 'M19.35 10.04A7.49 7.49 0 0 0 12 4C9.11 4 6.6 5.64 5.35 8.04A5.994 5.994 0 0 0 0 14c0 3.31 2.69 6 6 6h13c2.76 0 5-2.24 5-5 0-2.64-2.05-4.78-4.65-4.96z',
  album: 'M12 2a10 10 0 1 0 0 20 10 10 0 0 0 0-20zm0 14.5a4.5 4.5 0 1 1 0-9 4.5 4.5 0 0 1 0 9zm0-5.5a1 1 0 1 0 0 2 1 1 0 0 0 0-2z',
  person: 'M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8zm0 2c-2.67 0-8 1.34-8 4v2h16v-2c0-2.66-5.33-4-8-4z',
  me: 'M12 2C6.48 2 2 6.48 2 12s4.48 10 10 10 10-4.48 10-10S17.52 2 12 2zm0 4c1.93 0 3.5 1.57 3.5 3.5S13.93 13 12 13s-3.5-1.57-3.5-3.5S10.07 6 12 6zm0 14c-2.03 0-4.43-.82-6.14-2.88a9.947 9.947 0 0 1 12.28 0C16.43 19.18 14.03 20 12 20z',
  note: 'M12 3v10.55A4 4 0 1 0 14 17V7h4V3h-6z',
  add: 'M19 13h-6v6h-2v-6H5v-2h6V5h2v6h6v2z',
  upload: 'M9 16h6v-6h4l-7-7-7 7h4zm-4 2h14v2H5z',
  download: 'M19 9h-4V3H9v6H5l7 7 7-7zM5 18v2h14v-2H5z',
  language: 'M11.99 2C6.47 2 2 6.48 2 12s4.47 10 9.99 10C17.52 22 22 17.52 22 12S17.52 2 11.99 2zm6.93 6h-2.95a15.65 15.65 0 0 0-1.38-3.56A8.03 8.03 0 0 1 18.92 8zM12 4.04c.83 1.2 1.48 2.53 1.91 3.96h-3.82c.43-1.43 1.08-2.76 1.91-3.96zM4.26 14C4.1 13.36 4 12.69 4 12s.1-1.36.26-2h3.38c-.08.66-.14 1.32-.14 2s.06 1.34.14 2H4.26zm.82 2h2.95c.32 1.25.78 2.45 1.38 3.56A7.987 7.987 0 0 1 5.08 16zm2.95-8H5.08a7.987 7.987 0 0 1 4.33-3.56A15.65 15.65 0 0 0 8.03 8zM12 19.96c-.83-1.2-1.48-2.53-1.91-3.96h3.82c-.43 1.43-1.08 2.76-1.91 3.96zM14.34 14H9.66c-.09-.66-.16-1.32-.16-2s.07-1.35.16-2h4.68c.09.65.16 1.32.16 2s-.07 1.34-.16 2zm.25 5.56c.6-1.11 1.06-2.31 1.38-3.56h2.95a8.03 8.03 0 0 1-4.33 3.56zM16.36 14c.08-.66.14-1.32.14-2s-.06-1.34-.14-2h3.38c.16.64.26 1.31.26 2s-.1 1.36-.26 2h-3.38z',
  passkey: 'M12.65 10C11.83 7.67 9.61 6 7 6c-3.31 0-6 2.69-6 6s2.69 6 6 6c2.61 0 4.83-1.67 5.65-4H17v4h4v-4h2v-4H12.65zM7 14c-1.1 0-2-.9-2-2s.9-2 2-2 2 .9 2 2-.9 2-2 2z',
  check: 'M9 16.17 4.83 12l-1.42 1.41L9 19 21 7l-1.41-1.41z',
  devices: 'M4 6h18V4H4c-1.1 0-2 .9-2 2v11H0v3h14v-3H4V6zm19 2h-6c-.55 0-1 .45-1 1v10c0 .55.45 1 1 1h6c.55 0 1-.45 1-1V9c0-.55-.45-1-1-1zm-1 9h-4v-7h4v7z',
  key: 'M12.65 10A5.99 5.99 0 0 0 7 6c-3.31 0-6 2.69-6 6s2.69 6 6 6a5.99 5.99 0 0 0 5.65-4H17v4h4v-4h2v-4H12.65zM7 14c-1.1 0-2-.9-2-2s.9-2 2-2 2 .9 2 2-.9 2-2 2z',
  logout: 'M17 7l-1.41 1.41L18.17 11H8v2h10.17l-2.58 2.58L17 17l5-5zM4 5h8V3H4c-1.1 0-2 .9-2 2v14c0 1.1.9 2 2 2h8v-2H4V5z',
  back: 'M20 11H7.83l5.59-5.59L12 4l-8 8 8 8 1.41-1.41L7.83 13H20v-2z',
  expand: 'M16.59 8.59L12 13.17 7.41 8.59 6 10l6 6 6-6z',
  refresh: 'M17.65 6.35A7.96 7.96 0 0 0 12 4a8 8 0 1 0 7.73 10h-2.08A6 6 0 1 1 12 6c1.66 0 3.14.69 4.22 1.78L13 11h7V4l-2.35 2.35z',
  backup: 'M19.35 10.04A7.49 7.49 0 0 0 12 4C9.11 4 6.6 5.64 5.35 8.04A5.994 5.994 0 0 0 0 14c0 3.31 2.69 6 6 6h13c2.76 0 5-2.24 5-5 0-2.64-2.05-4.78-4.65-4.96zM14 13v4h-4v-4H7l5-5 5 5h-3z',
  favorite: 'M12 21.35l-1.45-1.32C5.4 15.36 2 12.28 2 8.5 2 5.42 4.42 3 7.5 3c1.74 0 3.41.81 4.5 2.09C13.09 3.81 14.76 3 16.5 3 19.58 3 22 5.42 22 8.5c0 3.78-3.4 6.86-8.55 11.54L12 21.35z',
  favoriteOff: 'M16.5 3c-1.74 0-3.41.81-4.5 2.09C10.91 3.81 9.24 3 7.5 3 4.42 3 2 5.42 2 8.5c0 3.78 3.4 6.86 8.55 11.54L12 21.35l1.45-1.32C18.6 15.36 22 12.28 22 8.5 22 5.42 19.58 3 16.5 3zm-4.4 15.55l-.1.1-.1-.1C7.14 14.24 4 11.39 4 8.5 4 6.5 5.5 5 7.5 5c1.54 0 3.04.99 3.57 2.36h1.87C13.46 5.99 14.96 5 16.5 5c2 0 3.5 1.5 3.5 3.5 0 2.89-3.14 5.74-7.9 10.05z',
  more: 'M12 8c1.1 0 2-.9 2-2s-.9-2-2-2-2 .9-2 2 .9 2 2 2zm0 2c-1.1 0-2 .9-2 2s.9 2 2 2 2-.9 2-2-.9-2-2-2zm0 6c-1.1 0-2 .9-2 2s.9 2 2 2 2-.9 2-2-.9-2-2-2z',
  playlistAdd: 'M14 10H2v2h12v-2zm0-4H2v2h12V6zm4 8v-4h-2v4h-4v2h4v4h2v-4h4v-2h-4zM2 16h8v-2H2v2z',
  mic: 'M12 14c1.66 0 2.99-1.34 2.99-3L15 5c0-1.66-1.34-3-3-3S9 3.34 9 5v6c0 1.66 1.34 3 3 3zm5.3-3c0 3-2.54 5.1-5.3 5.1S6.7 14 6.7 11H5c0 3.41 2.72 6.23 6 6.72V21h2v-3.28c3.28-.48 6-3.3 6-6.72h-1.7z',
  playNext: 'M3 10h11v2H3v-2zm0-4h11v2H3V6zm0 8h7v2H3v-2zm13-1v8l6-4-6-4z',
  lyrics: 'M14 17H4v2h10v-2zm6-8H4v2h16V9zM4 15h16v-2H4v2zM4 5v2h16V5H4z',
  history: 'M13 3a9 9 0 0 0-9 9H1l3.89 3.89.07.14L9 12H6c0-3.87 3.13-7 7-7s7 3.13 7 7-3.13 7-7 7c-1.93 0-3.68-.79-4.94-2.06l-1.42 1.42A8.954 8.954 0 0 0 13 21a9 9 0 0 0 0-18zm-1 5v5l4.28 2.54.72-1.21-3.5-2.08V8H12z',
  delete: 'M6 19c0 1.1.9 2 2 2h8c1.1 0 2-.9 2-2V7H6v12zM19 4h-3.5l-1-1h-5l-1 1H5v2h14V4z',
  edit: 'M3 17.25V21h3.75L17.81 9.94l-3.75-3.75L3 17.25zM20.71 7.04a1 1 0 0 0 0-1.41l-2.34-2.34a1 1 0 0 0-1.41 0l-1.83 1.83 3.75 3.75 1.83-1.83z',
  drag: 'M20 9H4v2h16V9zM4 15h16v-2H4v2z',
  up: 'M4 12l1.41 1.41L11 7.83V20h2V7.83l5.58 5.59L20 12l-8-8-8 8z',
  left: 'M15.41 7.41 14 6l-6 6 6 6 1.41-1.41L10.83 12z',
  right: 'M10 6 8.59 7.41 13.17 12l-4.58 4.59L10 18l6-6z',
  down: 'M20 12l-1.41-1.41L13 16.17V4h-2v12.17l-5.58-5.59L4 12l8 8 8-8z',
  merge: 'M17 20.41L18.41 19 15 15.59 13.59 17 17 20.41zM7.5 8H11v5.59L5.59 19 7 20.41l6-6V8h3.5L12 3.5 7.5 8z',
  split: 'M14 4l2.29 2.29-2.88 2.88 1.42 1.42 2.88-2.88L20 10V4h-6zm-4 0H4v6l2.29-2.29 4.71 4.7V20h2v-8.41l-5.29-5.3L10 4z',
  restore: 'M13 3a9 9 0 0 0-9 9H1l3.89 3.89.07.14L9 12H6c0-3.87 3.13-7 7-7s7 3.13 7 7-3.13 7-7 7c-1.93 0-3.68-.79-4.94-2.06l-1.42 1.42A8.954 8.954 0 0 0 13 21a9 9 0 0 0 0-18z',
  identify: 'M15.5 14h-.79l-.28-.27A6.47 6.47 0 0 0 16 9.5 6.5 6.5 0 1 0 9.5 16c1.61 0 3.09-.59 4.23-1.57l.27.28v.79l5 4.99L20.49 19l-4.99-5zm-6 0C7.01 14 5 11.99 5 9.5S7.01 5 9.5 5 14 7.01 14 9.5 11.99 14 9.5 14zm2.5-4h-2v2H9v-2H7V9h2V7h1v2h2v1z',
  image: 'M21 19V5c0-1.1-.9-2-2-2H5c-1.1 0-2 .9-2 2v14c0 1.1.9 2 2 2h14c1.1 0 2-.9 2-2zM8.5 13.5l2.5 3.01L14.5 12l4.5 6H5l3.5-4.5z',
  equalizer: 'M10 20h4V4h-4v16zm-6 0h4v-8H4v8zM16 9v11h4V9h-4z',
  dataSaver: 'M11 8v3H8v2h3v3h2v-3h3v-2h-3V8h-2zm2-5.95v3.03c3.39.49 6 3.39 6 6.92 0 .9-.18 1.75-.48 2.54l2.6 1.53c.56-1.24.88-2.62.88-4.07 0-5.18-3.95-9.45-9-9.95zM12 19c-3.87 0-7-3.13-7-7 0-3.53 2.61-6.43 6-6.92V2.05c-5.06.5-9 4.76-9 9.95 0 5.52 4.47 10 9.99 10 3.31 0 6.24-1.61 8.06-4.09l-2.6-1.53C16.17 17.98 14.21 19 12 19z',
  zoomIn: 'M15.5 14h-.79l-.28-.27A6.47 6.47 0 0 0 16 9.5 6.5 6.5 0 1 0 9.5 16c1.61 0 3.09-.59 4.23-1.57l.27.28v.79l5 4.99L20.49 19l-4.99-5zm-6 0C7.01 14 5 11.99 5 9.5S7.01 5 9.5 5 14 7.01 14 9.5 11.99 14 9.5 14zm2.5-4h-2v2H9v-2H7V9h2V7h1v2h2v1z',
  zoomOut: 'M15.5 14h-.79l-.28-.27A6.47 6.47 0 0 0 16 9.5 6.5 6.5 0 1 0 9.5 16c1.61 0 3.09-.59 4.23-1.57l.27.28v.79l5 4.99L20.49 19l-4.99-5zm-6 0C7.01 14 5 11.99 5 9.5S7.01 5 9.5 5 14 7.01 14 9.5 11.99 14 9.5 14zM7 9h5v1H7z',
  fit: 'M17 4h3c1.1 0 2 .9 2 2v2h-2V6h-3V4zM4 8V6h3V4H4c-1.1 0-2 .9-2 2v2h2zm16 8v2h-3v2h3c1.1 0 2-.9 2-2v-2h-2zM7 18H4v-2H2v2c0 1.1.9 2 2 2h3v-2zM18 8H6v8h12V8z',
  contrast: 'M12 22c5.52 0 10-4.48 10-10S17.52 2 12 2 2 6.48 2 12s4.48 10 10 10zm1-17.93c3.94.49 7 3.86 7 7.93s-3.06 7.44-7 7.93V4.07z',
  undo: 'M12.5 8c-2.65 0-5.05.99-6.9 2.6L2 7v9h9l-3.62-3.62A7.95 7.95 0 0 1 12.5 10c3.54 0 6.55 2.31 7.6 5.5l2.37-.78C21.08 10.53 17.15 8 12.5 8z',
  repeat: 'M7 7h10v3l4-4-4-4v3H5v6h2V7zm10 10H7v-3l-4 4 4 4v-3h12v-6h-2v4z',
  order: 'M2 17h2v.5H3v1h1v.5H2v1h3v-4H2v1zm1-9h1V4H2v1h1v3zm-1 3h1.8L2 13.1v.9h3v-1H3.2L5 10.9V10H2v1zm5-6v2h14V5H7zm0 14h14v-2H7v2zm0-6h14v-2H7v2z',
  repeatOne: 'M7 7h10v3l4-4-4-4v3H5v6h2V7zm10 10H7v-3l-4 4 4 4v-3h12v-6h-2v4zm-4-2V9h-1l-2 1v1h1.5v4H13z',
  copy: 'M16 1H4c-1.1 0-2 .9-2 2v14h2V3h12V1zm3 4H8c-1.1 0-2 .9-2 2v14c0 1.1.9 2 2 2h11c1.1 0 2-.9 2-2V7c0-1.1-.9-2-2-2zm0 16H8V7h11v14z',
  work: 'M18 4l2 4h-3l-2-4h-2l2 4h-3l-2-4H8l2 4H7L5 4H4c-1.1 0-1.99.9-1.99 2L2 18c0 1.1.9 2 2 2h16c1.1 0 2-.9 2-2V4h-4z',
  link: 'M3.9 12c0-1.71 1.39-3.1 3.1-3.1h4V7H7c-2.76 0-5 2.24-5 5s2.24 5 5 5h4v-1.9H7c-1.71 0-3.1-1.39-3.1-3.1zM8 13h8v-2H8v2zm9-6h-4v1.9h4c1.71 0 3.1 1.39 3.1 3.1s-1.39 3.1-3.1 3.1h-4V17h4c2.76 0 5-2.24 5-5s-2.24-5-5-5z',
  openNew: 'M19 19H5V5h7V3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14c1.1 0 2-.9 2-2v-7h-2v7zM14 3v2h3.59l-9.83 9.83 1.41 1.41L19 6.41V10h2V3h-7z',
  info: 'M11 7h2v2h-2zm0 4h2v6h-2zm1-9C6.48 2 2 6.48 2 12s4.48 10 10 10 10-4.48 10-10S17.52 2 12 2zm0 18c-4.41 0-8-3.59-8-8s3.59-8 8-8 8 3.59 8 8-3.59 8-8 8z',
  volume: 'M3 9v6h4l5 5V4L7 9H3zm13.5 3A4.5 4.5 0 0 0 14 7.97v8.05c1.48-.73 2.5-2.25 2.5-4.02zM14 3.23v2.06c2.89.86 5 3.54 5 6.71s-2.11 5.85-5 6.71v2.06c4.01-.91 7-4.49 7-8.77s-2.99-7.86-7-8.77z',
  volumeOff: 'M16.5 12A4.5 4.5 0 0 0 14 7.97v2.21l2.45 2.45c.03-.2.05-.41.05-.63zm2.5 0c0 .94-.2 1.82-.54 2.64l1.51 1.51A8.796 8.796 0 0 0 21 12c0-4.28-2.99-7.86-7-8.77v2.06c2.89.86 5 3.54 5 6.71zM4.27 3L3 4.27 7.73 9H3v6h4l5 5v-6.73l4.25 4.25c-.67.52-1.42.93-2.25 1.18v2.06a8.99 8.99 0 0 0 3.69-1.81L19.73 21 21 19.73l-9-9L4.27 3zM12 4L9.91 6.09 12 8.18V4z',
};

export function Icon({ name, size = 24, label }) {
  return html`<svg class="icon" width=${size} height=${size} viewBox="0 0 24 24" aria-hidden=${label ? undefined : 'true'}
    role=${label ? 'img' : undefined} aria-label=${label}><path d=${icons[name]} /></svg>`;
}

export function IconButton({ icon, label, onClick, disabled, filled, size = 24, className = '', pressed }) {
  return html`<button class=${'icon-btn' + (filled ? ' filled' : '') + (className ? ' ' + className : '')} type="button" title=${label}
    aria-label=${label} aria-pressed=${pressed} onClick=${onClick} disabled=${disabled}><${Icon} name=${icon} size=${size} /></button>`;
}

// Shape is one of Material's soft shapes, drawn round: lobes bumps (or dents) of the given depth.
// The color is the text's (looks/material.css); it says nothing to a screen reader. The other looks
// have none.
export function Shape({ lobes = 9, depth = 0.06, className = '' }) {
  if (useLook() !== 'material') return null;
  const at = (i, n) => {
    const a = (i / n) * 2 * Math.PI, r = 50 * (1 - depth + depth * Math.cos(lobes * a));
    return `${(50 + r * Math.sin(a)).toFixed(1)} ${(50 - r * Math.cos(a)).toFixed(1)}`;
  };
  const n = lobes * 12;
  return html`<svg class=${'shape ' + className} viewBox="0 0 100 100" aria-hidden="true"><path d=${'M' + Array.from({ length: n }, (_, i) => at(i, n)).join('L') + 'Z'} /></svg>`;
}

// PlayButton says whether it plays (.on): each look shows that its own way.
export function PlayButton({ on, onClick, size, label }) {
  return html`<${IconButton} icon=${on ? 'pause' : 'play'} label=${label || (on ? tr('暫停') : tr('播放'))} onClick=${onClick} filled size=${size}
    className=${'play' + (on ? ' on' : '')} />`;
}

// Ambient is the light behind a page in Neural Expressive (D16): soft colours rising from the bottom,
// those of the page or, with a song, of its cover, moving only while it plays.
export function Ambient({ place, on }) {
  if (useLook() !== 'neural') return null;
  return html`<div class=${'ambient' + (place ? ' shell-light' : '') + (on ? ' playing' : '')} data-place=${place} aria-hidden="true"><i></i><i></i><i></i></div>`;
}

// SeekLine is a progress line whose played part (pct) shows whether it plays (on): a wave that runs
// in Material, a line of light in Neural Expressive (the classic look draws it in the slider alone).
// children: the slider laid over it, when it can be dragged.
export function SeekLine({ pct, on, className = '', children }) {
  return html`<span class=${'seek-line' + (on ? ' on' : '') + (className ? ' ' + className : '')} style=${{ '--p': pct + '%' }}>
    <span class="played" aria-hidden="true"></span>${children}</span>`;
}

// Tips (Leo, 2026-12-12): a setting shows its title only; what it does shows when asked, floating
// over what is below so nothing on the page moves: with a mouse while the pointer is on it, from the
// keyboard while it has focus, on a touch screen when the ⓘ by its title is tapped (tapped again, or
// anywhere else, it goes). Esc hides it. Screen readers read it as the description of the control,
// or of the ⓘ. What is the case now (a warning, a value in use) is no tip: it stays on the page.
//
// t = useTip(text, control): t.host is the class of the element hovered, t.at that of the element
// the tip hangs under (often the same), t.mark the ⓘ, t.tip the text and t.by its id, for the
// control's aria-describedby. With control, the control's focus shows the tip and the ⓘ is only
// for touch: no button, so that a label holding it and its control still labels the control, and a
// click on the title reaches the control (review #304); without, the ⓘ is a button of its own for
// the keyboard too.
export function useTip(text, control) {
  const id = useId();
  if (!text) return { host: '', at: '', mark: null, tip: null, by: undefined };
  return {
    host: ' has-tip', at: ' tip-at', by: id,
    mark: control
      ? html`<span class="tip-mark" aria-hidden="true" onClick=${tipToggle}><${Icon} name="info" size=${18} /></span>`
      : html`<button type="button" class="tip-mark" aria-label=${tr('說明')} aria-describedby=${id} onClick=${tipToggle}><${Icon} name="info" size=${18} /></button>`,
    // Hidden from screen readers where it is: read as the description of what it is about instead,
    // and not part of the name of a control its label holds.
    tip: html`<span class="tip" id=${id} aria-hidden="true" onClick=${tipClick}>${text}</span>`,
  };
}

// Tip is a heading, a line or a label with a tip: tip says what it is about (none, none shown).
export function Tip({ as = 'div', className = '', tip, children }) {
  const t = useTip(tip);
  return h(as, { class: (className + t.host + t.at).trim() || undefined }, children, t.mark, t.tip);
}

// Toggle is a switch in a row: its title, its tip (sub), and note, what is the case now (a warning
// that holds here), shown always.
export function Toggle({ label, sub, note, checked, onChange, disabled }) {
  const t = useTip(sub, true);
  const id = useId();
  return html`<label class=${'toggle-row' + t.host} for=${id + 'c'}>
    <span class="grow"><span class=${'tip-line' + t.at}><span class="title" id=${id}>${label}</span>${t.mark}${t.tip}</span>${
      note && html`<span class="sub note">${note}</span>`}</span>
    <input type="checkbox" role="switch" id=${id + 'c'} aria-labelledby=${id} aria-describedby=${t.by} checked=${checked} disabled=${disabled}
      onChange=${(e) => onChange(e.target.checked)} />
  </label>`;
}

// Labeled is a labelled field (a select, a text) with a tip and a note (what is the case now).
export function Labeled({ label, tip, note, className = '', children }) {
  const t = useTip(tip, true);
  const ref = useRef();
  const id = useId();
  useEffect(() => {
    const c = ref.current && ref.current.querySelector('input, select, textarea');
    if (!c) return;
    if (!c.id) c.id = id;
    ref.current.htmlFor = c.id;
    if (t.by) c.setAttribute('aria-describedby', t.by);
  });
  return html`<label ref=${ref} class=${'field' + t.host + t.at + (className ? ' ' + className : '')}><span class="tip-line">${label}${t.mark}</span>${
    children}${note && html`<span class="hint tight">${note}</span>`}${t.tip}</label>`;
}

// FormField is a labelled field of a form with a tip that shows when its label is pointed at or its ⓘ
// pressed, not while the field is typed in: it would cover the next one. children: the control, as a
// function of the id it is to have.
export function FormField({ label, tip, className = '', children }) {
  const id = useId();
  return html`<div class=${'field' + (className ? ' ' + className : '')}>
    <${Tip} className="tip-line" tip=${tip}><label for=${id}>${label}</label><//>${children(id)}</div>`;
}

// ActionRow is a row like a switch's with something else at its end (a button).
export function ActionRow({ label, sub, note, children }) {
  const t = useTip(sub);
  return html`<div class=${'toggle-row' + t.host}>
    <span class="grow"><span class=${'tip-line' + t.at}><span class="title">${label}</span>${t.mark}${t.tip}</span>${
      note && html`<span class="sub note">${note}</span>`}</span>
    ${children}
  </div>`;
}

// NumberField is a whole number (or with step, a decimal) with its unit; hint is its tip, note what
// is the case now (what it uses), shown always.
export function NumberField({ label, value, unit, min, max, step = 1, onInput, hint, note }) {
  const t = useTip(hint, true);
  const id = useId();
  return html`<label class=${'field num-field' + t.host + t.at} for=${id + 'c'}><span class="tip-line" id=${id}>${label}${t.mark}</span>
    <span class="with-unit"><input type="number" id=${id + 'c'} inputmode=${step < 1 ? 'decimal' : 'numeric'} min=${min} max=${max} step=${step}
      aria-labelledby=${id} aria-describedby=${t.by} value=${value} onInput=${(e) => onInput(e.target.value)} /><span class="unit">${unit}</span></span>
    ${note && html`<span class="hint tight">${note}</span>`}${t.tip}</label>`;
}

function tipHost(el) {
  return el && el.closest ? el.closest('.has-tip') : null;
}

// tipPlace puts a tip above its title when below would run under the bottom of the window.
function tipPlace(host) {
  const at = host.classList.contains('tip-at') ? host : host.querySelector('.tip-at') || host;
  host.classList.toggle('tip-up', at.getBoundingClientRect().bottom > innerHeight * 0.62);
}

function tipToggle(e) {
  e.preventDefault(); // in a switch's row: not the switch
  e.stopPropagation();
  const host = tipHost(e.currentTarget);
  const open = !host.classList.contains('tip-open');
  for (const o of document.querySelectorAll('.tip-open')) o.classList.remove('tip-open');
  host.classList.remove('tip-hush');
  if (open) {
    tipPlace(host);
    host.classList.add('tip-open');
  }
}

// A tap or click on a tip closes it and does not reach the switch whose row it is in (a link in it
// still works).
function tipClick(e) {
  if (e.target.closest('a, button')) return;
  e.preventDefault();
  tipHost(e.currentTarget)?.classList.remove('tip-open');
}

if (typeof document !== 'undefined') {
  let over = null;
  document.addEventListener('pointerover', (e) => {
    const host = tipHost(e.target);
    for (const h of document.querySelectorAll('.tip-hush')) if (!h.contains(e.target)) h.classList.remove('tip-hush');
    if (host && host !== over && e.pointerType === 'mouse') tipPlace(host);
    over = host;
  });
  document.addEventListener('focusin', (e) => {
    const host = tipHost(e.target);
    for (const h of document.querySelectorAll('.tip-hush')) if (!h.contains(e.target)) h.classList.remove('tip-hush');
    if (host) tipPlace(host);
  });
  document.addEventListener('pointerdown', (e) => {
    for (const h of document.querySelectorAll('.tip-open')) if (!h.contains(e.target)) h.classList.remove('tip-open');
  }, true);
  document.addEventListener('keydown', (e) => {
    if (e.key !== 'Escape') return;
    for (const h of document.querySelectorAll('.tip-open, .has-tip:hover, .has-tip:focus-within')) {
      h.classList.remove('tip-open');
      h.classList.add('tip-hush');
    }
  });
}

// FilePick opens a file chooser from a button of the theme: a real button, so Tab, Enter and Space
// reach it, with the file input hidden beside it (reviews #119, #121). chosen, when given, names
// the file chosen (or says none is). onPick gets the input's change event.
export function FilePick({ label, icon, onPick, disabled, accept, multiple, directory, chosen, className = 'btn tonal' }) {
  const input = useRef(null);
  return html`<span class="file-pick">
    <button type="button" class=${className} disabled=${disabled} onClick=${() => input.current && input.current.click()}>
      ${icon && html`<${Icon} name=${icon} />`}${label}</button>
    <input ref=${input} type="file" class="visually-hidden" tabindex="-1" aria-hidden="true" accept=${accept} multiple=${multiple}
      webkitdirectory=${directory} disabled=${disabled} onChange=${onPick} />
    ${chosen !== undefined && html`<span class="file-chosen">${chosen || tr('尚未選擇檔案')}</span>`}
  </span>`;
}

// Cover shows a cover, or a placeholder when there is none or it fails to load. A failure belongs to
// that image: a reused Cover given another one tries it (review #12).
export function Cover({ id, size = 300, alt = '', className = '' }) {
  const [failedSrc, setFailedSrc] = useState(null);
  const src = coverURL(id, size);
  if (!src || failedSrc === src) {
    return html`<div class=${'cover placeholder ' + className} ...${placeholderA11y(alt)}><${Icon} name="album" size=${40} /></div>`;
  }
  return html`<img key=${src} class=${'cover ' + className} src=${src} alt=${alt} loading="lazy" onError=${() => setFailedSrc(src)} />`;
}

// Radio groups of buttons (role="radio") work as radio buttons do (review #271): the group is one tab
// stop, the one chosen (the first when none is), and the arrow keys choose the next or the previous
// one, round at the ends, Home and End the first and the last. radioKeys is the group's onKeyDown;
// rove(keys, value) gives each button's tabindex, by its key.
export function radioKeys(e) {
  const step = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 }[e.key];
  if (!step && e.key !== 'Home' && e.key !== 'End') return;
  const radios = [...e.currentTarget.querySelectorAll('[role="radio"]:not(:disabled)')];
  const at = radios.indexOf(document.activeElement);
  if (at < 0) return;
  e.preventDefault();
  const n = radios.length;
  const next = radios[e.key === 'Home' ? 0 : e.key === 'End' ? n - 1 : (at + step + n) % n];
  next.focus();
  next.click();
}
export function rove(keys, value) {
  const tab = keys.includes(value) ? value : keys[0];
  return (k) => (k === tab ? 0 : -1);
}

// placeholderA11y names a picture's placeholder as the picture would be (alt), or hides it where the
// picture is only decoration, its title beside it (alt ""): an image without a name is none (review #265).
export const placeholderA11y = (alt) => (alt ? { role: 'img', 'aria-label': alt } : { 'aria-hidden': 'true' });

// copyText: the clipboard API needs https; reached over plain http (an IP address), the old way.
export async function copyText(text) {
  try {
    await navigator.clipboard.writeText(text);
  } catch {
    const t = document.createElement('textarea');
    t.value = text;
    document.body.append(t);
    t.select();
    const ok = document.execCommand('copy');
    t.remove();
    if (!ok) throw new Error(tr('無法複製，請自己選取後複製。'));
  }
}

export function fmtTime(ms) {
  if (!ms || !isFinite(ms) || ms < 0) return '0:00';
  const s = Math.floor(ms / 1000);
  const hh = Math.floor(s / 3600), mm = Math.floor((s % 3600) / 60), ss = String(s % 60).padStart(2, '0');
  return hh ? `${hh}:${String(mm).padStart(2, '0')}:${ss}` : `${mm}:${ss}`;
}

export function fmtBytes(n) {
  if (!n) return '0 B';
  const u = ['B', 'KB', 'MB', 'GB', 'TB'];
  const i = Math.min(Math.floor(Math.log(n) / Math.log(1024)), u.length - 1);
  return `${(n / 1024 ** i).toFixed(i ? 1 : 0)} ${u[i]}`;
}

// "FLAC 96/24", "MP3 320k": what the listener cares about.
export function fmtQuality(a) {
  if (!a) return '';
  const f = (a.format === 'm4a' ? a.codec : a.format).toUpperCase();
  if (a.bit_depth) return `${f} ${a.sample_rate / 1000}/${a.bit_depth}`;
  return a.bitrate ? `${f} ${Math.round(a.bitrate / 1000)}k` : f;
}

// Spinner shows a wait, once it goes on (style.css).
export function Spinner() {
  return html`<div class="spinner" role="status" aria-label=${tr('載入中')}></div>`;
}

// PageTitle is a page's title. A page under another names that one first, as a link back to it, on
// the title's line: the title is where every page has it, and going in from that page leaves its
// name where it was.
export function PageTitle({ up, className, children }) {
  const h1 = html`<h1 class=${'page-title' + (className ? ' ' + className : '')}>${children}</h1>`;
  if (!up) return h1;
  return html`<div class="title-path"><a class="up" href=${href(up[0])}>${up[1]}</a><span class="sep" aria-hidden="true">›</span>${h1}</div>`;
}

// Tabs is a row of tabs, the chosen one (.active) in view where they are wider than the page.
export function Tabs({ label, role, children }) {
  const nav = useRef(), seen = useRef('');
  useLayoutEffect(() => {
    const a = nav.current.querySelector(':scope > .active');
    if (!a || a.textContent === seen.current) return;
    seen.current = a.textContent;
    const r = a.getBoundingClientRect(), box = nav.current.getBoundingClientRect();
    if (r.right > box.right) nav.current.scrollLeft += r.right - box.right + 24;
    else if (r.left < box.left) nav.current.scrollLeft += r.left - box.left - 24;
  });
  return html`<nav class="tabs" ref=${nav} role=${role} aria-label=${label}>${children}</nav>`;
}

export function Empty({ icon = 'note', children }) {
  return html`<div class="empty"><span class="empty-pic"><${Shape} /><${Icon} name=${icon} size=${48} /></span><p>${children}</p></div>`;
}

// ErrorBox shows an error with a retry button; when the server asked to wait (Retry-After), the
// button counts down first.
export function ErrorBox({ error, onRetry }) {
  const [left, setLeft] = useState(0);
  useEffect(() => {
    const until = Date.now() + ((error && error.retryAfter) || 0) * 1000;
    const tick = () => setLeft(Math.max(0, Math.ceil((until - Date.now()) / 1000)));
    tick();
    if (until <= Date.now()) return;
    const t = setInterval(tick, 1000);
    return () => clearInterval(t);
  }, [error]);
  if (!error) return null;
  return html`<div class="error-box" role="alert"><span>${error.message || String(error)}</span>
    ${onRetry && html`<button class="btn text" disabled=${left > 0} onClick=${onRetry}>${left > 0 ? tr('{left} 秒後可重試', { left }) : tr('重試')}</button>`}</div>`;
}

// useLoad runs an async loader and keeps loading / error / data together. Data loaded for other
// deps (another tab, another album) is never returned: rendering one tab's rows with another
// tab's component crashed the library page. A change of refresh (the library revision after an
// edit) loads again but keeps showing the current data meanwhile.
// kept: the last answers of the pages that name a place for theirs (keep), so going back to one shows
// it at once, where it was left, while it is read again (review 2.1).
const kept = new Map();

// keptAnswer and keepAnswer are that for a page that reads in its own way (the task page polls).
export const keptAnswer = (keep) => kept.get(keep);
export function keepAnswer(keep, data) {
  kept.delete(keep);
  kept.set(keep, data);
  if (kept.size > 40) kept.delete(kept.keys().next().value);
}

export function useLoad(loader, deps, refresh, keep) {
  const key = JSON.stringify(deps);
  const [state, setState] = useState(() => (keep && kept.has(keep) ? { key, loading: false, error: null, data: kept.get(keep) }
    : { key: null, loading: true, error: null, data: null }));
  const [tick, setTick] = useState(0);
  useEffect(() => {
    let alive = true;
    setState((s) => ({ ...s, loading: true, error: null }));
    loader().then(
      (data) => {
        if (keep) keepAnswer(keep, data);
        if (alive) setState({ key, loading: false, error: null, data });
      },
      (error) => alive && setState({ key, loading: false, error, data: null }),
    );
    return () => { alive = false; };
  }, [key, tick, refresh]);
  const fresh = state.key === key;
  return {
    loading: !fresh || state.loading,
    error: fresh ? state.error : null,
    data: fresh ? state.data : null,
    reload: () => setTick((t) => t + 1),
  };
}

// Boundary keeps a failing page from taking the whole app (navigation, player) down with it.
export function Boundary({ children }) {
  const [error, reset] = useErrorBoundary((e) => console.error(e));
  if (error) {
    return html`<div class="error-box" role="alert"><span>${tr('這個頁面發生錯誤：{String}', { String: String(error.message || error) })}</span>
      <button class="btn text" onClick=${reset}>${tr('重新載入')}</button></div>`;
  }
  return children;
}

// ---- toasts ----

export const toasts = createStore({ list: [] });
let toastSeq = 0;
export const dropToast = (id) => toasts.set((s) => ({ list: s.list.filter((t) => t.id !== id) }));

// toast shows a message; action { label, onClick } adds a button (for example "undo") and keeps
// the toast up longer.
export function toast(message, kind = 'info', action = null) {
  const id = ++toastSeq;
  toasts.set((s) => ({ list: [...s.list, { id, message, kind, action }] }));
  setTimeout(() => dropToast(id), action ? 8000 : kind === 'error' ? 6000 : 3500);
  return id; // for dropToast
}

export function Toasts() {
  const { list } = useStore(toasts);
  return html`<div class="toasts" aria-live="polite">
    ${list.map((t) => html`<div key=${t.id} class=${'toast ' + t.kind}><span>${t.message}</span>
      ${t.action && html`<button class="toast-action" onClick=${() => { dropToast(t.id); t.action.onClick(); }}>${t.action.label}</button>`}</div>`)}
  </div>`;
}

// ---- menus ----
// One popover menu at a time, anchored to the button that opened it, or where a right click was.
// items: { icon, label, onClick, danger } (falsy entries are skipped, so callers can write
// `cond && {...}`); '-' between two of them draws a line.

const menus = createStore({ menu: null });

// While a menu is up the keys are its own, not those of the dialog or the viewer under it. Its Esc
// is marked as taken: the menu can be gone by the time they hear of it.
export const menuHas = (e) => !!menus.get().menu || e.defaultPrevented;

export function openMenu(e, items) {
  e.stopPropagation();
  const opener = e.currentTarget;
  let rect;
  if (e.type === 'contextmenu') {
    e.preventDefault();
    rect = { top: e.clientY, bottom: e.clientY, right: e.clientX + menuW() }; // it opens to the right of the pointer
  } else {
    const r = opener.getBoundingClientRect();
    rect = { top: r.top, bottom: r.bottom, right: r.right };
  }
  // No line first, last, or twice in a row.
  const list = items.filter(Boolean).filter((it, i, all) => it !== '-' || (i > 0 && i < all.length - 1 && all[i + 1] !== '-'));
  menus.set({ menu: { rect, items: list, opener } });
}

const menuW = () => (/^zh/.test(lang.get().code) ? 240 : 296); // the same thing takes more room in the others

// closeMenu with refocus puts the keyboard focus back on the button that opened the menu.
const closeMenu = (refocus = false) => {
  const { menu } = menus.get();
  menus.set({ menu: null });
  if (refocus === true && menu?.opener?.isConnected) menu.opener.focus({ preventScroll: true });
};

// placeMenu puts a menu of this height below the button, or above it when only that side has
// room; when neither does but the window has, over the button, so no item is cut off. In a shorter
// window it takes the roomier side and scrolls inside: every item stays reachable (review #47).
function placeMenu(rect, height, vh = innerHeight) {
  const margin = 8, gap = 4;
  const below = vh - rect.bottom - gap - margin, above = rect.top - gap - margin;
  if (height > below && height > above && height <= vh - 2 * margin) return { top: vh - margin - height, maxHeight: height };
  if (height <= below || (height > above && below >= above)) return { top: rect.bottom + gap, maxHeight: below };
  return { bottom: vh - rect.top + gap, maxHeight: above };
}

export function MenuHost() {
  const { menu } = useStore(menus);
  const ref = useRef(null);
  useEffect(() => {
    if (!menu) return;
    const items = () => [...ref.current.querySelectorAll('[role=menuitem]')];
    if (ref.current) items()[0]?.focus({ preventScroll: true });
    const onKey = (e) => {
      if (!ref.current) return; // closed, this listener not yet gone
      if (e.key === 'Escape') {
        e.preventDefault();
        return closeMenu(true);
      }
      const list = items(), at = list.indexOf(document.activeElement);
      const to = { ArrowDown: at + 1, ArrowUp: at - 1, Home: 0, End: list.length - 1 }[e.key];
      if (to === undefined || !list.length) return;
      e.preventDefault();
      list[(to + list.length) % list.length].focus(); // scrolls a long menu to it
    };
    addEventListener('keydown', onKey);
    const away = () => closeMenu();
    addEventListener('resize', away);
    addEventListener('hashchange', away);
    return () => {
      removeEventListener('keydown', onKey);
      removeEventListener('resize', away);
      removeEventListener('hashchange', away);
    };
  }, [menu]);
  if (!menu) return null;
  const { rect, items } = menu;
  const lines = items.filter((it) => it === '-').length;
  const width = menuW(), height = (items.length - lines) * 48 + lines * 9 + 16;
  const left = Math.max(8, Math.min(rect.right - width, innerWidth - width - 8));
  const place = placeMenu(rect, height);
  const style = { left: left + 'px', width: width + 'px', maxHeight: place.maxHeight + 'px',
    ...(place.top !== undefined ? { top: place.top + 'px' } : { bottom: place.bottom + 'px' }) };
  // Scrolling the wheel outside the menu closes it; inside, it scrolls the menu.
  const onWheel = (e) => !ref.current?.contains(e.target) && closeMenu();
  return html`<div class="menu-scrim" onClick=${() => closeMenu(true)} onWheel=${onWheel}>
    <ul class="menu" role="menu" ref=${ref} style=${style} onClick=${(e) => e.stopPropagation()}>
      ${items.map((it, i) => (it === '-' ? html`<li key=${i} role="separator" class="menu-line"></li>`
        : html`<li key=${i} role="none"><button role="menuitem" class=${it.danger ? 'danger' : undefined} onClick=${() => { closeMenu(true); it.onClick(); }}>
          <${Icon} name=${it.icon} /><span>${it.label}</span></button></li>`))}
    </ul>
  </div>`;
}

// ---- layers: dialogs, now playing, the cover viewer (review #159) ----
// A layer covers the app: while one is open, going back (a phone's back gesture, the browser's
// button) closes the top one, not the page under it; focus goes into it and Tab stays there; what
// is under it is inert; closing it gives focus back to what opened it; and going to another page
// closes them all. However many are open, they take one entry of the history.

const layers = []; // open, the top one last: { el, close, opener, popped }
const FOCUSABLE = 'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

let inerted = []; // what inertUnderTop made inert

// pushLayer takes an entry of the history for the layers; it is the page's still, so the page is put
// back where it was when the history comes back to it (router.js).
const pushLayer = () => history.pushState({ kanadeLayer: true, kanadeEntry: history.state && history.state.kanadeEntry }, '');

function inertUnderTop() {
  for (const el of inerted) el.inert = false;
  inerted = [];
  const top = layers[layers.length - 1];
  if (!top || !top.el) return;
  const hide = (el) => {
    el.inert = true;
    inerted.push(el);
  };
  for (const el of [document.querySelector('.shell'), ...layers.slice(0, -1).map((l) => l.el)]) {
    if (!el) continue;
    if (!el.contains(top.el)) {
      hide(el);
      continue;
    }
    // The layer is inside it (a dialog a page shows itself): what is beside the way down to it.
    for (let at = top.el; at !== el; at = at.parentElement) {
      for (const other of at.parentElement.children) if (other !== at) hide(other);
    }
  }
}

// staying is called where something slow is asked for that leads to a page or opens something: what it
// returns says, once the answer is there, whether the user is still there, nothing opened since.
export function staying() {
  const page = location.hash, open = new Set(layers);
  return () => location.hash === page && layers.every((l) => open.has(l));
}

addEventListener('popstate', () => {
  const top = layers[layers.length - 1];
  if (!top || !history.state) return; // none: another page, which closes them all (hashchange)
  if (takingBack()) return pushLayer(); // the entry of the one before, this one opened meanwhile: not gone back from
  if (menus.get().menu) { // a menu over it closes first
    closeMenu(true);
    pushLayer();
    return;
  }
  if (top.hold()) { // stays: its entry is put back
    pushLayer();
    return;
  }
  top.popped = true;
  if (layers.length > 1) pushLayer(); // the rest keep their entry
  top.close();
});
addEventListener('hashchange', () => { // another page: nothing stays over it
  for (const l of [...layers].reverse()) {
    l.popped = true; // its entry is under the new page's: nothing to take back
    l.close();
  }
});
addEventListener('keydown', (e) => { // Tab goes round the top layer
  const top = layers[layers.length - 1];
  if (e.key !== 'Tab' || !top || !top.el || document.activeElement?.closest('.menu')) return;
  const list = [...top.el.querySelectorAll(FOCUSABLE)].filter((x) => x.offsetParent !== null || x === document.activeElement);
  if (!list.length) {
    e.preventDefault();
    return;
  }
  const i = list.indexOf(document.activeElement);
  if (i < 0 || (e.shiftKey && i === 0) || (!e.shiftKey && i === list.length - 1)) {
    e.preventDefault();
    list[e.shiftKey ? (i <= 0 ? list.length - 1 : i - 1) : (i < 0 || i === list.length - 1 ? 0 : i + 1)].focus();
  }
});

// useLayer makes the element of ref a layer while the component is shown; close closes it. focus,
// when given, is where focus goes (else the first element marked autofocus, else the layer). hold,
// when given, is asked before going back closes it: true keeps it open.
export function useLayer(ref, close, focus, hold) {
  const closing = useRef(close);
  closing.current = close;
  const holding = useRef(hold);
  holding.current = hold;
  // In the commit, before any timer: one dialog replacing another is open before the first one's
  // entry would be taken back.
  useLayoutEffect(() => {
    const layer = { el: ref.current, close: () => closing.current(), hold: () => !!(holding.current && holding.current()),
      opener: document.activeElement, popped: false };
    layers.push(layer);
    if (!(history.state && history.state.kanadeLayer)) pushLayer();
    inertUnderTop();
    const target = (focus && focus.current) || layer.el?.querySelector('[autofocus]') || layer.el;
    if (target) {
      if (target === layer.el && !target.hasAttribute('tabindex')) target.tabIndex = -1;
      target.focus({ preventScroll: true });
    }
    return () => {
      const i = layers.indexOf(layer);
      if (i >= 0) layers.splice(i, 1);
      inertUnderTop();
      const back = layer.opener;
      if (back && back.focus && document.contains(back) && !back.closest('[inert]')) back.focus({ preventScroll: true });
      // The last one closed by itself takes its entry back, unless another opens at once (one
      // dialog replacing another).
      if (!layers.length && !layer.popped) {
        setTimeout(() => {
          if (!layers.length && history.state && history.state.kanadeLayer) takeBack();
        }, 0);
      }
    };
  }, []);
}

// ---- dialog ----
// showDialog(render) puts one dialog on screen; render receives close(). That close closes this
// dialog only: called late (a save answered after it was left, its "discard" toast), it leaves the
// dialog opened since alone (review #299).

const dialogs = createStore({ dialog: null });
let dialogSeq = 0;

export function showDialog(render) {
  const dialog = { id: ++dialogSeq };
  const close = () => {
    if (dialogs.get().dialog === dialog) dialogs.set({ dialog: null });
  };
  dialog.render = () => render(close);
  dialogs.set({ dialog });
}

export function DialogHost() {
  const { dialog } = useStore(dialogs);
  // keyed: another dialog of the same kind starts afresh, nothing of the one before kept
  return dialog ? html`<${Fragment} key=${dialog.id}>${dialog.render()}<//>` : null;
}

// A dialog something was typed or chosen in stays open when the page around it is tapped, or on a
// back gesture made by mistake: what was entered is not lost. It closes with its own buttons, Esc,
// or the toast's "discard". A click that began in the dialog (selecting text, say) and ended
// outside it is no tap outside. Esc that ends a word being composed (Chinese, Japanese) is the
// input method's. What is chosen with buttons of the dialog's own sends no input or change: such a
// dialog says it is changed (dirty, #281).
export function Dialog({ title, onClose, children, actions, wide, dirty }) {
  const box = useRef(null);
  const touched = useRef(false), downOutside = useRef(false), told = useRef(0), toastID = useRef(0);
  const [nudged, setNudged] = useState(0);
  const hold = () => {
    if (!touched.current && !dirty) return false;
    setNudged((n) => n + 1);
    if (Date.now() - told.current > 8000) { // one toast up at a time
      told.current = Date.now();
      toastID.current = toast(tr('還有輸入的內容沒存，所以沒有關閉'), 'info', { label: tr('捨棄並關閉'), onClick: onClose });
    }
    return true;
  };
  // Its "discard" goes with it (review #299).
  useEffect(() => () => { if (toastID.current) dropToast(toastID.current); }, []);
  useLayer(box, onClose, undefined, hold);
  // A text longer than its box can be reached to scroll it with the keys, where nothing in it can
  // (review #347).
  const body = useRef(null);
  const reach = () => {
    const el = body.current;
    if (el.scrollHeight > el.clientHeight + 1 && !el.querySelector('a[href], button, input, select, textarea, [tabindex]')) el.tabIndex = 0;
    else el.removeAttribute('tabindex');
  };
  useEffect(reach);
  useEffect(() => {
    const sized = new ResizeObserver(reach);
    sized.observe(body.current);
    return () => sized.disconnect();
  }, []);
  useEffect(() => {
    const onKey = (e) => e.key === 'Escape' && !e.isComposing && e.keyCode !== 229 && !menuHas(e) && onClose();
    addEventListener('keydown', onKey);
    return () => removeEventListener('keydown', onKey);
  }, [onClose]);
  const outside = (e) => e.target === e.currentTarget;
  return html`<div class="scrim" onPointerDown=${(e) => { downOutside.current = outside(e); }}
    onClick=${(e) => outside(e) && downOutside.current && !hold() && onClose()}>
    <div class=${'dialog' + (wide ? ' wide' : '') + (nudged % 2 ? ' nudge' : nudged ? ' nudge2' : '')} role="dialog" aria-modal="true" aria-label=${title} ref=${box}
      onInput=${() => { touched.current = true; }} onChange=${() => { touched.current = true; }}>
      <h2 title=${typeof title === 'string' ? title : undefined}>${title}</h2>
      <div class="dialog-body" ref=${body}>${children}</div>
      ${actions && html`<div class="dialog-actions">${actions}</div>`}
    </div>
  </div>`;
}
