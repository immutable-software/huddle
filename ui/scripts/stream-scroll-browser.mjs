// The session stream's scrolling, checked in a REAL Chromium against a REAL API (IMM-3485). jsdom has no layout, so
// the earlier scroll fixes (#430, #431) passed their unit tests and were still worse in use; this is the check that counts.
//
//   DEV_HUDDLE_TOKEN=... node scripts/stream-scroll-browser.mjs [probe|check]
//
// It starts `vite dev` from this checkout, a proxy on :8080 that forwards /api to the dev API with the project token
// (and stubs the few user routes a project token is refused), and drives Chromium (playwright-core) on the seeded
// session (see /workspace/notes/dev-scroll-test-session.md) at desktop 1280x800 and phone 390x844 (touch).
//
// Env: DEV_HUDDLE_TOKEN (required, never logged), API (default the dev API service), PROJECT, SESSION, CHROME,
// PLAYWRIGHT_CORE (a dir with node_modules/playwright-core), SHOTS (a dir for screenshots), VIEWPORTS (desktop,phone),
// SKIP_PAGES (skip the scroll-to-top part), VERBOSE. `probe` only opens the session and lists its API reads.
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
		const comp = document.querySelector('[data-testid="composer"]');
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
			firstKey: first?.dataset.key ?? null,
			firstTop: first ? Math.round(first.getBoundingClientRect().top) : null,
			firstText: first ? first.textContent.replace(/\s+/g, ' ').trim().slice(0, 40) : null,
			// The entries on screen, top down, with where they sit: the anchors a page load must not move.
			onScreen: rows
				.filter((r) => r.getBoundingClientRect().bottom > 0 && r.getBoundingClientRect().top < vh)
				.slice(0, 12)
				.map((r) => ({ key: r.dataset.key, top: Math.round(r.getBoundingClientRect().top) })),
			// The first entry in the DOM, whether on screen or not: what an anchor read with querySelector picks.
			domFirst: rows[0] ? { key: rows[0].dataset.key, top: Math.round(rows[0].getBoundingClientRect().top), text: rows[0].textContent.replace(/\s+/g, ' ').trim().slice(0, 40) } : null,
			sentinelInView: !!sr && sr.bottom > 0 && sr.top < vh,
			hasSentinel: !!sent,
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
	// `momentum` is how far the same entry moved in the frame before (a fling still running): the reader's own motion
	// carrying on, which the insert frame shows too and is not a jump.
	let prev = null;
	let prev2 = null;
	const frame = () => {
		if (document.querySelector('.streambox')) {
			const g = window.__geo();
			if (prev && Math.abs(g.height - prev.height) > 150) {
				const now = new Map(g.onScreen.map((a) => [a.key, a.top]));
				const kept = prev.onScreen.find((a) => now.has(a.key) && a.top >= 0) ?? prev.onScreen.find((a) => now.has(a.key));
				const was = kept && prev2 ? prev2.onScreen.find((a) => a.key === kept.key) : null;
				window.__jumps.push({ t: Date.now(), grown: g.height - prev.height, topBefore: prev.top, topAfter: g.top, drift: kept ? now.get(kept.key) - kept.top : null, momentum: was ? kept.top - was.top : 0 });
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

const results = [];
const fail = [];
function check(name, ok, detail) {
	results.push({ name, ok, detail });
	if (!ok) fail.push(name);
	console.log(`${ok ? 'PASS' : 'FAIL'} ${name}: ${detail}`);
}

async function runViewport(name) {
	const how = VIEWPORTS[name].hasTouch ? 'touch' : 'wheel';
	const { ctx, page, hist } = await open(name);
	await settle(hist);
	const g0 = await geo(page);
	console.log(`[${name}] open: history reads ${hist.length} ${JSON.stringify(hist)}; geo ${JSON.stringify(g0)}`);
	if (SHOTS) await page.screenshot({ path: path.join(SHOTS, `${name}-open.png`) });
	// 1. one page on open.
	check(`${name} 1 one page on open`, hist.length === 1, `history reads on open: ${hist.length}`);
	// 2. the newest entry whole, just above the composer.
	const gap = g0.composerTop - g0.lastBottom;
	check(`${name} 2 newest entry whole above composer`, g0.lastTop >= 0 && gap >= 0 && gap <= 48, `last entry ${g0.lastTop}..${g0.lastBottom}, composer top ${g0.composerTop}, gap ${gap}px, scrollTop ${g0.top}/${g0.height - g0.client}`);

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
		const kept = await page.evaluate((list) => list.map((a) => ({ ...a, now: window.__topOf(a.key) })).find((a) => a.now !== null) ?? null, at.onScreen);
		const anchorNow = kept?.now ?? null;
		at.firstTop = kept?.top ?? at.firstTop;
		const reads = hist.length - before;
		const jumps = await page.evaluate((t) => window.__jumps.filter((j) => j.t >= t), reqs[before]?.t ?? 0);
		const jump = jumps.find((j) => j.grown > 0);
		loads.push({ jumpDrift: jump ? jump.drift : 'none', momentum: jump ? jump.momentum : 0, reads, topAt: at.top, topAfter: after.top, grown: after.height - at.height, anchor: at.firstText, anchorTopBefore: at.firstTop, anchorTopAfter: anchorNow, sentinelInView: after.sentinelInView });
		console.log(`[${name}] ${how} step ${steps}: ${reads} read(s) at t=${hist[before].t}ms; scrollTop ${g.top} -> ${at.top} (asked) -> ${after.top}; height +${after.height - at.height}; first visible "${at.firstText}" top ${at.firstTop} -> ${anchorNow}; sentinel in view after: ${after.sentinelInView}; at insert: ${JSON.stringify(jump ?? null)}`);
		if (SHOTS && loads.length === 1) await page.screenshot({ path: path.join(SHOTS, `${name}-after-page.png`) });
	}
	const oneEach = loads.length >= 3 && loads.every((l) => l.reads === 1);
	check(`${name} 3a one page per arrival at the top`, oneEach, `pages ${loads.length}, reads per arrival [${loads.map((l) => l.reads)}]`);
	// The frame before the page went in against the frame after: the reader's own scrolling in between is not counted.
	// A fling still running moves the view by about as much in the insert frame as in the frame before: only the
	// difference is the load's.
	const still = loads.length >= 3 && loads.every((l) => typeof l.jumpDrift === 'number' && Math.abs(l.jumpDrift - l.momentum) <= 4);
	check(`${name} 3b view does not move`, still, `drift at insert px [${loads.map((l) => l.jumpDrift)}], fling in the frame before [${loads.map((l) => l.momentum)}]; from ask to settled [${loads.map((l) => (l.anchorTopAfter === null ? 'gone' : l.anchorTopAfter - l.anchorTopBefore))}]`);
	const out = loads.length >= 3 && loads.every((l) => !l.sentinelInView && l.topAfter > 0);
	check(`${name} 3c sentinel out of view after each page`, out, `scrollTop after [${loads.map((l) => l.topAfter)}], sentinel in view [${loads.map((l) => l.sentinelInView)}]`);

	// Tab return: from up in the history, to Files and back, then to the shell and back.
	for (const tab of ['files', 'shell']) {
		// The Shell button is hidden where session shells are off (IMM-3489): nothing to return from.
		if (!(await page.$(`a[aria-label="${tab === 'files' ? 'Files' : 'Shell'}"]`))) {
			console.log(`SKIP ${name} tab ${tab}: no ${tab} button on this deployment`);
			continue;
		}
		// Somewhere in the middle of what is loaded, well away from the top and the bottom.
		await page.evaluate(() => window.scrollTo({ top: Math.round((document.scrollingElement.scrollHeight - innerHeight) / 2), behavior: 'instant' }));
		await sleep(600);
		const g = await geo(page);
		const n = hist.length;
		await page.evaluate(() => (window.__marker = document.querySelector('.streambox')));
		await page.click(`a[aria-label="${tab === 'files' ? 'Files' : 'Shell'}"]`);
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
	await page.evaluate(() => window.scrollTo({ top: document.scrollingElement.scrollHeight, behavior: 'instant' }));
	await sleep(500);
	const n = hist.length;
	await page.click('a[aria-label="Files"]');
	await sleep(1200);
	await page.click('a[aria-label="Stream"]');
	await settle(hist, 2500, 10000);
	const gb = await geo(page);
	check(`${name} tab files return at bottom`, hist.length === n && gb.height - gb.client - gb.top <= 12, `distance from bottom ${gb.height - gb.client - gb.top}px, history reads ${hist.length - n}`);
	if (SHOTS) await page.screenshot({ path: path.join(SHOTS, `${name}-tab-return.png`) });
	await ctx.close();
}

if (MODE === 'check') {
	for (const name of (process.env.VIEWPORTS || 'desktop,phone').split(',')) await runViewport(name);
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
