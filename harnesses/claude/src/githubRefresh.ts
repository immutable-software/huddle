// Refreshing the session's GitHub tokens mid-session (IMM-3608, epic IMM-3606,
// ADR 0004 section 8.2 option C).
//
// A launch's installation tokens last an hour. About 10 minutes before the
// earliest one expires (GitHubTokenExpiresEnv at launch, then each answer's
// expires_at), and at once when a git or gh call fails on authentication, the
// refresher sends a GitHubTokensRequest on the hub stream and rewrites every
// clone's stored credential through repoClone's storeCredential, which stays
// the one place stored credentials are written.
//
// Authentication failures are detected where the call is made, not by parsing
// output: git calls the clone's credential helper with `erase` after a 401,
// and the gh wrapper sees gh's auth exit code (4). Each leaves a marker file
// (GITHUB_AUTH_MARK) that this module polls.
//
// What the answer means for a clone:
//   - a token names its repository: the credential is replaced;
//   - `error` is set: nothing changes, the old credentials stand until they
//     expire, and the request is retried later;
//   - the repository is in failed_repositories (its installation could not
//     mint now): the old credential is kept until it expires;
//   - no token names it and it is not failed: it is no longer linked, and its
//     credential is removed.
//
// A token value is handed to storeCredential and to onSecrets (the harness
// redaction list) and goes nowhere else: no log line, error or return value
// of this module carries one.

import { randomUUID } from 'node:crypto';
import { existsSync, rmSync } from 'node:fs';
import { create } from '@bufbuild/protobuf';
import { GitHubTokensRequestSchema, type GitHubTokens, type GitHubTokensRequest } from './gen/huddle/harness/v1/harness_pb.js';
import { credentialFile, repoGit, storeCredential, type RepoClone, type RepoGit } from './repoClone.js';

/** The env name of the earliest launch token's expiry (server.GitHubTokenExpiresEnv), RFC 3339. */
export const GITHUB_TOKEN_EXPIRES_ENV = 'HUDDLE_GITHUB_TOKEN_EXPIRES_AT';
/** How long before the earliest expiry a refresh is made. */
export const REFRESH_LEAD_MS = 10 * 60 * 1000;
/** The server answers one request a minute per session; no timer is shorter. */
export const MIN_REFRESH_GAP_MS = 61 * 1000;
/** The longest wait before a retry after a failed or partial refresh. */
export const MAX_RETRY_MS = 5 * 60 * 1000;
const MAX_TIMER_MS = 2 ** 31 - 1;

/** A fresh token as the refresher reads it from the wire. */
interface Wire {
  repositories: readonly string[];
  token: string;
  expiresAtMs: number;
}

/**
 * The pending GitHubTokensRequests. One ends once: by the server's answer, its
 * timeout or failAll. The answer is returned whole, error and all.
 */
export class GitHubTokenBroker {
  private readonly pending = new Map<string, { resolve: (t: GitHubTokens) => void; reject: (e: Error) => void; timer: NodeJS.Timeout }>();

  constructor(
    private readonly send: (req: GitHubTokensRequest) => boolean,
    private readonly timeoutMs = 30_000,
  ) {}

  fetch(): Promise<GitHubTokens> {
    const requestId = randomUUID();
    return new Promise<GitHubTokens>((resolve, reject) => {
      const timer = setTimeout(() => {
        this.pending.delete(requestId);
        reject(new Error('no answer to the GitHub tokens request in time'));
      }, this.timeoutMs);
      timer.unref?.();
      this.pending.set(requestId, { resolve, reject, timer });
      if (!this.send(create(GitHubTokensRequestSchema, { requestId }))) {
        this.pending.delete(requestId);
        clearTimeout(timer);
        reject(new Error('the hub stream is not up'));
      }
    });
  }

  /** The server's answer; an unknown request id (a late answer) is dropped. */
  resolve(r: GitHubTokens): void {
    const p = this.pending.get(r.requestId);
    if (!p) return;
    this.pending.delete(r.requestId);
    clearTimeout(p.timer);
    p.resolve(r);
  }

  failAll(): void {
    for (const [id, p] of this.pending) {
      this.pending.delete(id);
      clearTimeout(p.timer);
      p.reject(new Error('the run ended'));
    }
  }
}

export interface GitHubRefresherOptions {
  /** The clones of the launch, with their paths; a repository with no clone has no stored credential to refresh. */
  clones: readonly RepoClone[];
  /** Asks the server for fresh tokens (GitHubTokenBroker.fetch). */
  request: () => Promise<GitHubTokens>;
  /** The launch's earliest token expiry (ms since the epoch), when known. */
  launchExpiresAtMs?: number;
  git?: RepoGit;
  /** Called with every token value (and its basic-auth form) before it is stored, for the redaction list. */
  onSecrets?: (values: string[]) => void;
  /** Called after a refresh with the stored token file of the answer's first token, or undefined; the CLAUDE_ENV_FILE script names it. */
  onDefaultTokenFile?: (file: string | undefined) => void;
  /** The auth failure marker (GITHUB_AUTH_MARK); polled. */
  mark?: string;
  /** How often the marker is looked for; 5 s. */
  pollMs?: number;
  now?: () => number;
  /** A line for the harness log; never carries a token. */
  log?: (line: string) => void;
}

/** What one refresh did, for logs and tests (counts and names only). */
export interface RefreshOutcome {
  /** The request was answered with tokens (no error). */
  answered: boolean;
  stored: string[];
  kept: string[];
  removed: string[];
  /** Why nothing was changed; a fixed text, never a token. */
  error?: string;
}

export class GitHubRefresher {
  private readonly git: RepoGit;
  private readonly now: () => number;
  /** Per repository (lowercase): when the credential we hold for it stops working. */
  private readonly expiry = new Map<string, number>();
  private timer: NodeJS.Timeout | undefined;
  private poll: NodeJS.Timeout | undefined;
  private running: Promise<RefreshOutcome> | undefined;
  private lastAttempt = Number.NEGATIVE_INFINITY;
  private failures = 0;
  private stopped = false;
  /** When the next scheduled refresh is due (ms since the epoch); for tests. */
  nextAt: number | undefined;

  constructor(private readonly o: GitHubRefresherOptions) {
    this.git = o.git ?? repoGit;
    this.now = o.now ?? Date.now;
    if (o.launchExpiresAtMs !== undefined && Number.isFinite(o.launchExpiresAtMs)) {
      for (const c of o.clones) if (c.credential) this.expiry.set(c.repository.toLowerCase(), o.launchExpiresAtMs);
    }
  }

  /** Schedules the first refresh and starts watching the marker. */
  start(): void {
    this.schedule();
    if (this.o.mark) {
      this.poll = setInterval(() => this.checkMark(), this.o.pollMs ?? 5000);
      this.poll.unref?.();
    }
  }

  stop(): void {
    this.stopped = true;
    if (this.timer) clearTimeout(this.timer);
    if (this.poll) clearInterval(this.poll);
    this.timer = this.poll = undefined;
  }

  /** The marker is there: a git or gh call failed on authentication. */
  private checkMark(): void {
    const mark = this.o.mark;
    if (!mark || this.stopped || !existsSync(mark)) return;
    try {
      rmSync(mark, { force: true });
    } catch {
      return; // cannot clear it: do not refresh on every poll
    }
    // Within the server's one-a-minute window a refresh would be refused: wait for it.
    const wait = Math.max(0, this.lastAttempt + MIN_REFRESH_GAP_MS - this.now());
    this.o.log?.('a git or gh call failed on authentication; refreshing the GitHub tokens');
    if (wait === 0) void this.refresh();
    else this.arm(wait);
  }

  /** Arms the timer for the earliest expiry minus the lead, and a retry sooner after a failure. */
  schedule(): void {
    if (this.stopped) return;
    let earliest = Number.POSITIVE_INFINITY;
    for (const t of this.expiry.values()) earliest = Math.min(earliest, t);
    let delay = Number.POSITIVE_INFINITY;
    if (Number.isFinite(earliest)) delay = earliest - REFRESH_LEAD_MS - this.now();
    if (this.failures > 0) delay = Math.min(delay, Math.min(MAX_RETRY_MS, MIN_REFRESH_GAP_MS * 2 ** (this.failures - 1)));
    if (!Number.isFinite(delay)) {
      if (this.timer) clearTimeout(this.timer);
      this.timer = undefined;
      this.nextAt = undefined;
      return;
    }
    this.arm(Math.max(delay, this.lastAttempt + MIN_REFRESH_GAP_MS - this.now(), 0));
  }

  private arm(delay: number): void {
    if (this.stopped) return;
    if (this.timer) clearTimeout(this.timer);
    const ms = Math.min(Math.max(delay, 0), MAX_TIMER_MS);
    this.nextAt = this.now() + ms;
    this.timer = setTimeout(() => {
      this.timer = undefined;
      void this.refresh();
    }, ms);
    this.timer.unref?.();
  }

  /** One refresh; calls made while one runs share it. Never throws. */
  refresh(): Promise<RefreshOutcome> {
    if (this.running) return this.running;
    this.lastAttempt = this.now();
    this.running = this.doRefresh().finally(() => {
      this.running = undefined;
      this.schedule();
    });
    return this.running;
  }

  private async doRefresh(): Promise<RefreshOutcome> {
    const out: RefreshOutcome = { answered: false, stored: [], kept: [], removed: [] };
    let ans: GitHubTokens;
    try {
      ans = await this.o.request();
    } catch (err) {
      this.failures++;
      out.error = err instanceof Error ? err.message : String(err);
      this.o.log?.(`GitHub tokens were not refreshed: ${out.error}`);
      return out;
    }
    if (ans.error !== '') {
      // The server's fixed text (never a token). Everything stands.
      this.failures++;
      out.error = ans.error;
      this.o.log?.(`GitHub tokens were not refreshed: ${ans.error}`);
      return out;
    }
    const tokens: Wire[] = ans.tokens
      .filter((t) => t.token !== '')
      .map((t) => ({
        repositories: t.repositories,
        token: t.token,
        expiresAtMs: t.expiresAt ? Number(t.expiresAt.seconds) * 1000 + Math.floor(t.expiresAt.nanos / 1e6) : Number.NaN,
      }));
    // Redaction first: no value is stored or used before it is known.
    this.o.onSecrets?.(tokens.flatMap((t) => [t.token, Buffer.from(`x-access-token:${t.token}`).toString('base64')]));
    out.answered = true;
    const byRepo = new Map<string, Wire>();
    for (const t of tokens) for (const r of t.repositories) if (!byRepo.has(r.toLowerCase())) byRepo.set(r.toLowerCase(), t);
    const failed = new Set(ans.failedRepositories.map((r) => r.toLowerCase()));
    const nextExpiry = new Map<string, number>();
    let storeFailed = false;
    for (const c of this.o.clones) {
      const key = c.repository.toLowerCase();
      const t = byRepo.get(key);
      try {
        if (t) {
          await storeCredential(c.path, t.token, this.git);
          out.stored.push(c.repository);
          nextExpiry.set(key, Number.isFinite(t.expiresAtMs) ? t.expiresAtMs : this.now() + 3600_000);
        } else if (failed.has(key)) {
          out.kept.push(c.repository);
          const was = this.expiry.get(key);
          if (was !== undefined) nextExpiry.set(key, was);
        } else {
          await storeCredential(c.path, '', this.git);
          out.removed.push(c.repository);
        }
      } catch (err) {
        // A write that failed leaves the old credential; try again soon.
        storeFailed = true;
        this.o.log?.(`${c.repository}: the refreshed git credential was not stored: ${err instanceof Error ? scrubMsg(err.message, tokens) : 'failed'}`);
        const was = this.expiry.get(key);
        if (was !== undefined) nextExpiry.set(key, was);
      }
    }
    this.expiry.clear();
    for (const [k, v] of nextExpiry) this.expiry.set(k, v);
    // gh's default token comes from the answer's first token: the first clone it covers.
    const first = tokens[0];
    const lead = first ? this.o.clones.find((c) => first.repositories.some((r) => r.toLowerCase() === c.repository.toLowerCase())) : undefined;
    this.o.onDefaultTokenFile?.(lead ? credentialFile(lead.path) : undefined);
    // A failed mint or write is retried sooner than the next expiry.
    this.failures = failed.size > 0 || storeFailed ? this.failures + 1 : 0;
    this.o.log?.(`GitHub tokens refreshed: ${out.stored.length} stored, ${out.kept.length} kept, ${out.removed.length} removed`);
    return out;
  }
}

/** Drops any token value from a message. */
function scrubMsg(msg: string, tokens: readonly Wire[]): string {
  let s = msg;
  for (const t of tokens) s = s.split(t.token).join('[redacted]');
  return s.slice(0, 300);
}

/** The launch's earliest expiry (ms), from GITHUB_TOKEN_EXPIRES_ENV; undefined when absent or unreadable. */
export function launchExpiry(env: NodeJS.ProcessEnv = process.env): number | undefined {
  const raw = env[GITHUB_TOKEN_EXPIRES_ENV];
  if (!raw) return undefined;
  const t = Date.parse(raw);
  return Number.isFinite(t) ? t : undefined;
}

const HEADER_KEY = /^http\.https:\/\/github\.com\/(?:[a-z0-9-]+\/)?\.extraheader$/i;

/**
 * env without the GIT_CONFIG_* extraheaders the server put there for the
 * launch's tokens (gitHeaderConfig): a fixed header would override a refreshed
 * credential. Only an entry whose key is a github.com extraheader and whose
 * value is a basic Authorization header is dropped; any other GIT_CONFIG entry
 * stays, renumbered. Returns env unchanged (a copy) when none match.
 */
export function withoutGitHubExtraHeaders<T extends Record<string, string | undefined>>(env: T): T {
  const count = Number(env['GIT_CONFIG_COUNT']);
  if (!Number.isInteger(count) || count <= 0 || count > 1000) return { ...env };
  const keep: Array<[string, string]> = [];
  let dropped = 0;
  for (let i = 0; i < count; i++) {
    const k = env[`GIT_CONFIG_KEY_${i}`];
    const v = env[`GIT_CONFIG_VALUE_${i}`];
    if (k === undefined || v === undefined) return { ...env };
    if (HEADER_KEY.test(k) && /^authorization:\s*basic\s/i.test(v)) dropped++;
    else keep.push([k, v]);
  }
  if (dropped === 0) return { ...env };
  const out: Record<string, string | undefined> = { ...env };
  for (let i = 0; i < count; i++) {
    delete out[`GIT_CONFIG_KEY_${i}`];
    delete out[`GIT_CONFIG_VALUE_${i}`];
  }
  if (keep.length === 0) delete out['GIT_CONFIG_COUNT'];
  else {
    out['GIT_CONFIG_COUNT'] = String(keep.length);
    keep.forEach(([k, v], i) => {
      out[`GIT_CONFIG_KEY_${i}`] = k;
      out[`GIT_CONFIG_VALUE_${i}`] = v;
    });
  }
  return out as T;
}
