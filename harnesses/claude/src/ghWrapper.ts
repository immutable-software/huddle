// The agent's `gh` wrapper (IMM-3421): shims/gh, which picks the token of the
// repository a command targets from that clone's git credential (repoClone.ts
// stores one per repository, IMM-3420) and execs the real gh with GH_TOKEN
// set to it. The harness puts the shims folder first on the PATH it hands the
// CLI, so the agent's Bash runs the wrapper ahead of the image's own gh
// (a catalog image installs it in /usr/local/bin).
//
// The folder sits beside the harness's code folder in every layout: src/ (the
// tests), /app/dist (the stock image, which copies shims to /app/shims) and
// /harness/lib (the injected CLI tree, which package-cli.sh gives a
// /harness/shims).

import { accessSync, constants } from 'node:fs';
import { delimiter, dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

/** The shims folder for the module at moduleUrl (import.meta.url of the harness's code). */
export function shimDir(moduleUrl: string): string {
  return join(dirname(fileURLToPath(moduleUrl)), '..', 'shims');
}

/**
 * env with dir first on PATH, when dir holds an executable gh; env unchanged
 * (a copy) otherwise, so a tree without the wrapper runs the image's gh as
 * before. dir is not added twice.
 */
export function withGhWrapper<T extends Record<string, string | undefined>>(env: T, dir: string): T {
  try {
    accessSync(join(dir, 'gh'), constants.X_OK);
  } catch {
    return { ...env };
  }
  const rest = (env['PATH'] ?? '').split(delimiter).filter((p) => p !== '' && p !== dir);
  return { ...env, PATH: [dir, ...rest].join(delimiter) };
}
