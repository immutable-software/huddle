package huddle

import (
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// TestAgentsRole pins the agents-namespace Role charts/huddle-platform renders (agents-rbac.yaml): a Role in
// huddle-go-agents with exactly the verbs the Kubernetes runtime driver and
// volumes/ use, bound to the API's ServiceAccount in huddle-go-dev.
func TestAgentsRole(t *testing.T) {
	t.Parallel()
	forEachEnv(t, checkAgentsRole)
}

func checkAgentsRole(t *testing.T, e deployEnv) {
	data, err := chartManifest(e.dir + "/agents-rbac.yaml")
	if err != nil {
		t.Fatal(err)
	}
	type ref struct {
		Kind      string `yaml:"kind"`
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	}
	var (
		kinds    []string
		rules    []rbacRule
		roleRef  ref
		subjects []ref
	)
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	for {
		var doc struct {
			Kind     string     `yaml:"kind"`
			Metadata ref        `yaml:"metadata"`
			Rules    []rbacRule `yaml:"rules"`
			RoleRef  ref        `yaml:"roleRef"`
			Subjects []ref      `yaml:"subjects"`
		}
		if err := dec.Decode(&doc); err != nil {
			break
		}
		if doc.Metadata.Name != "huddle-go-api" || doc.Metadata.Namespace != e.agentsNS {
			t.Errorf("%s is %s/%s, want %s/huddle-go-api", doc.Kind, doc.Metadata.Namespace, doc.Metadata.Name, e.agentsNS)
		}
		kinds = append(kinds, doc.Kind)
		switch doc.Kind {
		case "Role":
			rules = doc.Rules
		case "RoleBinding":
			roleRef, subjects = doc.RoleRef, doc.Subjects
		}
	}
	if want := []string{"Role", "RoleBinding"}; !reflect.DeepEqual(kinds, want) {
		t.Fatalf("kinds = %v, want %v", kinds, want)
	}
	want := []rbacRule{
		// patch: the per-volume broker manager writes its huddle-go/last-used
		// annotation on broker pods (IMM-3460).
		{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"create", "get", "list", "patch", "delete"}},
		{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: []string{"create", "delete"}},
		{APIGroups: []string{"networking.k8s.io"}, Resources: []string{"networkpolicies"}, Verbs: []string{"create", "get", "update", "delete"}},
		{APIGroups: []string{""}, Resources: []string{"persistentvolumeclaims"}, Verbs: []string{"create", "get", "list", "delete"}},
		// IMM-2763: a project's own ServiceAccount, made and deleted, never
		// read, rewritten or given a token or a role. patch (IMM-3546) only
		// sets the two slug labels, which admission enforces.
		{APIGroups: []string{""}, Resources: []string{"serviceaccounts"}, Verbs: []string{"create", "patch", "delete"}},
	}
	if !reflect.DeepEqual(rules, want) {
		t.Errorf("rules = %+v, want exactly %+v", rules, want)
	}
	if roleRef.Kind != "Role" || roleRef.Name != "huddle-go-api" {
		t.Errorf("roleRef = %+v", roleRef)
	}
	if w := []ref{{Kind: "ServiceAccount", Name: "huddle-go-api", Namespace: e.ns}}; !reflect.DeepEqual(subjects, w) {
		t.Errorf("subjects = %+v, want %+v", subjects, w)
	}
}

// TestAgentsPolicy pins the agents policy (charts/huddle-platform agents-policy.yaml)'s match and bindings:
// six Fail policies, each matching only huddle-go-agents, five of them only
// the API's ServiceAccount and the fourth (the files guard, IMM-2424) only
// everyone else, each bound with Deny. deploy_agents_cel_test.go evaluates
// the validations themselves.
func TestAgentsPolicy(t *testing.T) {
	t.Parallel()
	forEachEnv(t, checkAgentsPolicy)
}

func checkAgentsPolicy(t *testing.T, e deployEnv) {
	data, err := chartManifest(e.dir + "/agents-policy.yaml")
	if err != nil {
		t.Fatal(err)
	}
	type doc struct {
		Kind     string `yaml:"kind"`
		Metadata struct {
			Name string `yaml:"name"`
		} `yaml:"metadata"`
		Spec struct {
			FailurePolicy     string   `yaml:"failurePolicy"`
			PolicyName        string   `yaml:"policyName"`
			ValidationActions []string `yaml:"validationActions"`
			MatchConstraints  struct {
				NamespaceSelector struct {
					MatchLabels map[string]string `yaml:"matchLabels"`
				} `yaml:"namespaceSelector"`
				ResourceRules []struct {
					Operations []string `yaml:"operations"`
					Resources  []string `yaml:"resources"`
				} `yaml:"resourceRules"`
			} `yaml:"matchConstraints"`
			MatchConditions []struct {
				Expression string `yaml:"expression"`
			} `yaml:"matchConditions"`
			Validations []struct {
				Expression string `yaml:"expression"`
			} `yaml:"validations"`
		} `yaml:"spec"`
	}
	var docs []doc
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	for {
		var d doc
		if err := dec.Decode(&d); err != nil {
			break
		}
		docs = append(docs, d)
	}
	if len(docs) != 12 {
		t.Fatalf("%d documents, want six policies and their bindings", len(docs))
	}
	resources := map[string]string{
		e.policy + "harness-pods":           "pods",
		e.policy + "agents-claims":          "persistentvolumeclaims",
		e.policy + "harness-netpols":        "networkpolicies",
		e.policy + "agents-serviceaccounts": "serviceaccounts",
		e.policy + "agents-secrets":         "secrets",
		e.agentsNS + "-files-guard":         "pods",
	}
	ops := map[string][]string{
		e.policy + "harness-pods":           {"CREATE"},
		e.policy + "agents-claims":          {"CREATE", "DELETE"},
		e.policy + "harness-netpols":        {"CREATE", "UPDATE", "DELETE"},
		e.policy + "agents-serviceaccounts": {"CREATE", "UPDATE", "DELETE"},
		e.policy + "agents-secrets":         {"CREATE"},
		e.agentsNS + "-files-guard":         {"CREATE"},
	}
	seen := map[string]bool{}
	for i := 0; i < 12; i += 2 {
		pol, bind := docs[i], docs[i+1]
		if pol.Kind != "ValidatingAdmissionPolicy" || bind.Kind != "ValidatingAdmissionPolicyBinding" {
			t.Fatalf("documents %d and %d are %s and %s", i, i+1, pol.Kind, bind.Kind)
		}
		res, ok := resources[pol.Metadata.Name]
		if !ok {
			t.Fatalf("unexpected policy %s", pol.Metadata.Name)
		}
		if pol.Spec.FailurePolicy != "Fail" {
			t.Errorf("%s failurePolicy = %q", pol.Metadata.Name, pol.Spec.FailurePolicy)
		}
		if ns := pol.Spec.MatchConstraints.NamespaceSelector.MatchLabels; len(ns) != 1 || ns["kubernetes.io/metadata.name"] != e.agentsNS {
			t.Errorf("%s namespaceSelector = %v", pol.Metadata.Name, ns)
		}
		rr := pol.Spec.MatchConstraints.ResourceRules
		if len(rr) != 1 || !reflect.DeepEqual(rr[0].Resources, []string{res}) || !reflect.DeepEqual(rr[0].Operations, ops[pol.Metadata.Name]) {
			t.Errorf("%s resourceRules = %+v", pol.Metadata.Name, rr)
		}
		seen[pol.Metadata.Name] = true
		mc := pol.Spec.MatchConditions
		if pol.Metadata.Name == e.agentsNS+"-files-guard" {
			// The one policy that matches everyone BUT the API (IMM-2424):
			// its first condition excludes exactly the API's ServiceAccount.
			if len(mc) != 2 || mc[0].Expression != "request.userInfo.username != '"+e.apiUser()+"'" {
				t.Errorf("%s matchConditions = %+v, want the API excluded, then the storage test", pol.Metadata.Name, mc)
			}
		} else if e.name == "prod" && pol.Metadata.Name == e.policy+"harness-pods" {
			// IMM-3387: prod runs per-volume broker pods, so this policy also
			// skips the pods the volume-broker policy judges; and, with the
			// session shell on too, the pods the session-shell policy judges.
			if len(mc) != 3 || !strings.Contains(mc[0].Expression, "'"+e.apiUser()+"'") || !strings.Contains(mc[1].Expression, "'volume-broker'") || !strings.Contains(mc[2].Expression, "'session-shell'") {
				t.Errorf("%s matchConditions = %+v, want the API, then the volume-broker skip, then the session-shell skip", pol.Metadata.Name, mc)
			}
		} else if e.name == "dev" && pol.Metadata.Name == e.policy+"harness-pods" {
			// IMM-3410: dev runs session shells, so this policy skips the pods
			// the session-shell policy judges.
			if len(mc) != 2 || !strings.Contains(mc[0].Expression, "'"+e.apiUser()+"'") || !strings.Contains(mc[1].Expression, "'session-shell'") {
				t.Errorf("%s matchConditions = %+v, want the API, then the session-shell skip", pol.Metadata.Name, mc)
			}
		} else if len(mc) != 1 || !strings.Contains(mc[0].Expression, "'"+e.apiUser()+"'") {
			t.Errorf("%s matchConditions = %+v", pol.Metadata.Name, mc)
		}
		if bind.Spec.PolicyName != pol.Metadata.Name || !reflect.DeepEqual(bind.Spec.ValidationActions, []string{"Deny"}) {
			t.Errorf("binding %s = %+v", bind.Metadata.Name, bind.Spec)
		}
	}
	if len(seen) != 6 {
		t.Errorf("policies = %v, want all six", seen)
	}
	// What the validations admit and refuse is tested by evaluating them,
	// in deploy_agents_cel_test.go.
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// TestAgentsObserverRole pins IMM-3141 (agents-observer-rbac.yaml): dev lists
// no observer and renders nothing; prod renders a read-only Role (pods, pod
// logs, events) bound to the Huddle project's account only.
func TestAgentsObserverRole(t *testing.T) {
	t.Parallel()
	if _, err := chartManifest("dev/agents-observer-rbac.yaml"); err == nil {
		t.Error("dev renders agents-observer-rbac.yaml objects, want none")
	}
	data, err := chartManifest("prod/agents-observer-rbac.yaml")
	if err != nil {
		t.Fatal(err)
	}
	type ref struct {
		Kind      string `yaml:"kind"`
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	}
	var (
		kinds    []string
		rules    []rbacRule
		roleRef  ref
		subjects []ref
	)
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	for {
		var doc struct {
			Kind     string     `yaml:"kind"`
			Metadata ref        `yaml:"metadata"`
			Rules    []rbacRule `yaml:"rules"`
			RoleRef  ref        `yaml:"roleRef"`
			Subjects []ref      `yaml:"subjects"`
		}
		if err := dec.Decode(&doc); err != nil {
			break
		}
		if doc.Metadata.Name != "huddle-agents-observer" || doc.Metadata.Namespace != prodEnv.agentsNS {
			t.Errorf("%s is %s/%s, want %s/huddle-agents-observer", doc.Kind, doc.Metadata.Namespace, doc.Metadata.Name, prodEnv.agentsNS)
		}
		kinds = append(kinds, doc.Kind)
		switch doc.Kind {
		case "Role":
			rules = doc.Rules
		case "RoleBinding":
			roleRef, subjects = doc.RoleRef, doc.Subjects
		}
	}
	if want := []string{"Role", "RoleBinding"}; !reflect.DeepEqual(kinds, want) {
		t.Fatalf("kinds = %v, want %v", kinds, want)
	}
	want := []rbacRule{
		{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get", "list", "watch"}},
		{APIGroups: []string{""}, Resources: []string{"pods/log"}, Verbs: []string{"get"}},
		{APIGroups: []string{"", "events.k8s.io"}, Resources: []string{"events"}, Verbs: []string{"get", "list", "watch"}},
	}
	if !reflect.DeepEqual(rules, want) {
		t.Errorf("rules = %+v, want exactly %+v", rules, want)
	}
	for _, r := range rules {
		for _, res := range r.Resources {
			if strings.Contains(res, "secrets") || strings.Contains(res, "exec") || res == "*" {
				t.Errorf("rule grants %q", res)
			}
		}
		for _, v := range r.Verbs {
			switch v {
			case "get", "list", "watch":
			default:
				t.Errorf("rule grants verb %q on %v", v, r.Resources)
			}
		}
	}
	if roleRef.Kind != "Role" || roleRef.Name != "huddle-agents-observer" {
		t.Errorf("roleRef = %+v", roleRef)
	}
	if w := []ref{{Kind: "ServiceAccount", Name: "proj-37a2fa50-7351-4313-ad6a-f330a4ae1813", Namespace: prodEnv.agentsNS}}; !reflect.DeepEqual(subjects, w) {
		t.Errorf("subjects = %+v, want %+v", subjects, w)
	}
}

// TestAppObserverRole pins IMM-3349 (app-observer-rbac.yaml): dev renders
// nothing; prod renders a read-only Role in the app namespace (pods, pod logs,
// deployments and replicasets) bound to the same observer accounts as
// agents-observer-rbac.yaml, in the agents namespace.
func TestAppObserverRole(t *testing.T) {
	t.Parallel()
	if _, err := chartManifest("dev/app-observer-rbac.yaml"); err == nil {
		t.Error("dev renders app-observer-rbac.yaml objects, want none")
	}
	data, err := chartManifest("prod/app-observer-rbac.yaml")
	if err != nil {
		t.Fatal(err)
	}
	type ref struct {
		Kind      string `yaml:"kind"`
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	}
	var (
		kinds    []string
		rules    []rbacRule
		roleRef  ref
		subjects []ref
	)
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	for {
		var doc struct {
			Kind     string     `yaml:"kind"`
			Metadata ref        `yaml:"metadata"`
			Rules    []rbacRule `yaml:"rules"`
			RoleRef  ref        `yaml:"roleRef"`
			Subjects []ref      `yaml:"subjects"`
		}
		if err := dec.Decode(&doc); err != nil {
			break
		}
		if doc.Metadata.Name != "huddle-app-observer" || doc.Metadata.Namespace != prodEnv.ns {
			t.Errorf("%s is %s/%s, want %s/huddle-app-observer", doc.Kind, doc.Metadata.Namespace, doc.Metadata.Name, prodEnv.ns)
		}
		kinds = append(kinds, doc.Kind)
		switch doc.Kind {
		case "Role":
			rules = doc.Rules
		case "RoleBinding":
			roleRef, subjects = doc.RoleRef, doc.Subjects
		}
	}
	if want := []string{"Role", "RoleBinding"}; !reflect.DeepEqual(kinds, want) {
		t.Fatalf("kinds = %v, want %v", kinds, want)
	}
	want := []rbacRule{
		{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get", "list", "watch"}},
		{APIGroups: []string{""}, Resources: []string{"pods/log"}, Verbs: []string{"get"}},
		{APIGroups: []string{"apps"}, Resources: []string{"deployments", "replicasets"}, Verbs: []string{"get", "list"}},
	}
	if !reflect.DeepEqual(rules, want) {
		t.Errorf("rules = %+v, want exactly %+v", rules, want)
	}
	if roleRef.Kind != "Role" || roleRef.Name != "huddle-app-observer" {
		t.Errorf("roleRef = %+v", roleRef)
	}
	if w := []ref{{Kind: "ServiceAccount", Name: "proj-37a2fa50-7351-4313-ad6a-f330a4ae1813", Namespace: prodEnv.agentsNS}}; !reflect.DeepEqual(subjects, w) {
		t.Errorf("subjects = %+v, want %+v", subjects, w)
	}
}
