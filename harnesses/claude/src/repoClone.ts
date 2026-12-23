// Clone the project's linked repositories into the session's repository
// workspace before the agent's first turn (IMM-3041).
//
// The server lists them in HUDDLE_REPO_CLONES, a JSON array of
// {repository, path} (path is /repos/<folder>). For each:
//
//   - the folder is missing or empty: `git clone`;
//   - the folder is already a clone of that repository (a resume or a restart
//     finds the session's own claim, IMM-3041): `git fetch` and nothing else,
//     so the working tree, the index and the checked-out branch are untouched
//     and unpushed commits stay where they are;
//   - the folder holds anything else: that repository fails, and nothing is
//     overwritten.
//
// A failure never stops the launch: it is reported (RepoCloneReport) and the
// agent starts.
//
// Credentials (IMM-3420): an entry may name `credential`, the env name
// (HUDDLE_GITHUB_TOKEN_<n>) of the token of the repository's own GitHub
// installation. The clone or fetch then authenticates through a credential
// helper given on that git process's command line which echoes the env value
// (the argument names the variable, never the token), and the harness stores
// the credential in the repository's own config: a token file in the
// clone's .git (mode 0600) and a repo-local `credential.https://github.com`
// helper that prints it, with `useHttpPath` on. So the agent's later plain
// `git fetch` and `git push` there use that repository's token, and
// `git credential fill` (protocol=https, host=github.com,
// path=<owner>/<name>.git) returns it, for gh (IMM-3421). This step is the one
// place the stored credentials are written: every launch (a resume mints new
// tokens) rewrites each one, and removes it when the launch has none, so an
// expired token is replaced at the next launch, and githubRefresh.ts calls it
// again mid-session with the tokens the server sends before they expire
// (IMM-3608). An entry without a credential
// relies on the process env the server set (GIT_CONFIG_* with an
// http.extraheader when the session has one token, IMM-3004), which git reads
// and never writes down. Either way the URL cloned is plain
// https://github.com/<repo>.git, the token is in no URL, remote, argument or
// log line, other credential helpers are switched off for these commands, and
// a reason is scrubbed of tokens, credential URLs and Authorization headers
// before it is reported or logged.

import { execFile } from 'node:child_process';
import { chmodSync, existsSync, lstatSync, readdirSync, realpathSync, renameSync, rmSync, writeFileSync } from 'node:fs';
import { create } from '@bufbuild/protobuf';
import { basename, dirname, join } from 'node:path';
import { RepoCloneReportSchema, type RepoCloneReport } from './gen/huddle/harness/v1/harness_pb.js';

export const REPO_CLONES_ENV = 'HUDDLE_REPO_CLONES';
export const REPOS_ROOT = '/repos';
export const GITHUB_BASE = 'https://github.com';

export interface RepoClone {
  repository: string;
  path: string;
  /** The env name holding this repository's token (IMM-3420); absent when the launch has none for it. */
  credential?: string;
}

/** The env names a credential may be read from. */
const credentialRe = /^HUDDLE_GITHUB_TOKEN_[0-9]{1,3}$/;
/** The token file in a clone's .git that its repo-local credential helper prints. */
export const CREDENTIAL_FILE = 'huddle-github-credential';
/**
 * The file a clone's credential helper creates when git rejects its token
 * (git calls a helper with `erase` after a 401), and the gh wrapper creates when
 * gh exits with its auth-failure code (IMM-3608). The token refresher
 * watches it and asks the server for fresh tokens at once. It holds no
 * secret. Under /tmp/huddle-agent (sessionContext's SESSION_DIR).
 */
export const GITHUB_AUTH_MARK = '/tmp/huddle-agent/github-auth-failed';
/** The env name the gh wrapper reads the marker path from. */
export const GITHUB_AUTH_MARK_ENV = 'HUDDLE_GITHUB_AUTH_MARK';
/** The path of a clone's stored token file. */
export function credentialFile(clonePath: string): string {
  return join(clonePath, '.git', CREDENTIAL_FILE);
}
/** The repo-local config section the credential lives under. */
const CREDENTIAL_SECTION = 'credential.https://github.com';

export interface RepoCloneOptions {
  /** Runs git; the real one by default. */
  git?: RepoGit;
  /** Where repositories live; /repos. */
  root?: string;
  /** The host a repository is cloned from; https://github.com. */
  base?: string;
  /** Redacts the session's secret values from a message. */
  scrub?: (s: string) => string;
  log?: (line: string) => void;
  /** The time the clone phase as a whole may take before the rest are skipped (IMM-3043); REPO_CLONE_BUDGET_MS. */
  budgetMs?: number;
  /** The clock the budget reads; Date.now. */
  now?: () => number;
  /** Where a credential's value is read from; process.env. */
  env?: NodeJS.ProcessEnv;
  /**
   * Called as each report is ready: a `cloning` one when a repository starts
   * (IMM-3043), then its final one. Awaited, so the caller can wait for the
   * stream. A throw is ignored.
   */
  onReport?: (r: RepoCloneReport) => void | Promise<void>;
}

export type RepoGit = (cwd: string, args: string[]) => Promise<{ code: number | null; stdout: string; stderr: string }>;

const CLONE_TIMEOUT_MS = 10 * 60 * 1000;
/** The whole clone phase's budget: repositories not started by then are skipped. */
export const REPO_CLONE_BUDGET_MS = 5 * 60 * 1000;
export const REPO_CLONE_SKIPPED = 'skipped, the clone budget ran out';
/** The reason a clone that replaced a leftover of an interrupted one carries (IMM-3044). */
export const REPO_CLONE_RETRIED = 'retried after an interrupted clone';
const repoRe = /^[A-Za-z0-9][A-Za-z0-9-]{0,99}\/[A-Za-z0-9._-]{1,100}$/;

/** Parses the env value. Entries that are not usable are named in ignored, never fatal. */
export function parseRepoClones(raw: string | undefined, root = REPOS_ROOT): { clones: RepoClone[]; ignored: string[] } {
  const out = { clones: [] as RepoClone[], ignored: [] as string[] };
  if (!raw || raw.trim() === '') return out;
  let list: unknown;
  try {
    list = JSON.parse(raw);
  } catch {
    out.ignored.push('(the whole value)');
    return out;
  }
  if (!Array.isArray(list)) {
    out.ignored.push('(the whole value)');
    return out;
  }
  const seen = new Set<string>();
  for (const e of list) {
    const r = (e as { repository?: unknown })?.repository;
    const p = (e as { path?: unknown })?.path;
    const ok =
      typeof r === 'string' && typeof p === 'string' && repoRe.test(r) && p.startsWith(root + '/') && !p.slice(root.length + 1).includes('/') &&
      !p.includes('..') && p.length > root.length + 1 && !p.slice(root.length + 1).startsWith('.') && !seen.has(p);
    if (!ok) {
      out.ignored.push(typeof r === 'string' ? r : '(entry)');
      continue;
    }
    seen.add(p);
    const cred = (e as { credential?: unknown })?.credential;
    // A credential name that is not one of ours is dropped (the clone goes on
    // without it), never read: the helper names it on a command line.
    out.clones.push(typeof cred === 'string' && credentialRe.test(cred) ? { repository: r, path: p, credential: cred } : { repository: r, path: p });
  }
  return out;
}

/** git with a time limit, no prompts and no credential helper. */
export const repoGit: RepoGit = (cwd, args) =>
  new Promise((resolve) => {
    execFile(
      'git',
      ['-c', 'safe.directory=*', '-c', 'credential.helper=', ...args],
      { cwd, maxBuffer: 16 * 1024 * 1024, timeout: CLONE_TIMEOUT_MS, env: { ...process.env, GIT_TERMINAL_PROMPT: '0' } },
      (err, stdout, stderr) => {
        if (err) {
          const code = typeof (err as unknown as { code?: unknown }).code === 'number' ? (err as unknown as { code: number }).code : null;
          resolve({ code, stdout: String(stdout), stderr: String(stderr) || err.message });
          return;
        }
        resolve({ code: 0, stdout: String(stdout), stderr: String(stderr) });
      },
    );
  });

/** What no reason may carry whatever the caller's scrubber knows. */
export function scrubReason(text: string, scrub?: (s: string) => string): string {
  let s = scrub ? scrub(text) : text;
  s = s
    .replace(/\b(ghs|ghp|gho|ghu|ghr|github_pat)_[A-Za-z0-9_]{10,}/g, '[redacted]')
    .replace(/(https?:\/\/)[^\s/@]+@/gi, '$1[redacted]@')
    .replace(/(authorization:\s*)\S+(\s+\S+)?/gi, '$1[redacted]')
    .replace(/x-access-token:\S+/gi, '[redacted]')
    .replace(/\s+/g, ' ')
    .trim();
  return s.length > 300 ? s.slice(0, 300) : s;
}

function sameRepo(url: string, repository: string, base: string): boolean {
  const want = `${base}/${repository}`.toLowerCase();
  const have = url.trim().toLowerCase().replace(/\.git$/, '');
  return have === want;
}

function report(c: RepoClone, status: string, reason = ''): RepoCloneReport {
  return create(RepoCloneReportSchema, { repository: c.repository, path: c.path, status, reason });
}

function isEmptyDir(path: string): boolean {
  try {
    return readdirSync(path).length === 0;
  } catch {
    return false;
  }
}

/**
 * The `-c` options that make one git process authenticate with the token in
 * env name `credential`: the helper list is cleared and one helper echoes the
 * variable. Empty when there is no credential.
 */
export function envCredentialArgs(credential: string | undefined): string[] {
  if (!credential || !credentialRe.test(credential)) return [];
  return ['-c', 'credential.helper=', '-c', `credential.helper=!f() { test "$1" = get || exit 0; cat >/dev/null; echo username=x-access-token; echo "password=$${credential}"; }; f`];
}

/**
 * Stores (token set) or removes (token empty) the repository's credential in
 * its own config: the token file in .git and the repo-local helper that
 * prints it. Throws on a failure; the caller reports it.
 */
export async function storeCredential(path: string, token: string, git: RepoGit, mark: string = GITHUB_AUTH_MARK): Promise<void> {
  const dotgit = join(path, '.git');
  const own = safeLstat(dotgit) && lstatSync(dotgit).isDirectory();
  if (!own) {
    if (!token) return; // nothing stored there, nothing to remove
    throw new Error('the clone has no .git folder of its own');
  }
  const file = join(dotgit, CREDENTIAL_FILE);
  // No token and none stored by an earlier launch: nothing to do (and no git call).
  if (!token && !safeLstat(file)) return;
  // The helper names the file inside single quotes.
  if (file.includes("'") || mark.includes("'")) throw new Error('the clone path cannot be named in a credential helper');
  const cfg = async (args: string[], okCodes = [0]) => {
    const r = await git(path, ['config', '--local', ...args]);
    if (!okCodes.includes(r.code ?? -1)) throw new Error(lastLines(r.stderr) || 'git config failed');
  };
  // 5: the key was not set, which is what removal wants.
  await cfg(['--unset-all', `${CREDENTIAL_SECTION}.helper`], [0, 5]);
  if (!token) {
    rmSync(file, { force: true });
    return;
  }
  const tmp = `${file}.tmp`;
  rmSync(tmp, { force: true });
  writeFileSync(tmp, `username=x-access-token\npassword=${token}\n`, { mode: 0o600, flag: 'wx' });
  chmodSync(tmp, 0o600);
  renameSync(tmp, file);
  // An empty value first clears every helper configured before this file
  // (system and global), so only this repository's token answers.
  await cfg(['--add', `${CREDENTIAL_SECTION}.helper`, '']);
  // get prints the file; erase (git's 401 answer) leaves the marker the
  // refresher watches (IMM-3608). No stored value is touched by either.
  await cfg(['--add', `${CREDENTIAL_SECTION}.helper`, `!f() { cat >/dev/null; case "$1" in get) cat '${file}';; erase) : >'${mark}' 2>/dev/null;; esac; exit 0; }; f`]);
  await cfg([`${CREDENTIAL_SECTION}.useHttpPath`, 'true']);
}

async function one(c: RepoClone, git: RepoGit, base: string, scrub?: (s: string) => string, env: NodeJS.ProcessEnv = process.env): Promise<RepoCloneReport> {
  const fail = (why: string) => report(c, 'failed', scrubReason(why, scrub));
  const url = `${base}/${c.repository}.git`;
  // The token of this repository's installation, when the launch has one.
  const token = c.credential ? (env[c.credential] ?? '') : '';
  const auth = token ? envCredentialArgs(c.credential) : [];
  const parent = dirname(c.path);
  if (!existsSync(parent)) return fail('the repository workspace is not available (it could not be created, so /repos is not mounted)');
  let kind: 'missing' | 'empty' | 'other' = 'missing';
  if (existsSync(c.path) || safeLstat(c.path)) {
    const st = lstatSync(c.path);
    if (st.isSymbolicLink() || !st.isDirectory()) return fail('the folder holds something that is not a clone of this repository, so it was left alone');
    kind = isEmptyDir(c.path) ? 'empty' : 'other';
  }
  if (kind !== 'other') {
    // Clone beside the folder and rename on success (IMM-3044): a clone killed
    // half way (the timeout, the pod) leaves only the partial, never a folder
    // that looks like something else. A partial from an earlier launch is ours
    // by its name (a folder name never starts with a dot), so it is removed and
    // the clone retried.
    const partial = join(parent, `.${basename(c.path)}.partial`);
    const retried = safeLstat(partial);
    if (retried) rmSync(partial, { recursive: true, force: true });
    const r = await git(parent, [...auth, 'clone', '--quiet', url, basename(partial)]);
    if (r.code !== 0) {
      rmSync(partial, { recursive: true, force: true });
      return fail(lastLines(r.stderr) || 'git clone failed');
    }
    try {
      renameSync(partial, c.path);
    } catch (err) {
      rmSync(partial, { recursive: true, force: true });
      return fail(`the clone could not be moved into place: ${err instanceof Error ? err.message : String(err)}`);
    }
    // Stored after the rename, so the helper names the clone's final path.
    const stored = await credentialNote(c.path, token, git);
    return report(c, 'cloned', [retried ? REPO_CLONE_RETRIED : '', stored].filter((x) => x !== '').join('; '));
  }
  // A folder with content: only an existing clone of this very repository is
  // fetched. Its own top level must be the folder (not an enclosing repo).
  const top = await git(c.path, ['rev-parse', '--show-toplevel']);
  let isTop = false;
  try {
    isTop = top.code === 0 && realpathSync(top.stdout.trim()) === realpathSync(c.path);
  } catch {
    isTop = false;
  }
  const origin = isTop ? await git(c.path, ['config', '--get', 'remote.origin.url']) : undefined;
  if (!origin || origin.code !== 0 || !sameRepo(origin.stdout, c.repository, base)) {
    return fail('the folder holds something that is not a clone of this repository, so it was left alone');
  }
  // This launch's credential replaces (or removes) the last launch's.
  const stored = await credentialNote(c.path, token, git);
  // fetch moves remote-tracking refs only: no checkout, merge or reset.
  const f = await git(c.path, [...auth, 'fetch', '--quiet', 'origin']);
  if (f.code === 0) return report(c, 'updated', stored);
  return fail(lastLines(f.stderr) || 'git fetch failed');
}

/** storeCredential, as a reason note: '' when it worked, what failed otherwise (the clone itself stands). */
async function credentialNote(path: string, token: string, git: RepoGit): Promise<string> {
  try {
    await storeCredential(path, token, git);
    return '';
  } catch (err) {
    return `the git credential was not stored: ${err instanceof Error ? err.message : String(err)}`;
  }
}

function safeLstat(p: string): boolean {
  try {
    lstatSync(p);
    return true;
  } catch {
    return false;
  }
}

function lastLines(stderr: string): string {
  const lines = stderr.split('\n').map((l) => l.trim()).filter((l) => l !== '');
  return lines.slice(-2).join(' ');
}

/**
 * Clones or fetches each repository in turn. Never throws: each outcome is a
 * report. A repository not started within the budget is reported failed and
 * skipped (IMM-3043); one already running is not cut short here (git's own
 * limit applies). onReport sees a `cloning` report as each repository starts
 * and its final one; the returned list holds the final ones only.
 */
export async function cloneRepos(clones: RepoClone[], opts: RepoCloneOptions = {}): Promise<RepoCloneReport[]> {
  const git = opts.git ?? repoGit;
  const base = (opts.base ?? GITHUB_BASE).replace(/\/+$/, '');
  const now = opts.now ?? Date.now;
  const budget = opts.budgetMs ?? REPO_CLONE_BUDGET_MS;
  const began = now();
  const out: RepoCloneReport[] = [];
  const emit = async (r: RepoCloneReport) => {
    try {
      await opts.onReport?.(r);
    } catch {
      // progress is best effort
    }
  };
  for (const c of clones) {
    let r: RepoCloneReport;
    if (now() - began >= budget) {
      r = report(c, 'failed', REPO_CLONE_SKIPPED);
    } else {
      await emit(report(c, 'cloning'));
      try {
        r = await one(c, git, base, opts.scrub, opts.env);
      } catch (err) {
        r = report(c, 'failed', scrubReason(err instanceof Error ? err.message : String(err), opts.scrub));
      }
    }
    opts.log?.(`repository ${c.repository}: ${r.status}${r.reason ? ` (${r.reason})` : ''}`);
    out.push(r);
    await emit(r);
  }
  await sweepCredentials(opts.root ?? REPOS_ROOT, clones, git, opts.log);
  return out;
}

/**
 * Removes the stored credential (the token file and the repo-local helper
 * entries, as storeCredential does with no token) from every folder under
 * root that this launch's clone list does not name: a repository unlinked
 * since an earlier launch keeps its clone but loses the token it held. Only
 * a folder whose .git holds our credential file is touched. Never throws.
 */
export async function sweepCredentials(root: string, keep: readonly RepoClone[], git: RepoGit = repoGit, log?: (line: string) => void): Promise<void> {
  const named = new Set(keep.map((c) => c.path));
  let entries: string[];
  try {
    entries = readdirSync(root);
  } catch {
    return; // no workspace
  }
  for (const name of entries) {
    const dir = join(root, name);
    if (name.startsWith('.') || named.has(dir)) continue;
    try {
      if (!lstatSync(dir).isDirectory() || !safeLstat(join(dir, '.git', CREDENTIAL_FILE))) continue;
      await storeCredential(dir, '', git);
      log?.(`folder ${name}: removed the git credential of a repository no longer linked`);
    } catch (err) {
      log?.(`folder ${name}: the stale git credential could not be removed: ${scrubReason(err instanceof Error ? err.message : String(err))}`);
    }
  }
}

const sleep = (ms: number): Promise<void> => new Promise((r) => setTimeout(r, ms));

/** Sends one report once the stream is up (best effort, like reportSharedEarly). */
export async function sendRepoCloneReport(
  r: RepoCloneReport,
  send: (r: RepoCloneReport) => boolean,
  stopped: () => boolean,
  tries = 50,
  delayMs = 100,
): Promise<void> {
  for (let i = 0; i < tries && !stopped(); i++) {
    if (send(r)) return;
    await sleep(delayMs);
  }
}

const SAFE_BRANCH = /^[A-Za-z0-9._/-]{1,100}$/;

/** A failure reason as plain text for session.md: no backticks or newlines, capped. */
function plain(reason: string): string {
  return reason.replace(/[`\r\n]+/g, ' ').replace(/\s+/g, ' ').trim().slice(0, 300);
}

/** One linked repository as the agent should be told of it (IMM-3051): the clone's ACTUAL outcome. */
export interface RepoOutcome {
  repository: string;
  path: string;
  /** cloned, updated, failed or skipped (the budget ran out before it started). */
  status: 'cloned' | 'updated' | 'failed' | 'skipped';
  reason: string;
  /** The branch checked out, when it could be read. */
  branch?: string;
}

/** Whether the outcome left a usable clone on disk. */
export function repoUsable(o: RepoOutcome): boolean {
  return o.status === 'cloned' || o.status === 'updated';
}

/**
 * Turns the clone reports into outcomes, reading each usable clone's branch
 * (best effort: a git failure just leaves it out). Never throws.
 */
export async function describeRepos(reports: readonly RepoCloneReport[], git: RepoGit = repoGit): Promise<RepoOutcome[]> {
  const out: RepoOutcome[] = [];
  for (const r of reports) {
    const status: RepoOutcome['status'] =
      r.status === 'cloned' || r.status === 'updated' ? r.status : r.reason === REPO_CLONE_SKIPPED ? 'skipped' : 'failed';
    const o: RepoOutcome = { repository: r.repository, path: r.path, status, reason: r.reason };
    if (status === 'cloned' || status === 'updated') {
      try {
        const b = await git(r.path, ['rev-parse', '--abbrev-ref', 'HEAD']);
        const name = b.stdout.trim();
        // A branch name is repository-controlled text: only a plain one is kept.
        if (b.code === 0 && name !== 'HEAD' && SAFE_BRANCH.test(name)) o.branch = name;
      } catch {
        // the branch is a nicety
      }
    }
    out.push(o);
  }
  return out;
}

/** The "Repositories" section of session.md; '' when there are no outcomes. */
export function repoSection(outcomes: readonly RepoOutcome[]): string {
  if (outcomes.length === 0) return '';
  const lines = ['## Repositories', '', 'The project\'s linked GitHub repositories, as the launch actually cloned them. Work in these paths; do not clone them again.', ''];
  for (const o of outcomes) {
    const detail = o.status === 'failed' || o.status === 'skipped' ? `${o.status}${plain(o.reason) ? `: ${plain(o.reason)}` : ''}` : o.status === 'updated' ? 'updated (existing clone, fetched only)' : 'cloned';
    lines.push(`- \`${o.path}\`: ${o.repository}, ${detail}${o.branch ? `, branch \`${o.branch}\`` : ''}`);
  }
  return lines.join('\n');
}

/** The one system-prompt line; '' when no clone succeeded. Failures are named so the agent does not re-clone blindly. */
export function repoPromptLine(outcomes: readonly RepoOutcome[]): string {
  const ok = outcomes.filter(repoUsable);
  if (ok.length === 0) return '';
  let line = `Linked GitHub repositories are cloned under /repos: ${ok.map((o) => o.path).join(', ')}. See session.md.`;
  const bad = outcomes.filter((o) => !repoUsable(o));
  if (bad.length > 0) line += ` Not cloned (do not retry blindly): ${bad.map((o) => o.repository).join(', ')}; see session.md for why.`;
  return line;
}
