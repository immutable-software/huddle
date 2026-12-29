// The phone session bar stays pinned when Chrome's address bar collapses (IMM-3680). Real Chromium, a replayed fake
// session, no cluster: serves ui/build (run `pnpm build` first), scrolls the stream at 390x844 with touch, then changes the
// viewport height (844 to 900, what Android Chrome does as the toolbar hides) and asserts the bar's top stays 0.
//
//   REPLAY=/dir/with/session.json+events.jsonl PLAYWRIGHT_CORE=/dir/with/node_modules node scripts/phone-bar-browser.mjs
//   (SHOTS=<dir> saves a screenshot; the dump comes from /workspace/notes/imm-3680/gen-dump.cjs)
// Not run in CI: it needs a browser.
import { createRequire } from 'node:module'; import http from 'node:http'; import fs from 'node:fs'; import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const ui = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const API = process.env.API || 'http://huddle-go-api.huddle-go-dev.svc.cluster.local';
// REPLAY=<dir>: serve a real session's dumped history (session.json, events.jsonl: one event per line, every kind)
// from this stub instead of proxying to dev, with the server's paging (see stream-scroll-replay.mjs). No token, no cluster.
const REPLAY = process.env.REPLAY || '';
const replayed = REPLAY ? (await import('./stream-scroll-replay.mjs')).loadReplay(REPLAY) : null;
const PROJECT = process.env.PROJECT || replayed?.project || 'd88a5b78-0196-48de-8fc8-42f8bc959847';
const SESSION = process.env.SESSION || replayed?.session || '5c0e3485-0000-4000-8000-000000003485';
const TOKEN = process.env.DEV_HUDDLE_TOKEN;
const MODE = process.argv[2] || 'check';
const SHOTS = process.env.SHOTS || '';
if (!TOKEN && !REPLAY) throw new Error('DEV_HUDDLE_TOKEN is not set (or set REPLAY=<dir>)');

function loadPlaywright() {
	for (const b of [process.env.PLAYWRIGHT_CORE, ui, process.cwd()].filter(Boolean)) {
		try {
			return createRequire(path.join(b, 'package.json'))('playwright-core');
		} catch {}
	}
	throw new Error('playwright-core not found: set PLAYWRIGHT_CORE=/dir/that/has/node_modules/playwright-core');
}
function findChrome() {
	if (process.env.CHROME) return process.env.CHROME;
	for (const cache of ['/opt/ms-playwright', path.join(os.homedir(), '.cache', 'ms-playwright')]) {
		if (!fs.existsSync(cache)) continue;
		for (const d of fs.readdirSync(cache).sort().reverse()) {
			for (const p of [path.join(cache, d, 'chrome-linux64', 'chrome'), path.join(cache, d, 'chrome-headless-shell-linux64', 'chrome-headless-shell')]) {
				if (fs.existsSync(p)) return p;
			}
		}
	}
	throw new Error('no Chromium found: set CHROME=/path/to/chrome');
}

// ---- the proxy: /api to the dev API with the token; the user routes a project token cannot read are stubbed.
const T = '2026-12-01T00:00:00Z';
const ORG = { id: '55755bb0-e66d-4a94-affb-df4ae132e3b3', slug: 'immutable-software', name: 'Immutable Software', personal: false, created_by: 'u-test', created_at: T, updated_at: T };
const STUBS = {
	'/api/v1/me': { id: 'u-test', name: 'Scroll Tester', email: 'scroll@test.invalid', avatar: '', multiple_organizations: false, roles: [{ role: 'Organization Owner', domain: `org:${ORG.id}` }] },
	'/api/v1/orgs': { organizations: [ORG] },
	'/api/v1/me/settings': { display: { messages: true, thoughts: true, tool_uses: true, hooks: false, timestamps: true }, theme: 'light', palette: 'blush', launch_on_subscription: false, updated_at: T },
	'/api/v1/me/notifications/count': { unread: 0, by_organization: [] },
	'/api/v1/session-invitations': { invitations: [] },
	'/api/v1/workflow-runs': { runs: [] },
	// The person's own activity listing: only the seeded session, which is how the home page finds its project.
	'/api/v1/activity': {
		sessions: [
			{
				id: SESSION,
				organization: { id: ORG.id, slug: ORG.slug, name: ORG.name },
				project: { id: PROJECT, slug: 'test-project', name: 'Test Project' },
				title: 'scroll test (IMM-3485, fake history)',
				status: 'idle',
				state: 'idle',
				waiting: false,
				attention: false,
				lost: false,
				detail: '',
				provider_name: 'Claude',
				model: 'claude-haiku-5-5',
				created_by: 'u-test',
				created_at: T,
				updated_at: T,
				state_since: T,
				sub_agents: []
			}
		]
	}
};
const proxied = [];
const proxy = http.createServer((req, res) => {
	const u = new URL(req.url, 'http://x');
	if (u.pathname === '/api/v1/listing/stream') {
		// The lists' live signal is per user; an open stream that says nothing is enough here.
		res.writeHead(200, { 'content-type': 'text/event-stream', 'cache-control': 'no-cache' });
		res.write(': stub\n\n');
		return;
	}
	if (STUBS[u.pathname] !== undefined && req.method === 'GET') {
		res.setHeader('content-type', 'application/json');
		res.end(JSON.stringify(STUBS[u.pathname]));
		return;
	}
	if (replayed) {
		// The page makes sure the person has a personal organization (a POST that only reads here).
		if (u.pathname === '/api/v1/me/personal-organization') {
			res.setHeader('content-type', 'application/json');
			res.end(JSON.stringify({ ...ORG, id: '00000000-0000-4000-8000-00000000beef', slug: 'scroll-tester', name: 'Scroll Tester', personal: true }));
			return;
		}
		replayed.serve(req, res, u, proxied);
		return;
	}
	const target = new URL(req.url, API);
	const headers = { ...req.headers, host: target.host, authorization: `Bearer ${TOKEN}` };
	delete headers.cookie;
	const up = http.request(target, { method: req.method, headers }, (r) => {
		proxied.push({ path: u.pathname, status: r.statusCode });
		res.writeHead(r.statusCode, r.headers);
		r.pipe(res);
	});
	up.on('error', () => {
		res.statusCode = 502;
		res.end();
	});
	req.pipe(up);
});
await new Promise((r) => proxy.listen(8080, '127.0.0.1', r));

const BASE = 'http://127.0.0.1:5173';
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const BUILD = ui + '/build';
if (!fs.existsSync(BUILD + '/index.html')) throw new Error('no build/: run `pnpm build` first');
const web = http.createServer((req, res) => {
	const u = new URL(req.url, 'http://x');
	if (u.pathname.startsWith('/api/') || u.pathname.startsWith('/auth')) {
		const r = http.request({ host: '127.0.0.1', port: 8080, path: req.url, method: req.method, headers: req.headers }, (x) => {
			res.writeHead(x.statusCode, x.headers);
			x.pipe(res);
		});
		req.pipe(r);
		return;
	}
	let f = path.join(BUILD, u.pathname);
	if (!fs.existsSync(f) || fs.statSync(f).isDirectory()) f = path.join(BUILD, 'index.html');
	res.setHeader('content-type', { '.js': 'text/javascript', '.css': 'text/css', '.svg': 'image/svg+xml', '.json': 'application/json' }[path.extname(f)] || 'text/html');
	res.end(fs.readFileSync(f));
}).listen(5173, '127.0.0.1');
const { chromium } = loadPlaywright();
const browser = await chromium.launch({ executablePath: findChrome(), args: ['--no-sandbox'] });
const ctx = await browser.newContext({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true, deviceScaleFactor: 2 });
const page = await ctx.newPage();
const fail = [];
const barTop = () => page.evaluate(() => Math.round(document.querySelector('[data-testid="phone-bar"]').getBoundingClientRect().top));
const check = async (what) => {
	const top = await barTop();
	console.log(`${what}: phone bar top ${top}`);
	if (top !== 0) fail.push(`${what}: phone bar top ${top}, want 0`);
};
await page.goto(`${BASE}/?session=${SESSION}`);
await page.waitForSelector('[data-testid="phone-bar"]', { timeout: 30000 });
await sleep(8000);
const cdp = await ctx.newCDPSession(page);
const swipe = async (n) => {
	for (let i = 0; i < n; i++) await cdp.send('Input.synthesizeScrollGesture', { x: 200, y: 300, yDistance: 400, speed: 1200, gestureSourceType: 'touch' });
	await sleep(500);
};
await check('at open');
await swipe(4);
await check('after scrolling');
// Android Chrome collapses its address bar on scroll: the viewport gets taller (IMM-3680). Emulate it mid-scroll.
await page.setViewportSize({ width: 390, height: 900 });
await sleep(500);
await check('after the toolbar collapses (844 to 900)');
await swipe(3);
await check('after scrolling more');
await page.setViewportSize({ width: 390, height: 844 });
await sleep(500);
await check('after the toolbar returns (900 to 844)');
if (SHOTS) await page.screenshot({ path: path.join(SHOTS, 'scrolled.png') });
await browser.close();
web.close();
proxy.close();
if (fail.length) {
	console.error('FAIL\n' + fail.join('\n'));
	process.exit(1);
}
console.log('ok');
process.exit(0);
