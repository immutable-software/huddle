// Session transcripts left on the sessions volume (IMM-3675). The SDK keeps a
// session's transcript at $CLAUDE_CONFIG_DIR/projects/<cwd slug>/<session id>.jsonl.
// The API cannot reach that volume, so each launch carries the ids whose
// transcripts must go, in HUDDLE_TRANSCRIPT_PURGE (server/sessiontranscripts.go):
// the deleted sessions and the idle ones past the retention. This removes their
// files before the session runs. The launching session's own id is never removed,
// even if it were listed.

import { readdirSync, rmSync, statSync, unlinkSync } from 'node:fs';
import { join } from 'node:path';

/** The launch variable carrying the comma separated session ids to purge. */
export const TRANSCRIPT_PURGE_ENV = 'HUDDLE_TRANSCRIPT_PURGE';

/** The launching session's id (HUDDLE_SESSION_ID), kept out of any purge. */
const OWN_ID_ENV = 'HUDDLE_SESSION_ID';

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;

/** What a purge removed: transcript files and the session's own folders. */
export interface PurgeResult {
  files: number;
  dirs: number;
}

/**
 * The valid, distinct session ids in raw, lower-cased, minus keep. Anything
 * that is not a canonical uuid is dropped, so a name can never reach a path.
 */
export function purgeIds(raw: string | undefined, keep: string | undefined = undefined): string[] {
  if (!raw) return [];
  const own = keep?.toLowerCase();
  const seen = new Set<string>();
  for (const part of raw.split(',')) {
    const id = part.trim().toLowerCase();
    if (!UUID.test(id) || id === own) continue;
    seen.add(id);
  }
  return [...seen];
}

/**
 * Removes the transcript files of ids from every cwd folder under
 * configDir/projects, and each id's own folder there (the SDK's per-session
 * directory). A missing file or folder is nothing to do; any other failure is
 * reported and the purge goes on.
 */
export function purgeTranscripts(ids: string[], configDir: string, onError?: (err: unknown) => void): PurgeResult {
  const result: PurgeResult = { files: 0, dirs: 0 };
  if (ids.length === 0) return result;
  const projects = join(configDir, 'projects');
  let slugs: string[];
  try {
    slugs = readdirSync(projects);
  } catch (err) {
    if (!isMissing(err)) onError?.(err);
    return result;
  }
  for (const slug of slugs) {
    const dir = join(projects, slug);
    for (const id of ids) {
      try {
        unlinkSync(join(dir, `${id}.jsonl`));
        result.files++;
      } catch (err) {
        if (!isMissing(err)) onError?.(err);
      }
      const sub = join(dir, id);
      try {
        if (!statSync(sub).isDirectory()) continue;
        rmSync(sub, { recursive: true, force: true });
        result.dirs++;
      } catch (err) {
        if (!isMissing(err)) onError?.(err);
      }
    }
  }
  return result;
}

/**
 * The launch's purge: reads HUDDLE_TRANSCRIPT_PURGE and removes those
 * transcripts under configDir. It logs one line when anything was removed.
 */
export function purgeLaunchTranscripts(
  env: Record<string, string | undefined>,
  configDir: string,
  onError?: (err: unknown) => void,
  log: (line: string) => void = (line) => process.stderr.write(`${line}\n`),
): PurgeResult {
  const ids = purgeIds(env[TRANSCRIPT_PURGE_ENV], env[OWN_ID_ENV]);
  const result = purgeTranscripts(ids, configDir, onError);
  if (result.files + result.dirs > 0) {
    log(`harness: transcripts: removed ${result.files} transcript file(s) and ${result.dirs} session folder(s) of ${ids.length} session(s) the server listed`);
  }
  return result;
}

function isMissing(err: unknown): boolean {
  const code = (err as NodeJS.ErrnoException | undefined)?.code;
  return code === 'ENOENT' || code === 'ENOTDIR';
}
