package huddle

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// These tests pin the provider egress proxy's objects (IMM-3317) in both
// environments: the pod is stateless and unprivileged with no API access, the
// Service is the only way in, and the NetworkPolicy admits only the API and
// the harness pods and lets the pod reach only DNS, the internet and the
// private ranges the install lists.

// proxyOnByDefault is each environment's intended state of egressProxy.enabled
// in its values file: dev is on (IMM-2985), prod stays off for now.
var proxyOnByDefault = map[string]bool{"dev": true, "prod": false}

func TestEgressProxyChartObjects(t *testing.T) {
	t.Parallel()
	appRequireHelm(t)
	for _, e := range appEnvs {
		objs := appParse(t, e.name, appTemplate(t, e, "--set", "egressProxy.enabled=true", "--set", "egressProxy.privateCIDRs={192.168.77.29/32}"))
		dep := objs["apps/v1 Deployment "+e.namespace+"/huddle-egress-proxy"]
		if dep == nil {
			t.Fatalf("%s: no egress proxy Deployment", e.name)
		}
		for _, k := range []string{"v1 Service " + e.namespace + "/huddle-egress-proxy", "networking.k8s.io/v1 NetworkPolicy " + e.namespace + "/huddle-egress-proxy"} {
			if objs[k] == nil {
				t.Errorf("%s: chart does not render %q", e.name, k)
			}
		}
		for _, k := range []string{"v1 ServiceAccount", "rbac.authorization.k8s.io/v1 Role", "rbac.authorization.k8s.io/v1 RoleBinding"} {
			for key := range objs {
				if strings.HasPrefix(key, k+" ") && strings.Contains(key, "egress-proxy") {
					t.Errorf("%s: the proxy needs no API access, but the chart renders %s", e.name, key)
				}
			}
		}
		spec := dep["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
		if spec["automountServiceAccountToken"] != false {
			t.Errorf("%s: the proxy must not mount a ServiceAccount token", e.name)
		}
		c := spec["containers"].([]any)[0].(map[string]any)
		txt := fmt.Sprint(c) + fmt.Sprint(spec["dnsConfig"])
		for _, w := range []string{"huddle-go-egress-proxy@sha256:", "HUDDLE_EGRESS_PROXY_KEY", "huddle-go-egress-proxy", "readOnlyRootFilesystem:true", "allowPrivilegeEscalation:false", "requests:map", "ndots", "HUDDLE_EGRESS_PROXY_MAX_CONNS", "HUDDLE_EGRESS_PROXY_IDLE_TUNNEL", "HUDDLE_EGRESS_PROXY_MAX_BODY"} {
			if !strings.Contains(txt, w) {
				t.Errorf("%s: proxy container lacks %q: %s", e.name, w, txt)
			}
		}
		for _, bad := range []string{"DATABASE", "POSTGRES", "KUBECONFIG"} {
			if strings.Contains(txt, bad) {
				t.Errorf("%s: the proxy must have no database or cluster access, container mentions %s", e.name, bad)
			}
		}
		// The control host and every node are in the never list.
		for _, w := range []string{deployFixture["HUDDLE_HOST_IP"] + "/32"} {
			if !strings.Contains(txt, w) {
				t.Errorf("%s: NEVER_CIDRS lacks %s: %s", e.name, w, txt)
			}
		}

		np := fmt.Sprint(objs["networking.k8s.io/v1 NetworkPolicy "+e.namespace+"/huddle-egress-proxy"]["spec"])
		for _, w := range []string{
			"huddle-go-api", "kubernetes.io/metadata.name:" + e.agents, "app.kubernetes.io/component:harness", "port:3128",
			"cidr:0.0.0.0/0", "169.254.0.0/16", "127.0.0.0/8", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "cidr:::/0", "fe80::/10", "fc00::/7",
			"cidr:192.168.77.29/32", "k8s-app:kube-dns",
			"192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
			"::/96", "64:ff9b:1::/48", "100::/64", "2001::/32",
		} {
			if !strings.Contains(np, w) {
				t.Errorf("%s: proxy NetworkPolicy lacks %q: %s", e.name, w, np)
			}
		}
		// The internet rule excepts the nodes and the control host too.
		for _, n := range strings.Split(deployFixture["HUDDLE_NODE_CIDRS"], ",") {
			if !strings.Contains(np, n) {
				t.Errorf("%s: proxy NetworkPolicy does not except node %s", e.name, n)
			}
		}
	}
}

// With the proxy off nothing of it renders, and with no private CIDRs the
// policy has no private egress rule. The environments' own values decide the
// default: dev has the proxy on (IMM-2985), prod still has it off.
func TestEgressProxyChartSwitches(t *testing.T) {
	t.Parallel()
	appRequireHelm(t)
	e := appEnvs[1]
	for _, env := range appEnvs {
		if out := string(appTemplate(t, env, "--set", "egressProxy.enabled=false")); strings.Contains(out, "huddle-egress-proxy") {
			t.Errorf("%s: the proxy must render nothing when disabled (no Secret exists until it is enabled)", env.name)
		}
		def := strings.Contains(string(appTemplate(t, env)), "huddle-egress-proxy")
		if want := proxyOnByDefault[env.name]; def != want {
			t.Errorf("%s: the proxy renders by default = %v, want %v (see proxyOnByDefault)", env.name, def, want)
		}
	}
	objs := appParse(t, e.name, appTemplate(t, e, "--set", "egressProxy.enabled=true"))
	np := objs["networking.k8s.io/v1 NetworkPolicy "+e.namespace+"/huddle-egress-proxy"]["spec"].(map[string]any)
	if n := len(np["egress"].([]any)); n != 2 {
		t.Errorf("default egress rules = %d, want 2 (DNS, the internet) with no private CIDRs", n)
	}
}

// IMM-3318: with the proxy on the API gets its address and the shared key from
// the same Secret the proxy reads; with it off the API has neither and dials
// providers directly. Either way the two deprecated private-CIDR variables
// still render, so the one-time seed copies them into the install-admin
// setting on first start; IMM-3319 removes them from the chart.
func TestEgressProxyChartWiresTheAPI(t *testing.T) {
	t.Parallel()
	appRequireHelm(t)
	for _, e := range appEnvs {
		off := string(appTemplate(t, e, "--set", "egressProxy.enabled=false"))
		on := string(appTemplate(t, e, "--set", "egressProxy.enabled=true"))
		def := string(appTemplate(t, e))
		if got := strings.Contains(def, "HUDDLE_EGRESS_PROXY_URL"); got != proxyOnByDefault[e.name] {
			t.Errorf("%s: API gets proxy settings by default = %v, want %v", e.name, got, proxyOnByDefault[e.name])
		}
		if proxyOnByDefault[e.name] && def != on {
			t.Errorf("%s: the default render must equal the proxy-on render", e.name)
		}
		if !proxyOnByDefault[e.name] && def != off {
			t.Errorf("%s: the default render must equal the proxy-off render", e.name)
		}
		for name, out := range map[string]string{"off": off, "on": on} {
			for _, kept := range []string{"HUDDLE_PROVIDER_PRIVATE_CIDRS", "HUDDLE_ORG_PROVIDER_PRIVATE_CIDRS"} {
				if !strings.Contains(out, kept) {
					t.Errorf("%s (proxy %s): %s must still render so the allowlist seeds", e.name, name, kept)
				}
			}
		}
		if strings.Contains(off, "HUDDLE_EGRESS_PROXY_URL") || strings.Contains(off, "HUDDLE_EGRESS_PROXY_KEY") {
			t.Errorf("%s: the API must not get proxy settings while the proxy is off", e.name)
		}
		objs := appParse(t, e.name, []byte(on))
		api := fmt.Sprint(objs["apps/v1 Deployment "+e.namespace+"/huddle-go-api"])
		for _, w := range []string{"HUDDLE_EGRESS_PROXY_URL", "http://huddle-egress-proxy." + e.namespace + ".svc.cluster.local:3128", "HUDDLE_EGRESS_PROXY_KEY", "huddle-go-egress-proxy"} {
			if !strings.Contains(api, w) {
				t.Errorf("%s: API Deployment lacks %q with the proxy on", e.name, w)
			}
		}
	}
}

// IMM-3319: with the proxy on the API tells the driver where the proxy is and
// gets no provider /32 pin (the harness policy names the proxy Service); with
// it off the pin stays, exactly as before, and the proxy variable is absent.
func TestEgressProxyChartHarnessPolicyModes(t *testing.T) {
	t.Parallel()
	appRequireHelm(t)
	for _, e := range appEnvs {
		off := string(appTemplate(t, e, "--set", "egressProxy.enabled=false"))
		on := string(appTemplate(t, e, "--set", "egressProxy.enabled=true"))
		def := string(appTemplate(t, e))
		if proxyOnByDefault[e.name] != strings.Contains(def, "HUDDLE_RUNTIME_KUBERNETES_EGRESS_PROXY") {
			t.Errorf("%s: the default must name the proxy peer exactly when the proxy is on (%v)", e.name, proxyOnByDefault[e.name])
		}
		if !strings.Contains(off, "HUDDLE_RUNTIME_KUBERNETES_PRIVATE_PROVIDER_EGRESS") || strings.Contains(off, "HUDDLE_RUNTIME_KUBERNETES_EGRESS_PROXY") {
			t.Errorf("%s: proxy off must keep the provider pin and name no proxy peer", e.name)
		}
		if strings.Contains(on, "HUDDLE_RUNTIME_KUBERNETES_PRIVATE_PROVIDER_EGRESS") {
			t.Errorf("%s: proxy on must not render the provider /32 pin", e.name)
		}
		objs := appParse(t, e.name, []byte(on))
		api := fmt.Sprint(objs["apps/v1 Deployment "+e.namespace+"/huddle-go-api"])
		if want := "HUDDLE_RUNTIME_KUBERNETES_EGRESS_PROXY value:" + e.namespace + ":3128"; !strings.Contains(api, want) {
			t.Errorf("%s: API Deployment lacks %q with the proxy on", e.name, want)
		}
	}
}

// The proxy's port is set in two charts: egressProxy.port in huddle (the
// Service and the API's env) and egressProxyPort in huddle-platform (the
// harness NetworkPolicy's egress rule). They must agree in each environment,
// or a harness could not reach the proxy.
func TestEgressProxyPortsAgree(t *testing.T) {
	t.Parallel()
	port := func(path string, pick func(m map[string]any) any, base any) any {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := yaml.Unmarshal(b, &m); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if v := pick(m); v != nil {
			return v
		}
		return base
	}
	appPick := func(m map[string]any) any {
		if e, ok := m["egressProxy"].(map[string]any); ok {
			return e["port"]
		}
		return nil
	}
	platPick := func(m map[string]any) any { return m["egressProxyPort"] }
	appBase := port("charts/huddle/values.yaml", appPick, nil)
	platBase := port("charts/huddle-platform/values.yaml", platPick, nil)
	if appBase == nil || platBase == nil {
		t.Fatalf("both charts must set the proxy port in values.yaml: huddle %v, huddle-platform %v", appBase, platBase)
	}
	for _, env := range []string{"dev", "prod"} {
		a := port("charts/huddle/values-"+env+".yaml", appPick, appBase)
		p := port("charts/huddle-platform/values-"+env+".yaml", platPick, platBase)
		if fmt.Sprint(a) != fmt.Sprint(p) {
			t.Errorf("%s: huddle egressProxy.port = %v but huddle-platform egressProxyPort = %v; they must match", env, a, p)
		}
	}
}
