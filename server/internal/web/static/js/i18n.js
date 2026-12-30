import { createStore, useStore } from './store.js';

// The interface's languages (D17). The texts stand in the source in Traditional Chinese, and that
// text is their key: tr('已選 {n} 首', { n }) looks it up in the language chosen (locales/<code>.json)
// and says it as it stands when there is none. So Traditional Chinese needs no file, and a text
// missing in a file shows in Chinese, never as a key. scripts/check-web.mjs finds what a file lacks,
// has too much of, or names wrong. A word that needs saying in two ways elsewhere has "##" and a note
// after it (tr('關閉##off')): part of the key, not of what is said.
//
// Names of songs, artists and albums, lyrics, paths and what the server's owner typed are never
// given to tr but as parameters, which stand as they are.
export const LOCALES = [
  { code: 'zh-Hant', name: '繁體中文', tag: 'zh-TW' },
  { code: 'zh-Hans', name: '简体中文', tag: 'zh-CN' },
  { code: 'en', name: 'English', tag: 'en-US' },
  { code: 'ja', name: '日本語', tag: 'ja-JP' },
];
const BASE = LOCALES[0];
const KEY = 'kanade.locale'; // a code, or 'auto': as the browser's; nothing: never chosen, the base

// lang: the language shown (code), the locale its dates and numbers are written in (tag), what was
// chosen (choice), and its texts (null: the source's own).
export const lang = createStore({ code: BASE.code, tag: BASE.tag, choice: '', texts: null });
export const useLang = () => useStore(lang, (s) => s.code);

// matching is the language of ours a browser's language tag asks for, or null. Chinese goes by its
// script, or where none is said by the region; "zh" alone is the base.
export function matching(tag) {
  let l;
  try {
    l = new Intl.Locale(tag);
  } catch {
    return null;
  }
  if (l.language !== 'zh') return LOCALES.find((x) => x.code === l.language) || null;
  const hans = l.script ? l.script === 'Hans' : ['CN', 'SG', 'MY'].includes(l.region);
  return LOCALES.find((x) => x.code === (hans ? 'zh-Hans' : 'zh-Hant'));
}

const browsers = () => (navigator.languages && navigator.languages.length ? navigator.languages : [navigator.language]).filter(Boolean);
export function browserLocale(tags = browsers()) {
  for (const t of tags) {
    const l = matching(t);
    if (l) return l;
  }
  return BASE;
}

// regional is how a language's dates and numbers are written here: as in the browser's own region of
// it (en-GB), else in the usual one.
function regional(l) {
  if (l === BASE) return l.tag;
  return browsers().find((t) => /-/.test(t) && matching(t) === l) || l.tag;
}

function saved() {
  try {
    return localStorage.getItem(KEY) || '';
  } catch {
    return ''; // no storage: for this visit
  }
}

// ---- the texts ----

const files = new Map(); // code -> its texts, or a promise of them
function load(l) {
  if (l === BASE) return Promise.resolve(null);
  if (!files.has(l.code)) {
    files.set(l.code, fetch(new URL(`../locales/${l.code}.json`, import.meta.url), { signal: AbortSignal.timeout(15000) })
      .then((r) => (r.ok ? r.json() : Promise.reject(new Error('HTTP ' + r.status))))
      .catch((e) => {
        files.delete(l.code); // asked for again the next time
        throw e;
      }));
  }
  return files.get(l.code);
}

// localeOf is the language a choice stands for.
const localeOf = (choice) => (choice === 'auto' ? browserLocale() : LOCALES.find((x) => x.code === choice) || BASE);

// shownChoice is what the picker says: the choice made, or, its language not shown (its file could
// not be loaded when the page opened), the one that is.
export const shownChoice = ({ choice, code } = lang.get()) => (choice && localeOf(choice).code === code ? choice : code);

let asked = 0;
async function show(choice) {
  const n = ++asked, l = localeOf(choice);
  let texts;
  try {
    texts = await load(l);
  } catch (e) {
    if (n !== asked) return; // another was chosen meanwhile: that this one failed is no matter
    throw e;
  }
  if (n !== asked) return;
  document.documentElement.lang = l.code;
  plurals = new Intl.PluralRules(l.code);
  lang.set({ code: l.code, tag: regional(l), choice, texts });
}

// follow shows a language chosen before, or in another tab. Its file not to be had, it is asked for a
// few times more, unless another is chosen meanwhile, here or there (review #336).
let turn = 0;
function follow(choice) {
  const mine = ++turn;
  const tryIt = (left) => show(choice).catch(() => {
    if (left > 0) setTimeout(() => { if (mine === turn) tryIt(left - 1); }, 10_000);
  });
  return tryIt(4);
}

// startLang shows the language chosen before. Its file not there in five seconds, the page goes on
// in the base and changes once the file has come.
export function startLang() {
  const choice = saved();
  lang.set({ choice });
  return Promise.race([follow(choice), new Promise((r) => { setTimeout(r, 5000); })])
    .then(() => { document.documentElement.lang = lang.get().code; }); // js/theme-init.js took it as loaded
}

// chooseLang shows a language and keeps the choice, or fails and leaves all as it was.
export async function chooseLang(choice) {
  turn++;
  await show(choice);
  if (lang.get().choice !== choice) return; // another was chosen meanwhile
  try {
    localStorage.setItem(KEY, choice);
  } catch { /* for this visit only */ }
}

// Chosen in another tab, it is shown here too.
addEventListener('storage', (e) => {
  if (e.key === KEY && e.newValue) follow(e.newValue);
});

// ---- saying them ----

let plurals = new Intl.PluralRules(BASE.code);
const counted = (v) => typeof v === 'number' || (typeof v === 'string' && /^\d[\d,.]*$/.test(v));

const isOne = (v) => counted(v) && plurals.select(Number(String(v).replace(/,/g, ''))) === 'one';

// tr says a text in the language shown. {name} in it stands for a parameter: a number, a string, or
// an element or a list of them, and then what comes back is a list for html. A text of a language
// that tells one from many has its forms (as Intl.PluralRules names and orders them: one, other)
// between "||", and the first number named in it says which; where several numbers are named, words
// have theirs beside them: {n} {n|song|songs}.
export function tr(text, params) {
  const { texts } = lang.get();
  let s = (texts && texts[text]) || text.replace(/##.*$/, '');
  if (!params) return s;
  if (s.includes('||')) {
    const forms = s.split('||');
    const by = [...forms[0].matchAll(/\{(\w+)\}/g)].map((m) => params[m[1]]).find(counted);
    s = forms[isOne(by) ? 0 : 1];
  }
  const parts = [];
  let rich = false, at = 0;
  for (const m of s.matchAll(/\{(\w+)(?:\|([^{}|]*)\|([^{}|]*))?\}/g)) {
    let v = params[m[1]];
    if (m[2] !== undefined) v = isOne(v) ? m[2] : m[3];
    if (v === null || v === undefined || typeof v === 'boolean') v = '';
    if (typeof v === 'object') rich = true;
    parts.push(s.slice(at, m.index), v);
    at = m.index + m[0].length;
  }
  parts.push(s.slice(at));
  return rich ? parts : parts.join('');
}

// Said is an error a page may keep showing: it is said in the language shown when it is read, not in
// the one it came about in (review #335). say says it: () => tr(…).
export class Said extends Error {
  constructor(say) {
    super();
    this.say = say;
  }
  get message() {
    return this.say ? this.say() : ''; // read once as it is made, for its stack
  }
}

// words is a table made as the page loads (an object, a list, or lists in them) whose texts are said
// in the language shown at the time they are read: names[kind], or each of tabs.map(…).
export function words(table) {
  const out = Array.isArray(table) ? [] : {};
  for (const [k, v] of Object.entries(table)) {
    if (typeof v === 'string') Object.defineProperty(out, k, { get: () => tr(v), enumerable: true });
    else out[k] = v && typeof v === 'object' && !(v instanceof Set) ? words(v) : v;
  }
  return out;
}

// sentences puts whole sentences one after another (what is empty left out), with a space between
// where the language has one. For html, which drops the line breaks of its template.
export function sentences(...list) {
  const said = list.filter(Boolean);
  return lang.get().code === 'en' ? said.flatMap((s, i) => (i ? [' ', s] : [s])) : said;
}

// Dates, times and numbers as the language shown writes them, the hours of a day 0 to 23 in all.
export const fmtDate = (at, how) => new Date(at).toLocaleDateString(lang.get().tag, how);
export const fmtClock = (at, how) => new Date(at).toLocaleTimeString(lang.get().tag, { hourCycle: 'h23', ...how });
export const fmtMoment = (at, how) => new Date(at).toLocaleString(lang.get().tag, { hourCycle: 'h23', ...how });
export const fmtNumber = (n, how) => new Intl.NumberFormat(lang.get().tag, how).format(n);
