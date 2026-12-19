// The session stream's scrolling, checked in a REAL Chromium against a REAL API (IMM-3485, IMM-3499). jsdom has no layout, so
// the earlier scroll fixes (#430, #431) passed their unit tests and were still worse in use; this is the check that counts.
//
//   DEV_HUDDLE_TOKEN=... node scripts/stream-scroll-browser.mjs [probe|check|runaway]
//   REPLAY=/dir/with/session.json+events.jsonl node scripts/stream-scroll-browser.mjs [check|runaway]
//
// It starts `vite dev` from this checkout, a proxy on :8080 that forwards /api to the dev API with the project token
// (and stubs the few user routes a project token is refused), and drives Chromium (playwright-core) on the seeded
// session (see /workspace/notes/dev-scroll-test-session.md) at desktop 1280x800 and phone 390x844 (touch).
//
// Env: DEV_HUDDLE_TOKEN (required, never logged), API (default the dev API service), PROJECT, SESSION, CHROME,
// PLAYWRIGHT_CORE (a dir with node_modules/playwright-core), SHOTS (a dir for screenshots), VIEWPORTS (desktop,phone),
// SKIP_PAGES (skip the scroll-to-top part), VERBOSE. `probe` only opens the session and lists its API reads. `pin`
// (IMM-3499) opens it from its URL and from Home at CPU slowdowns (CPU=1,4,8) and checks it settles at 100%, also
// through simulated late layout.
// Not run in CI: it needs a browser and the dev cluster.
import { createRequire } from 'node:module';
import http from 'node:http';
import fs from 'node:fs';
import os from 'node:os';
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

const { createServer } = await import('vite');
const vite = await createServer({ root: ui, logLevel: 'error', server: { port: 5173, strictPort: true, host: '127.0.0.1' } });
await vite.listen();
const BASE = 'http://127.0.0.1:5173';

const { chromium } = loadPlaywright();
const browser = await chromium.launch({ executablePath: findChrome(), args: ['--no-sandbox'] });
const VIEWPORTS = {
	desktop: { viewport: { width: 1280, height: 800 }, hasTouch: false },
	phone: { viewport: { width: 390, height: 844 }, hasTouch: true }
};
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// ---- what the page shows: the element that scrolls the stream, the newest entry and the composer.
async function snap(page) {
	return page.evaluate(() => {
		const sc = window.__streamScroller?.() ?? null;
		const rows = sc ? [...sc.querySelectorAll('[data-entry-key], [data-entry], .entry, article, li')].filter((e) => e.getBoundingClientRect().height > 0) : [];
		const vis = rows.find((e) => {
			const r = e.getBoundingClientRect();
			const top = sc === document.scrollingElement ? 0 : sc.getBoundingClientRect().top;
			return r.bottom > top + 1;
		});
		return {
			scroller: sc ? (sc === document.scrollingElement ? 'document' : sc.className.toString().slice(0, 60)) : null,
			scrollTop: sc ? Math.round(sc.scrollTop) : null,
			scrollHeight: sc?.scrollHeight ?? null,
			clientHeight: sc?.clientHeight ?? null,
			firstVisible: vis ? vis.textContent.replace(/\s+/g, ' ').trim().slice(0, 50) : null
		};
	});
}

// Find the element that actually scrolls the stream: the nearest scrollable ancestor of the thread (or the document).
const FIND_SCROLLER = () => {
	window.__streamScroller = () => {
		const markers = [...document.querySelectorAll('*')].filter((e) => /\[1[23]\d\]/.test(e.textContent ?? '') && e.children.length === 0);
		let el = markers[markers.length - 1] ?? null;
		while (el && el !== document.body) {
			const s = getComputedStyle(el);
			if (/(auto|scroll)/.test(s.overflowY) && el.scrollHeight > el.clientHeight) return el;
			el = el.parentElement;
		}
		return document.scrollingElement;
	};
};

async function openSession(name) {
	const ctx = await browser.newContext({ ...VIEWPORTS[name], deviceScaleFactor: 1 });
	const page = await ctx.newPage();
	await page.addInitScript(FIND_SCROLLER);
	const reqs = [];
	const t0 = Date.now();
	if (process.env.VERBOSE) {
		page.on('pageerror', (e) => console.log('pageerror', e.message));
		page.on('console', (m) => m.type() === 'error' && console.log('console', m.text().slice(0, 200)));
	}
	page.on('request', (r) => {
		const u = new URL(r.url());
		if (u.pathname.startsWith('/api/')) reqs.push({ t: Date.now() - t0, path: u.pathname.replace(/\/api\/v1\/projects\/[^/]+\/sessions\/[^/]+/, '…/S'), q: u.search });
	});
	await page.goto(`${BASE}/?session=${SESSION}`);
	return { ctx, page, reqs, t0 };
}

// ---- in the page: a recorder of the stream's geometry, sampled every frame, and the measures the checks read.
const RECORDER = () => {
	const sc = () => document.scrollingElement;
	window.__geo = () => {
		const e = sc();
		// The composer's sticky area (status lines and notes over the box are part of it), else the box itself.
		let comp = document.querySelector('[data-testid="composer"]');
		for (let el = comp; el && el !== document.body; el = el.parentElement) {
			if (getComputedStyle(el).position === 'sticky') {
				comp = el;
				break;
			}
		}
		const rows = [...document.querySelectorAll('.streambox li.entry')];
		const last = rows[rows.length - 1];
		const vh = window.innerHeight;
		const first = rows.find((r) => r.getBoundingClientRect().bottom > 0 && r.getBoundingClientRect().height > 0);
		const sent = document.querySelector('[data-testid="older-sentinel"]');
		const sr = sent?.getBoundingClientRect();
		return {
			top: Math.round(e.scrollTop),
			height: e.scrollHeight,
			client: e.clientHeight,
			rows: rows.length,
			lastTop: last ? Math.round(last.getBoundingClientRect().top) : null,
			lastBottom: last ? Math.round(last.getBoundingClientRect().bottom) : null,
			composerTop: comp ? Math.round(comp.getBoundingClientRect().top) : null,
			// The stream's own bottom: under the newest entry it may hold a status line ("2 background agents running").
			streamBottom: Math.round(document.querySelector('.streambox')?.getBoundingClientRect().bottom ?? 0),
			firstKey: first?.dataset.key ?? null,
			firstTop: first ? Math.round(first.getBoundingClientRect().top) : null,
			firstText: first ? first.textContent.replace(/\s+/g, ' ').trim().slice(0, 40) : null,
			// The entries on screen, top down, with where they sit: the anchors a page load must not move.
			onScreen: rows
				.filter((r) => r.getBoundingClientRect().bottom > 0 && r.getBoundingClientRect().top < vh)
				.slice(0, 60)
				.map((r) => ({ key: r.dataset.key, top: Math.round(r.getBoundingClientRect().top) })),
			// The first entry in the DOM, whether on screen or not: what an anchor read with querySelector picks.
			domFirst: rows[0] ? { key: rows[0].dataset.key, top: Math.round(rows[0].getBoundingClientRect().top), text: rows[0].textContent.replace(/\s+/g, ' ').trim().slice(0, 40) } : null,
			sentinelInView: !!sr && sr.bottom > 0 && sr.top < vh,
			hasSentinel: !!sent,
			sentinelHeight: sr ? Math.round(sr.height) : null,
			vh
		};
	};
	// The geometry at the instant each history page is asked for: what the reader was looking at when it loaded.
	window.__reqGeo = [];
	const f = window.fetch;
	window.fetch = function (input, init) {
		const url = typeof input === 'string' ? input : input.url;
		if (/\/events\?.*before_seq=/.test(url)) window.__reqGeo.push({ t: Date.now(), geo: window.__geo() });
		return f.call(this, input, init);
	};
	// Every frame: when the page grows or shrinks by more than 150px (a page put in above), how far the entries that
	// were on screen in the frame before moved in the frame after. 0 means the reader's view did not move.
	window.__jumps = [];
	// IMM-3499: every frame from load, how far the page sits from its bottom and how tall it is (the pin on open).
	window.__pinLog = [];
	const t0 = Date.now();
	// `momentum` is how far the same entry moved in the frame before (a fling still running): the reader's own motion
	// carrying on, which the insert frame shows too and is not a jump.
	let prev = null;
	let prev2 = null;
	let pending = null;
	const frame = () => {
		if (document.querySelector('.streambox')) {
			const g = window.__geo();
			if (window.__pinLog.length < 4000) window.__pinLog.push({ t: Date.now() - t0, dist: g.height - g.client - g.top, height: g.height, rows: g.rows });
			if (prev && Math.abs(g.height - prev.height) > 30) {
				const now = new Map(g.onScreen.map((a) => [a.key, a.top]));
				// The lowest entry on screen that is still there: rows pinned to the stream's start (repository clones,
				// a message in flight) stay at the top whatever goes in under them, so they cannot tell (IMM-3485).
				const kept = prev.onScreen.findLast((a) => now.has(a.key));
				const was = kept && prev2 ? prev2.onScreen.find((a) => a.key === kept.key) : null;
				const j = { t: Date.now(), grown: g.height - prev.height, topBefore: prev.top, topAfter: g.top, drift: kept ? now.get(kept.key) - kept.top : null, momentum: was ? kept.top - was.top : 0, painted: null };
				window.__jumps.push(j);
				// rAF runs before the frame's ResizeObserver callbacks (the component's hold corrects there, before the
				// paint): the next frame shows what was painted.
				if (kept) {
					pending = { j, key: kept.key, top: kept.top };
					// Where it sits in the document in the insert frame: a later change of that is content moving.
					Object.assign(j, { key: kept.key, keyTop: kept.top, keyDoc: now.get(kept.key) + g.top });
				}
			} else if (pending) {
				const now = window.__topOf(pending.key);
				pending.j.painted = now === null ? null : now - pending.top;
				pending = null;
			}
			prev2 = prev;
			prev = g;
		}
		requestAnimationFrame(frame);
	};
	requestAnimationFrame(frame);
	// Where an entry with this key sits now (viewport px), or null when it is gone.
	window.__topOf = (key) => {
		const el = [...document.querySelectorAll('.streambox li.entry')].find((r) => r.dataset.key === key);
		return el ? Math.round(el.getBoundingClientRect().top) : null;
	};
};

async function open(name) {
	const ctx = await browser.newContext({ ...VIEWPORTS[name], deviceScaleFactor: 1 });
	const page = await ctx.newPage();
	await page.addInitScript(RECORDER);
	if (process.env.VERBOSE) page.on('pageerror', (e) => console.log('pageerror', e.message));
	const hist = []; // the backward reads: the history pages
	const t0 = Date.now();
	page.on('request', (r) => {
		const u = new URL(r.url());
		if (/\/sessions\/[^/]+\/events$/.test(u.pathname) && u.searchParams.has('before_seq')) hist.push({ t: Date.now() - t0, before: Number(u.searchParams.get('before_seq')) });
	});
	await page.goto(`${BASE}/?session=${SESSION}`);
	await page.waitForSelector('.streambox li.entry', { timeout: 60000 });
	return { ctx, page, hist, t0 };
}
const geo = (page) => page.evaluate(() => window.__geo());
// Wait until no history read has started for `quiet` ms (and the page has had time to settle).
async function settle(hist, quiet = 2500, max = 20000) {
	const start = Date.now();
	let n = hist.length;
	let since = Date.now();
	while (Date.now() - start < max) {
		await sleep(100);
		if (hist.length !== n) {
			n = hist.length;
			since = Date.now();
		}
		if (Date.now() - since >= quiet) return;
	}
}

// One step of the reader scrolling up: a mouse wheel notch, or a touch drag (CDP's synthetic touch scroll).
async function scrollUp(page, how, px) {
	// Over the middle of the stream's box, so the stream (not a side pane) is what scrolls.
	const r = await page.evaluate(() => {
		const b = document.querySelector('.streambox').getBoundingClientRect();
		return { x: Math.round(b.left + b.width / 2), y: Math.round(Math.min(window.innerHeight / 3, window.innerHeight - 200)) };
	});
	if (how === 'wheel') {
		await page.mouse.move(r.x, r.y);
		await page.mouse.wheel(0, -px);
	} else {
		// A finger dragging down the screen, in moves of 25px, then lifted: the page scrolls up by about px.
		const cdp = await page.context().newCDPSession(page);
		const y0 = Math.max(60, r.y - 100);
		const pt = (y) => [{ x: r.x, y, id: 1 }];
		await cdp.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: pt(y0) });
		// The finger stops once a page has been asked for: the frame the page goes in then holds no drag of the reader's.
		const asked = await page.evaluate(() => window.__reqGeo.length);
		for (let d = 25; d <= px; d += 25) {
			await cdp.send('Input.dispatchTouchEvent', { type: 'touchMove', touchPoints: pt(y0 + d) });
			await sleep(8);
			if ((await page.evaluate(() => window.__reqGeo.length)) > asked) {
				// Held still until the page is in (as a reader resting a finger), so no fling runs over the insert.
				const jumps = await page.evaluate(() => window.__jumps.length);
				for (let w = 0; w < 100 && (await page.evaluate(() => window.__jumps.length)) === jumps; w++) await sleep(50);
				break;
			}
		}
		// Rested before lifting, so no fling carries on into the next step: a page asked for by a fling would go in
		// while the view still moves on its own (measured at up to 6px past the fling's own motion; see IMM-3485).
		await sleep(150);
		await cdp.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] });
		await cdp.detach();
	}
}

// IMM-3499: the jump control. On origin/main before the change it was a text button shown only with unseen entries.
const JUMP = '[data-testid="jump-latest"], button.jump:not([data-testid="agent-jump"])';
const jumpState = (page) =>
	page.evaluate((sel) => {
		const b = document.querySelector(sel);
		const r = b?.getBoundingClientRect();
		const shown = !!b && r.height > 0 && r.bottom > 0 && r.top < innerHeight && getComputedStyle(b).visibility !== 'hidden';
		let comp = document.querySelector('[data-testid="composer"]');
		for (let el = comp; el && el !== document.body; el = el.parentElement) {
			if (getComputedStyle(el).position === 'sticky') {
				comp = el;
				break;
			}
		}
		const box = document.querySelector('.streambox')?.getBoundingClientRect();
		const e = document.scrollingElement;
		return {
			shown,
			label: b?.getAttribute('aria-label') ?? null,
			title: b?.getAttribute('title') ?? null,
			text: b?.textContent.replace(/\s+/g, ' ').trim() ?? null,
			glyph: !!b?.querySelector('svg'),
			w: r ? Math.round(r.width) : null,
			h: r ? Math.round(r.height) : null,
			right: r && box ? Math.round(box.right - r.right) : null,
			aboveComposer: r && comp ? Math.round(comp.getBoundingClientRect().top - r.bottom) : null,
			dist: e.scrollHeight - e.clientHeight - e.scrollTop
		};
	}, JUMP);
// The button's background (must be opaque) and its glyph/text contrast, in every palette and both modes.
const jumpColours = (page) =>
	page.evaluate((sel) => {
		const b = document.querySelector(sel);
		if (!b) return null;
		const rgb = (c) => {
			const m = c.match(/rgba?\(([^)]+)\)/);
			if (m) {
				const p = m[1].split(/[ ,/]+/).filter(Boolean).map(Number);
				return [p[0], p[1], p[2], p[3] ?? 1];
			}
			// color(srgb r g b / a) and other spaces: resolve through a canvas.
			const cx = document.createElement('canvas').getContext('2d');
			cx.fillStyle = c;
			cx.fillRect(0, 0, 1, 1);
			const d = cx.getImageData(0, 0, 1, 1).data;
			return [d[0], d[1], d[2], d[3] / 255];
		};
		const lum = ([r, g, bb]) => {
			const f = (v) => ((v /= 255) <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4);
			return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(bb);
		};
		const ids = new Set();
		for (const ss of document.styleSheets) {
			let rules = [];
			try {
				rules = [...ss.cssRules];
			} catch {}
			const walk = (list) => {
				for (const r of list) {
					if (r.cssRules) walk([...r.cssRules]);
					const m = r.selectorText?.match(/data-palette=['"]?([\w-]+)/);
					if (m) ids.add(m[1]);
				}
			};
			walk(rules);
		}
		const root = document.documentElement;
		const keep = [root.getAttribute('data-palette'), root.getAttribute('data-theme')];
		const out = [];
		for (const id of [...ids].sort()) {
			for (const theme of ['light', 'dark']) {
				root.setAttribute('data-palette', id);
				root.setAttribute('data-theme', theme);
				root.style.colorScheme = theme;
				const cs = getComputedStyle(b);
				const bg = rgb(cs.backgroundColor);
				const fg = rgb(cs.color);
				const [l1, l2] = [lum(fg), lum(bg)].sort((x, y) => y - x);
				out.push({ id, theme, alpha: bg[3], ratio: Math.round(((l1 + 0.05) / (l2 + 0.05)) * 100) / 100 });
			}
		}
		keep[0] === null ? root.removeAttribute('data-palette') : root.setAttribute('data-palette', keep[0]);
		keep[1] === null ? root.removeAttribute('data-theme') : root.setAttribute('data-theme', keep[1]);
		root.style.colorScheme = '';
		return out;
	}, JUMP);

const results = [];
const fail = [];
function check(name, ok, detail) {
	results.push({ name, ok, detail });
	if (!ok) fail.push(name);
	console.log(`${ok ? 'PASS' : 'FAIL'} ${name}: ${detail}`);
}

// The link to a session tab: Files and Shell are buttons in the bar; Participants is the same URL with its tab.
async function tabLink(page, tab) {
	if (tab === 'participants') {
		const files = await page.getAttribute('a[aria-label="Files"]', 'href').catch(() => null);
		return files ? files.replace(/([?&]tab=)files\b/, '$1participants') : null;
	}
	const a = await page.$(`a[aria-label="${tab === 'files' ? 'Files' : 'Shell'}"]`);
	return a ? a.getAttribute('href') : null;
}
// Open a tab as its link does (a client-side navigation that keeps the scroll), through an anchor of the page's own.
async function goTab(page, tab) {
	const href = await tabLink(page, tab);
	if (!href || !/participants/.test(href) || tab !== 'participants') {
		await page.click(`a[aria-label="${tab === 'files' ? 'Files' : 'Shell'}"]`);
		return;
	}
	await page.evaluate((h) => {
		const a = Object.assign(document.createElement('a'), { href: h });
		a.setAttribute('data-sveltekit-noscroll', '');
		document.body.append(a);
		a.click();
		a.remove();
	}, href);
	await page.waitForSelector('[data-testid="participants-panel"]', { timeout: 10000 });
}

async function runViewport(name) {
	const how = VIEWPORTS[name].hasTouch ? 'touch' : 'wheel';
	const { ctx, page, hist } = await open(name);
	await settle(hist);
	const g0 = await geo(page);
	console.log(`[${name}] open: history reads ${hist.length} ${JSON.stringify(hist)}; geo ${JSON.stringify(g0)}`);
	if (SHOTS) await page.screenshot({ path: path.join(SHOTS, `${name}-open.png`) });
	// What sits between the newest entry and the composer, when anything does.
	if (process.env.VERBOSE) console.log(`[${name}] between newest and composer: ${JSON.stringify(await page.evaluate(({ a, b }) => { const out = []; for (let y = a + 4; y < b; y += 20) { const el = document.elementFromPoint(innerWidth / 2, y); out.push(`${y}:${el?.tagName}.${(el?.className?.toString() ?? '').slice(0, 40)} "${(el?.textContent ?? '').trim().slice(0, 40)}"`); } return out; }, { a: g0.lastBottom, b: g0.composerTop }))}`);
	// 1. one page on open.
	check(`${name} 1 one page on open`, hist.length === 1, `history reads on open: ${hist.length}`);
	// 2. the newest entry whole, just above the composer.
	const gap = g0.composerTop - g0.lastBottom;
	const slack = g0.composerTop - g0.streamBottom;
	// An entry that with the status lines under it is taller than the view cannot be whole at the bottom (IMM-3499 holds
	// the scroll at 100%): then its end must sit above the composer.
	const tall = g0.streamBottom - g0.lastTop > g0.composerTop;
	check(`${name} 2 newest entry whole above composer`, (g0.lastTop >= 0 || tall) && gap >= 0 && slack >= -1 && slack <= 48, `last entry ${g0.lastTop}..${g0.lastBottom}, composer area top ${g0.composerTop} (gap ${gap}px; the stream ends ${slack}px above it${g0.streamBottom - g0.lastBottom > 24 ? `, with ${g0.streamBottom - g0.lastBottom}px of status lines under the entry` : ''}), scrollTop ${g0.top}/${g0.height - g0.client}`);

	// P (IMM-3499): pinned at 100% once layout has settled, with no input: wait for the height to hold still for 1.5s.
	{
		let last = await page.evaluate(() => document.scrollingElement.scrollHeight);
		let since = Date.now();
		for (const start = Date.now(); Date.now() - start < 15000 && Date.now() - since < 1500; ) {
			await sleep(100);
			const h = await page.evaluate(() => document.scrollingElement.scrollHeight);
			if (h !== last) {
				last = h;
				since = Date.now();
			}
		}
		const log = await page.evaluate(() => window.__pinLog.slice());
		const end = log[log.length - 1];
		// Frames, once the first entries were in, that sat more than 1px short (a rAF sample: before that frame's own
		// ResizeObserver correction, so an upper bound on what was painted).
		const firstRows = log.findIndex((l) => l.rows > 0);
		const short = log.slice(firstRows).filter((l) => l.dist > 1);
		const lastChange = log.reduce((t, l, i) => (i && l.height !== log[i - 1].height ? l.t : t), 0);
		check(`${name} P pinned at 100% after open`, end.dist <= 1, `settled distance from bottom ${end.dist}px (scrollHeight ${end.height}); last height change at ${lastChange}ms; frames short >1px after first rows ${short.length}/${log.length - firstRows} (worst ${short.reduce((m, l) => Math.max(m, l.dist), 0)}px, last at ${short.length ? short[short.length - 1].t : '-'}ms)`);
	}

	// J (IMM-3499): the jump control. Hidden at the bottom; after scrolling up past the newest entry a glyph button at the
	// bottom right above the composer, labelled "Jump to latest"; a click lands at the bottom and hides it.
	{
		const j0 = await jumpState(page);
		check(`${name} J1 jump hidden at bottom`, !j0.shown, `shown ${j0.shown} at ${j0.dist}px from bottom`);
		for (let k = 0; k < 12; k++) {
			const g = await geo(page);
			if (g.lastTop > g.composerTop + 4 && g.height - g.client - g.top > g.client) break;
			await scrollUp(page, how, 200);
			await sleep(150);
		}
		await sleep(700);
		const g = await geo(page);
		const j1 = await jumpState(page);
		const placed = j1.shown && j1.right !== null && j1.right >= -1 && j1.right <= 48 && j1.aboveComposer >= 0 && j1.aboveComposer <= 48;
		check(`${name} J2 arrow when newest out of view`, g.lastTop > g.composerTop && j1.shown && j1.glyph && /^Jump to latest( \(\d+ new\))?$/.test(j1.label ?? '') && j1.title === 'Jump to latest' && placed && j1.h <= 44, `newest entry top ${g.lastTop} vs composer ${g.composerTop}; shown ${j1.shown}, glyph ${j1.glyph}, label "${j1.label}", title "${j1.title}", text "${j1.text}", ${j1.w}x${j1.h}px, ${j1.right}px from the stream's right, ${j1.aboveComposer}px above the composer`);
		const cols = j1.shown ? await jumpColours(page) : null;
		const bad = (cols ?? []).filter((c) => c.alpha < 1 || c.ratio < 4.5);
		check(`${name} J3 opaque, AA in every palette`, !!cols && cols.length >= 2 && bad.length === 0, cols ? `${cols.length} palette x mode; min contrast ${Math.min(...cols.map((c) => c.ratio))}, min alpha ${Math.min(...cols.map((c) => c.alpha))}${bad.length ? `; failing ${bad.map((c) => `${c.id}/${c.theme} ${c.ratio}:${c.alpha}`).join(', ')}` : ''}` : 'no control');
		if (SHOTS && j1.shown) {
			const r = await page.evaluate((sel) => document.querySelector(sel).getBoundingClientRect().toJSON(), JUMP);
			const vw = VIEWPORTS[name].viewport.width;
			const w = Math.min(vw, 360);
			await page.screenshot({ path: path.join(SHOTS, `${name}-arrow.png`), clip: { x: vw - w, y: Math.max(0, r.top - 120), width: w, height: 200 } });
		}
		if (j1.shown) {
			if (how === 'touch') await page.tap(JUMP);
			else await page.click(JUMP);
		}
		let j2 = await jumpState(page);
		for (let w = 0; w < 30 && (j2.dist > 1 || j2.shown); w++) {
			await sleep(100);
			j2 = await jumpState(page);
		}
		await sleep(1000);
		const j3 = await jumpState(page);
		check(`${name} J4 click lands at bottom, arrow hides`, j1.shown && j3.dist <= 1 && !j3.shown, `after click ${j2.dist}px from bottom, 1s later ${j3.dist}px; shown ${j3.shown}`);
	}

	// 3. scroll up to the top of what is loaded, step by step; each arrival must load ONE page, keep the view still,
	// and leave the sentinel out of view until the reader scrolls up again.
	const loads = [];
	let steps = 0;
	const STEP = name === 'phone' ? 500 : 400;
	while (!process.env.SKIP_PAGES && loads.length < 4 && steps < 400) {
		steps++;
		const before = hist.length;
		const g = await geo(page);
		await scrollUp(page, how, STEP);
		await sleep(250);
		if (hist.length === before) continue;
		// A page was asked for: what was on screen at that instant, and where it is once the page is in.
		await settle(hist, 2000, 15000);
		const reqs = await page.evaluate(() => window.__reqGeo.slice());
		const at = reqs[before]?.geo ?? g;
		const after = await geo(page);
		// The first entry on screen when it was asked that is still there (a fold the page joins is re-keyed).
		const tops = await page.evaluate((list) => list.map((a) => ({ ...a, now: window.__topOf(a.key) })), at.onScreen);
		const kept = tops.findLast((a) => a.now !== null) ?? null;
		// Of the entries on screen when the page was asked for, how many sit where they were (within 4px) after it.
		const stayed = tops.filter((a) => a.now !== null && Math.abs(a.now - a.top) <= 4);
		const movedKeys = tops.filter((a) => a.now !== null && Math.abs(a.now - a.top) > 4).map((a) => a.key);
		const anchorNow = kept?.now ?? null;
		at.firstTop = kept?.top ?? at.firstTop;
		const reads = hist.length - before;
		// Then the reader keeps still: no page may be read, ever (the runaway read one every ~300ms).
		const still0 = hist.length;
		await sleep(5000);
		const idleReads = hist.length - still0;
		const jumps = await page.evaluate((t) => window.__jumps.filter((j) => j.t >= t), reqs[before]?.t ?? 0);
		const jump = jumps.find((j) => j.grown > 0);
		// From the frame before the page went in to settled: the load's own effect, without the input that asked for it.
		const settledTop = jump?.key ? await page.evaluate((k) => window.__topOf(k), jump.key) : null;
		const settledDrift = settledTop === null ? null : settledTop - jump.keyTop;
		// The same entry's move in the document from the insert frame to settled (content above it changing), and the
		// scroll's own move then: a touch move sent just before the ask can land after the insert (the reader's drag).
		const docMove = settledTop === null ? null : settledTop + after.top - jump.keyDoc;
		const readerScroll = jump ? after.top - jump.topAfter : 0;
		loads.push({ settledDrift, docMove, readerScroll, painted: jump ? jump.painted : null, stayed: `${stayed.length}/${tops.length}${movedKeys.length ? ` (moved: ${movedKeys.join(',')})` : ''}`, idleReads, jumpDrift: jump ? jump.drift : 'none', momentum: jump ? jump.momentum : 0, reads, topAt: at.top, topAfter: after.top, grown: after.height - at.height, anchor: at.firstText, anchorTopBefore: at.firstTop, anchorTopAfter: anchorNow, sentinelInView: after.sentinelInView });
		console.log(`[${name}] sentinel heights: at the ask ${at.sentinelHeight}, after ${after.sentinelHeight}`);
		console.log(`[${name}] ${how} step ${steps}: ${reads} read(s) at t=${hist[before].t}ms; scrollTop ${g.top} -> ${at.top} (asked) -> ${after.top}; height +${after.height - at.height}; first visible "${at.firstText}" top ${at.firstTop} -> ${anchorNow}; sentinel in view after: ${after.sentinelInView}; at insert: ${JSON.stringify(jump ?? null)}`);
		if (SHOTS && loads.length === 1) await page.screenshot({ path: path.join(SHOTS, `${name}-after-page.png`) });
	}
	const oneEach = loads.length >= 3 && loads.every((l) => l.reads === 1);
	check(`${name} 3a one page per arrival at the top`, oneEach, `pages ${loads.length}, reads per arrival [${loads.map((l) => l.reads)}]`);
	// The frame before the page went in against the frame after: the reader's own scrolling in between is not counted.
	// A fling still running moves the view by about as much in the insert frame as in the frame before: only the
	// difference is the load's.
	check(`${name} 3d no page while the reader keeps still (5s after each)`, loads.length >= 3 && loads.every((l) => l.idleReads === 0), `reads in the 5s after each page [${loads.map((l) => l.idleReads)}]`);
	// A page that added under 150px leaves no insert frame to read: its anchor from the ask to settled is the measure.
	// The reader's own motion is not the load's: a drag that stops as the page is asked moves 0 in the insert frame,
	// a fling still running moves on by about its own speed.
	const own = (d, m) => Math.abs(d) <= 4 || Math.abs(d - m) <= 4;
	const step = how === 'touch' ? 25 : 0;
	const settled = (l) => l.settledDrift !== null && (Math.abs(l.settledDrift) <= 4 || (Math.abs(l.docMove) <= 4 && Math.abs(l.readerScroll) <= step));
	const still = loads.length >= 3 && loads.every((l) => typeof l.jumpDrift === 'number' && own(l.painted ?? l.jumpDrift, l.momentum) && settled(l));
	check(`${name} 3b view does not move`, still, `drift painted px [${loads.map((l) => l.painted ?? '-')}], at the insert rAF [${loads.map((l) => l.jumpDrift)}], insert to settled [${loads.map((l) => l.settledDrift ?? '-')}] of which content [${loads.map((l) => l.docMove ?? '-')}] and the reader's last drag [${loads.map((l) => l.readerScroll)}], fling in the frame before [${loads.map((l) => l.momentum)}]; from ask to settled [${loads.map((l) => (l.anchorTopAfter === null ? 'gone' : l.anchorTopAfter - l.anchorTopBefore))}]; on-screen entries kept in place [${loads.map((l) => l.stayed)}]`);
	// A page shorter than the view can leave the sentinel in view at the top: then the scroll must have moved by
	// what it added (3b) and nothing load until the reader goes up again (3d).
	const out = loads.length >= 3 && loads.every((l) => (!l.sentinelInView && l.topAfter > 0) || l.grown < VIEWPORTS[name].viewport.height);
	check(`${name} 3c sentinel out of view after each page of a screen or more`, out, `scrollTop after [${loads.map((l) => l.topAfter)}], sentinel in view [${loads.map((l) => l.sentinelInView)}], page heights [${loads.map((l) => l.grown)}]`);

	// Tab return: from up in the history, to Files and back, then to the shell and back.
	for (const tab of ['files', 'participants', 'shell']) {
		// The Shell button is hidden where session shells are off (IMM-3489): nothing to return from.
		if (!(await tabLink(page, tab))) {
			console.log(`SKIP ${name} tab ${tab}: no ${tab} button on this deployment`);
			continue;
		}
		// Somewhere in the middle of what is loaded, well away from the top and the bottom.
		await page.evaluate(() => window.scrollTo({ top: Math.round((document.scrollingElement.scrollHeight - innerHeight) / 2), behavior: 'instant' }));
		await sleep(600);
		const g = await geo(page);
		const n = hist.length;
		await page.evaluate(() => (window.__marker = document.querySelector('.streambox')));
		await goTab(page, tab);
		await sleep(1200);
		const away = await page.evaluate(() => ({ top: Math.round(scrollY), height: document.scrollingElement.scrollHeight, url: location.pathname + location.search, chat: !!document.querySelector('[data-testid="session-chat"]') }));
		if (process.env.VERBOSE) console.log(`[${name}] on ${tab}: ${JSON.stringify(away)}`);
		await page.click('a[aria-label="Stream"]');
		await sleep(400);
		if (process.env.VERBOSE) console.log(`[${name}] back: same stream box ${await page.evaluate(() => window.__marker === document.querySelector('.streambox'))}, url ${await page.evaluate(() => location.pathname + location.search)}`);
		const back = await geo(page);
		await settle(hist, 2500, 10000);
		const later = await geo(page);
		const moved = Math.abs(back.top - g.top);
		check(`${name} tab ${tab} return keeps place`, moved <= 4 && hist.length === n && later.top === back.top, `scrollTop ${g.top} -> ${away.top} on ${tab} (page ${away.height}px) -> ${back.top} back -> ${later.top} settled; history reads after return ${hist.length - n}`);
	}
	// And from the bottom (pinned): back at the bottom, nothing read.
	for (const tab of ['files', 'participants']) {
		await page.evaluate(() => window.scrollTo({ top: document.scrollingElement.scrollHeight, behavior: 'instant' }));
		await sleep(800);
		const n = hist.length;
		await goTab(page, tab);
		await sleep(1200);
		await page.click('a[aria-label="Stream"]');
		await settle(hist, 2500, 10000);
		const gb = await geo(page);
		check(`${name} tab ${tab} return at bottom`, hist.length === n && gb.height - gb.client - gb.top <= 12, `distance from bottom ${gb.height - gb.client - gb.top}px, history reads ${hist.length - n}`);
	}
	if (SHOTS) await page.screenshot({ path: path.join(SHOTS, `${name}-tab-return.png`) });
	await ctx.close();
}

if (MODE === 'check') {
	for (const name of (process.env.VIEWPORTS || 'desktop,phone').split(',')) await runViewport(name);
	console.log(`\n| result | check | detail |\n|---|---|---|\n${results.map((r) => `| ${r.ok ? 'PASS' : 'FAIL'} | ${r.name} | ${r.detail.replace(/\|/g, '/')} |`).join('\n')}\n`);
	console.log(fail.length ? `FAILED ${fail.length}/${results.length}: ${fail.join('; ')}` : `ALL ${results.length} PASSED`);
	process.exitCode = fail.length ? 1 : 0;
}

// Scroll up like a person until the first history page is asked for, then take the hands off for IDLE ms and log
// every page asked for meanwhile: when, the scroll at the ask, the DOM's first entry and the first one on screen.
if (MODE === 'runaway') {
	for (const name of (process.env.VIEWPORTS || 'desktop,phone').split(',')) {
		const how = VIEWPORTS[name].hasTouch ? 'touch' : 'wheel';
		const { ctx, page, hist } = await open(name);
		await settle(hist);
		const g0 = await geo(page);
		console.log(`[${name}] open: reads ${hist.length}, scrollTop ${g0.top}/${g0.height - g0.client}, rows ${g0.rows}, DOM first ${JSON.stringify(g0.domFirst)}`);
		const n0 = hist.length;
		let steps = 0;
		while (hist.length === n0 && steps++ < 500) {
			await scrollUp(page, how, name === 'phone' ? 500 : 400);
			await sleep(120);
		}
		const tStop = Date.now();
		console.log(`[${name}] first page asked after ${steps} ${how} steps; hands off now`);
		await sleep(Number(process.env.IDLE || 10000));
		// NUDGES: then that many more single steps up, each followed by hands off, as a reader reaching the top again.
		for (let k = 0; k < Number(process.env.NUDGES || 0); k++) {
			const before = hist.length;
			const gb = await geo(page);
			await scrollUp(page, how, name === 'phone' ? 500 : 400);
			await sleep(Number(process.env.IDLE || 10000));
			const ga = await geo(page);
			console.log(`[${name}] nudge ${k + 1}: scrollTop ${gb.top} -> ${ga.top}, ${hist.length - before} page(s) read in ${process.env.IDLE || 10000}ms hands off, sentinel in view ${ga.sentinelInView}`);
		}
		const reqs = await page.evaluate(() => window.__reqGeo.slice());
		const g1 = await geo(page);
		const jumps = await page.evaluate(() => window.__jumps.slice());
		for (const [i, r] of reqs.slice(n0).entries()) {
			const g = r.geo;
			const j = jumps.find((x) => x.t >= r.t);
			console.log(`  page ${i + 1} at +${r.t - tStop}ms: scrollTop ${g.top} height ${g.height} sentinel ${g.sentinelInView}; DOM first ${g.domFirst?.key} top ${g.domFirst?.top} "${g.domFirst?.text}"; first on screen ${g.firstKey} top ${g.firstTop} "${g.firstText}"; next insert ${j ? `grown ${j.grown} top ${j.topBefore}->${j.topAfter} drift ${j.drift}` : 'none'}`);
		}
		const unseen = await page.evaluate(() => document.querySelector('button.jump, [data-testid="jump-latest"]')?.textContent?.trim() ?? [...document.querySelectorAll('button')].find((b) => /Jump to latest/.test(b.textContent))?.textContent.trim() ?? null);
		console.log(`[${name}] in ${process.env.IDLE || 10000}ms with no input: ${hist.length - n0} page(s) read; scrollTop now ${g1.top}, height ${g1.height}; jump button "${unseen}"`);
		if (SHOTS) await page.screenshot({ path: path.join(SHOTS, `runaway-${name}.png`) });
		await ctx.close();
	}
}

// IMM-3499: open the session several ways (straight to its URL, or from Home by its link) at several CPU slowdowns (a
// phone is 4-6x slower than this pod), with no input, and report where the page settles against its bottom.
if (MODE === 'pin') {
	for (const name of (process.env.VIEWPORTS || 'desktop,phone').split(',')) {
		for (const rate of (process.env.CPU || '1,4,8').split(',').map(Number)) {
			for (const via of ['url', 'home']) {
				const ctx = await browser.newContext({ ...VIEWPORTS[name], deviceScaleFactor: 1 });
				const page = await ctx.newPage();
				await page.addInitScript(RECORDER);
				const cdp = await ctx.newCDPSession(page);
				await cdp.send('Emulation.setCPUThrottlingRate', { rate });
				if (via === 'url') await page.goto(`${BASE}/?session=${SESSION}`);
				else {
					await page.goto(`${BASE}/`);
					const a = page.locator(`a[href*="${SESSION}"]`).first();
					await a.waitFor({ timeout: 60000 });
					await a.click();
				}
				await page.waitForSelector('.streambox li.entry', { timeout: 90000 });
				let last = -1;
				let since = Date.now();
				for (const start = Date.now(); Date.now() - start < 30000 && Date.now() - since < 2500; ) {
					await sleep(150);
					const h = await page.evaluate(() => document.scrollingElement.scrollHeight);
					if (h !== last) {
						last = h;
						since = Date.now();
					}
				}
				const log = await page.evaluate(() => window.__pinLog.slice());
				const end = await page.evaluate(() => {
					const e = document.scrollingElement;
					return { dist: e.scrollHeight - e.clientHeight - e.scrollTop, height: e.scrollHeight };
				});
				const firstRows = log.findIndex((l) => l.rows > 0);
				const short = log.slice(firstRows).filter((l) => l.dist > 1);
				check(`${name} cpu ${rate}x via ${via} pinned`, end.dist <= 1, `settled ${end.dist}px from bottom (height ${end.height}); frames short ${short.length}/${log.length - firstRows}, worst ${short.reduce((m, l) => Math.max(m, l.dist), 0)}px`);
				// Late layout, as images, code blocks and folds settle in real use: the newest entry grows in many small
				// steps from timers (between frames, so growth can land after a follow and before its scroll event).
				await page.evaluate(
					() =>
						new Promise((done) => {
							const rows = document.querySelectorAll('.streambox li.entry');
							const host = rows[rows.length - 1];
							const t0 = performance.now();
							const grow = () => {
								const d = document.createElement('div');
								d.style.height = `${4 + Math.round(Math.random() * 40)}px`;
								d.className = 'late-layout';
								host.append(d);
								if (performance.now() - t0 < 2000) setTimeout(grow, Math.round(Math.random() * 12));
								else done();
							};
							grow();
						})
				);
				await sleep(1500);
				const late = await page.evaluate(() => {
					const e = document.scrollingElement;
					return { dist: e.scrollHeight - e.clientHeight - e.scrollTop, height: e.scrollHeight, added: document.querySelectorAll('.late-layout').length };
				});
				check(`${name} cpu ${rate}x via ${via} pinned through late layout`, late.dist <= 1, `${late.added} late growths, then ${late.dist}px from bottom (height ${late.height})`);
				await ctx.close();
			}
		}
	}
	console.log(fail.length ? `FAILED ${fail.length}/${results.length}: ${fail.join('; ')}` : `ALL ${results.length} PASSED`);
}

if (MODE === 'probe') {
	for (const name of (process.env.VIEWPORTS || 'desktop').split(',')) {
		const { ctx, page, reqs } = await openSession(name);
		await sleep(Number(process.env.WAIT || 6000));
		console.log("body", (await page.evaluate(() => document.body.innerText)).slice(0, 300).replace(/\s+/g, " "));
		console.log(name, JSON.stringify(await snap(page)));
		console.log(reqs.map((r) => `${r.t}ms ${r.path}${r.q}`).join('\n'));
		console.log('statuses', JSON.stringify(proxied.filter((p) => p.status >= 400)));
		if (SHOTS) await page.screenshot({ path: path.join(SHOTS, `probe-${name}.png`) });
		await ctx.close();
	}
}

await browser.close();
await vite.close();
proxy.close();
