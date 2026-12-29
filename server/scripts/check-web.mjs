// Checks the web client, which has no build step to catch mistakes: every module parses, every
// named import exists in the module it comes from, and every named import is used; the components in
// templates and the functions of i18n.js called are there; and every text is said in every language.
//
//   node server/scripts/check-web.mjs [server/internal/web/static]
//
// Exits non-zero when something is wrong (CI runs it).

import { execFileSync } from 'node:child_process';
import { copyFileSync, mkdtempSync, readFileSync, readdirSync, rmSync, statSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, relative, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { checkTexts, texts } from './texts.mjs';

const root = resolve(process.argv[2] || join(dirname(fileURLToPath(import.meta.url)), '..', 'internal', 'web', 'static'));
const files = [];
const walk = (d) => {
  for (const f of readdirSync(d)) {
    const p = join(d, f);
    if (statSync(p).isDirectory()) {
      if (f !== 'vendor') walk(p);
    } else if (p.endsWith('.js')) {
      files.push(p);
    }
  }
};
walk(join(root, 'js'));

const problems = [];
const name = (f) => relative(root, f);

// Syntax: as an ES module (the client is served as modules; .mjs makes node read it as one).
const tmp = mkdtempSync(join(tmpdir(), 'check-web-'));
try {
  for (const f of files) {
    const copy = join(tmp, 'm.mjs');
    copyFileSync(f, copy);
    try {
      execFileSync(process.execPath, ['--check', copy], { stdio: 'pipe' });
    } catch (e) {
      problems.push(`${name(f)}: ${String(e.stderr).split('\n').filter(Boolean).slice(0, 4).join(' | ').replaceAll(copy, name(f))}`);
    }
  }
} finally {
  rmSync(tmp, { recursive: true, force: true });
}

const exportsOf = new Map();
const exported = (file) => {
  if (!exportsOf.has(file)) {
    const src = readFileSync(file, 'utf8');
    const names = new Set();
    for (const m of src.matchAll(/export\s+(?:async\s+)?(?:function\*?|const|let|var|class)\s+([A-Za-z_$][\w$]*)/g)) names.add(m[1]);
    for (const m of src.matchAll(/export\s*\{([^}]*)\}/g)) {
      for (const x of m[1].split(',')) {
        const n = x.trim().split(/\s+as\s+/).pop().trim();
        if (n) names.add(n);
      }
    }
    exportsOf.set(file, names);
  }
  return exportsOf.get(file);
};

for (const f of files) {
  const src = readFileSync(f, 'utf8');
  for (const m of src.matchAll(/import\s*\{([^}]*)\}\s*from\s*(['"])([^'"]+)\2/g)) {
    const from = m[3];
    const target = resolve(dirname(f), from);
    let names;
    try {
      names = exported(target);
    } catch {
      problems.push(`${name(f)}: imports ${from}, which does not exist`);
      continue;
    }
    for (const spec of m[1].split(',').map((x) => x.trim()).filter(Boolean)) {
      const [orig, local = orig] = spec.split(/\s+as\s+/).map((x) => x.trim());
      if (!names.has(orig)) problems.push(`${name(f)}: '${orig}' is not exported by ${from}`);
      // A use is the name on its own: not part of a longer name, not a property (a.name), but
      // spread (...name) counts.
      const uses = src.split(new RegExp(`(?<![\\w$])(?<!(?<!\\.\\.)\\.)${local.replaceAll('$', '\\$')}(?![\\w$])`)).length - 1;
      if (uses < 2) problems.push(`${name(f)}: '${local}' is imported but not used`);
    }
  }
}

// What a template or a call names, and nothing imports or declares, fails only once it is drawn.
const i18n = [...exported(join(root, 'js', 'i18n.js'))].filter((x) => /^[a-z]/.test(x));
for (const f of files) {
  const src = readFileSync(f, 'utf8').replace(/(^|\s)\/\/ .*$/gm, '$1');
  const used = new Set([...src.matchAll(/<\$\{([A-Z]\w*)\}?/g)].map((m) => m[1]));
  for (const x of i18n) if (new RegExp(`(?<![\\w$.])${x}\\(`).test(src)) used.add(x);
  for (const x of used) {
    const said = new RegExp(`(?:function\\*?|const|let|class)\\s+${x}(?![\\w$])|(?:import|const|let)\\s*\\{[^}]*(?<![\\w$])${x}(?![\\w$])[^}]*\\}|:\\s*${x}(?=\\s*[,}=])`);
    if (!said.test(src)) problems.push(`${name(f)}: '${x}' is used, but not imported or declared`);
  }
}

// The texts of the interface (js/i18n.js): none outside of tr, and all of them in every language.
const { all, loose } = texts(root);
for (const l of loose) problems.push(`Chinese outside of tr: ${l}`);
for (const f of readdirSync(join(root, 'locales'))) {
  problems.push(...checkTexts(f.replace('.json', ''), JSON.parse(readFileSync(join(root, 'locales', f), 'utf8')), all));
}

// What the server says as a code is said here in the same words (D17): the edit log's sentences.
const table = (src, from, line) => new Map([...src.slice(src.indexOf(from)).split(/^\}/m)[0].matchAll(line)].map((m) => [m[1], m[2]]));
const compare = (what, server, client) => {
  if (!server.size) problems.push(`${what}: none found in the server`);
  for (const [k, t] of server) if (client.get(k) !== t) problems.push(`${what} ${k}: the server says ${t}, the client ${client.get(k) || 'nothing'}`);
  for (const k of client.keys()) if (!server.has(k)) problems.push(`${what} ${k}: only in the client`);
};
const go = (f) => readFileSync(resolve(root, '../..', f), 'utf8');
const codes = new Map([...go('reason/table.go').matchAll(/^\t\{"(\w+)", \[\]string\{([^]*?)\}\},$/gm)].map((m) => [m[1], m[2]]));
const client = table(readFileSync(join(root, 'js/reasons.js'), 'utf8'), 'const reasons =', /^ {2}(\w+): \(p?\) => tr\('([^']+)'/gm);
if (!codes.size) problems.push('reason: none found in the server');
for (const [k, said] of client) {
  if (!codes.has(k)) problems.push(`reason ${k}: only in the client`);
  else for (const [p] of said.matchAll(/\{\w+\}/g)) if (!codes.get(k).includes(p)) problems.push(`reason ${k}: the server does not give ${p}`);
}
for (const k of codes.keys()) if (!client.has(k)) problems.push(`reason ${k}: the client does not say it`);
compare('edit', table(go('library/said.go'), 'var summaries =', /"([\w.]+)":\s+"([^"]+)"/g),
  table(readFileSync(join(root, 'js/edits.js'), 'utf8'), 'const summaries =', /'([\w.]+)': .*?tr\('([^'#]+)/g));

if (problems.length) {
  console.log(problems.join('\n'));
  console.log(`${problems.length} problem(s) in ${files.length} files`);
  process.exit(1);
}
console.log(`web client ok (${files.length} files, ${all.size} texts)`);
