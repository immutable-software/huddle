package huddle

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/andrewmyhre/huddle/egress"
	"github.com/andrewmyhre/huddle/harness/runtime"
)

// IMM-3391 (docs/lan-services.md): the platform chart publishes a LAN service
// to agents as a socat relay pod behind a ClusterIP Service in lan-services,
// which a project reaches through the existing allow-list kind `service`.
// These tests pin what prod renders, that dev renders nothing, that the relay
// is locked down (restricted pod, ingress from harness pods only, egress to
// the one address on the listed ports only), that the chart refuses the
// values that would break that, and that the session rule the driver builds
// for the Service is admitted while a rule to the node address is not.

const lanNS = "lan-services"

// lanObjects is env's rendered objects in the lan-services namespace, and the
// Namespace itself, keyed kind/name.
func lanObjects(t *testing.T, env string) map[string]map[string]any {
	t.Helper()
	objs, err := envObjects(env)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]any{}
	for _, o := range objs {
		md, _ := o["metadata"].(map[string]any)
		ns, _ := md["namespace"].(string)
		name, _ := md["name"].(string)
		if ns == lanNS || (o["kind"] == "Namespace" && name == lanNS) {
			out[fmt.Sprint(o["kind"])+"/"+name] = o
		}
	}
	return out
}

func lanDig(o any, path ...any) any {
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, _ := o.(map[string]any)
			o = m[k]
		case int:
			s, _ := o.([]any)
			if k >= len(s) {
				return nil
			}
			o = s[k]
		}
	}
	return o
}

func TestLANServicesRenderOnlyInProd(t *testing.T) {
	t.Parallel()
	if got := lanObjects(t, "dev"); len(got) != 0 {
		t.Errorf("dev renders %d lan-services objects, want none: %v", len(got), sortedKeys(got))
	}
	got := lanObjects(t, "prod")
	want := []string{
		"CiliumNetworkPolicy/lan-relay-samba", "Deployment/lan-relay-samba", "Namespace/lan-services",
		"NetworkPolicy/default-deny", "NetworkPolicy/lan-relay-samba", "Service/samba",
	}
	if keys := sortedKeys(got); !reflect.DeepEqual(keys, want) {
		t.Fatalf("prod renders %v in lan-services, want %v", keys, want)
	}
	// Discovery would offer it: not in the floor, so not refused by the API or
	// the driver, and not in the core admission refuses.
	if egress.InFloor(lanNS) || egress.InCore(lanNS) {
		t.Errorf("%s is in the egress floor: no project could allow it", lanNS)
	}
	ns := got["Namespace/lan-services"]
	if lanDig(ns, "metadata", "labels", "pod-security.kubernetes.io/enforce") != "restricted" {
		t.Errorf("lan-services Namespace does not enforce the restricted pod security profile")
	}
	dd := got["NetworkPolicy/default-deny"]
	if lanDig(dd, "spec", "podSelector") == nil || len(lanDig(dd, "spec", "podSelector").(map[string]any)) != 0 ||
		!reflect.DeepEqual(lanDig(dd, "spec", "policyTypes"), []any{"Ingress", "Egress"}) {
		t.Errorf("default-deny does not deny every pod both ways: %v", lanDig(dd, "spec"))
	}
}

// TestLANServicesSambaRelay pins prod's samba relay: Service port 445 to the
// relay's 10445, socat to hostIP:445, a restricted pod, ingress from harness
// pods in the agents namespace on 10445 only, egress to hostIP on 445 only.
func TestLANServicesSambaRelay(t *testing.T) {
	t.Parallel()
	got := lanObjects(t, "prod")
	host := deployFixture["HUDDLE_HOST_IP"]
	sel := map[string]any{"app.kubernetes.io/name": "lan-relay", "huddle-go/lan-service": "samba"}

	svc := got["Service/samba"]
	if !reflect.DeepEqual(lanDig(svc, "spec", "selector"), sel) {
		t.Errorf("Service selector = %v, want %v", lanDig(svc, "spec", "selector"), sel)
	}
	if lanDig(svc, "spec", "type") != "ClusterIP" {
		t.Errorf("Service type = %v, want ClusterIP", lanDig(svc, "spec", "type"))
	}
	wantPorts := []any{map[string]any{"name": "tcp-445", "port": 445, "targetPort": 10445, "protocol": "TCP"}}
	if !reflect.DeepEqual(lanDig(svc, "spec", "ports"), wantPorts) {
		t.Errorf("Service ports = %v, want %v (a numeric target port, as discovery requires)", lanDig(svc, "spec", "ports"), wantPorts)
	}

	dep := got["Deployment/lan-relay-samba"]
	pod := lanDig(dep, "spec", "template", "spec")
	if !reflect.DeepEqual(lanDig(dep, "spec", "template", "metadata", "labels", "huddle-go/lan-service"), "samba") ||
		!reflect.DeepEqual(lanDig(dep, "spec", "selector", "matchLabels"), sel) {
		t.Errorf("Deployment selector or pod labels do not match the Service selector")
	}
	for k, v := range map[string]any{"automountServiceAccountToken": false, "enableServiceLinks": false} {
		if lanDig(pod, k) != v {
			t.Errorf("relay pod %s = %v, want %v", k, lanDig(pod, k), v)
		}
	}
	for _, f := range []string{"hostNetwork", "hostPID", "hostIPC", "volumes", "initContainers"} {
		if lanDig(pod, f) != nil {
			t.Errorf("relay pod sets %s", f)
		}
	}
	psc := lanDig(pod, "securityContext")
	if lanDig(psc, "runAsNonRoot") != true || lanDig(psc, "runAsUser") != 65534 || lanDig(psc, "seccompProfile", "type") != "RuntimeDefault" {
		t.Errorf("relay pod securityContext = %v, want non-root 65534 with RuntimeDefault seccomp", psc)
	}
	cs, _ := lanDig(pod, "containers").([]any)
	if len(cs) != 1 {
		t.Fatalf("relay has %d containers, want 1 (one per port)", len(cs))
	}
	c := cs[0]
	img, _ := lanDig(c, "image").(string)
	if !strings.HasPrefix(img, "docker.io/alpine/socat:") || !digestRe.MatchString(img[strings.LastIndex(img, "@")+1:]) {
		t.Errorf("relay image = %q, want docker.io/alpine/socat pinned by digest", img)
	}
	wantArgs := []any{"-d", "-d", "TCP4-LISTEN:10445,fork,reuseaddr,max-children=32", "TCP4:" + host + ":445,connect-timeout=10"}
	if !reflect.DeepEqual(lanDig(c, "command"), []any{"socat"}) || !reflect.DeepEqual(lanDig(c, "args"), wantArgs) {
		t.Errorf("relay runs %v %v, want socat %v", lanDig(c, "command"), lanDig(c, "args"), wantArgs)
	}
	csc := lanDig(c, "securityContext")
	if lanDig(csc, "allowPrivilegeEscalation") != false || lanDig(csc, "privileged") != false ||
		lanDig(csc, "readOnlyRootFilesystem") != true || !reflect.DeepEqual(lanDig(csc, "capabilities"), map[string]any{"drop": []any{"ALL"}}) {
		t.Errorf("relay container securityContext = %v, want no escalation, read-only root, all capabilities dropped", csc)
	}
	if lanDig(c, "resources", "limits", "cpu") == nil || lanDig(c, "resources", "limits", "memory") == nil {
		t.Errorf("relay container has no cpu and memory limits")
	}

	np := got["NetworkPolicy/lan-relay-samba"]
	wantNP := map[string]any{
		"podSelector": map[string]any{"matchLabels": sel},
		"policyTypes": []any{"Ingress"},
		"ingress": []any{map[string]any{
			"from": []any{map[string]any{
				"namespaceSelector": map[string]any{"matchLabels": map[string]any{"kubernetes.io/metadata.name": prodEnv.agentsNS}},
				"podSelector":       map[string]any{"matchLabels": map[string]any{"app.kubernetes.io/component": "harness"}},
			}},
			"ports": []any{map[string]any{"port": 10445, "protocol": "TCP"}},
		}},
	}
	if !reflect.DeepEqual(lanDig(np, "spec"), wantNP) {
		t.Errorf("relay NetworkPolicy spec = %v\nwant %v", lanDig(np, "spec"), wantNP)
	}

	cnp := got["CiliumNetworkPolicy/lan-relay-samba"]
	ports := []any{map[string]any{"ports": []any{map[string]any{"port": "445", "protocol": "TCP"}}}}
	wantCNP := map[string]any{
		"endpointSelector": map[string]any{"matchLabels": sel},
		"egress": []any{
			map[string]any{"toCIDR": []any{host + "/32"}, "toPorts": ports},
			map[string]any{"toEntities": []any{"host", "remote-node"}, "toPorts": ports},
		},
	}
	if !reflect.DeepEqual(lanDig(cnp, "spec"), wantCNP) {
		t.Errorf("relay CiliumNetworkPolicy spec = %v\nwant %v", lanDig(cnp, "spec"), wantCNP)
	}
}

// TestLANServicesChartRefuses: values that would put the relay where no
// project can allow it, or open more than one TCP port's worth, fail the
// render instead.
func TestLANServicesChartRefuses(t *testing.T) {
	t.Parallel()
	render := func(sets ...string) error {
		var args []string
		for _, s := range sets {
			args = append(args, "--set", s)
		}
		_, err := chartHelm("huddle-platform", "prod", "", args...)
		return err
	}
	if err := render(); err != nil {
		t.Fatalf("prod values fail to render: %v", err)
	}
	bad := map[string][]string{
		"UDP":                {"lanServices[0].ports[0].protocol=UDP"},
		"privileged relay":   {"lanServices[0].ports[0].relayPort=445"},
		"port 0":             {"lanServices[0].ports[0].port=0"},
		"port too high":      {"lanServices[0].ports[0].port=65536"},
		"two addresses":      {"lanServices[0].address=10.1.2.0/24"},
		"not an address":     {"lanServices[0].address=nas.local"},
		"bad octet":          {"lanServices[0].address=192.168.77.300"},
		"upper case name":    {"lanServices[0].name=Samba"},
		"image by tag":       {"lanRelayImage=docker.io/alpine/socat:1.8.1.3"},
		"duplicate name":     {"lanServices[1].name=samba", "lanServices[1].ports[0].port=139"},
		"core namespace":     {"lanServicesNamespace=huddle-go-prod-agents"},
		"old huddle prefix":  {"lanServicesNamespace=huddle-lan"},
		"project prefix":     {"lanServicesNamespace=proj-lan"},
		"not a DNS label":    {"lanServicesNamespace=LAN"},
		"no ports":           {"lanServices[0].ports=null"},
		"empty relay images": {"lanRelayImage="},
	}
	for _, ns := range egress.Floor() {
		bad["floor namespace "+ns] = []string{"lanServicesNamespace=" + ns}
	}
	for name, sets := range bad {
		if err := render(sets...); err == nil {
			t.Errorf("%s: the chart renders %v", name, sets)
		}
	}
	// An explicit address and a high port render as given.
	if err := render("lanServices[0].address=203.0.113.9", "lanServices[0].ports[0].port=8445"); err != nil {
		t.Errorf("an explicit address and port 8445: %v", err)
	}
}

// TestNetpolAdmitsTheLANRelayRule: the rule the kube driver builds for a
// project that allows lan-services / samba (a `service` entry, resolved from
// the rendered Service's selector and numeric target port) is admitted by
// huddle-go-api-harness-netpols with no policy change, in both environments;
// the direct route to the share, an ipBlock to the node address on 445, is
// still refused, so the relay is the only way to the node.
func TestNetpolAdmitsTheLANRelayRule(t *testing.T) {
	t.Parallel()
	svc := lanObjects(t, "prod")["Service/samba"]
	sel := map[string]string{}
	for k, v := range lanDig(svc, "spec", "selector").(map[string]any) {
		sel[k] = v.(string)
	}
	target := int32(lanDig(svc, "spec", "ports", 0, "targetPort").(int))
	ep := runtime.ServiceEndpoint{Namespace: lanNS, Selector: sel, Port: target}
	tcp := corev1.ProtocolTCP
	forEachEnv(t, func(t *testing.T, e deployEnv) {
		nps := loadPolicies(t, e.dir+"/agents-policy.yaml")[e.policy+"harness-netpols"]
		np := cidrPolicyFor(t, e, ep)
		if got, want := np.Spec.Egress[len(np.Spec.Egress)-1], serviceRule(lanNS, sel, target); !reflect.DeepEqual(got, want) {
			t.Fatalf("driver rule = %+v, want %+v", got, want)
		}
		mustAllow(t, "the samba relay rule", nps.eval(t, "CREATE", e.apiUser(), np, nil))
		mustAllow(t, "the samba relay rule on update", nps.eval(t, "UPDATE", e.apiUser(), np, np))

		nodes := append([]string{deployFixture["HUDDLE_HOST_IP"] + "/32"}, strings.Split(deployFixture["HUDDLE_NODE_CIDRS"], ",")...)
		for _, n := range nodes {
			p := intstr.FromInt32(445)
			r := networkingv1.NetworkPolicyEgressRule{
				To:    []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: n}}},
				Ports: []networkingv1.NetworkPolicyPort{{Protocol: &tcp, Port: &p}},
			}
			mustRefuse(t, "ipBlock "+n+" on 445", nps.eval(t, "CREATE", e.apiUser(), withRule(t, e, r), nil))
		}
	})
}
