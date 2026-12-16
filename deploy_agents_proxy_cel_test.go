package huddle

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// IMM-3319: the harness network policy of a launch whose provider traffic
// goes through the egress proxy. Admission (agents-policy.yaml) admits the
// proxy Service's pods in the app namespace on the proxy port, and nothing
// near it.

func proxiedNetpol(t *testing.T, e deployEnv) (*networkingv1.NetworkPolicy, int) {
	t.Helper()
	s := celSpec()
	s.EgressProxy = true
	np := celDriverFor(t, e).NetworkPolicy(celLaunch, s)
	for i, r := range np.Spec.Egress {
		if len(r.To) == 1 && r.To[0].PodSelector != nil && r.To[0].PodSelector.MatchLabels["app.kubernetes.io/name"] == "huddle-egress-proxy" {
			return np, i
		}
	}
	t.Fatalf("%s: the driver's proxied policy has no rule for the egress proxy: %+v", e.name, np.Spec.Egress)
	return nil, 0
}

func TestAgentsPolicyAdmitsTheEgressProxyRule(t *testing.T) {
	t.Parallel()
	forEachEnv(t, func(t *testing.T, e deployEnv) {
		ps := loadPolicies(t, e.dir+"/agents-policy.yaml")
		nps := ps[e.policy+"harness-netpols"]
		if nps == nil {
			t.Fatalf("no netpols policy for %s", e.name)
		}
		user := "system:serviceaccount:" + e.ns + ":huddle-go-api"
		np, i := proxiedNetpol(t, e)
		r := np.Spec.Egress[i]
		if r.To[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != e.ns || r.Ports[0].Port.IntValue() != 3128 {
			t.Errorf("proxy rule = %+v, want %s on 3128", r, e.ns)
		}
		mustAllow(t, "proxied driver network policy", nps.eval(t, "CREATE", user, np, nil))
		// The pin shape stays admitted for an install with the proxy off.
		mustAllow(t, "pinned driver network policy", nps.eval(t, "CREATE", user, celDriverFor(t, e).NetworkPolicy(celLaunch, celSpec()), nil))

		mutate := map[string]func(r *networkingv1.NetworkPolicyEgressRule){
			"other port": func(r *networkingv1.NetworkPolicyEgressRule) { r.Ports[0].Port = ptrIntstr(3129) },
			"two ports":  func(r *networkingv1.NetworkPolicyEgressRule) { r.Ports = append(r.Ports, r.Ports[0]) },
			"no port":    func(r *networkingv1.NetworkPolicyEgressRule) { r.Ports = nil },
			"other pod": func(r *networkingv1.NetworkPolicyEgressRule) {
				r.To[0].PodSelector.MatchLabels["app.kubernetes.io/name"] = "huddle-go-api-x"
			},
			"extra pod label": func(r *networkingv1.NetworkPolicyEgressRule) { r.To[0].PodSelector.MatchLabels["x"] = "y" },
			"other core namespace": func(r *networkingv1.NetworkPolicyEgressRule) {
				r.To[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] = "huddle-go-other"
			},
			"agents namespace": func(r *networkingv1.NetworkPolicyEgressRule) {
				r.To[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] = e.agentsNS
			},
			"udp": func(r *networkingv1.NetworkPolicyEgressRule) {
				udp := corev1.ProtocolUDP
				r.Ports[0] = networkingv1.NetworkPolicyPort{Protocol: &udp, Port: r.Ports[0].Port}
			},
			"ip block alongside": func(r *networkingv1.NetworkPolicyEgressRule) {
				r.To[0].IPBlock = &networkingv1.IPBlock{CIDR: "10.0.0.0/8"}
			},
		}
		for name, m := range mutate {
			bad := np.DeepCopy()
			m(&bad.Spec.Egress[i])
			mustRefuse(t, "proxy rule, "+name, nps.eval(t, "CREATE", user, bad, nil))
		}
	})
}

func ptrIntstr(n int32) *intstr.IntOrString { v := intstr.FromInt32(n); return &v }
