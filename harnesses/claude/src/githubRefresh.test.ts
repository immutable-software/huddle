import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { create } from '@bufbuild/protobuf';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { GitHubTokenSchema, GitHubTokensSchema, type GitHubTokens, type GitHubTokensRequest } from './gen/huddle/harness/v1/harness_pb.js';
import { GitHubRefresher, GitHubTokenBroker, launchExpiry, MIN_REFRESH_GAP_MS, REFRESH_LEAD_MS, withoutGitHubExtraHeaders } from './githubRefresh.js';
import { credentialFile, repoGit, storeCredential, type RepoClone } from './repoClone.js';

// IMM-3608. The refresher runs against real temp clones and git, and a fake
// hub: a broker whose send answers from a script, as the server's handler
// would. The tokens are markers, not real tokens.
const T0 = 1_800_000_000_000;
const OLD_A = 'ghs_old_token_for_account_a_0001';
const OLD_B = 'ghs_old_token_for_account_b_0002';
const NEW_A = 'ghs_new_token_for_account_a_0003';
const NEW_B = 'ghs_new_token_for_account_b_0004';

let root: string;
let clones: RepoClone[];
let now: number;
let mark: string;

function git(cwd: string, ...args: string[]): string {
  return execFileSync('git', args, { cwd, encoding: 'utf8' }).trim();
}

async function clone(name: string, repository: string, token: string): Promise<RepoClone> {
  const path = join(root, 'repos', name);
  mkdirSync(path, { recursive: true });
  git(path, 'init', '-q');
  git(path, 'remote', 'add', 'origin', `https://github.com/${repository}.git`);
  await storeCredential(path, token, repoGit, mark);
  return { repository, path, credential: 'HUDDLE_GITHUB_TOKEN_1' };
}

const stored = (c: RepoClone): string | undefined => {
  try {
    return /^password=(.*)$/m.exec(readFileSync(credentialFile(c.path), 'utf8'))?.[1];
  } catch {
    return undefined;
  }
};

function answer(a: { tokens?: Array<{ repos: string[]; token: string; at?: number }>; failed?: string[]; error?: string }): GitHubTokens {
  return create(GitHubTokensSchema, {
    requestId: 'x',
    error: a.error ?? '',
    failedRepositories: a.failed ?? [],
    tokens: (a.tokens ?? []).map((t) =>
      create(GitHubTokenSchema, { repositories: t.repos, token: t.token, expiresAt: { seconds: BigInt(Math.floor((t.at ?? T0 + 3600_000) / 1000)), nanos: 0 } }),
    ),
  });
}

/** The fake hub: each request is answered with the next scripted answer, or is refused when the stream is down. */
function fakeHub(script: Array<GitHubTokens | Error>) {
  const sent: GitHubTokensRequest[] = [];
  const state = { up: true };
  const broker: GitHubTokenBroker = new GitHubTokenBroker((req) => {
    if (!state.up) return false;
    sent.push(req);
    const next = script.shift();
    if (next instanceof Error || next === undefined) return true; // no answer: the broker times out
    queueMicrotask(() => broker.resolve({ ...next, requestId: req.requestId }));
    return true;
  }, 50);
  return { broker, sent, state };
}

beforeEach(() => {
  root = realpathSync(mkdtempSync(join(tmpdir(), 'ghr-')));
  mark = join(root, 'auth-mark');
  now = T0;
});
afterEach(() => {
  vi.useRealTimers();
  rmSync(root, { recursive: true, force: true });
});

/** Fake clock and timers, set after the real git work of a test's setup; the refresher then runs on a stub git. */
function fakeTime(): void {
  vi.useFakeTimers({ now: T0, toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
}
const stubGit = async () => ({ code: 0 as number | null, stdout: '', stderr: '' });

async function twoClones(): Promise<[RepoClone, RepoClone]> {
  return [await clone('a', 'acme/a', OLD_A), await clone('b', 'Other/b', OLD_B)];
}

function refresher(clones: RepoClone[], hub: ReturnType<typeof fakeHub>, extra: Partial<ConstructorParameters<typeof GitHubRefresher>[0]> = {}, logs: string[] = [], secrets: string[] = []) {
  return new GitHubRefresher({
    clones,
    request: () => hub.broker.fetch(),
    now: () => now,
    git: repoGit,
    log: (l) => logs.push(l),
    onSecrets: (v) => secrets.push(...v),
    mark,
    pollMs: 1000,
    ...extra,
  });
}

describe('a refresh', () => {
  it('rewrites every clone token file from the answer, case-insensitively, and tells the redaction list first', async () => {
    const [a, b] = await twoClones();
    const hub = fakeHub([answer({ tokens: [{ repos: ['acme/a'], token: NEW_A }, { repos: ['other/B'], token: NEW_B }] })]);
    const logs: string[] = [];
    const secrets: string[] = [];
    const files: Array<string | undefined> = [];
    const r = refresher([a, b], hub, { onDefaultTokenFile: (f) => files.push(f) }, logs, secrets);
    const out = await r.refresh();
    expect(out.stored).toEqual(['acme/a', 'Other/b']);
    expect(stored(a)).toBe(NEW_A);
    expect(stored(b)).toBe(NEW_B);
    expect(files).toEqual([credentialFile(a.path)]);
    // The repo-local helper still reads the new file.
    const fill = execFileSync('git', ['-C', a.path, '-c', 'core.askPass=', 'credential', 'fill'], { input: 'protocol=https\nhost=github.com\npath=acme/a.git\n\n', encoding: 'utf8', env: { ...process.env, GIT_TERMINAL_PROMPT: '0', GIT_CONFIG_NOSYSTEM: '1', HOME: root } });
    expect(fill).toContain(`password=${NEW_A}`);
    expect(secrets).toEqual(expect.arrayContaining([NEW_A, NEW_B, Buffer.from(`x-access-token:${NEW_A}`).toString('base64')]));
    for (const l of logs) for (const v of [NEW_A, NEW_B, OLD_A]) expect(l).not.toContain(v);
    expect(JSON.stringify(out)).not.toContain(NEW_A);
  });

  it('removes a credential only for a repository the answer no longer links', async () => {
    const [a, b] = await twoClones();
    const hub = fakeHub([answer({ tokens: [{ repos: ['acme/a'], token: NEW_A }] })]);
    const out = await refresher([a, b], hub).refresh();
    expect(out.removed).toEqual(['Other/b']);
    expect(stored(a)).toBe(NEW_A);
    expect(stored(b)).toBeUndefined();
    expect(existsSync(credentialFile(b.path))).toBe(false);
  });

  it('keeps the old credential of a repository whose mint failed, and of everything on an error', async () => {
    const [a, b] = await twoClones();
    const hub = fakeHub([answer({ tokens: [{ repos: ['acme/a'], token: NEW_A }], failed: ['other/b'] }), answer({ error: 'GitHub tokens could not be issued' })]);
    const r = refresher([a, b], hub);
    const first = await r.refresh();
    expect(first.kept).toEqual(['Other/b']);
    expect(stored(a)).toBe(NEW_A);
    expect(stored(b)).toBe(OLD_B);
    now += MIN_REFRESH_GAP_MS;
    const second = await r.refresh();
    expect(second.error).toBe('GitHub tokens could not be issued');
    expect(second.answered).toBe(false);
    expect(stored(a)).toBe(NEW_A);
    expect(stored(b)).toBe(OLD_B);
  });

  it('keeps everything when the hub gives no answer or the stream is down', async () => {
    const [a, b] = await twoClones();
    const hub = fakeHub([new Error('no answer')]);
    const r = refresher([a, b], hub);
    expect((await r.refresh()).error).toMatch(/no answer/);
    hub.state.up = false;
    now += MIN_REFRESH_GAP_MS;
    expect((await r.refresh()).error).toMatch(/not up/);
    expect(stored(a)).toBe(OLD_A);
    expect(stored(b)).toBe(OLD_B);
  });

  it('gives a clone with no credential at launch one the answer names', async () => {
    const c = await clone('c', 'acme/c', '');
    const hub = fakeHub([answer({ tokens: [{ repos: ['acme/c'], token: NEW_A }] })]);
    await refresher([{ ...c, credential: undefined }], hub).refresh();
    expect(stored(c)).toBe(NEW_A);
  });

  it('shares one in-flight refresh between callers', async () => {
    const [a] = await twoClones();
    const hub = fakeHub([answer({ tokens: [{ repos: ['acme/a'], token: NEW_A }] })]);
    const r = refresher([a], hub);
    await Promise.all([r.refresh(), r.refresh()]);
    expect(hub.sent).toHaveLength(1);
  });
});

describe('the schedule', () => {
  it('fires 10 minutes before the launch expiry, then before the answer\'s earliest expiry', async () => {
    const [a, b] = await twoClones();
    fakeTime();
    const expiry = T0 + 3600_000;
    const hub = fakeHub([answer({ tokens: [{ repos: ['acme/a'], token: NEW_A, at: T0 + 7200_000 }, { repos: ['other/b'], token: NEW_B, at: T0 + 5400_000 }] })]);
    const r = refresher([a, b], hub, { launchExpiresAtMs: expiry, now: () => Date.now(), git: stubGit, mark: undefined, pollMs: 2_000_000_000 });
    r.start();
    expect(r.nextAt).toBe(expiry - REFRESH_LEAD_MS);
    await vi.advanceTimersByTimeAsync(expiry - REFRESH_LEAD_MS - T0 - 1);
    expect(hub.sent).toHaveLength(0);
    await vi.advanceTimersByTimeAsync(1);
    expect(hub.sent).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(0);
    expect(stored(a)).toBe(NEW_A);
    // The next one is for b's earlier expiry.
    expect(r.nextAt).toBe(T0 + 5400_000 - REFRESH_LEAD_MS);
    r.stop();
  });

  it('retries a failed mint soon, keeping the old credential\'s expiry in view', async () => {
    const [a, b] = await twoClones();
    fakeTime();
    const hub = fakeHub([answer({ tokens: [{ repos: ['acme/a'], token: NEW_A, at: T0 + 7200_000 }], failed: ['other/b'] })]);
    const r = refresher([a, b], hub, { launchExpiresAtMs: T0 + 3600_000, now: () => Date.now(), git: stubGit });
    await r.refresh();
    // b is failed: retried within minutes, not at the hour.
    expect(r.nextAt! - Date.now()).toBeLessThanOrEqual(5 * 60 * 1000);
    expect(r.nextAt! - Date.now()).toBeGreaterThanOrEqual(MIN_REFRESH_GAP_MS - 1);
    r.stop();
  });

  it('never schedules sooner than the server\'s one-a-minute window', async () => {
    const [a] = await twoClones();
    fakeTime();
    const hub = fakeHub([answer({ tokens: [{ repos: ['acme/a'], token: NEW_A, at: T0 + 60_000 }] })]);
    const r = refresher([a], hub, { now: () => Date.now(), git: stubGit });
    await r.refresh();
    expect(r.nextAt! - Date.now()).toBeGreaterThanOrEqual(MIN_REFRESH_GAP_MS - 1);
    r.stop();
  });

  it('reads the launch expiry from the env', () => {
    expect(launchExpiry({ HUDDLE_GITHUB_TOKEN_EXPIRES_AT: '2027-01-01T00:00:00Z' })).toBe(Date.parse('2027-01-01T00:00:00Z'));
    expect(launchExpiry({ HUDDLE_GITHUB_TOKEN_EXPIRES_AT: 'soon' })).toBeUndefined();
    expect(launchExpiry({})).toBeUndefined();
  });
});

describe('an authentication failure', () => {
  it('refreshes at once when the marker appears, and clears it', async () => {
    const [a] = await twoClones();
    fakeTime();
    const hub = fakeHub([answer({ tokens: [{ repos: ['acme/a'], token: NEW_A }] })]);
    const r = refresher([a], hub, { now: () => Date.now(), git: stubGit });
    r.start();
    await vi.advanceTimersByTimeAsync(2000);
    expect(hub.sent).toHaveLength(0);
    writeFileSync(mark, '');
    await vi.advanceTimersByTimeAsync(1000);
    expect(hub.sent).toHaveLength(1);
    expect(existsSync(mark)).toBe(false);
    expect(stored(a)).toBe(NEW_A);
    r.stop();
  });

  it('waits out the server window when it refreshed a moment ago', async () => {
    const [a] = await twoClones();
    fakeTime();
    const hub = fakeHub([answer({ tokens: [{ repos: ['acme/a'], token: NEW_A }] }), answer({ tokens: [{ repos: ['acme/a'], token: NEW_B }] })]);
    const r = refresher([a], hub, { now: () => Date.now(), git: stubGit });
    r.start();
    await r.refresh();
    writeFileSync(mark, '');
    await vi.advanceTimersByTimeAsync(1000);
    expect(hub.sent).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(MIN_REFRESH_GAP_MS);
    expect(hub.sent).toHaveLength(2);
    r.stop();
  });

  it('is left by a clone\'s git credential helper when git rejects the token', async () => {
    const [a] = await twoClones();
    expect(existsSync(mark)).toBe(false);
    const env = { ...process.env, GIT_TERMINAL_PROMPT: '0', GIT_CONFIG_NOSYSTEM: '1', HOME: root };
    // A fill does not leave it; git's reject (what a 401 triggers) does.
    execFileSync('git', ['-C', a.path, 'credential', 'fill'], { input: 'protocol=https\nhost=github.com\npath=acme/a.git\n\n', env });
    expect(existsSync(mark)).toBe(false);
    execFileSync('git', ['-C', a.path, 'credential', 'reject'], { input: 'protocol=https\nhost=github.com\npath=acme/a.git\nusername=x-access-token\npassword=whatever\n\n', env });
    expect(existsSync(mark)).toBe(true);
    // The stored token is not touched by the reject.
    expect(stored(a)).toBe(OLD_A);
  });
});

describe('the broker', () => {
  it('drops a late answer and fails pending ones when the run ends', async () => {
    const sent: GitHubTokensRequest[] = [];
    const b = new GitHubTokenBroker((r) => (sent.push(r), true), 1000);
    const p = b.fetch();
    b.resolve(answer({}));
    const q = b.fetch();
    b.failAll();
    await expect(p.then(() => 'x', (e: Error) => e.message)).resolves.toMatch(/run ended/);
    await expect(q).rejects.toThrow(/run ended/);
    expect(sent).toHaveLength(2);
  });
});

describe('the CLI env', () => {
  const header = (t: string) => `Authorization: basic ${Buffer.from('x-access-token:' + t).toString('base64')}`;
  it('loses the launch\'s github.com extraheaders and keeps other git config, renumbered', () => {
    const env = {
      PATH: '/bin',
      GIT_CONFIG_COUNT: '3',
      GIT_CONFIG_KEY_0: 'http.https://github.com/acme/.extraheader',
      GIT_CONFIG_VALUE_0: header(OLD_A),
      GIT_CONFIG_KEY_1: 'user.name',
      GIT_CONFIG_VALUE_1: 'Agent',
      GIT_CONFIG_KEY_2: 'http.https://github.com/.extraheader',
      GIT_CONFIG_VALUE_2: header(OLD_B),
    };
    const out = withoutGitHubExtraHeaders(env);
    expect(out).toEqual({ PATH: '/bin', GIT_CONFIG_COUNT: '1', GIT_CONFIG_KEY_0: 'user.name', GIT_CONFIG_VALUE_0: 'Agent' });
    expect(env.GIT_CONFIG_COUNT).toBe('3'); // not mutated
  });

  it('drops the whole group when only headers were set, and leaves other envs alone', () => {
    const only = { GIT_CONFIG_COUNT: '1', GIT_CONFIG_KEY_0: 'http.https://github.com/.extraheader', GIT_CONFIG_VALUE_0: header(OLD_A), X: '1' };
    expect(withoutGitHubExtraHeaders(only)).toEqual({ X: '1' });
    const other = { GIT_CONFIG_COUNT: '1', GIT_CONFIG_KEY_0: 'http.https://example.com/.extraheader', GIT_CONFIG_VALUE_0: 'Authorization: basic abc' };
    expect(withoutGitHubExtraHeaders(other)).toEqual(other);
    expect(withoutGitHubExtraHeaders({ A: '1' })).toEqual({ A: '1' });
    expect(withoutGitHubExtraHeaders({ GIT_CONFIG_COUNT: 'x' })).toEqual({ GIT_CONFIG_COUNT: 'x' });
  });
});
