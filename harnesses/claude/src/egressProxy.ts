// The provider egress proxy, from the harness's side (IMM-3319, part of
// IMM-2985). A launch the API sends through the proxy carries
// HUDDLE_EGRESS_PROXY_URL, HUDDLE_EGRESS_PROXY_TOKEN and
// HUDDLE_EGRESS_PROXY_DESTS (the host:port list the token names). The Claude
// CLI honours HTTPS_PROXY, HTTP_PROXY and NO_PROXY and nothing finer, and its
// tools (git, curl, a package manager) inherit them, so pointing it at the
// egress proxy would send every project's other traffic there too, where the
// token names the provider only. So the harness runs a small forwarder on
// 127.0.0.1 and gives the CLI that address: a CONNECT or an absolute-URI
// request for one of the token's destinations is sent on to the egress proxy
// with the token; anything else is dialled directly, as it was before (the
// pod's NetworkPolicy still decides what it can reach). The three settings are
// removed from process.env as soon as they are read (takeProxyConfig) and
// withheld from the CLI's env (subscription.ts).
//
// The token is short lived (an hour). The forwarder holds the current one and,
// at half its remaining life, asks the server for a fresh one over the hub
// stream (ProxyTokenRequest, answered with a ProxyToken), for as long as the
// session lives; the server issues none to a stopped session. The forwarder
// also requires a per-launch random secret from whoever connects to it, as
// Proxy-Authorization (the CLI gets it inside its HTTPS_PROXY URL), so another
// local process cannot borrow the token by dialling the loopback port.

import { createServer, request as httpRequest, type IncomingMessage, type Server, type ServerResponse } from 'node:http';
import { connect as netConnect, type Socket } from 'node:net';
import { randomBytes, randomUUID, timingSafeEqual } from 'node:crypto';
import { create } from '@bufbuild/protobuf';
import { ProxyTokenRequestSchema, type ProxyToken, type ProxyTokenRequest } from './gen/huddle/harness/v1/harness_pb.js';

export const PROXY_URL_ENV = 'HUDDLE_EGRESS_PROXY_URL';
export const PROXY_TOKEN_ENV = 'HUDDLE_EGRESS_PROXY_TOKEN';
export const PROXY_DESTS_ENV = 'HUDDLE_EGRESS_PROXY_DESTS';

export interface ProxyConfig {
  host: string;
  port: number;
  token: string;
  /** When the token expires, in ms since the epoch; read from the token, or an hour on if it cannot be. */
  expiresAt: number;
  /** Lower-case host:port, IPv6 hosts in brackets. */
  dests: Set<string>;
}

/** host:port in the form the token names: lower case, no trailing dot, port always given. */
export function destKey(host: string, port: number | string): string {
  let h = host.toLowerCase();
  if (h.endsWith('.')) h = h.slice(0, -1);
  if (h.includes(':') && !h.startsWith('[')) h = `[${h}]`;
  return `${h}:${port}`;
}

/** Splits "host:port" (IPv6 in brackets) of a CONNECT target. */
function splitTarget(target: string): { host: string; port: number } | undefined {
  const m = /^(\[[^\]]+\]|[^:\[\]]+):(\d{1,5})$/.exec(target);
  if (!m) return undefined;
  const port = Number(m[2]);
  if (port < 1 || port > 65535) return undefined;
  const host = m[1]!.startsWith('[') ? m[1]!.slice(1, -1) : m[1]!;
  return { host, port };
}

/**
 * The proxy settings in env: undefined when the launch has none (the proxy is
 * off), the parsed settings when all three are set, and an error when only
 * some are or they are not usable, so a launch never runs half-proxied.
 */
export function readProxyConfig(env: NodeJS.ProcessEnv = process.env): ProxyConfig | undefined {
  const rawURL = env[PROXY_URL_ENV] ?? '';
  const token = env[PROXY_TOKEN_ENV] ?? '';
  const rawDests = env[PROXY_DESTS_ENV] ?? '';
  if (rawURL === '' && token === '' && rawDests === '') return undefined;
  if (rawURL === '' || token === '' || rawDests === '') {
    throw new Error(`${PROXY_URL_ENV}, ${PROXY_TOKEN_ENV} and ${PROXY_DESTS_ENV} must all be set or none`);
  }
  let u: URL;
  try {
    u = new URL(rawURL);
  } catch {
    throw new Error(`${PROXY_URL_ENV} is not a URL`);
  }
  if (u.protocol !== 'http:' || u.hostname === '') throw new Error(`${PROXY_URL_ENV} must be an http URL with a host`);
  const dests = new Set<string>();
  for (const d of rawDests.split(',')) {
    const t = splitTarget(d.trim());
    if (!t) throw new Error(`${PROXY_DESTS_ENV} entry is not host:port`);
    dests.add(destKey(t.host, t.port));
  }
  const host = u.hostname.startsWith('[') ? u.hostname.slice(1, -1) : u.hostname;
  return { host, port: u.port === '' ? 80 : Number(u.port), token, expiresAt: tokenExpiry(token), dests };
}

/** The expiry a token carries (its claims' `e`, Unix seconds), in ms; an hour from now if it cannot be read. */
export function tokenExpiry(token: string, now: number = Date.now()): number {
  try {
    const claims = JSON.parse(Buffer.from(token.split('.')[0] ?? '', 'base64url').toString('utf8')) as { e?: unknown };
    if (typeof claims.e === 'number' && Number.isFinite(claims.e)) return claims.e * 1000;
  } catch {
    // fall through
  }
  return now + 3600_000;
}

/**
 * readProxyConfig on env, then removes the three settings from it, whether or
 * not they were usable, so the token is not left in process.env where the
 * agent's tools (the same user, /proc/<pid>/environ) could read it.
 */
export function takeProxyConfig(env: NodeJS.ProcessEnv = process.env): ProxyConfig | undefined {
  try {
    return readProxyConfig(env);
  } finally {
    for (const n of [PROXY_URL_ENV, PROXY_TOKEN_ENV, PROXY_DESTS_ENV]) delete env[n];
  }
}

/** A fresh token from the server and how long it is good for. */
export interface FreshToken {
  token: string;
  ttlSeconds: number;
}

/**
 * The pending ProxyTokenRequests. One ends once: by the server's answer, its
 * timeout or failAll. Sent when the hub stream is live (send says whether it
 * went out); the caller retries.
 */
export class ProxyTokenBroker {
  private readonly pending = new Map<string, { resolve: (t: FreshToken) => void; reject: (e: Error) => void; timer: NodeJS.Timeout }>();

  constructor(
    private readonly send: (req: ProxyTokenRequest) => boolean,
    private readonly timeoutMs = 30_000,
  ) {}

  fetch(): Promise<FreshToken> {
    const requestId = randomUUID();
    return new Promise<FreshToken>((resolve, reject) => {
      const timer = setTimeout(() => {
        this.pending.delete(requestId);
        reject(new Error('no answer to the proxy token request in time'));
      }, this.timeoutMs);
      timer.unref?.();
      this.pending.set(requestId, { resolve, reject, timer });
      if (!this.send(create(ProxyTokenRequestSchema, { requestId }))) {
        this.pending.delete(requestId);
        clearTimeout(timer);
        reject(new Error('the hub stream is not up'));
      }
    });
  }

  /** The server's answer; an unknown request id (a late answer) is dropped. */
  resolve(r: ProxyToken): void {
    const p = this.pending.get(r.requestId);
    if (!p) return;
    this.pending.delete(r.requestId);
    clearTimeout(p.timer);
    if (r.error !== '' || r.token === '') p.reject(new Error(`no proxy token issued: ${r.error || 'empty'}`));
    else p.resolve({ token: r.token, ttlSeconds: Number(r.ttlSeconds) });
  }

  failAll(): void {
    for (const [id, p] of this.pending) {
      this.pending.delete(id);
      clearTimeout(p.timer);
      p.reject(new Error('the run ended'));
    }
  }
}

export interface ForwarderOptions {
  /** What it cannot deliver to a caller; never receives a token. */
  onError?: (err: unknown) => void;
  /** Asks the server for a fresh token; without it the launch's token is used until it expires. */
  refresh?: () => Promise<FreshToken>;
  /** Retry delay after a failed refresh, default 30 s. */
  retryMs?: number;
}

export interface Forwarder {
  /** The loopback port the CLI's proxy variables name. */
  port: number;
  /** The per-launch secret a client must give as Proxy-Authorization (Basic, any user). */
  secret: string;
  /** The token the forwarder is using now. For tests; never logged. */
  currentToken(): string;
  close(): Promise<void>;
}

const HOP = ['proxy-authorization', 'proxy-connection', 'connection', 'keep-alive', 'te', 'trailer', 'upgrade'];

/** Headers a message names in its Connection header are hop-by-hop too (RFC 9110 7.6.1). */
function dropHopHeaders(headers: Record<string, string | string[] | undefined>): void {
  const named = String(headers['connection'] ?? '')
    .split(',')
    .map((t) => t.trim().toLowerCase())
    .filter((t) => t !== '');
  for (const h of HOP) delete headers[h];
  for (const h of named) delete headers[h];
}

function pipeBoth(a: Socket, b: Socket): void {
  a.pipe(b);
  b.pipe(a);
  const end = (): void => {
    a.destroy();
    b.destroy();
  };
  a.on('error', end);
  b.on('error', end);
  a.on('close', end);
  b.on('close', end);
}

/** Whether a Proxy-Authorization header is Basic with the secret as its password. */
function hasSecret(header: string | undefined, secret: string): boolean {
  const m = /^Basic\s+(\S+)$/i.exec(header ?? '');
  if (!m) return false;
  const decoded = Buffer.from(m[1]!, 'base64').toString('utf8');
  const given = Buffer.from(decoded.slice(decoded.indexOf(':') + 1));
  const want = Buffer.from(secret);
  return given.length === want.length && timingSafeEqual(given, want);
}

const REFUSED = 'HTTP/1.1 407 Proxy Authentication Required\r\nProxy-Authenticate: Basic realm="huddle"\r\nContent-Length: 0\r\nConnection: close\r\n\r\n';

/**
 * Starts the forwarder on 127.0.0.1 (an ephemeral port) for cfg. Only a
 * client that gives the forwarder's secret is served; the rest get 407.
 */
export function startForwarder(cfg: ProxyConfig, opts: ForwarderOptions | ((err: unknown) => void) = {}): Promise<Forwarder> {
  const o: ForwarderOptions = typeof opts === 'function' ? { onError: opts } : opts;
  const onError = o.onError ?? (() => undefined);
  const secret = randomBytes(24).toString('base64url');
  const server: Server = createServer();

  // The token in use, replaced before it expires while the session lives.
  const state = { token: cfg.token, expiresAt: cfg.expiresAt };
  let timer: NodeJS.Timeout | undefined;
  let closed = false;
  const schedule = (delay: number): void => {
    if (closed || !o.refresh) return;
    timer = setTimeout(() => void refreshNow(), Math.max(10, delay));
    timer.unref?.();
  };
  const refreshNow = async (): Promise<void> => {
    try {
      const fresh = await o.refresh!();
      state.token = fresh.token;
      state.expiresAt = Date.now() + fresh.ttlSeconds * 1000;
      schedule((state.expiresAt - Date.now()) / 2);
    } catch (err) {
      onError(new Error(`egress proxy token refresh failed: ${err instanceof Error ? err.message : String(err)}`));
      schedule(Math.min(o.retryMs ?? 30_000, Math.max(0, state.expiresAt - Date.now()) / 2));
    }
  };
  schedule((state.expiresAt - Date.now()) / 2);

  server.on('connect', (req: IncomingMessage, client: Socket, head: Buffer) => {
    client.on('error', () => undefined);
    if (!hasSecret(req.headers['proxy-authorization'], secret)) {
      client.end(REFUSED);
      return;
    }
    const target = splitTarget(req.url ?? '');
    if (!target) {
      client.end('HTTP/1.1 400 Bad Request\r\n\r\n');
      return;
    }
    if (!cfg.dests.has(destKey(target.host, target.port))) {
      // Not the provider: as without a proxy.
      const out = netConnect(target.port, target.host);
      // A 502 is only for a connect that failed; once the tunnel is up a
      // socket error just closes both ends (pipeBoth), never a status line
      // into the live stream.
      const onConnectError = (): void => {
        client.end('HTTP/1.1 502 Bad Gateway\r\n\r\n');
        out.destroy();
      };
      const onClientClose = (): void => {
        out.destroy();
      };
      out.once('error', onConnectError);
      client.once('close', onClientClose);
      client.once('end', onClientClose);
      out.once('connect', () => {
        out.off('error', onConnectError);
        client.off('close', onClientClose);
        client.off('end', onClientClose);
        client.write('HTTP/1.1 200 Connection Established\r\n\r\n');
        if (head.length > 0) out.write(head);
        pipeBoth(client, out);
      });
      return;
    }
    const up = netConnect(cfg.port, cfg.host);
    let buf = Buffer.alloc(0);
    up.once('connect', () => {
      up.write(`CONNECT ${req.url} HTTP/1.1\r\nHost: ${req.url}\r\nProxy-Authorization: Bearer ${state.token}\r\n\r\n`);
    });
    // Either side going away before the proxy has answered ends the other:
    // no upstream socket is left open for a client that has gone.
    const onUpError = (): void => {
      client.end('HTTP/1.1 502 Bad Gateway\r\n\r\n');
      up.destroy();
    };
    const onClientClose = (): void => {
      up.destroy();
    };
    const onUpClose = (): void => {
      client.destroy();
    };
    up.once('error', onUpError);
    // The server's sockets are half-open: a client that hung up sends only an end.
    client.once('close', onClientClose);
    client.once('end', onClientClose);
    up.once('close', onUpClose);
    const onData = (chunk: Buffer): void => {
      buf = Buffer.concat([buf, chunk]);
      const end = buf.indexOf('\r\n\r\n');
      if (end < 0) {
        if (buf.length > 16 * 1024) up.destroy();
        return;
      }
      up.off('data', onData);
      up.off('error', onUpError);
      client.off('close', onClientClose);
      client.off('end', onClientClose);
      up.off('close', onUpClose);
      const status = /^HTTP\/1\.[01] (\d{3})/.exec(buf.subarray(0, end).toString('latin1'));
      if (!status || status[1] !== '200') {
        // 407 and 403 say the token or destination was refused; the client
        // sees a bad gateway and the cause is logged without the token.
        onError(new Error(`egress proxy refused CONNECT ${req.url}: ${status ? status[1] : 'no status'}`));
        client.end('HTTP/1.1 502 Bad Gateway\r\n\r\n');
        up.destroy();
        return;
      }
      client.write('HTTP/1.1 200 Connection Established\r\n\r\n');
      const rest = buf.subarray(end + 4);
      if (rest.length > 0) client.write(rest);
      if (head.length > 0) up.write(head);
      pipeBoth(client, up);
    };
    up.on('data', onData);
  });

  server.on('request', (req: IncomingMessage, res: ServerResponse) => {
    if (!hasSecret(req.headers['proxy-authorization'], secret)) {
      res.writeHead(407, { 'Proxy-Authenticate': 'Basic realm="huddle"', 'Content-Length': '0', Connection: 'close' }).end();
      return;
    }
    let u: URL;
    try {
      u = new URL(req.url ?? '');
    } catch {
      res.writeHead(400).end();
      return;
    }
    if (u.protocol !== 'http:') {
      res.writeHead(400).end();
      return;
    }
    const headers = { ...req.headers };
    dropHopHeaders(headers);
    const viaProxy = cfg.dests.has(destKey(u.hostname.replace(/^\[|\]$/g, ''), u.port === '' ? 80 : u.port));
    const opts = viaProxy
      ? { host: cfg.host, port: cfg.port, method: req.method, path: req.url, headers: { ...headers, 'proxy-authorization': `Bearer ${state.token}` } }
      : { host: u.hostname.replace(/^\[|\]$/g, ''), port: u.port === '' ? 80 : Number(u.port), method: req.method, path: `${u.pathname}${u.search}`, headers };
    const up = httpRequest(opts, (ur) => {
      res.writeHead(ur.statusCode ?? 502, ur.headers);
      ur.pipe(res);
    });
    up.on('error', () => {
      if (!res.headersSent) res.writeHead(502);
      res.end();
    });
    req.pipe(up);
  });

  server.on('clientError', (_err, socket) => socket.destroy());
  return new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', () => {
      const addr = server.address();
      if (addr === null || typeof addr === 'string') return reject(new Error('forwarder has no port'));
      resolve({
        port: addr.port,
        secret,
        currentToken: () => state.token,
        close: () => {
          closed = true;
          if (timer) clearTimeout(timer);
          return new Promise<void>((r) => server.close(() => r()));
        },
      });
    });
    server.unref();
  });
}

/**
 * env for the CLI with the forwarder in use: the proxy variables name it, the
 * hub, the cluster and loopback are not proxied, and the three settings
 * (token included) are gone.
 */
export function withForwarder(env: Record<string, string | undefined>, port: number, secret: string): Record<string, string | undefined> {
  const out: Record<string, string | undefined> = { ...env };
  for (const n of [PROXY_URL_ENV, PROXY_TOKEN_ENV, PROXY_DESTS_ENV]) delete out[n];
  // The secret rides only in the proxy URL, which the CLI needs to prove itself to the forwarder.
  const url = `http://x:${secret}@127.0.0.1:${port}`;
  const noProxy = ['localhost', '127.0.0.1', '::1', '.svc', '.cluster.local'];
  const hub = (env['HUDDLE_HUB_ADDR'] ?? '').replace(/:\d+$/, '').replace(/^\[|\]$/g, '');
  if (hub !== '') noProxy.push(hub);
  for (const n of ['HTTPS_PROXY', 'HTTP_PROXY', 'https_proxy', 'http_proxy']) out[n] = url;
  for (const n of ['NO_PROXY', 'no_proxy']) out[n] = noProxy.join(',');
  return out;
}
