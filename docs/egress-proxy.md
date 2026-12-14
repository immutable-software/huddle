# Provider egress proxy

`cmd/huddle-egress-proxy` and the `egressproxy` package (IMM-3317, part of IMM-2985). Phase 1 built the proxy, off by default (`egressProxy.enabled: false`). Phase 2 (IMM-3318) sends the API's own provider requests through it and moves the private allowlist into an install-admin setting; see "The API's provider requests" below. Phase 3 (IMM-3319) sends the harnesses' provider traffic through it too; see "Harness provider traffic" below. Removing `HUDDLE_PROVIDER_IP` from the chart waits for a deploy with the proxy on ("After deploy" below).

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
- The key is Secret `huddle-go-egress-proxy` (name in `secrets.egressProxy.name`), key `key`, at least 32 bytes, shared with the API: with `egressProxy.enabled` the API Deployment reads the same Secret key as `HUDDLE_EGRESS_PROXY_KEY` and gets `HUDDLE_EGRESS_PROXY_URL` (`http://huddle-egress-proxy.<namespace>.svc.cluster.local:<port>`). Like every secret in these charts it is created outside the chart; until it exists the pod stays in `CreateContainerConfigError`, which is why the chart ships disabled.

### Enabling it

Create the Secret in the app namespace first, then switch the chart on (this turns the proxy on for the API too):

```sh
kubectl -n <app-namespace> create secret generic huddle-go-egress-proxy --from-literal=key="$(openssl rand -base64 48)"
# then in the install's values:  egressProxy: { enabled: true }
```

The CI kind install leaves it disabled.

`egressProxy.clusterCIDRs` (default `10.0.0.0/8,10.96.0.0/12,172.16.0.0/12`) feeds `HUDDLE_EGRESS_PROXY_DENY_CIDRS`: set it to the install's real Service and pod ranges. The nodes and control host come from the existing `nodeCIDRs` and `hostIP` values.

## The API's provider requests (IMM-3318)

With `HUDDLE_EGRESS_PROXY_URL` and `HUDDLE_EGRESS_PROXY_KEY` set (the chart does this when `egressProxy.enabled`), every provider HTTP request the API makes itself leaves through the proxy: the models listing, the model capability and context window lookups, and any test call (they all use `ProviderAPI.clientFor`). With them unset the API dials directly, behind the same address check as before, so the proxy can be merged and left off.

- **Transport.** An `http.Transport` with `Proxy` set to the Service URL. An HTTPS provider opens a `CONNECT` tunnel and the token goes on the CONNECT (`GetProxyConnectHeader`); a plain HTTP provider is sent as an absolute-URI request with `Proxy-Authorization: Bearer <token>`. The token is minted per request (per tunnel for HTTPS), valid for one minute, naming exactly the destination `host:port` and the private allowlist of the provider's tier (install providers get the install list, an organization's the organization list, so a request can never use the other tier's). The proxy URL is plain http inside the cluster: the token is short lived and names one destination.
- **The API check stays.** Before a request is sent the API checks the destination with the same rule the direct dialer applies: a literal address, or every address the name resolves to (looked up fully qualified, as the proxy does), must be public or inside the allowlist; otherwise the request is refused (502, "the provider's address is not allowed") and never reaches the proxy. It is defence in depth, using the database allowlist: the proxy resolves again and enforces the token's list and its own deny ranges, so a name that changes between the two lookups is still stopped by the proxy.
- **Direct mode.** With the proxy off the dialer's `Control` hook checks the address actually connected to, as before.
- **Fail closed.** A failed read of the allowlist counts as an empty list.

### The private provider allowlist

An install-admin setting (`install_settings.provider_private_cidrs` for install providers, `org_provider_private_cidrs` for an organization's; migration `000134`), edited under Settings, Providers, "Private provider networks", or with `GET`/`PUT /api/v1/admin/provider-private-cidrs` (body `{install_cidrs, organization_cidrs}`; `InstallProviders: Read` and `Patch`, so the global Admin or an install token holding them; every other token is refused). The PUT replaces both lists. Each entry must be a CIDR; the server refuses (422) `0.0.0.0/0` and `::/0`, any range that contains loopback, link-local (169.254.0.0/16 and fe80::/10, the metadata address 169.254.169.254 included), `fd00:ec2::/32`, the unspecified range or multicast space, an IPv4-mapped range, and more than 64 entries. Replicas cache it for five seconds; the replica that took a change applies it at once.

`HUDDLE_PROVIDER_PRIVATE_CIDRS` and `HUDDLE_ORG_PROVIDER_PRIVATE_CIDRS` are deprecated. At startup, a list that was never set (NULL, not merely empty) is seeded once from them, a warning says they are deprecated, and from then on they are ignored; a list an admin has set, even to empty, is never overwritten. A value that does not validate is logged and not imported. The chart still renders both (from `providerIP`) for this release, so an existing install keeps its allowlist across the upgrade; they are read once to seed and will be removed from the chart in IMM-3319 (P3) after this has been deployed.

The allowlist also feeds per-launch harness egress (`LaunchEgress`) when the proxy is off, and the private ranges in a harness launch's token when it is on.

## Harness provider traffic (IMM-3319)

With `egressProxy.enabled` harness pods reach their provider through the same proxy. Off by default, so nothing changes until an install turns it on.

- **Token.** Each launch (and each resume) mints its own token with `egressproxy.Mint`: destinations are the provider's `host:port` (a Claude subscription launch: the Anthropic hosts on 443), the private CIDRs are the provider's tier's list from the install-admin setting (none for a subscription). The API's own address check runs first, so a provider at a range the list does not name refuses the launch with a 422.
- **Lifetime and refresh.** A token lives one hour (`harnessProxyTokenTTL`). The harness's tools run as the same user in the pod, so a long-lived token could be read from the harness (and would outlive the session). Instead the harness's forwarder holds the current token and, at half its remaining life (about 30 minutes), sends `ProxyTokenRequest` over the hub stream; the server answers `ProxyToken` with a new hour-long token for the same destinations and allowlist. The server issues one only to a run that is live: a run that is stopping, stopped, ended or superseded gets an error and no token, and so does a run launched without the proxy. A failed refresh is retried every 30 seconds and the old token keeps being used until it expires. **After a stop** nothing more is issued, so a token copied out of a pod stops working at most one hour after the last refresh, and the proxy needs no list of revoked tokens. The harness also removes the three settings from its own `process.env` as soon as it has read them, and withholds them from the CLI and its tools, so the token is not in `/proc/<pid>/environ`.
- **Harness.** The launch env carries `HUDDLE_EGRESS_PROXY_URL`, `HUDDLE_EGRESS_PROXY_TOKEN` and `HUDDLE_EGRESS_PROXY_DESTS`. The harness runs a loopback forwarder (`harnesses/claude/src/egressProxy.ts`) and points the CLI's `HTTPS_PROXY`/`HTTP_PROXY` at it (`NO_PROXY`: loopback, `.svc`, `.cluster.local`, the hub). Destinations in the list go to the egress proxy with the token; every other connection is dialled directly, as today, so git and package managers on a project's own egress rules keep working. The token is withheld from the CLI's env. The forwarder requires a per-launch random secret as `Proxy-Authorization` (Basic, any user name) from every client and answers 407 otherwise; the CLI gets it only inside `HTTPS_PROXY`/`HTTP_PROXY` (`http://x:<secret>@127.0.0.1:<port>`), so another local process cannot borrow the token by dialling the loopback port. Headers named in a request's `Connection` header are dropped along with the fixed hop-by-hop list.
- **NetworkPolicy.** A proxied launch's policy allows egress to the proxy pods on the proxy port instead of the provider's `/32:port` (the API's env sets `HUDDLE_RUNTIME_KUBERNETES_EGRESS_PROXY=<namespace>:<port>` and omits `HUDDLE_RUNTIME_KUBERNETES_PRIVATE_PROVIDER_EGRESS`). The proxy's own ingress already admits pods labelled `app.kubernetes.io/component=harness` from the agents namespace. `agents-policy.yaml` admits that rule when the platform chart's `egressProxyPort` is set (default 3128). That value and the huddle chart's `egressProxy.port` are the same port set in two charts: they must match in both environments' values files, and `TestEgressProxyPortsAgree` fails when they do not. With the proxy off the provider pin path is unchanged.
- **Not covered.** Other harness internet traffic (git, registries, the project's internet and CIDR rules) is not routed through the proxy.

## After deploy: remove `HUDDLE_PROVIDER_IP` (checklist, owner step)

Do not do this until IMM-3318 and IMM-3319 are deployed with `egressProxy.enabled: true` on every install and a provider call and a harness launch work (check the allowlist page shows the seeded ranges, and a session on the private provider runs). The seed env vars are read once, on the first start of IMM-3318's API; removing them earlier leaves an install with an empty allowlist.

1. Confirm in each environment: the Secret `huddle-go-egress-proxy` exists, `egressProxy.enabled: true`, the allowlist page shows the private provider range, a session on the private provider runs.
2. Chart `huddle`: remove `HUDDLE_PROVIDER_PRIVATE_CIDRS` and `HUDDLE_ORG_PROVIDER_PRIVATE_CIDRS` from `templates/api.yaml`, the `providerIP` value and its `required`, and the `api.privateProviderPort` value; drop the proxy-off `PRIVATE_PROVIDER_EGRESS` branch only when the proxy can no longer be off.
3. Chart `huddle-platform`: remove `providerIP`, `providerEndpointLabel` and the `/32:9100` rule and its message text in `templates/agents-policy.yaml`.
4. Repo: remove `HUDDLE_PROVIDER_IP` from `deploy/`, `render-deploy.sh`, `scripts/ci-kind-install.sh`, `docs/install.md`, `docs/deploy-config.md` and the chart tests' fixtures; remove `HUDDLE_PROVIDER_PRIVATE_CIDRS`, `HUDDLE_ORG_PROVIDER_PRIVATE_CIDRS` and `HUDDLE_RUNTIME_KUBERNETES_PRIVATE_PROVIDER_EGRESS` from settings (`settings/settings.go`, the seed in `server/providerallowlist.go`, `cmd/huddle-go/runtime.go`).
5. Woodpecker: remove the secret `huddle_go_provider_ip` (IMM-3140, homelab).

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

`egressproxy/token_test.go` (sign, verify, expiry, tamper, wrong key, malformed claims), `server/harnessproxy_test.go` (a launch's token claims, expiry, tier allowlist, address refusal, proxy-off nil, the planner's env), `server/harnessproxyrefresh_test.go` (a fresh token while live, none after a stop, none without the proxy), `harnesses/claude/src/egressProxy.test.ts` (the forwarder: refresh before expiry, the env stripped, the loopback secret and 407, tunnel error and close handling, Connection-named headers), `deploy_agents_proxy_cel_test.go` (admission admits the proxy rule and refuses variants), `server/providerproxy_test.go` (the transport uses the proxy with a token `egressproxy.Verify` accepts, for HTTP and HTTPS, and goes direct when it is off; a provider URL at a cluster, loopback or metadata range is refused before the proxy), `server/providerallowlist_test.go` (validation, the routes' handlers, the one-time env seed, fail closed), `egressproxy/proxy_test.go` (metadata, loopback, cluster ranges, a name resolving to a private IP, mixed answers, IPv4-mapped, NAT64 and 6to4 forms, decimal and octal literals, a CONNECT to an unlisted port or host, an allowlisted private range passing, no second lookup, redirects not followed), and the chart tests in `chart_egressproxy_test.go`.

## Not yet

Cilium deny rules that make the node, control host and cluster-range refusal a baseline the API cannot loosen are homelab work (IMM-3139). Harness traffic other than the provider's is not routed through the proxy.
