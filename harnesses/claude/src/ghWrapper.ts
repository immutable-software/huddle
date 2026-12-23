// The agent's `gh` wrapper (IMM-3421): shims/gh, which picks the token of the
// repository a command targets from that clone's git credential (repoClone.ts
// stores one per repository, IMM-3420) and execs the real gh with GH_TOKEN
// set to it. The harness puts the shims folder first on the PATH it hands the
// CLI, so the agent's Bash runs the wrapper ahead of the image's own gh
// (a catalog image installs it in /usr/local/bin).
//
// PATH alone does not reach the Bash tool reliably: the CLI builds its shell
// snapshot in a login shell (`$SHELL -c -l`) and writes that shell's PATH into
// it, and a Debian /etc/profile sets PATH afresh for a non-root user. So the
// harness also writes a one-line script that puts the folder first and names
// it in CLAUDE_ENV_FILE, which the CLI runs ahead of every Bash command.
//
// The folder sits beside the harness's code folder in every layout: src/ (the
// tests), /app/dist (the stock image, which copies shims to /app/shims) and
// /harness/lib (the injected CLI tree, which package-cli.sh gives a
// /harness/shims).

import { accessSync, constants, mkdirSync, renameSync, writeFileSync } from 'node:fs';
import { delimiter, dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

/** The CLI's env var naming a script it runs ahead of each Bash command. */
export const CLAUDE_ENV_FILE = 'CLAUDE_ENV_FILE';

/** The shims folder for the module at moduleUrl (import.meta.url of the harness's code). */
export function shimDir(moduleUrl: string): string {
  return join(dirname(fileURLToPath(moduleUrl)), '..', 'shims');
}

const sq = (v: string): string => `'${v.replace(/'/g, `'\\''`)}'`;

/**
 * The script that puts dir first on PATH, for CLAUDE_ENV_FILE. With tokenFile
 * (a clone's stored credential, repoClone.ts), it also exports GH_TOKEN from
 * that file before each Bash command, so a shell started after a refresh
 * (IMM-3608) holds the fresh default token, not the launch's. The file is read
 * here and never copied; the script holds its path, not the token.
 */
export function pathScript(dir: string, tokenFile?: string): string {
  let out = `PATH=${sq(dir)}\${PATH:+:\$PATH}; export PATH\n`;
  if (tokenFile) {
    out += `__huddle_t=$(sed -n 's/^password=//p' ${sq(tokenFile)} 2>/dev/null | head -n 1); if [ -n "$__huddle_t" ]; then GH_TOKEN=$__huddle_t; export GH_TOKEN; fi; unset __huddle_t\n`;
  }
  return out;
}

/** Writes the CLAUDE_ENV_FILE script atomically; false when it could not be written. */
export function writeEnvScript(envFile: string, dir: string, tokenFile?: string): boolean {
  try {
    mkdirSync(dirname(envFile), { recursive: true });
    const tmp = `${envFile}.tmp`;
    writeFileSync(tmp, pathScript(dir, tokenFile), { mode: 0o644 });
    renameSync(tmp, envFile);
    return true;
  } catch {
    return false;
  }
}

/**
 * env with dir first on PATH, when dir holds an executable gh; env unchanged
 * (a copy) otherwise, so a tree without the wrapper runs the image's gh as
 * before. dir is not added twice. With envFile, and no CLAUDE_ENV_FILE in env
 * already, it also writes pathScript there and names it in CLAUDE_ENV_FILE; a
 * failed write leaves that out.
 */
export function withGhWrapper<T extends Record<string, string | undefined>>(env: T, dir: string, envFile?: string, tokenFile?: string): T {
  try {
    accessSync(join(dir, 'gh'), constants.X_OK);
  } catch {
    return { ...env };
  }
  const rest = (env['PATH'] ?? '').split(delimiter).filter((p) => p !== '' && p !== dir);
  const out: Record<string, string | undefined> = { ...env, PATH: [dir, ...rest].join(delimiter) };
  if (envFile && !env[CLAUDE_ENV_FILE]) {
    // PATH is still set when this fails; only a login profile that resets it loses the wrapper.
    if (writeEnvScript(envFile, dir, tokenFile)) out[CLAUDE_ENV_FILE] = envFile;
  }
  return out as T;
}
