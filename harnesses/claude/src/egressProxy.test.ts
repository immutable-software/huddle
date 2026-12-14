import { createServer, type Server } from 'node:http';
import { connect, createServer as createTcp, type Socket } from 'node:net';
import { afterEach, describe, expect, it } from 'vitest';
import { destKey, ProxyTokenBroker, readProxyConfig, startForwarder, takeProxyConfig, tokenExpiry, withForwarder, type ForwarderOptions, type Forwarder } from './egressProxy.js';
import { sdkEnv } from './subscription.js';

const proxyEnv = {
  HUDDLE_EGRESS_PROXY_URL: 'http://huddle-egress-proxy.ns.svc.cluster.local:3128',
  HUDDLE_EGRESS_PROXY_TOKEN: 'tok.en-value',
  HUDDLE_EGRESS_PROXY_DESTS: 'Llama.Example:9100, api.anthropic.com:443',
};

describe('readProxyConfig', () => {
  it('is undefined when the launch has no proxy', () => {
    expect(readProxyConfig({})).toBeUndefined();
  });
  it('parses the three settings, destinations normalised', () => {
    const c = readProxyConfig(proxyEnv)!;
    expect(c.host).toBe('huddle-egress-proxy.ns.svc.cluster.local');
    expect(c.port).toBe(3128);
    expect(c.token).toBe('tok.en-value');
    expect([...c.dests]).toEqual(['llama.example:9100', 'api.anthropic.com:443']);
  });
  it('refuses a partial or unusable setting', () => {
    expect(() => readProxyConfig({ HUDDLE_EGRESS_PROXY_URL: proxyEnv.HUDDLE_EGRESS_PROXY_URL })).toThrow(/all be set/);
    expect(() => readProxyConfig({ ...proxyEnv, HUDDLE_EGRESS_PROXY_URL: 'https://p:3128' })).toThrow(/http URL/);
    expect(() => readProxyConfig({ ...proxyEnv, HUDDLE_EGRESS_PROXY_DESTS: 'nohost' })).toThrow(/host:port/);
  });
});

describe('takeProxyConfig', () => {
  it('reads the settings and removes them from the env, even when they are unusable', () => {
    const env: NodeJS.ProcessEnv = { ...proxyEnv, PATH: '/bin' };
    expect(takeProxyConfig(env)!.token).toBe('tok.en-value');
    expect(env).toEqual({ PATH: '/bin' });
    const bad: NodeJS.ProcessEnv = { ...proxyEnv, HUDDLE_EGRESS_PROXY_URL: 'https://p:3128' };
    expect(() => takeProxyConfig(bad)).toThrow();
    for (const n of Object.keys(proxyEnv)) expect(bad, n).not.toHaveProperty(n);
  });
});

describe('tokenExpiry', () => {
  it('reads the expiry claim, in ms', () => {
    expect(tokenExpiry(tokenExpiringAt(1_700_000_000_000))).toBe(1_700_000_000_000);
  });
  it('falls back to an hour from now', () => {
    expect(tokenExpiry('not-a-token', 1000)).toBe(1000 + 3600_000);
  });
});

function tokenExpiringAt(ms: number): string {
  return `${Buffer.from(JSON.stringify({ h: ['llama.example:9100'], e: Math.floor(ms / 1000) })).toString('base64url')}.mac`;
}

describe('destKey', () => {
  it('lower-cases, drops a trailing dot and brackets IPv6', () => {
    expect(destKey('Host.Example.', 443)).toBe('host.example:443');
    expect(destKey('2001:db8::1', 80)).toBe('[2001:db8::1]:80');
  });
});

describe('withForwarder', () => {
  it('points the proxy variables at the loopback port, spares the hub and drops the token', () => {
    const out = withForwarder({ ...proxyEnv, HUDDLE_HUB_ADDR: 'huddle-go-api.ns.svc:9090', PATH: '/bin' }, 4321, 'sekret');
    expect(out['HTTPS_PROXY']).toBe('http://x:sekret@127.0.0.1:4321');
    expect(out['HTTP_PROXY']).toBe('http://x:sekret@127.0.0.1:4321');
    expect(out['NO_PROXY']).toContain('huddle-go-api.ns.svc');
    expect(out['NO_PROXY']).toContain('.cluster.local');
    expect(out['PATH']).toBe('/bin');
    for (const n of Object.keys(proxyEnv)) expect(out, n).not.toHaveProperty(n);
  });
  it('sdkEnv withholds the settings even without it', () => {
    const out = sdkEnv({ ...proxyEnv, HUDDLE_PROVIDER: 'anthropic' });
    for (const n of Object.keys(proxyEnv)) expect(out, n).not.toHaveProperty(n);
  });
});

describe('forwarder', () => {
  const closers: Array<() => void> = [];
  afterEach(() => {
    while (closers.length > 0) closers.pop()!();
  });

  // A fake egress proxy: records what it was sent and answers CONNECT 200 / plain requests 204.
  async function fakeProxy(connectStatus = 200): Promise<{ port: number; seen: string[] }> {
    const seen: string[] = [];
    const srv: Server = createServer((req, res) => {
      seen.push(`${req.method} ${req.url} auth=${req.headers['proxy-authorization'] ?? ''}`);
      res.writeHead(204).end();
    });
    srv.on('connect', (req, sock: Socket) => {
      seen.push(`CONNECT ${req.url} auth=${req.headers['proxy-authorization'] ?? ''}`);
      if (connectStatus !== 200) return void sock.end(`HTTP/1.1 ${connectStatus} No\r\n\r\n`);
      sock.write('HTTP/1.1 200 OK\r\n\r\n');
      sock.on('data', (d) => sock.write(d));
    });
    await new Promise<void>((r) => srv.listen(0, '127.0.0.1', r));
    closers.push(() => srv.close());
    return { port: (srv.address() as { port: number }).port, seen };
  }

  async function forwarderFor(proxyPort: number, dests: string, opts: ForwarderOptions = {}, token = proxyEnv.HUDDLE_EGRESS_PROXY_TOKEN): Promise<Forwarder> {
    const cfg = readProxyConfig({ ...proxyEnv, HUDDLE_EGRESS_PROXY_TOKEN: token, HUDDLE_EGRESS_PROXY_URL: `http://127.0.0.1:${proxyPort}`, HUDDLE_EGRESS_PROXY_DESTS: dests })!;
    const f = await startForwarder(cfg, opts);
    closers.push(() => void f.close());
    return f;
  }

  const basic = (secret: string): string => `Basic ${Buffer.from(`x:${secret}`).toString('base64')}`;

  function connectVia(f: Forwarder, target: string, secret: string = f.secret): Promise<{ status: string; sock: Socket }> {
    const port = f.port;
    return new Promise((resolve, reject) => {
      const sock = connect(port, '127.0.0.1', () => sock.write(`CONNECT ${target} HTTP/1.1\r\nHost: ${target}\r\nProxy-Authorization: ${basic(secret)}\r\n\r\n`));
      sock.once('data', (d) => resolve({ status: d.toString().split('\r\n')[0]!, sock }));
      sock.once('error', reject);
      closers.push(() => sock.destroy());
    });
  }

  it('sends a CONNECT to a provider destination through the proxy with the token', async () => {
    const px = await fakeProxy();
    const f = await forwarderFor(px.port, 'llama.example:9100');
    const { status, sock } = await connectVia(f, 'llama.example:9100');
    expect(status).toBe('HTTP/1.1 200 Connection Established');
    const echoed = new Promise<string>((r) => sock.once('data', (d) => r(d.toString())));
    sock.write('ping');
    expect(await echoed).toBe('ping');
    expect(px.seen).toEqual(['CONNECT llama.example:9100 auth=Bearer tok.en-value']);
  });

  it('answers 502 when the proxy refuses the destination', async () => {
    const px = await fakeProxy(403);
    const f = await forwarderFor(px.port, 'llama.example:9100');
    expect((await connectVia(f, 'llama.example:9100')).status).toBe('HTTP/1.1 502 Bad Gateway');
  });

  it('dials a destination that is not the provider directly, never through the proxy', async () => {
    const px = await fakeProxy();
    const direct = createTcp((s) => s.on('data', (d) => s.write(d)));
    await new Promise<void>((r) => direct.listen(0, '127.0.0.1', r));
    closers.push(() => direct.close());
    const f = await forwarderFor(px.port, 'llama.example:9100');
    const { status } = await connectVia(f, `127.0.0.1:${(direct.address() as { port: number }).port}`);
    expect(status).toBe('HTTP/1.1 200 Connection Established');
    expect(px.seen).toEqual([]);
  });

  it('sends an absolute-URI request for the provider through the proxy with the token, and others direct', async () => {
    const px = await fakeProxy();
    const origin = createServer((_req, res) => res.writeHead(200).end('direct'));
    await new Promise<void>((r) => origin.listen(0, '127.0.0.1', r));
    closers.push(() => origin.close());
    const f = await forwarderFor(px.port, 'llama.example:9100');
    const viaProxy = await fetchVia(f, 'llama.example', 9100, 'http://llama.example:9100/v1/models');
    expect(viaProxy.status).toBe(204);
    expect(px.seen).toEqual(['GET http://llama.example:9100/v1/models auth=Bearer tok.en-value']);
    const op = (origin.address() as { port: number }).port;
    const direct = await fetchVia(f, '127.0.0.1', op, `http://127.0.0.1:${op}/x`);
    expect(direct.body).toBe('direct');
    expect(px.seen).toHaveLength(1);
  });
  it('refuses a local client without the per-launch secret with 407', async () => {
    const px = await fakeProxy();
    const f = await forwarderFor(px.port, 'llama.example:9100');
    expect((await connectVia(f, 'llama.example:9100', 'wrong')).status).toBe('HTTP/1.1 407 Proxy Authentication Required');
    const noAuth = await new Promise<string>((resolve, reject) => {
      const sock = connect(f.port, '127.0.0.1', () => sock.write('CONNECT llama.example:9100 HTTP/1.1\r\nHost: x\r\n\r\n'));
      sock.once('data', (d) => resolve(d.toString().split('\r\n')[0]!));
      sock.once('error', reject);
      closers.push(() => sock.destroy());
    });
    expect(noAuth).toBe('HTTP/1.1 407 Proxy Authentication Required');
    expect((await fetchVia(f, 'llama.example', 9100, 'http://llama.example:9100/x', {}, 'wrong')).status).toBe(407);
    expect(px.seen).toEqual([]);
  });

  it('swaps in a fresh token before the old one expires, and uses it for new tunnels', async () => {
    const px = await fakeProxy();
    let asked = 0;
    const f = await forwarderFor(
      px.port,
      'llama.example:9100',
      { refresh: async () => ({ token: `fresh-${++asked}`, ttlSeconds: 3600 }) },
      tokenExpiringAt(Date.now() + 400),
    );
    expect(f.currentToken()).toContain('.mac');
    await waitFor(() => f.currentToken() === 'fresh-1');
    expect(asked).toBe(1);
    await connectVia(f, 'llama.example:9100');
    expect(px.seen).toEqual(['CONNECT llama.example:9100 auth=Bearer fresh-1']);
  });

  it('keeps the old token and retries when a refresh fails', async () => {
    const px = await fakeProxy();
    const errors: string[] = [];
    let n = 0;
    const f = await forwarderFor(
      px.port,
      'llama.example:9100',
      {
        retryMs: 50,
        onError: (e) => errors.push(String(e)),
        refresh: async () => {
          if (++n === 1) throw new Error('no answer');
          return { token: 'fresh-2', ttlSeconds: 3600 };
        },
      },
      tokenExpiringAt(Date.now() + 2000),
    );
    await waitFor(() => f.currentToken() === 'fresh-2', 3000);
    expect(errors).toHaveLength(1);
    expect(errors[0]).not.toContain('fresh-2');
  });

  it('sends nothing into a live direct tunnel when its socket errors, and closes the client', async () => {
    const px = await fakeProxy();
    let upstream: Socket | undefined;
    const direct = createTcp((s) => {
      upstream = s;
    });
    await new Promise<void>((r) => direct.listen(0, '127.0.0.1', r));
    closers.push(() => direct.close());
    const f = await forwarderFor(px.port, 'llama.example:9100');
    const { status, sock } = await connectVia(f, `127.0.0.1:${(direct.address() as { port: number }).port}`);
    expect(status).toBe('HTTP/1.1 200 Connection Established');
    await waitFor(() => upstream !== undefined);
    const got: Buffer[] = [];
    sock.on('data', (d) => got.push(Buffer.from(d)));
    const closed = new Promise<void>((r) => sock.once('close', () => r()));
    upstream!.resetAndDestroy();
    await closed;
    expect(Buffer.concat(got).toString()).not.toContain('502');
  });

  it('closes the upstream socket when the client goes before the proxy has answered', async () => {
    let upstreamClosed = false;
    const silent = createTcp((s) => {
      s.on('data', () => undefined);
      s.on('close', () => (upstreamClosed = true));
    });
    await new Promise<void>((r) => silent.listen(0, '127.0.0.1', r));
    closers.push(() => silent.close());
    const f = await forwarderFor((silent.address() as { port: number }).port, 'llama.example:9100');
    const sock = connect(f.port, '127.0.0.1', () => sock.write(`CONNECT llama.example:9100 HTTP/1.1\r\nHost: x\r\nProxy-Authorization: ${basic(f.secret)}\r\n\r\n`));
    sock.on('error', () => undefined);
    await new Promise((r) => setTimeout(r, 100));
    sock.destroy();
    await waitFor(() => upstreamClosed);
  });

  it('strips headers named in Connection from an absolute-URI request', async () => {
    const seen: Array<Record<string, unknown>> = [];
    const origin = createServer((req, res) => {
      seen.push({ ...req.headers });
      res.writeHead(200).end('ok');
    });
    await new Promise<void>((r) => origin.listen(0, '127.0.0.1', r));
    closers.push(() => origin.close());
    const px = await fakeProxy();
    const f = await forwarderFor(px.port, 'llama.example:9100');
    const op = (origin.address() as { port: number }).port;
    await fetchVia(f, '127.0.0.1', op, `http://127.0.0.1:${op}/x`, { connection: 'close, X-Secret-Hop', 'x-secret-hop': 'leak', 'x-keep': 'yes' });
    expect(seen[0]!['x-secret-hop']).toBeUndefined();
    expect(seen[0]!['x-keep']).toBe('yes');
  });
});

import { request } from 'node:http';
async function waitFor(cond: () => boolean, ms = 2000): Promise<void> {
  const end = Date.now() + ms;
  while (!cond()) {
    if (Date.now() > end) throw new Error('timed out');
    await new Promise((r) => setTimeout(r, 10));
  }
}

function fetchVia(f: Forwarder, host: string, port: number, absolute: string, extra: Record<string, string> = {}, secret: string = f.secret): Promise<{ status: number; body: string }> {
  return new Promise((resolve, reject) => {
    const r = request({ host: '127.0.0.1', port: f.port, method: 'GET', path: absolute, headers: { host: `${host}:${port}`, 'proxy-authorization': `Basic ${Buffer.from(`x:${secret}`).toString('base64')}`, ...extra } }, (res) => {
      let body = '';
      res.on('data', (d) => (body += d));
      res.on('end', () => resolve({ status: res.statusCode ?? 0, body }));
    });
    r.on('error', reject);
    r.end();
  });
}

describe('ProxyTokenBroker', () => {
  it('settles a request with the server answer and rejects an error answer', async () => {
    let sent: { requestId: string } | undefined;
    const b = new ProxyTokenBroker((r) => ((sent = r), true), 1000);
    const p = b.fetch();
    b.resolve({ requestId: sent!.requestId, token: 'new', ttlSeconds: 3600n, error: '' } as never);
    expect(await p).toEqual({ token: 'new', ttlSeconds: 3600 });
    const q = b.fetch();
    b.resolve({ requestId: sent!.requestId, token: '', ttlSeconds: 0n, error: 'stopped' } as never);
    await expect(q).rejects.toThrow(/stopped/);
  });
  it('rejects at once when the stream is not up', async () => {
    await expect(new ProxyTokenBroker(() => false).fetch()).rejects.toThrow(/not up/);
  });
});
