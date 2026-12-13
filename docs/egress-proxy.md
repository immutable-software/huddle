# Provider egress proxy

`cmd/huddle-egress-proxy` and the `egressproxy` package (IMM-3317, part of IMM-2985). Phase 1 of three: the proxy exists in the `huddle` chart but is off by default (`egressProxy.enabled: false`), and nothing sends traffic through it yet. The API's provider fetches move onto it, with the private allowlist as an install-admin setting, in IMM-3318; harness egress to private providers and the removal of `HUDDLE_PROVIDER_IP` and the `/32:9100` pin follow in IMM-3319.

## Why

A provider is an admin-typed URL. A network policy cannot tell the API calling the Kubernetes API from the API calling a provider that points at the same address, because both leave the API pod. So provider dialing moves out of the API into one small pod with its own network policy and its own address check. A provider URL at a node, the control host or a cluster range is then refused by the network layer and by the proxy, not only by the API's URL check (which stays as defence in depth).

## What it does

A forward proxy: `CONNECT host:port` for HTTPS and an absolute-URI request for plain HTTP (`GET http://host/...`). Every request needs `Proxy-Authorization: Bearer <token>` (or Basic with the token as the password, which is what an HTTP client sends for `http://user:token@proxy:3128`). Without a valid token it answers 407, and 403 for a destination it refuses.

- **Token.** `egressproxy.Mint(key, Claims{Hosts, PrivateCIDRs}, ttl, now)` returns `base64url(json).base64url(HMAC-SHA256)`. The claims are the allowed destinations as `host:port`, the private CIDRs the destination may resolve into, and an expiry. The MAC is over a fixed domain prefix and the payload. `Verify` checks the MAC (constant time), then the expiry, then the claims; it returns `ErrToken` for anything malformed or forged and `ErrExpired` for a good token past its time. The API imports `egressproxy` for `Mint` and `Claims` only.
- **Destination.** The requested host:port must equal a listed entry (host case-insensitive, trailing dot ignored; port exact). A numeric look-alike (`2130706433`, `0177.0.0.1`, `0x7f.1`), a zoned address or an IPv4-mapped IPv6 literal is refused outright; the canonical forms only.
- **Address check.** The proxy resolves the name itself, checks every address it got, and dials the checked IP, never the name, so a second lookup cannot rebind it. If any answer is refused the whole request is refused.
  - Never reachable, whatever the token says: unspecified, loopback, link-local (169.254.0.0/16, fe80::/10), the metadata address `fd00:ec2::254`, multicast, reserved space, and the control host and every node (`HUDDLE_EGRESS_PROXY_NEVER_CIDRS`).
  - Reachable only when the token's `PrivateCIDRs` contain the address: RFC 1918, CGNAT (100.64.0.0/10), IPv6 ULA (fc00::/7), and the cluster ranges in `HUDDLE_EGRESS_PROXY_DENY_CIDRS`.
  - IPv4-mapped, NAT64 (`64:ff9b::/96`) and 6to4 (`2002::/16`) forms are unwrapped and the embedded IPv4 is checked too.
- **No redirects.** A 3xx from the provider is returned to the caller untouched; the proxy never follows it. `Proxy-Authorization` is not forwarded. A CONNECT tunnel lives at most `HUDDLE_EGRESS_PROXY_MAX_TUNNEL` (default one hour).
- **No state.** No database, no Kubernetes API, no ServiceAccount token. The one secret is the shared key.

## Deployment

`charts/huddle/templates/egress-proxy.yaml`, in the release (app) namespace, switched by `egressProxy.enabled` (default `false`; values under `egressProxy`):

- `Deployment huddle-egress-proxy` (image `huddle-go-egress-proxy@<digest>`, built by the `build-egress-proxy` step from `deploy/egress-proxy.Dockerfile`, filled into `egressProxy.image.digest` by `scripts/publish-charts.sh`), uid 10001, read-only root, all capabilities dropped, no ServiceAccount token, requests 25m CPU and 32Mi.
- `Service huddle-egress-proxy` on port 3128: `huddle-egress-proxy.<namespace>.svc.cluster.local:3128`.
- `NetworkPolicy huddle-egress-proxy`. Ingress: TCP 3128 from the API pods in this namespace and from pods labelled `app.kubernetes.io/component=harness` in the agents namespace. Egress: cluster DNS; `0.0.0.0/0` and `::/0` excepting the private, CGNAT, link-local, loopback and multicast blocks, the control host and the nodes; and each CIDR in `egressProxy.privateCIDRs` (empty by default, so the public internet only). The proxy's own check enforces the same, so a bug in one layer is not enough.
- The key is Secret `huddle-go-egress-proxy` (name in `secrets.egressProxy.name`), key `key`, at least 32 bytes, shared with the API (IMM-3318 reads the same Secret). Like every secret in these charts it is created outside the chart; until it exists the pod stays in `CreateContainerConfigError`, which is why the chart ships disabled.

### Enabling it

Create the Secret in the app namespace first, then switch the chart on (IMM-3318 turns it on for the API):

```sh
kubectl -n <app-namespace> create secret generic huddle-go-egress-proxy --from-literal=key="$(openssl rand -base64 48)"
# then in the install's values:  egressProxy: { enabled: true }
```

The CI kind install leaves it disabled.

`egressProxy.clusterCIDRs` (default `10.0.0.0/8,10.96.0.0/12,172.16.0.0/12`) feeds `HUDDLE_EGRESS_PROXY_DENY_CIDRS`: set it to the install's real Service and pod ranges. The nodes and control host come from the existing `nodeCIDRs` and `hostIP` values.

## Details worth knowing

- **Host header.** For plain HTTP the upstream `Host` is the host of the authorized absolute URL, never the client's `Host` header (Go's server already discards a differing one; a request that still carries a disagreeing header is refused with 400).
- **DNS.** The proxy looks up `host.` (fully qualified) and the Deployment sets `dnsConfig.options ndots: 1`, so cluster search domains are never tried first and a provider name cannot be answered by a cluster Service.
- **Audit.** Every allowed destination is logged at info with `dest` (host:port) and `ip` (the address dialed). The token is never logged.
- **Also never reachable** (guard and NetworkPolicy `except`): 192.0.0.0/24, 192.0.2.0/24, 198.18.0.0/15, 198.51.100.0/24, 203.0.113.0/24, 240.0.0.0/4, `::/96`, `64:ff9b:1::/48`, `100::/64` and Teredo `2001::/32`.
- **Key.** `Mint`, `Verify` and `CheckKey` all trim surrounding whitespace, so a Secret value with a trailing newline works on both sides.

## Cilium

This repo's CNI is Cilium. Cilium may not match pod or node IPs against `ipBlock` CIDRs the way upstream Kubernetes does (cluster-internal endpoints are identity-based, so an `except` entry may not stop traffic to a pod or node). Treat the NetworkPolicy here as defence in depth. The network-layer baseline is IMM-3139 (Cilium policies in homelab). `egressProxy.clusterCIDRs` must list the real Service and pod ranges, including IPv6 ranges if the cluster uses them, because the proxy's own check relies on it.

## Environment

| Variable | Meaning |
|---|---|
| `HUDDLE_EGRESS_PROXY_KEY` | Required, at least 32 bytes after trimming. |
| `HUDDLE_EGRESS_PROXY_ADDR` | Listen address, default `:3128`. |
| `HUDDLE_EGRESS_PROXY_NEVER_CIDRS` | Comma list no token can open (nodes, control host). |
| `HUDDLE_EGRESS_PROXY_DENY_CIDRS` | Comma list a token's private CIDRs can open (Service and pod ranges). |
| `HUDDLE_EGRESS_PROXY_MAX_TUNNEL` | Longest CONNECT tunnel, default `1h`. |
| `HUDDLE_EGRESS_PROXY_IDLE_TUNNEL` | Close a CONNECT tunnel after this long with no bytes either way, default `5m` (`egressProxy.idleTunnel`). `MAX_TUNNEL` stays the absolute cap. |
| `HUDDLE_EGRESS_PROXY_MAX_CONNS` | Most simultaneous client connections, default `512` (`egressProxy.maxConns`); the rest wait in the accept backlog. |
| `HUDDLE_EGRESS_PROXY_MAX_BODY` | Largest plain-HTTP request body in bytes, default 32 MiB (`egressProxy.maxBody`). |
| `HUDDLE_EGRESS_PROXY_REQUEST_TIMEOUT` | Longest plain-HTTP exchange, default `10m`; also sets the server read and write timeouts. |
| `HUDDLE_EGRESS_PROXY_LOG_LEVEL` | `debug`, `info`, `warn`, `error`; default `info`. |

`GET /healthz` (a non-proxy request, no token) answers `ok` for the probes.

## Tests

`egressproxy/token_test.go` (sign, verify, expiry, tamper, wrong key, malformed claims), `egressproxy/proxy_test.go` (metadata, loopback, cluster ranges, a name resolving to a private IP, mixed answers, IPv4-mapped, NAT64 and 6to4 forms, decimal and octal literals, a CONNECT to an unlisted port or host, an allowlisted private range passing, no second lookup, redirects not followed), and the chart tests in `chart_egressproxy_test.go`.

## Not yet

Cilium deny rules that make the node, control host and cluster-range refusal a baseline the API cannot loosen are homelab work (IMM-3139). Until IMM-3318 and IMM-3319 land, the API and the harnesses still dial providers directly.
