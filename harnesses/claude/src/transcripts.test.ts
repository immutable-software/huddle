import { existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { purgeIds, purgeLaunchTranscripts, purgeTranscripts, TRANSCRIPT_PURGE_ENV } from './transcripts.js';

const OWN = '6aa305dd-b9fa-4664-9c9b-afd7a8d3b79e';
const GONE = '11111111-2222-4333-8444-555555555555';
const IDLE = '99999999-8888-4777-8666-555555555555';
const KEEP = 'aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee';

describe('purgeIds', () => {
  it('keeps canonical uuids, distinct, lower-cased, without the launching session', () => {
    const raw = ` ${GONE.toUpperCase()},${OWN},${IDLE},${GONE},not-a-uuid,../etc,`;
    expect(purgeIds(raw, OWN)).toEqual([GONE, IDLE]);
  });

  it('is empty for no value', () => {
    expect(purgeIds(undefined)).toEqual([]);
    expect(purgeIds('')).toEqual([]);
  });
});

describe('purgeTranscripts', () => {
  let config: string;

  beforeEach(() => {
    // TMPDIR is set to the repository cache by the sandbox; mkdtemp honours it.
    config = mkdtempSync(join(tmpdir(), 'transcripts-'));
    mkdirSync(join(config, 'projects', '-workspace'), { recursive: true });
    mkdirSync(join(config, 'projects', '-repos-huddle'), { recursive: true });
  });

  afterEach(() => {
    rmSync(config, { recursive: true, force: true });
  });

  it('removes the file of each id from every cwd folder and leaves the others', () => {
    const a = join(config, 'projects', '-workspace', `${GONE}.jsonl`);
    const b = join(config, 'projects', '-repos-huddle', `${GONE}.jsonl`);
    const keep = join(config, 'projects', '-workspace', `${KEEP}.jsonl`);
    for (const f of [a, b, keep]) writeFileSync(f, '{}\n');

    const result = purgeTranscripts([GONE, IDLE], config);

    expect(result).toEqual({ files: 2, dirs: 0 });
    expect(existsSync(a)).toBe(false);
    expect(existsSync(b)).toBe(false);
    expect(existsSync(keep)).toBe(true);
  });

  it('removes the session folder named by the id, with its contents', () => {
    const sub = join(config, 'projects', '-workspace', GONE, 'subagents');
    mkdirSync(sub, { recursive: true });
    writeFileSync(join(sub, 'agent-1.jsonl'), '{}\n');

    const result = purgeTranscripts([GONE], config);

    expect(result.dirs).toBe(1);
    expect(existsSync(join(config, 'projects', '-workspace', GONE))).toBe(false);
  });

  it('is quiet about ids with no transcript, and about a missing projects folder', () => {
    const errors: unknown[] = [];
    expect(purgeTranscripts([GONE], config, (e) => errors.push(e))).toEqual({ files: 0, dirs: 0 });
    expect(purgeTranscripts([GONE], join(config, 'nowhere'), (e) => errors.push(e))).toEqual({ files: 0, dirs: 0 });
    expect(errors).toEqual([]);
  });

  it('reports a failure other than a missing file and goes on', () => {
    // A directory where the transcript file should be: unlink fails with EISDIR.
    mkdirSync(join(config, 'projects', '-workspace', `${GONE}.jsonl`));
    const written = join(config, 'projects', '-repos-huddle', `${GONE}.jsonl`);
    writeFileSync(written, '{}\n');
    const errors: unknown[] = [];

    const result = purgeTranscripts([GONE], config, (e) => errors.push(e));

    expect(errors.length).toBeGreaterThan(0);
    expect(result.files).toBe(1);
    expect(existsSync(written)).toBe(false);
  });
});

describe('purgeLaunchTranscripts', () => {
  let config: string;

  beforeEach(() => {
    config = mkdtempSync(join(tmpdir(), 'transcripts-'));
    mkdirSync(join(config, 'projects', '-workspace'), { recursive: true });
  });

  afterEach(() => {
    rmSync(config, { recursive: true, force: true });
  });

  it('removes what the launch lists, never the launching session, and logs one line', () => {
    const gone = join(config, 'projects', '-workspace', `${GONE}.jsonl`);
    const own = join(config, 'projects', '-workspace', `${OWN}.jsonl`);
    writeFileSync(gone, '{}\n');
    writeFileSync(own, '{}\n');
    const lines: string[] = [];

    const result = purgeLaunchTranscripts({ [TRANSCRIPT_PURGE_ENV]: `${GONE},${OWN}`, HUDDLE_SESSION_ID: OWN }, config, undefined, (l) => lines.push(l));

    expect(result.files).toBe(1);
    expect(existsSync(gone)).toBe(false);
    expect(existsSync(own)).toBe(true);
    expect(lines).toHaveLength(1);
    expect(lines[0]).toContain('removed 1 transcript file(s)');
  });

  it('does nothing and logs nothing without a list', () => {
    const lines: string[] = [];
    expect(purgeLaunchTranscripts({}, config, undefined, (l) => lines.push(l))).toEqual({ files: 0, dirs: 0 });
    expect(lines).toEqual([]);
  });
});
