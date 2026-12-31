# Network access: global defaults, a cluster boundary, organization overrides (IMM-3628)

Design, 2026-12-28. **Status: proposed, for owner review. Nothing is built.** Epic IMM-3626 holds the owner's decisions; this answers its five open questions with options and a recommendation each, lists what is removed, how existing project rules migrate, and the build children. Mockups: `/workspace/mockups/network-access/` in the project files (not in the repo).

**Fixed by the owner (IMM-3626, 2026-12-28):**

- A project owner choosing their own project's network access is not a guardrail. **Projects have no network settings** (IMM-3627 removes the tab; existing rules keep applying, read-only).
- The guardrails are the **install (global) operator** and the **organization owner**.
- The **boundary** no organization can grant beyond is enforced by the cluster (operator-applied manifests, such as a CiliumClusterwideNetworkPolicy, IMM-3139), so Huddle cannot widen it, even through a bug.
- Huddle manages **defaults and organization overrides** inside that boundary.
- The provider private-network allowlist (IMM-3318: two lists, install and organization) folds into this model or goes.
- Cross-project isolation needs no per-project policy: each agent runs as its own `proj-<uuid>` ServiceAccount, admission keeps volumes per project, and "no ingress to agent pods" can be a static operator policy.

**Everything else below is a recommendation.**

## 1. What exists today

| layer | where | what it does |
|---|---|---|
| default deny | `charts/huddle-platform/templates/agents-namespace.yaml` (`NetworkPolicy default-deny`) | every pod in the agents namespace has no traffic unless its own policy opens it |
| per-launch policy | `harness/runtime/kube` `Driver.NetworkPolicy`, `docs/harness-runtime-kubernetes.md` | one NetworkPolicy per harness pod: no ingress; egress to DNS, the hub, the provider (or the egress proxy), plus the project's rules |
| project rules | `project_egress` (kinds `cluster`, `namespace`, `service`, `cidr`; `floor_grant`), `project_internet_egress`; routes `server/projectegress.go`, `server/projectinternet.go`; the project Network tab | an Organization Admin or Owner chooses, per project, internet (public TCP 80/443), Services or namespaces from discovery, the whole network (IMM-3114), custom CIDRs (IMM-2762) |
| floor and core | `egress.Floor`, `egress.Core`, `egress.CIDRFloor`; `HUDDLE_RUNTIME_KUBERNETES_EGRESS_FLOOR_CIDRS` | Huddle's own list of what a project rule may not name; the core is never grantable, the rest only by the global Admin per project (floor grants, IMM-2914; Settings, Protected namespaces) |
| admission | `charts/huddle-platform/templates/agents-policy.yaml` (`huddle-go-api-harness-netpols`) | CEL checks that each policy is one of the driver's shapes and never names the core or a floor CIDR. It cannot see who was granted what, so a compromised API can send the whole-network rule for any launch |
| provider networks | `install_settings.provider_private_cidrs`, `org_provider_private_cidrs`; Settings, Providers, "Private provider networks" (`AdminProviderNetworks.svelte`) | private ranges a provider URL may resolve into; feeds the egress proxy token's `PrivateCIDRs` (`docs/egress-proxy.md`) |
| proxy boundary | `charts/huddle/templates/egress-proxy.yaml` NetworkPolicy, `HUDDLE_EGRESS_PROXY_NEVER_CIDRS`, `egressProxy.privateCIDRs` | the proxy pod can never reach the nodes or the control host, and private ranges only as the chart allows |
| LAN relays | `lanServices` in `huddle-platform` (IMM-3391, `docs/lan-services.md`) | operator-published Services (socat relays) for node-hosted services such as samba |

The weakness the epic names: every widening (whole network, floor grants, CIDRs) is decided by Huddle's own database, and admission can only check shapes. The only layer Huddle cannot write is the namespace's default deny, and that is allow-only: anything a Huddle policy allows, the cluster allows.

## 2. The model in one picture

```
boundary (cluster, operator)      never reachable, whatever Huddle writes
  global defaults (Huddle, Admin) per policy: items + "organizations may"
    organization overrides (Huddle, Owner) within what the global level allows
      = effective access for every project in the organization
```

Effective access for a launch = (global default, adjusted by the organization's override where the global level allows it, plus any operator grants to the organization) and then cut by the boundary, which Huddle shows but does not enforce. The cluster enforces it: Huddle's NetworkPolicy may ask for more, Cilium drops it.

## 3. Open questions

### Q1. What a "policy" holds

| option | shape | for | against |
|---|---|---|---|
| A. One list of rules | a single list of free-form rules (CIDR, Service, namespace, internet) | simplest storage | "may organizations override" becomes per rule, and internet on/off is not a rule; hard to read on a phone |
| **B. Four fixed policies (recommended)** | **Internet**, **Cluster services**, **Local network**, **Provider networks**, each with its own item type | each maps to one existing kind and one existing driver shape; the override switch has an obvious meaning per policy; fits four cards on a phone | a fifth kind needs code (that is fine: every kind needs a driver shape and an admission branch anyway) |
| C. Named policy objects | admins create named policies ("Media access") and attach them | flexible | rebuilds a policy engine; the owner wants no app-managed rules beyond defaults and overrides |

**Recommendation: B.** The four policies and their items:

1. **Internet**: on or off; public IPv4 on TCP 80 and 443 (`kube.InternetRules`, unchanged). No items.
2. **Cluster services**: a list of operator-published Services and namespaces picked from discovery (`service`, `namespace` kinds), or **All within the boundary** (today's whole-network entry, IMM-3114, renamed and only offered when the boundary is detected, section Q3). LAN relays (IMM-3391) appear here as ordinary Services.
3. **Local network**: CIDRs with protocol and ports (today's `cidr` kind, IMM-2762, unchanged rules and floor checks).
4. **Provider networks**: the private ranges a provider may sit in (today's two allowlists, IMM-3318). Not a harness pod rule: it feeds the egress proxy token, as now. Global default = the install list (install providers); organization override = the organization list (that organization's providers).

DNS, the hub, the provider (or proxy) and Kubernetes API access are **not** policies: they are built in as today, and Kubernetes API access stays an RBAC grant by GitOps PR (IMM-2964).

### Q2. Override semantics

| option | meaning | for | against |
|---|---|---|---|
| A. Replace only | an organization's list replaces the default | can narrow and widen | an organization that only wants one extra host must copy the defaults and goes stale when they change |
| B. Add only | an organization's items are added to the default | defaults always apply; simple | an organization cannot narrow (cannot turn internet off if the default is on) |
| **C. Per policy mode, set globally (recommended)** | for each policy the Admin picks **Locked**, **May add**, or **May replace** | covers both; the Admin decides per policy, which is the epic's "per policy whether organizations may override it" | three states to explain (one line each in the UI) |
| D. Per item locks | each default item locked or not | finest control | per-item lock plus per-item override is hard to show and to migrate; no case for it yet |

**Recommendation: C, per policy.** Semantics:

- **Locked**: the organization sees the default, read-only.
- **May add**: effective = default + the organization's items. Internet: an organization may turn it on, not off.
- **May replace**: the organization may switch to "Use our own" and then its list (possibly empty) is effective; "Use default" goes back. Internet: on or off freely.
- Changing a mode does not delete an organization's stored items; a locked policy simply ignores them (shown greyed "not applied: locked by the operator"), so unlocking again restores them.
- Suggested starting modes: Internet **May replace**, Cluster services **May add**, Local network **May add**, Provider networks **May add** (matches today, where organizations already keep their own provider list).

Who edits an organization's overrides: **the organization Owner** (the epic's words), with Organization Admins reading them. Today Organization Admins can also edit project egress; option: let Admins edit too. Recommendation: Owner only, because the point of the change is fewer people setting network access.

Operator grants: the global Admin can add an item for **one organization** outside what overrides allow (the replacement for per-project floor grants, IMM-2914): a grantable floor namespace or Service such as `kube-system`, or any item of a locked policy. Shown to the organization read-only, "Granted by the operator". Still inside the boundary.

### Q3. Huddle's per-pod NetworkPolicies and the operator boundary

**How enforcement splits.** Standard NetworkPolicies only allow and add up, so a boundary in the same form would widen, not narrow. The boundary must be **deny rules that win over any allow**: under Cilium, a `CiliumClusterwideNetworkPolicy` with `egressDeny`, selecting the agents namespace's pods and the egress proxy. Huddle keeps writing one ordinary NetworkPolicy per launch, now built from the effective access; Cilium drops anything the deny rules cover, whatever Huddle wrote.

| option for where the boundary lives | for | against |
|---|---|---|
| A. Homelab repo only (IMM-3139 as filed) | operator-owned, out of Huddle's reach | every install writes its own; Huddle has nothing to show or to validate against |
| **B. Rendered by `huddle-platform` from operator values (recommended)** | one template every install gets; the operator sets the values (node and control host IPs, cluster ranges, extra denied hosts) and applies the chart by hand, as for the admission policies; Huddle's API has no write access to cluster-scoped Cilium objects | the chart lives in Huddle's repo, so a change to the template is reviewed like code; the operator still applies it |
| C. Huddle writes it | none | defeats the point: Huddle could widen its own limit |

**Recommendation: B.** `huddle-platform` gains `networkBoundary` values and renders:

1. `CiliumClusterwideNetworkPolicy huddle-agents-boundary`, `egressDeny` for pods in the agents namespace and the egress proxy: the reserved `host` and `remote-node` identities, `toCIDR` for the node and control host addresses, NFS and any extra hosts the operator lists, the cluster pod and Service ranges (`toCIDRSet`), and `toEndpoints` in the core namespaces (`huddle-go*` except the hub and the proxy, `proj-*`, `ingress-nginx`, `cilium-secrets`, `common-secrets`) and in the agents namespace itself (no agent pod reaches another). The hub and the proxy are excepted by pod labels the operator controls through the chart.
2. A static ingress deny for agent pods (the epic's "no ingress to agent pods"), so a policy can never open one.
3. ConfigMap `huddle-network-boundary` in the app namespace, from the **same values**: a plain list Huddle reads to show the boundary and to refuse an item outside it with a clear reason (422 `outside_boundary`). The ConfigMap is a description; the CCNP is the enforcement. A test in `deploy_*_test.go` renders both and checks they name the same things.

IMM-3139 then becomes: set these values for homelab, apply, verify. Its open question ("keep project 192.168.0.0/16 rules working") is answered: the boundary denies the specific node, control host and NFS addresses and the cluster ranges, not the whole LAN; LAN ranges are the Local network policy's job.

**Kubernetes API.** IMM-3139 asks to deny the API "except what agents are explicitly granted". A deny cannot be excepted by an allow, and an exception by pod label would be a label Huddle sets. Recommendation: **leave `kube-apiserver` out of the deny**; RBAC by GitOps PR stays the guard (an agent with no RoleBinding can do nothing there), and the per-launch policy keeps opening it only for launches that need it, as today.

**When the boundary is missing.** If the ConfigMap is absent, Huddle says "Boundary not detected" on both pages, falls back to today's built-in floor (`egress.Core`, `egress.CIDRFloor`) for validation, and does not offer **All within the boundary** or operator grants of floor namespaces. Huddle cannot prove the CCNP is applied from the ConfigMap alone; optionally the API gets `get` on that one CCNP by name to show "Enforced: yes" (one read-only ClusterRole rule). Recommendation: add it; the check is cheap and the status is what the owner will look at.

**What the UI shows.** A read-only Boundary card at the top of both Network pages: "Never reachable, applied by the operator in the cluster. Huddle cannot change it." with the list (nodes, control host, cluster ranges, Huddle's own namespaces, other projects' pods, no inbound connections), the source (`huddle-platform`, values revision) and the status. Organizations see the same card with addresses summarised ("the cluster's nodes and internal ranges") rather than listed.

**Admission stays.** `huddle-go-api-harness-netpols` keeps checking shapes and the core as a second layer; its comments change from "the API is the only enforcement" to "the boundary is the enforcement". It does not need to change in the first build.

### Q4. Migration of existing project rules

Today's rules are per project; the new model is per organization. Every option widens or narrows someone.

| option | effect | for | against |
|---|---|---|---|
| A. Union per organization, applied silently | every project in an organization gets what any of its projects had | nothing breaks | silent widening: one project's Home Assistant rule reaches every project in that organization |
| B. Intersection | only what all projects shared | never widens | breaks most sessions that use a rule |
| **C. Union, shown first, cut over by the owner (recommended)** | a dry-run report per organization lists every item and which projects gain it; the global Admin reviews and applies; until then project rules keep applying (IMM-3627) | nothing breaks, nothing widens unseen | one review step per install |
| D. Drop and start fresh | clean | every rule must be re-entered; sessions break |

**Recommendation: C.** Mapping, per organization:

| today (per project) | becomes (per organization) |
|---|---|
| internet on in any project | Internet override "on" (if the global mode allows; otherwise an operator grant) |
| `service`, `namespace` entries | Cluster services items (union, duplicates merged) |
| `cluster` (whole network, IMM-3114) | Cluster services "All within the boundary", flagged red in the report; only applied once the boundary is detected, otherwise reported and left out |
| `cidr` entries | Local network items (union, same floor checks) |
| `floor_grant` entries | operator grants to the organization |
| `org_provider_private_cidrs` | Provider networks override for that organization |
| `install_settings.provider_private_cidrs` | Provider networks global default |

Steps: (1) the report (`GET /api/v1/admin/network/migration`, and a page, mockup "Migration review"), (2) the global Admin applies per organization or all at once, which writes the overrides and flips the organization to the new resolver, (3) running sessions get the new policy in place through the existing live update (IMM-2771), (4) after every organization is cut over, a later release drops the project tables. Both resolvers exist during the switch, chosen per organization, so a mistake is undone by flipping back.

### Q5. Effect on the egress proxy (IMM-2985, IMM-3340) and IMM-3139

- **Egress proxy: no change to the proxy.** The token's `PrivateCIDRs` are read from the Provider networks policy for the provider's tier instead of the two allowlist columns. The proxy's own NetworkPolicy and `HUDDLE_EGRESS_PROXY_NEVER_CIDRS` stay; the boundary CCNP also selects the proxy, so it gets the same cluster-enforced limit (what IMM-3139 asked for).
- **IMM-3340** (remove `HUDDLE_PROVIDER_IP` and seed env vars) is unaffected and can go first; the seed it removes only filled the allowlist columns, which this design migrates.
- **The owner's decision 2026-12-14 holds:** the proxy carries provider calls only; Internet, Cluster services and Local network stay direct under the per-launch policy.
- **IMM-3139** becomes the boundary (Q3, option B): rescoped to "the platform chart renders the boundary; homelab sets its values and applies". It should land before organizations can widen beyond today (All within the boundary, operator grants of floor namespaces).

## 4. What is removed

| removed | replaced by | when |
|---|---|---|
| Project Network tab, `ProjectNetwork.svelte`, `ProjectProtectedNamespaces.svelte` | the organization Network page | IMM-3627 (in progress) removes the tab; the files go with the cutover |
| `GET/POST/DELETE /api/v1/projects/{id}/egress*`, `.../egress/internet`, `.../egress/discovered` | `/api/v1/orgs/{org}/network*` and `/api/v1/admin/network*` | after every organization is cut over |
| `ProjectEgress` permission | `OrganizationNetwork` (Owner: Read, Patch; Admin: Read) and `InstallNetwork` (global Admin) | same |
| floor grants per project (`/api/v1/admin/projects/{id}/egress-grants`), Settings, Protected namespaces | operator grants per organization on Settings, Network | same |
| `project_egress`, `project_internet_egress` tables | `network_policies`, `org_network_overrides`, `org_network_grants` | a later release, after cutover |
| Settings, Providers, "Private provider networks" (`AdminProviderNetworks.svelte`), `GET/PUT /api/v1/admin/provider-private-cidrs` | Provider networks policy on Settings, Network and the organization page | with the Provider networks child |
| "the whole network" wording and the unbounded allow-all meaning | "All within the boundary" (the same driver rule, now cut by the CCNP) | with the boundary |

Kept: egress discovery and its informers (the pickers need them), the per-launch NetworkPolicy builder and its validation, the admission policy, the egress proxy, LAN relays, live policy updates, the session notices, and session.md's list of reachable Services (now worded "set by your organization").

## 5. Data and resolution (sketch)

- `network_policies` (install): `policy` (`internet`, `services`, `lan`, `providers`), `mode` (`locked`, `add`, `replace`), `items jsonb` (the default).
- `org_network_overrides`: `org_id`, `policy`, `use_own bool` (replace mode), `items jsonb`, audit columns.
- `org_network_grants`: `org_id`, item, `granted_by`, `granted_at`.
- `NetworkAPI.Effective(org)` returns the four effective policies; the launch path (`SessionAPI.withProjectEgress`, renamed) calls it in place of `ProjectEgressAPI.Launch*`. Item checks (discovery, CIDR floor, boundary) and the 64-rule cap stay where they are.
- Every change is audited in the instance or organization audit and pushes a live update to the organization's running sessions.

## 6. Build children (filed after the owner agrees)

| # | child | estimate |
|---|---|---|
| 1 | Boundary in `huddle-platform`: `networkBoundary` values, the CCNP with `egressDeny` and static ingress deny, the boundary ConfigMap, render tests; homelab values and apply (replaces IMM-3139's scope) | 5 |
| 2 | Data model and resolver: three tables, `NetworkAPI.Effective`, per-organization switch between the old and new resolver, audit, live update fan-out | 8 |
| 3 | Settings, Network (global): API and page for defaults, modes, operator grants, the boundary card and status (with the read-only CCNP check) | 5 |
| 4 | Organization, Network: API and page for overrides within the modes, effective view, boundary and defaults read-only | 5 |
| 5 | Provider networks: fold the two allowlists into the policy, proxy token reads it, remove `AdminProviderNetworks` and its routes | 3 |
| 6 | Migration: dry-run report and page, apply per organization, flip to the new resolver | 5 |
| 7 | Removal: project egress routes, permission, tab components, floor-grant routes and Protected namespaces page; docs (ADR 0002 amendment, `docs/harness-runtime-kubernetes.md`, `docs/roles.md`, agent docs and session.md wording) | 3 |
| 8 | Drop `project_egress` and `project_internet_egress` (a later release) | 2 |

Order: 1 and 2 in parallel, then 3 and 4, then 6; 5 any time after 2; 7 after 6; 8 a release after 7. Total 36.

## 7. Trade-offs to confirm

- **No per-project difference.** Every project in an organization reaches the same things. An organization that needs one project on a LAN host and another not must split into two organizations. This follows the owner's decision; it is the main cost.
- **"All within the boundary" is still broad**: every pod in every non-core namespace and every LAN address the boundary leaves open. Recommend Cluster services' mode default to May add and the global Admin, not organizations, be able to pick All within the boundary (an operator grant).
- **The boundary's values are operator-maintained**: a new node IP not added to the values is reachable until it is. The API's existing "fails closed on a new node" check (IMM-2762) stays and compares discovery's node IPs with the boundary ConfigMap.
- **Unverified**: Cilium `egressDeny` precedence over the namespace's NetworkPolicies and the per-launch policies on this cluster's Cilium version, and the `host`/`remote-node` entity matching; the first build child probes both on dev.
