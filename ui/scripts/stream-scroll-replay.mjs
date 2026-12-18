// A real session's history served from a dump, for the stream scroll check (IMM-3485): the long sessions that ran
// away in use hold kinds and shapes a seeded session does not (repo clones, dispatches, folded tool runs).
//
// The dump dir holds session.json (GET .../sessions/{id}) and events.jsonl (every event, one per line, as the
// forward read returns them). Paging is the server's (server/sessions.go Events and eventsBefore,
// db/query/sessions.sql ListSessionEventsBefore and SessionHasEventsBefore): the same window, floor, row limit,
// 2 MiB budget, heartbeat rules, has_older and next_after_seq. The live stream stays open and says nothing.
import fs from 'node:fs';
import path from 'node:path';

const BUDGET = 2 << 20; // eventsPageBudget
const ENVELOPE = 128; // eventEnvelopeBytes

export function loadReplay(dir) {
	const session = JSON.parse(fs.readFileSync(path.join(dir, 'session.json'), 'utf8'));
	const all = fs
		.readFileSync(path.join(dir, 'events.jsonl'), 'utf8')
		.split('\n')
		.filter(Boolean)
		.map((l) => {
			const e = JSON.parse(l);
			return { e, seq: e.seq, at: Date.parse(e.received_at), size: Buffer.byteLength(JSON.stringify(e.event)) + ENVELOPE, hb: e.kind === 'heartbeat' };
		})
		.sort((a, b) => a.seq - b.seq);
	const hist = all.filter((x) => !x.hb);
	const lastSeq = all.length ? all[all.length - 1].seq : 0;
	// A finished replay: idle, its cursor at the newest event, so nothing is live.
	session.session = { ...session.session, status: 'idle', last_seq: lastSeq };
	const project = session.session.project_id;
	const id = session.session.id;
	const T = session.session.created_at;
	const projectRow = { id: project, slug: 'replay', name: 'Replay', organization_id: '55755bb0-e66d-4a94-affb-df4ae132e3b3', organization_slug: 'immutable-software', allowed_providers: null, default: { model: '', provider_id: null }, created_at: T, updated_at: T };
	const pf = path.join(dir, 'participants.json');
	const participants = fs.existsSync(pf) ? JSON.parse(fs.readFileSync(pf, 'utf8')) : null;
	// The index of the first element of `list` whose seq is >= seq.
	const lower = (list, seq) => {
		let lo = 0;
		let hi = list.length;
		while (lo < hi) {
			const m = (lo + hi) >> 1;
			if (list[m].seq < seq) lo = m + 1;
			else hi = m;
		}
		return lo;
	};
	function before(beforeSeq, windowSeconds, limit) {
		const end = lower(hist, beforeSeq); // hist[0..end) are the events before before_seq
		const out = { events: [], next_after_seq: 0, has_more: false };
		if (end === 0) return out;
		const cutoff = hist[end - 1].at - windowSeconds * 1000;
		// The floor: the newest event at or before anchor - window (by received_at, then seq), 0 when none.
		let floor = 0;
		let best = null;
		for (let i = end - 1; i >= 0; i--) {
			const x = hist[i];
			if (x.at <= cutoff && (best === null || x.at > best.at || (x.at === best.at && x.seq > best.seq))) best = x;
			// received_at rises with seq here, so the first hit going back is the newest; stop well past it.
			if (best && x.at < best.at - 60000) break;
		}
		if (best) floor = best.seq;
		const rows = [];
		for (let i = end - 1; i >= 0 && rows.length < limit && hist[i].seq > floor; i--) rows.push(hist[i]);
		let size = 0;
		let kept = 0;
		for (let i = 0; i < rows.length; i++) {
			size += rows[i].size;
			if (i > 0 && size > BUDGET) break;
			kept = i + 1;
		}
		for (let i = kept - 1; i >= 0; i--) out.events.push(rows[i].e);
		if (kept > 0) {
			out.next_after_seq = rows[0].seq;
			if (lower(hist, rows[kept - 1].seq) > 0) out.has_older = true;
		}
		return out;
	}
	function after(afterSeq, limit) {
		const out = { events: [], next_after_seq: afterSeq, has_more: false };
		const from = lower(all, afterSeq + 1);
		const rows = all.slice(from, from + limit);
		let size = 0;
		for (let i = 0; i < rows.length; i++) {
			size += rows[i].size;
			if (i > 0 && size > BUDGET) {
				out.has_more = true;
				break;
			}
			out.events.push(rows[i].e);
			out.next_after_seq = rows[i].seq;
		}
		if (rows.length === limit) out.has_more = true;
		return out;
	}
	const json = (res, code, body) => {
		res.writeHead(code, { 'content-type': 'application/json' });
		res.end(JSON.stringify(body));
	};
	const base = new RegExp(`^/api/v1/projects/[^/]+/(?:sessions|conversations)/${id}(/.*)?$`);
	function serve(req, res, u, log) {
		const m = base.exec(u.pathname);
		const rest = m ? (m[1] ?? '') : null;
		log.push({ path: u.pathname, q: u.search, status: m && req.method === 'GET' ? 200 : 404 });
		if (req.method !== 'GET') return json(res, 404, { title: 'replay is read-only' });
		// The project around it: enough for the page's tabs (Files, Participants) to show.
		if (u.pathname === '/api/v1/projects') return json(res, 200, { projects: [projectRow] });
		if (u.pathname === `/api/v1/projects/${project}/labels`) return json(res, 200, { labels: [] });
		if (rest === '/participants' && participants) return json(res, 200, participants);
		if (rest === '') return json(res, 200, session);
		if (rest === '/events/stream') {
			res.writeHead(200, { 'content-type': 'text/event-stream', 'cache-control': 'no-cache' });
			res.write(': replay\n\n');
			return;
		}
		if (rest === '/events') {
			const q = u.searchParams;
			const limit = Math.min(1000, Math.max(1, Number(q.get('limit') || 500)));
			const b = Number(q.get('before_seq') || 0);
			const w = Number(q.get('window_seconds') || 0);
			if (b > 0 || w > 0) {
				if (b <= 0 || w <= 0) return json(res, 400, { title: 'before_seq and window_seconds are used together' });
				return json(res, 200, before(b, w, limit));
			}
			return json(res, 200, after(Number(q.get('after_seq') || 0), limit));
		}
		return json(res, 404, { title: 'not in the replay' });
	}
	return { project, session: id, lastSeq, count: all.length, serve };
}
