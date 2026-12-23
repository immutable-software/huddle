import { spawnSync, execFileSync } from 'node:child_process';
import { chmodSync, mkdirSync, mkdtempSync, realpathSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { delimiter, join } from 'node:path';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { existsSync, readFileSync } from 'node:fs';
import { repoGit, storeCredential } from './repoClone.js';
import { CLAUDE_ENV_FILE, pathScript, shimDir, withGhWrapper } from './ghWrapper.js';

// IMM-3421. The wrapper is run for real (sh, git) against temp clones whose
// credentials repoClone's own storeCredential wrote, ahead of a fake gh that
// prints the GH_TOKEN it received. The tokens are markers, not real tokens.
const SHIMS = shimDir(import.meta.url);
const TOK_A = 'marker-token-account-a';
const TOK_B = 'marker-token-account-b';
const TOK_DEFAULT = 'marker-token-default';

function git(cwd: string, ...args: string[]): string {
  return execFileSync('git', args, { cwd, encoding: 'utf8' }).trim();
}

let root: string;
let repos: string;
let fakeBin: string;
let outside: string;

/** A clone at repos/<folder> with the given origin and (when token is set) the credential the harness stores. */
async function clone(folder: string, origin: string, token?: string): Promise<string> {
  const dir = join(repos, folder);
  mkdirSync(dir, { recursive: true });
  git(dir, 'init', '-q');
  git(dir, 'remote', 'add', 'origin', origin);
  if (token) await storeCredential(dir, token, repoGit);
  return dir;
}

beforeEach(async () => {
  root = realpathSync(mkdtempSync(join(tmpdir(), 'ghw-')));
  repos = join(root, 'repos');
  fakeBin = join(root, 'bin');
  outside = join(root, 'elsewhere');
  mkdirSync(repos);
  mkdirSync(outside);
  mkdirSync(fakeBin);
  // The fake gh: prints the token it got and its arguments, reads stdin when asked, exits as told.
  writeFileSync(
    join(fakeBin, 'gh'),
    '#!/bin/sh\necho "token=$GH_TOKEN"\necho "args=$*"\n[ -n "$FAKE_GH_STDIN" ] && cat\necho "to stderr" >&2\nexit "${FAKE_GH_EXIT:-0}"\n',
  );
  chmodSync(join(fakeBin, 'gh'), 0o755);
  await clone('a', 'https://github.com/acct-a/a.git', TOK_A);
  await clone('x', 'git@github.com:Acct-B/x.git', TOK_B);
  await clone('plain', 'https://github.com/acct-c/plain.git');
});
afterEach(() => {
  rmSync(root, { recursive: true, force: true });
});

function gh(cwd: string, args: string[], extra: Record<string, string> = {}, input?: string, timeout = 20_000) {
  const env: Record<string, string | undefined> = {
    PATH: [SHIMS, fakeBin, process.env['PATH'] ?? ''].join(delimiter),
    HOME: root,
    GIT_CONFIG_NOSYSTEM: '1',
    GH_TOKEN: TOK_DEFAULT,
    HUDDLE_REPOS_ROOT: repos,
    ...extra,
  };
  const r = spawnSync(join(SHIMS, 'gh'), args, { cwd, env: env as NodeJS.ProcessEnv, encoding: 'utf8', input, timeout });
  const token = /^token=(.*)$/m.exec(r.stdout)?.[1];
  return { ...r, token };
}

describe('the gh wrapper', () => {
  it('uses the token of the repository the current directory is in, from any subdirectory', () => {
    expect(gh(join(repos, 'a'), ['pr', 'list']).token).toBe(TOK_A);
    mkdirSync(join(repos, 'x', 'deep', 'er'), { recursive: true });
    expect(gh(join(repos, 'x', 'deep', 'er'), ['pr', 'list']).token).toBe(TOK_B);
  });

  it('uses the token of the repository -R or --repo names, in every form', () => {
    for (const args of [
      ['pr', 'list', '-R', 'acct-b/x'],
      ['pr', 'list', '-Racct-b/x'],
      ['pr', 'list', '--repo', 'ACCT-B/x'],
      ['pr', 'list', '--repo=acct-b/x'],
      ['pr', 'list', '-R', 'github.com/acct-b/x'],
      ['pr', 'list', '-R', 'https://github.com/acct-b/x.git'],
    ]) {
      expect(gh(join(repos, 'a'), args).token, args.join(' ')).toBe(TOK_B);
      expect(gh(outside, args).token, args.join(' ')).toBe(TOK_B);
    }
  });

  it('uses the token of a repos/<owner>/<repo> path in gh api', () => {
    expect(gh(join(repos, 'a'), ['api', 'repos/acct-b/x/pulls']).token).toBe(TOK_B);
    expect(gh(outside, ['api', '-X', 'GET', '/repos/acct-b/x/pulls?state=open']).token).toBe(TOK_B);
    // A placeholder path is filled by gh from the current repository.
    expect(gh(join(repos, 'a'), ['api', 'repos/{owner}/{repo}/pulls']).token).toBe(TOK_A);
  });

  it('honours GH_REPO when no -R is given', () => {
    expect(gh(outside, ['issue', 'list'], { GH_REPO: 'acct-a/a' }).token).toBe(TOK_A);
  });

  it('uses the default token outside any repository and for commands naming none', () => {
    expect(gh(outside, ['search', 'repos', 'x']).token).toBe(TOK_DEFAULT);
    expect(gh(outside, ['api', 'graphql', '-f', 'query={viewer{login}}']).token).toBe(TOK_DEFAULT);
    expect(gh(outside, ['auth', 'status']).token).toBe(TOK_DEFAULT);
  });

  it('falls back to the default for an unknown repository or one with no credential', () => {
    expect(gh(join(repos, 'a'), ['pr', 'list', '-R', 'nobody/nothing']).token).toBe(TOK_DEFAULT);
    expect(gh(join(repos, 'plain'), ['pr', 'list']).token).toBe(TOK_DEFAULT);
    expect(gh(outside, ['pr', 'list', '-R', 'acct-c/plain']).token).toBe(TOK_DEFAULT);
  });

  it('reads a -R it cannot parse as the current directory, as gh would', () => {
    expect(gh(join(repos, 'a'), ['pr', 'list', '-R', 'ghe.example.com/acct-b/x']).token).toBe(TOK_A);
    expect(gh(outside, ['pr', 'list', '-R', 'ghe.example.com/acct-b/x']).token).toBe(TOK_DEFAULT);
  });

  it('never reads another flag\'s value as -R, and stops at --', () => {
    const a = join(repos, 'a');
    expect(gh(a, ['pr', 'comment', '5', '--body', '-Racct-b/x']).token).toBe(TOK_A);
    expect(gh(a, ['issue', 'list', '--search', '--repo=acct-b/x']).token).toBe(TOK_A);
    expect(gh(a, ['issue', 'list', '-S', '-R', 'acct-b/x']).token).toBe(TOK_A);
    expect(gh(a, ['api', 'graphql', '-f', '-Racct-b/x']).token).toBe(TOK_A);
    expect(gh(a, ['pr', 'list', '--', '-R', 'acct-b/x']).token).toBe(TOK_A);
    // A value flag is skipped and a later -R still counts; a merge switch takes no value.
    expect(gh(a, ['pr', 'create', '-t', 'T', '-b', 'B', '-R', 'acct-b/x']).token).toBe(TOK_B);
    expect(gh(a, ['pr', 'merge', '-s', '-R', 'acct-b/x']).token).toBe(TOK_B);
  });

  it('reads ssh remotes with a port and ignores a bare relative remote', async () => {
    const d = await clone('port', 'ssh://git@github.com:22/acct-d/port.git', 'marker-token-account-d');
    expect(gh(d, ['pr', 'list']).token).toBe('marker-token-account-d');
    const rel = await clone('rel', 'acct-b/x', 'marker-token-relative');
    expect(gh(rel, ['pr', 'list']).token).toBe(TOK_DEFAULT);
  });

  it('asks only a clone holding the harness credential, and keeps looking past one without it', async () => {
    // Sorts before x: a clone of the same repository with no credential.
    const bare = await clone('b-nocred', 'https://github.com/acct-b/x.git');
    expect(gh(outside, ['pr', 'list', '-R', 'acct-b/x']).token).toBe(TOK_B);
    expect(gh(bare, ['pr', 'list']).token).toBe(TOK_B);
    // A global helper never answers for a clone without the harness credential.
    const global = join(root, 'gitconfig-global');
    writeFileSync(global, '[credential]\n\thelper = "!f() { echo username=u; echo password=global-helper-token; }; f"\n');
    expect(gh(join(repos, 'plain'), ['pr', 'list'], { GIT_CONFIG_GLOBAL: global }).token).toBe(TOK_DEFAULT);
  });

  it('does not recurse through a global `gh auth git-credential` helper', async () => {
    // The credential file without the repo-local helper list: git falls through to the global helper, which runs gh.
    const half = await clone('half', 'https://github.com/acct-e/half.git');
    writeFileSync(join(half, '.git', 'huddle-github-credential'), 'username=x-access-token\npassword=unused\n');
    const global = join(root, 'gitconfig-gh');
    writeFileSync(global, '[credential]\n\thelper = !gh auth git-credential\n');
    const r = gh(half, ['pr', 'list'], { GIT_CONFIG_GLOBAL: global }, undefined, 10_000);
    expect(r.error).toBeUndefined();
    expect(r.status).toBe(0);
    expect(r.token).toBe(TOK_DEFAULT);
  });

  it('passes exit codes, arguments, stdin and stderr through and never prints the token itself', () => {
    const r = gh(join(repos, 'a'), ['api', '--input', '-', 'repos/acct-a/a/issues'], { FAKE_GH_EXIT: '3', FAKE_GH_STDIN: '1' }, 'body from stdin\n');
    expect(r.status).toBe(3);
    expect(r.stdout).toContain('args=api --input - repos/acct-a/a/issues');
    expect(r.stdout).toContain('body from stdin');
    expect(r.stderr).toBe('to stderr\n');
    expect(gh(outside, ['x'], { FAKE_GH_EXIT: '0' }).status).toBe(0);
  });

  it('never execs itself: with only wrappers on PATH it says gh is missing', () => {
    const copy = join(root, 'copy');
    mkdirSync(copy);
    writeFileSync(join(copy, 'gh'), execFileSync('cat', [join(SHIMS, 'gh')]));
    chmodSync(join(copy, 'gh'), 0o755);
    // Only the tools the wrapper uses, so a gh installed on this machine is not found.
    const tools = join(root, 'tools');
    mkdirSync(tools);
    for (const t of ['readlink', 'tr', 'sed', 'head', 'git']) symlinkSync(execFileSync('sh', ['-c', `command -v ${t}`], { encoding: 'utf8' }).trim(), join(tools, t));
    const r = spawnSync(join(SHIMS, 'gh'), ['pr', 'list'], {
      cwd: outside,
      env: { PATH: [SHIMS, copy, SHIMS, tools].join(delimiter), HOME: root },
      encoding: 'utf8',
      timeout: 10_000,
    });
    expect(r.status).toBe(127);
    expect(r.stderr).toContain('command not found');
  });
});

describe('withGhWrapper', () => {
  it('puts the shims folder first on PATH once', () => {
    const env = withGhWrapper({ PATH: `/usr/local/bin${delimiter}${SHIMS}${delimiter}/usr/bin`, X: 'y' }, SHIMS);
    expect(env['PATH']).toBe([SHIMS, '/usr/local/bin', '/usr/bin'].join(delimiter));
    expect(env['X']).toBe('y');
  });

  it('writes a CLAUDE_ENV_FILE script that puts the folder first again after a login profile', () => {
    const file = join(root, 'agent', 'gh-path.sh');
    const env: Record<string, string | undefined> = withGhWrapper({ PATH: '/usr/bin' }, SHIMS, file);
    expect(env[CLAUDE_ENV_FILE]).toBe(file);
    // As a Debian /etc/profile does: PATH set afresh, then the CLI runs the env file.
    const path = execFileSync('sh', ['-c', `PATH=/usr/local/bin:/usr/bin:/bin; . '${file}'; printf %s "$PATH"`], { encoding: 'utf8' });
    expect(path).toBe(`${SHIMS}:/usr/local/bin:/usr/bin:/bin`);
    // One the launch already names is kept.
    expect(withGhWrapper({ PATH: '/usr/bin', CLAUDE_ENV_FILE: '/x' }, SHIMS, file)[CLAUDE_ENV_FILE]).toBe('/x');
  });

  it('quotes the folder in the script', () => {
    const out = execFileSync('sh', ['-c', `PATH=/bin; ${pathScript("/a b/it's")} printf %s "$PATH"`], { encoding: 'utf8' });
    expect(out).toBe("/a b/it's:/bin");
  });

  it('leaves PATH alone when the folder has no gh', () => {
    expect(withGhWrapper({ PATH: '/usr/bin' }, join(tmpdir(), 'no-such-shims'))).toEqual({ PATH: '/usr/bin' });
  });
});

// IMM-3608: the wrapper leaves a marker when gh exits with its auth code, and
// the CLAUDE_ENV_FILE script exports the default token from a stored file.
describe('the gh wrapper and token refresh', () => {
  it('leaves the marker on exit 4 and passes the exit code through', () => {
    const mark = join(root, 'mark');
    const r = gh(join(repos, 'a'), ['pr', 'list'], { HUDDLE_GITHUB_AUTH_MARK: mark, FAKE_GH_EXIT: '4' });
    expect(r.status).toBe(4);
    expect(r.token).toBe(TOK_A);
    expect(r.stderr).toContain('to stderr');
    expect(existsSync(mark)).toBe(true);
    expect(readFileSync(mark, 'utf8')).toBe('');
  });

  it('leaves no marker on another exit, or without the variable', () => {
    const mark = join(root, 'mark');
    expect(gh(join(repos, 'a'), ['pr', 'list'], { HUDDLE_GITHUB_AUTH_MARK: mark, FAKE_GH_EXIT: '1' }).status).toBe(1);
    expect(gh(join(repos, 'a'), ['pr', 'list'], { HUDDLE_GITHUB_AUTH_MARK: mark }).status).toBe(0);
    expect(gh(join(repos, 'a'), ['pr', 'list'], { FAKE_GH_EXIT: '4' }).status).toBe(4);
    expect(existsSync(mark)).toBe(false);
  });

  it('passes stdin through when it runs gh as a child', () => {
    const mark = join(root, 'mark');
    expect(gh(join(repos, 'a'), ['pr', 'create', '-F', '-'], { HUDDLE_GITHUB_AUTH_MARK: mark, FAKE_GH_STDIN: '1' }, 'the body\n').stdout).toContain('the body');
  });

  it('exports GH_TOKEN from the stored token file in the env script, and follows a refresh', async () => {
    const dir = join(repos, 'a');
    const file = join(dir, '.git', 'huddle-github-credential');
    const run = () =>
      execFileSync('sh', ['-c', `GH_TOKEN=launch; ${pathScript(SHIMS, file)} printf %s "$GH_TOKEN"`], { encoding: 'utf8' });
    expect(run()).toBe(TOK_A);
    await storeCredential(dir, 'marker-token-refreshed', repoGit);
    expect(run()).toBe('marker-token-refreshed');
    // No file (the repository was unlinked): the launch's value stands.
    await storeCredential(dir, '', repoGit);
    expect(run()).toBe('launch');
    // The script holds the path, never the token.
    expect(pathScript(SHIMS, file)).not.toContain(TOK_A);
  });
});
