# LAN services for agents (IMM-3391)

Agents can reach a service on the home LAN, such as the samba share on the control host (TCP 445), through an in-cluster Service that the global Admin allows for a project like any other Service (Project settings has no Network tab since IMM-3627). The `huddle-platform` chart publishes it: each entry of the value `lanServices` renders a small TCP relay pod and a ClusterIP Service in front of it, in the namespace `lanServicesNamespace` (default `lan-services`). Nothing is reachable until an Organization Admin allows the Service for a project. Prod lists the samba share; dev lists nothing.

Design inputs: ADR 0002 (sections 3.1, 3.2, 3.3 and 10) and `docs/harness-runtime-kubernetes.md` ("Egress discovery", "Egress allow-list", "Custom CIDR egress").

## Decision: a relay pod, not a selectorless Service

The share is on a cluster node: the control host, `hostIP` (the repository writes the documentation address `192.168.77.10`; the real install sets the real one). Read-only on 2026-12-15, prod pods on that node report it as their `hostIP`, so the share's address is a node address, not a plain LAN host.

Two mechanisms were considered.

**(a) A selectorless Service with an EndpointSlice to the node address.** Rejected, for three reasons, each enough on its own:

1. **The `service` kind cannot express it.** A project's `service` entry is built as a `namespaceSelector` plus a `podSelector` (the Service's own `spec.selector`) on the resolved target port; the ClusterIP never appears, because Cilium translates it to a backend before policy and the policy then sees the backend (ADR 0002, 3.1). A selectorless Service has no selector to copy.
2. **Discovery refuses it.** A Service is selectable only with a non-empty selector (`no_selector`), a target port read from the controller's own EndpointSlices (a hand-written slice is ignored), and no backend at a node address (`host_network`). (a) fails all three.
3. **Cilium would deny it anyway.** The backend is a node, so Cilium gives it the reserved `host` identity (on that node) or `remote-node` (elsewhere). No Kubernetes NetworkPolicy peer selects those: a `podSelector` matches pods only, and an `ipBlock` does not match a node address while `policy-cidr-match-mode` is unset (ADR 0002, sections 3.3 and 10). Making it work would need a new allow-list kind and a harness-side `CiliumNetworkPolicy` with `toEntities: [host, remote-node]`, which would open that port on **every** node to the harness pod itself, and admission would have to admit a CRD it does not model today.

**(b) A relay pod behind a Service.** Chosen. The relay is an ordinary pod, so:

- the existing `service` kind selects it by the Service's selector on its numeric target port, discovery offers it (`lan-services / samba`), and `huddle-go-api-harness-netpols` already admits that rule shape: **no admission change** (pinned by `TestNetpolAdmitsTheLANRelayRule`);
- a harness pod reaches only the relay's one port. The node stays closed to harness pods: the custom CIDR floor still refuses every node address (the same test checks an `ipBlock` to each node on 445 is refused), and Cilium still denies node identities to an `ipBlock`;
- only the relay may reach the node, through a `CiliumNetworkPolicy` limited to the listed ports, and its destination is fixed in its command line. A harness pod cannot steer it elsewhere.

The cost: one more pod per service, and the relay's own egress rule is by entity (`host`, `remote-node`), so the relay pod (not a harness pod) may open the listed ports on any node; socat's fixed destination is what narrows that to one address. Cilium's `toNodes` with a node selector could narrow it further, but needs `enable-node-selector-labels`, which this cluster is not known to set (unverified).

**Namespace.** `lan-services`, not the agents namespace: a Service in `huddle-go*` is in the egress core, which admission refuses whatever the API sends, and any `huddle*` or `proj-*` name is in the floor, which discovery hides. The chart refuses a floor namespace (pinned against `egress.Floor()`).

**Image.** `docker.io/alpine/socat:1.8.1.3`, pinned by its multi-arch index digest (`lanRelayImage`); the chart refuses a tag alone. The cluster pulls Docker Hub images already (the huddle chart's postgres and redis). No new image build step: the `huddle-platform` chart has no per-commit image, and socat is the whole relay.

## What the chart renders

Only when `lanServices` is non-empty (`charts/huddle-platform/templates/lan-services.yaml`):

| object | name | what it does |
|---|---|---|
| Namespace | `lan-services` | Pod Security `restricted`, kept by Argo (`Prune=false,Delete=false`) |
| NetworkPolicy | `default-deny` | no traffic in or out of any pod in the namespace |
| Deployment | `lan-relay-<name>` | one replica, one socat container per port: `TCP4-LISTEN:<relayPort>,fork,reuseaddr,max-children=32` to `TCP4:<address>:<port>,connect-timeout=10`; uid 65534, read-only root, no capabilities, no service account token, 10m/16Mi requested, 200m/64Mi limit |
| Service | `<name>` | ClusterIP, selector `app.kubernetes.io/name=lan-relay, huddle-go/lan-service=<name>`, each `port` to its numeric `relayPort` |
| NetworkPolicy | `lan-relay-<name>` | ingress only from pods labelled `app.kubernetes.io/component=harness` in `agentsNamespace`, on the relay ports |
| CiliumNetworkPolicy | `lan-relay-<name>` | egress only to `<address>/32` (`toCIDR`) and the `host` and `remote-node` entities, on the listed ports, TCP |

An entry is `name` (a DNS label, the Service name), `address` (one IPv4 address; empty means `hostIP`) and `ports` (`port`, TCP only; `relayPort` defaults to `port + 10000` below 1024, since the relay is not root, else `port`). The render fails on UDP, a range, a hostname, a duplicate name, a relay port below 1024 or a floor namespace.

Prod (`values-prod.yaml`):

```yaml
lanServices:
  - name: samba
    ports:
      - port: 445
```

So prod renders `samba.lan-services.svc.cluster.local:445`, relayed from `10445` to `hostIP:445`. No DNS is needed by the relay (an address, not a name).

## Operator steps

1. **Sync the platform.** Deploy a commit that carries this chart to prod ("Deploying prod" in `docs/deploy-config.md`), then Sync the `huddle-platform` Argo Application by hand (or `helm upgrade huddle-platform`). If the Argo AppProject restricts destination namespaces, add `lan-services` to it first (unverified whether it does).
2. **Check the relay is up** (post-deploy checks below, 1 to 3).
3. **Allow it per project.** As the global Admin, add `lan-services / samba` (or its port 445) to the project's allow-list with `POST /api/v1/projects/{projectID}/egress` (Project settings has no Network tab since IMM-3627). Discovery must be on (`HUDDLE_RUNTIME_KUBERNETES_EGRESS_DISCOVERY=true`, as prod has it). A running session gets the rule on its next policy push (IMM-2771); otherwise the next launch has it. `session.md` then lists `samba.lan-services.svc.cluster.local: 445/TCP (tcp-445)`.
4. **Give the project the share's credentials** as project secrets, for example `SMB_USERNAME` and `SMB_PASSWORD` (Secrets tab). The relay carries no credential; SMB authentication is the gate.

Do not allow the whole `lan-services` namespace unless every relay in it is meant for that project: a namespace entry reaches every relay there.

## How an agent uses it

A harness pod cannot mount a share (Pod Security `restricted`, no `CAP_SYS_ADMIN`), so use a userspace client against `samba.lan-services.svc.cluster.local`, port 445.

Python, with `smbprotocol` (`pip install smbprotocol`):

```python
import os, smbclient
server = "samba.lan-services.svc.cluster.local"
smbclient.register_session(server, username=os.environ["SMB_USERNAME"],
                           password=os.environ["SMB_PASSWORD"], port=445)
for name in smbclient.listdir(rf"\\{server}\share"):
    print(name)
with smbclient.open_file(rf"\\{server}\share\notes.txt", mode="r") as f:
    print(f.read())
```

Samba's `smbclient`, where the image has it:

```sh
smbclient //samba.lan-services.svc.cluster.local/share -p 445 \
  -U "$SMB_USERNAME" --password="$SMB_PASSWORD" -c 'ls'
```

Replace `share` with the share's name. NTLM authentication works through the relay; Kerberos would not (the server name is the Service's, not the host's). Only TCP 445 is relayed, so NetBIOS name lookup and browsing (137 to 139) do not work: name the server and share directly.

## Post-deploy checks

The owner runs these; none was run by the implementer (no access to `lan-services`, nodes or network policies).

1. `kubectl get pods,svc,endpointslices -n lan-services`: `lan-relay-samba` Running and Ready, Service `samba` with port 445 to 10445, one ready endpoint.
2. `kubectl logs -n lan-services deploy/lan-relay-samba`: no errors at start (socat logs each connection at notice level).
3. `GET /api/v1/projects/{projectID}/egress/discovered` lists `lan-services / samba` as selectable (not `target_port_unresolved`).
4. From a session of a project that allows it: `python3 -c "import socket; socket.create_connection(('samba.lan-services.svc.cluster.local', 445), 5); print('ok')"`, then list the share as above.
5. From a session of a project that does **not** allow it: the same connect times out.
6. Node isolation, from the allowed session: `hostIP` on 445, 22 and 30500 (the registry) still time out. Only the Service name works.
7. If 4 fails: `hubble observe --namespace lan-services --verdict DROPPED` (or `cilium monitor --type drop` on the node) shows which leg is denied, harness to relay or relay to node.
8. If the relay connects but SMB is refused: samba's `hosts allow` (or a host firewall) may not admit the relay's source. With Cilium's routing the source seen by samba is likely the relay pod's address in `10.0.0.0/8` or the node's own address; add the one samba logs.

## Unverified on the live cluster

- That Cilium matches the relay's traffic to `hostIP` as `host` (relay on the control host) or `remote-node` (elsewhere), so the entity rule allows it, and that the `toCIDR` rule is inert for a node address.
- The source address samba sees (check 8), and whether a host firewall on the control host drops pod traffic to 445.
- That the cluster pulls `docker.io/alpine/socat` by digest (other Docker Hub images are pulled today) and that socat 1.8.1.3 accepts `max-children`.
- Whether the Argo AppProject for `huddle-platform` admits the `lan-services` namespace.

## Adding another LAN service

Add an entry to `lanServices` in the environment's values (an `address` for a host that is not `hostIP`), add its objects to `lanServiceItems` in `chart_render_test.go`, sync the platform, then allow `lan-services / <name>` per project. A host outside the cluster's nodes can also be reached with a custom CIDR entry (`docs/harness-runtime-kubernetes.md`, "Custom CIDR egress"); a relay is needed only for a node address, or to give projects a name rather than an address.
