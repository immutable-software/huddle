// Usage: node chunks.mjs <ui dir>. Maps the Vite manifest to per-library lazy chunks and their sizes.
import { readFileSync, statSync } from 'node:fs';
import { gzipSync } from 'node:zlib';
const dir = process.argv[2] + '/.svelte-kit/output/client/';
const m = JSON.parse(readFileSync(dir + '.vite/manifest.json', 'utf8'));
const size = (f) => { const b = readFileSync(dir + f); return [b.length, gzipSync(b).length]; };
const kb = ([a, g]) => `${(a / 1024).toFixed(1)} KiB (gzip ${(g / 1024).toFixed(1)})`;
// Static closure of an entry.
function closure(key, seen = new Set()) {
  if (seen.has(key)) return seen; seen.add(key);
  for (const i of m[key].imports ?? []) closure(i, seen);
  return seen;
}
const files = (keys) => { const s = new Set(); for (const k of keys) { const e = m[k]; s.add(e.file); for (const c of e.css ?? []) s.add(c); for (const a of e.assets ?? []) s.add(a); } return s; };
for (const [k, e] of Object.entries(m)) {
  if (/lab\/terminals/.test(k)) { console.log('PAGE', k, e.file, kb(size(e.file)), 'dynamic:', (e.dynamicImports ?? []).length); }
}
const dyn = Object.entries(m).filter(([k]) => /node_modules/.test(k) && /ghostty|xterm|wterm/.test(k));
for (const [k, e] of dyn) {
  const all = files(closure(k));
  let t = [0, 0];
  for (const f of all) { const s = size(f); t[0] += s[0]; t[1] += s[1]; }
  console.log(k.replace(/.*node_modules\//, ''), '->', e.file, 'own', kb(size(e.file)), 'with deps', kb(t), e.isDynamicEntry ? 'dynamic' : 'STATIC');
}
// Does any non-lab entry statically reach a terminal chunk?
const libFiles = new Set(dyn.map(([, e]) => e.file));
for (const [k, e] of Object.entries(m)) {
  if (!e.isEntry || /lab\/terminals/.test(k)) continue;
  for (const c of closure(k)) if (libFiles.has(m[c].file)) console.log('LEAK', k, '->', m[c].file);
}
console.log('checked entries', Object.values(m).filter((e) => e.isEntry).length);
