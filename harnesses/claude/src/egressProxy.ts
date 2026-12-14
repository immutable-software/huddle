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
// pod's NetworkPolicy still decides what it can reach). The token and the
// proxy's address are withheld from the CLI's env (subscription.ts).

import { createServer, request as httpRequest, type IncomingMessage, type Server, type ServerResponse } from 'node:http';
import { connect as netConnect, type Socket } from 'node:net';

export const PROXY_URL_ENV = 'HUDDLE_EGRESS_PROXY_URL';
export const PROXY_TOKEN_ENV = 'HUDDLE_EGRESS_PROXY_TOKEN';
export const PROXY_DESTS_ENV = 'HUDDLE_EGRESS_PROXY_DESTS';

export interface ProxyConfig {
  host: string;
  port: number;
  token: string;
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
  return { host, port: u.port === '' ? 80 : Number(u.port), token, dests };
}

export interface Forwarder {
  /** The loopback port the CLI's proxy variables name. */
  port: number;
  close(): Promise<void>;
}

const HOP = ['proxy-authorization', 'proxy-connection', 'connection', 'keep-alive', 'te', 'trailer', 'upgrade'];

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

/**
 * Starts the forwarder on 127.0.0.1 (an ephemeral port) for cfg. onError gets
 * what it cannot deliver to a caller; it never receives the token.
 */
export function startForwarder(cfg: ProxyConfig, onError: (err: unknown) => void = () => undefined): Promise<Forwarder> {
  const server: Server = createServer();

  server.on('connect', (req: IncomingMessage, client: Socket, head: Buffer) => {
    client.on('error', () => undefined);
    const target = splitTarget(req.url ?? '');
    if (!target) {
      client.end('HTTP/1.1 400 Bad Request\r\n\r\n');
      return;
    }
    if (!cfg.dests.has(destKey(target.host, target.port))) {
      // Not the provider: as without a proxy.
      const out = netConnect(target.port, target.host);
      out.once('connect', () => {
        client.write('HTTP/1.1 200 Connection Established\r\n\r\n');
        if (head.length > 0) out.write(head);
        pipeBoth(client, out);
      });
      out.once('error', () => client.end('HTTP/1.1 502 Bad Gateway\r\n\r\n'));
      return;
    }
    const up = netConnect(cfg.port, cfg.host);
    let buf = Buffer.alloc(0);
    up.once('connect', () => {
      up.write(`CONNECT ${req.url} HTTP/1.1\r\nHost: ${req.url}\r\nProxy-Authorization: Bearer ${cfg.token}\r\n\r\n`);
    });
    const onData = (chunk: Buffer): void => {
      buf = Buffer.concat([buf, chunk]);
      const end = buf.indexOf('\r\n\r\n');
      if (end < 0) {
        if (buf.length > 16 * 1024) up.destroy();
        return;
      }
      up.off('data', onData);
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
    up.once('error', () => client.end('HTTP/1.1 502 Bad Gateway\r\n\r\n'));
  });

  server.on('request', (req: IncomingMessage, res: ServerResponse) => {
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
    for (const h of HOP) delete headers[h];
    const viaProxy = cfg.dests.has(destKey(u.hostname.replace(/^\[|\]$/g, ''), u.port === '' ? 80 : u.port));
    const opts = viaProxy
      ? { host: cfg.host, port: cfg.port, method: req.method, path: req.url, headers: { ...headers, 'proxy-authorization': `Bearer ${cfg.token}` } }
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
        close: () => new Promise<void>((r) => server.close(() => r())),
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
export function withForwarder(env: Record<string, string | undefined>, port: number): Record<string, string | undefined> {
  const out: Record<string, string | undefined> = { ...env };
  for (const n of [PROXY_URL_ENV, PROXY_TOKEN_ENV, PROXY_DESTS_ENV]) delete out[n];
  const url = `http://127.0.0.1:${port}`;
  const noProxy = ['localhost', '127.0.0.1', '::1', '.svc', '.cluster.local'];
  const hub = (env['HUDDLE_HUB_ADDR'] ?? '').replace(/:\d+$/, '').replace(/^\[|\]$/g, '');
  if (hub !== '') noProxy.push(hub);
  for (const n of ['HTTPS_PROXY', 'HTTP_PROXY', 'https_proxy', 'http_proxy']) out[n] = url;
  for (const n of ['NO_PROXY', 'no_proxy']) out[n] = noProxy.join(',');
  return out;
}
