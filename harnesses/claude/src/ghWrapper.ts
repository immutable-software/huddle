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

/** The script that puts dir first on PATH, for CLAUDE_ENV_FILE. */
export function pathScript(dir: string): string {
  const q = `'${dir.replace(/'/g, `'\\''`)}'`;
  return `PATH=${q}\${PATH:+:\$PATH}; export PATH\n`;
}

/**
 * env with dir first on PATH, when dir holds an executable gh; env unchanged
 * (a copy) otherwise, so a tree without the wrapper runs the image's gh as
 * before. dir is not added twice. With envFile, and no CLAUDE_ENV_FILE in env
 * already, it also writes pathScript there and names it in CLAUDE_ENV_FILE; a
 * failed write leaves that out.
 */
export function withGhWrapper<T extends Record<string, string | undefined>>(env: T, dir: string, envFile?: string): T {
  try {
    accessSync(join(dir, 'gh'), constants.X_OK);
  } catch {
    return { ...env };
  }
  const rest = (env['PATH'] ?? '').split(delimiter).filter((p) => p !== '' && p !== dir);
  const out: Record<string, string | undefined> = { ...env, PATH: [dir, ...rest].join(delimiter) };
  if (envFile && !env[CLAUDE_ENV_FILE]) {
    try {
      mkdirSync(dirname(envFile), { recursive: true });
      const tmp = `${envFile}.tmp`;
      writeFileSync(tmp, pathScript(dir), { mode: 0o644 });
      renameSync(tmp, envFile);
      out[CLAUDE_ENV_FILE] = envFile;
    } catch {
      // PATH is still set; only a login profile that resets it loses the wrapper.
    }
  }
  return out as T;
}
