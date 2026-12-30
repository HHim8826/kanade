// The texts of the web client (D17): what tr('…') and words(…) say, by the file they are in, and
// what is left in Chinese outside of them, which no language could change.
import { readFileSync, readdirSync } from 'node:fs';
import { join, relative } from 'node:path';

const CJK = /[　-〿぀-ヿ㐀-鿿＀-￯]/;
const STRING = /'(?:[^'\\\n]|\\.)*'/y;
const unquote = (s) => s.slice(1, -1).replace(/\\u([\da-f]{4})|\\(.)/gi, (_, u, c) => (u ? String.fromCharCode(parseInt(u, 16)) : c === 'n' ? '\n' : c));

// Chinese that is no text of the interface: names of the languages, words looked for in what sites
// and tags say.
const DATA = new Set(['js/i18n.js 繁體中文', 'js/i18n.js 简体中文', 'js/i18n.js 日本語', 'js/views/works.js 番组计划',
  'js/views/works.js 游戏', 'js/views/works.js 书籍', 'js/views/works.js 音乐', 'js/views/works.js 三次元']);

// textsIn finds the texts of one source.
export function textsIn(src) {
  const code = src.replace(/(^|\s)\/\/ .*$/gm, '$1');
  const said = [];
  let rest = '', at = 0;
  const string = (i) => {
    STRING.lastIndex = i;
    return STRING.exec(code);
  };
  for (const m of code.matchAll(/(?<![\w$.])(tr|words)\(\s*/g)) {
    if (m.index < at) continue;
    let i = m.index + m[0].length;
    if (m[1] === 'tr') {
      const s = string(i);
      if (!s) continue;
      said.push(unquote(s[0]));
      i += s[0].length;
    } else {
      for (let deep = 1; deep > 0 && i < code.length; i++) {
        const s = code[i] === "'" && string(i);
        if (s) {
          const t = unquote(s[0]);
          if (CJK.test(t)) said.push(t);
          i += s[0].length - 1;
        } else if (code[i] === '(') deep++;
        else if (code[i] === ')') deep--;
      }
    }
    rest += code.slice(at, m.index);
    at = i;
  }
  rest += code.slice(at);
  rest = rest.replace(/\/(?:\[(?:[^\]\\\n]|\\.)*\]|[^/\\\n[]|\\.)+\/[a-z]*(?=[.),;\s\]])/g, (r) => (CJK.test(r) ? '' : r)); // patterns
  return { said, loose: rest.match(/[　-〿぀-ヿ㐀-鿿＀-￯][^\n'"`<$]*/g) || [] };
}

export function sources(root) {
  const out = [];
  const walk = (d) => {
    for (const f of readdirSync(d, { withFileTypes: true })) {
      if (f.isDirectory()) walk(join(d, f.name));
      else if (f.name.endsWith('.js')) out.push(join(d, f.name));
    }
  };
  walk(join(root, 'js'));
  return out;
}

// texts are all there are (text -> the files it is in), and the Chinese outside of them.
export function texts(root) {
  const all = new Map(), loose = [];
  for (const f of sources(root)) {
    const file = relative(root, f), found = textsIn(readFileSync(f, 'utf8'));
    for (const t of found.said) all.set(t, [...(all.get(t) || []), file]);
    for (const l of found.loose) if (/[^\s·]/.test(l) && !DATA.has(`${file} ${l}`)) loose.push(`${file}: ${l}`);
  }
  return { all, loose };
}

const params = (s) => [...new Set([...s.matchAll(/\{(\w+)(?:\|[^{}|]*\|[^{}|]*)?\}/g)].map((m) => m[1]))].sort().join(' ');

// checkTexts says what is wrong with a language's file: { text: how it is said }.
export function checkTexts(code, dict, all) {
  const out = [];
  for (const t of all.keys()) if (!(t in dict)) out.push(`${code}: not said: ${t}`);
  for (const [t, s] of Object.entries(dict)) {
    if (!all.has(t)) out.push(`${code}: said, but nowhere in the client: ${t}`);
    if (typeof s !== 'string' || !s.trim()) {
      out.push(`${code}: empty: ${t}`);
      continue;
    }
    if (code !== 'en' && /\{\w+\|/.test(s)) out.push(`${code}: forms of a word where there is one: ${t}`);
    const forms = s.split('||');
    if (forms.length > (code === 'en' ? 2 : 1)) out.push(`${code}: too many forms: ${t}`);
    if (params(forms[forms.length - 1]) !== params(t) || forms.length > 1 && params(forms[0]).split(' ').some((p) => !params(t).split(' ').includes(p))) out.push(`${code}: other {names} than in: ${t}`);
    if (forms.length === 2) { // the first number named picks the form: no other may come before what differs
      let i = 0;
      while (i < forms[0].length && forms[0][i] === forms[1][i]) i++;
      if (params(forms[0].slice(0, i)).includes(' ')) out.push(`${code}: say {n|one|many} where a word has forms, as another {name} comes before the number: ${s}`);
    }
    if (code === 'en' && CJK.test(s.replace(/カラオケ|番组计划|inbox\/(重複|已處理)/g, ''))) out.push(`${code}: Chinese left in: ${s}`);
  }
  return out;
}
