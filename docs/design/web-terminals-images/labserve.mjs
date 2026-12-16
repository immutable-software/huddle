// node labserve.mjs <repo> <port>: serves <repo>/ui/build like deploy/ui-nginx.conf, with the real header files
// (script hashes filled), and a stub /api/v1/me (a global Admin).
import { createServer } from 'node:http';
import { readFileSync, existsSync, statSync } from 'node:fs';
import { execFileSync } from 'node:child_process';
import { extname, join } from 'node:path';
const [repo, port] = process.argv.slice(2);
const root = join(repo, 'ui/build');
const hashes = execFileSync('node', [join(repo, 'ui/scripts/csp-hashes.mjs'), join(root, 'index.html')]).toString().trim();
const csp = (f) => /Content-Security-Policy "([^"]*)"/.exec(readFileSync(join(repo, 'deploy', f), 'utf8'))[1].replace('@SCRIPT_HASHES@', hashes);
const APP = csp('ui-security-headers.conf'), LAB = csp('ui-lab-headers.conf');
const types = { '.js': 'text/javascript', '.css': 'text/css', '.html': 'text/html', '.wasm': 'application/wasm', '.svg': 'image/svg+xml', '.json': 'application/json', '.webmanifest': 'application/manifest+json' };
createServer((req, res) => {
  const u = new URL(req.url, 'http://x');
  if (u.pathname === '/api/v1/me') { res.setHeader('content-type', 'application/json'); return res.end(JSON.stringify({ id: 'u-1', name: 'Lab', email: '', avatar: '', roles: [{ role: 'Admin', domain: 'global' }], multiple_organizations: false })); }
  if (u.pathname.startsWith('/api/')) { res.statusCode = 404; res.setHeader('content-type', 'application/json'); return res.end('{"error":"stub"}'); }
  let f = join(root, u.pathname);
  if (!existsSync(f) || statSync(f).isDirectory()) f = join(root, 'index.html');
  res.setHeader('Content-Security-Policy', u.pathname === '/lab/terminals' ? LAB : APP);
  res.setHeader('content-type', types[extname(f)] ?? 'application/octet-stream');
  res.end(readFileSync(f));
}).listen(+port, () => console.log('listening', port));
