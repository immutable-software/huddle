package huddle

import (
	"bytes"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/andrewmyhre/go-web-base/core/app"
	"github.com/andrewmyhre/huddle/integrations"
	"github.com/andrewmyhre/huddle/roles"
	"github.com/andrewmyhre/huddle/settings"
)

// devAPI is the part of the api Deployment and Service charts/huddle renders for an environment, which these tests read.
type devAPI struct {
	Env []struct {
		Name      string    `yaml:"name"`
		Value     string    `yaml:"value"`
		ValueFrom yaml.Node `yaml:"valueFrom"`
	}
	ContainerPorts map[string]int
	ServiceName    string
	ServiceNS      string
	// ServicePorts maps a Service port name to its port and targetPort.
	ServicePorts map[string][2]string
}

func readDevAPI(t *testing.T) devAPI { t.Helper(); return readAPI(t, devEnv) }

func readAPI(t *testing.T, e deployEnv) devAPI {
	t.Helper()
	data, err := chartManifest(e.dir + "/api.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var out devAPI
	dec := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var doc struct {
			Kind     string `yaml:"kind"`
			Metadata struct {
				Name      string `yaml:"name"`
				Namespace string `yaml:"namespace"`
			} `yaml:"metadata"`
			Spec struct {
				Ports []struct {
					Name       string `yaml:"name"`
					Port       int    `yaml:"port"`
					TargetPort string `yaml:"targetPort"`
				} `yaml:"ports"`
				Template struct {
					Spec struct {
						Containers []struct {
							Name string `yaml:"name"`
							Env  []struct {
								Name      string    `yaml:"name"`
								Value     string    `yaml:"value"`
								ValueFrom yaml.Node `yaml:"valueFrom"`
							} `yaml:"env"`
							Ports []struct {
								Name          string `yaml:"name"`
								ContainerPort int    `yaml:"containerPort"`
							} `yaml:"ports"`
						} `yaml:"containers"`
					} `yaml:"spec"`
				} `yaml:"template"`
			} `yaml:"spec"`
		}
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		switch doc.Kind {
		case "Deployment":
			cs := doc.Spec.Template.Spec.Containers
			if len(cs) != 1 {
				t.Fatalf("api.yaml Deployment has %d containers, want 1", len(cs))
			}
			out.Env = cs[0].Env
			out.ContainerPorts = map[string]int{}
			for _, p := range cs[0].Ports {
				out.ContainerPorts[p.Name] = p.ContainerPort
			}
		case "Service":
			if doc.Metadata.Name != "huddle-go-api" {
				continue // the headless replicas Service (IMM-3456) has its own test
			}
			out.ServiceName, out.ServiceNS = doc.Metadata.Name, doc.Metadata.Namespace
			out.ServicePorts = map[string][2]string{}
			for _, p := range doc.Spec.Ports {
				out.ServicePorts[p.Name] = [2]string{strconv.Itoa(p.Port), p.TargetPort}
			}
		}
	}
	return out
}

// devAPIEnv is dev's api.yaml literal env values by name (entries from a
// secret are left out); apiEnv is the same for any env.
func devAPIEnv(t *testing.T) map[string]string { t.Helper(); return apiEnv(t, devEnv) }

func apiEnv(t *testing.T, d deployEnv) map[string]string {
	t.Helper()
	env := map[string]string{}
	for _, e := range readAPI(t, d).Env {
		if e.ValueFrom.Kind == 0 {
			env[e.Name] = e.Value
		}
	}
	return env
}

// settingKeys is every setting the server reads: core's and huddle-go's.
func settingKeys() []string {
	return append(append([]string{}, settings.CoreKeys...), settings.AppKeys...)
}

// TestDevAPIEnvNamesAreConfigKeys: viper reads only the variables named
// after a key, so a misspelt HUDDLE_ name in api.yaml is silently ignored
// and the setting falls back to its default (for HUDDLE_RUNTIME_DRIVER,
// the local driver). Every HUDDLE_ name must be a config key, once.
func TestDevAPIEnvNamesAreConfigKeys(t *testing.T) {
	t.Parallel()
	forEachEnv(t, checkAPIEnvNamesAreConfigKeys)
}

func checkAPIEnvNamesAreConfigKeys(t *testing.T, d deployEnv) {
	keys := map[string]bool{}
	for _, k := range settingKeys() {
		keys[settings.Env(k)] = true
	}
	// An integration's global level is read from its own variables
	// (integrations.EnvName), not through viper.
	for _, kind := range []string{integrations.KindGitHub, integrations.KindEmail, integrations.KindSlack, integrations.KindGoogle, integrations.KindVolumes} {
		for _, suffix := range []string{"CONFIG", "SECRETS", "SECRETS_FILE"} {
			keys[integrations.EnvName(kind, suffix)] = true
		}
	}
	// The platform gate's minimum version (IMM-3120, charts/huddle only) is read
	// straight from the environment by cmd/huddle-go/platformgate.go, not by viper.
	keys["HUDDLE_PLATFORM_MIN_VERSION"] = true
	// The session shell's cap and image (IMM-3396, cmd/huddle-go/shellpods.go)
	// are read straight from the environment too.
	keys["HUDDLE_SHELL_MAX"] = true
	keys["HUDDLE_SHELL_IMAGE"] = true
	seen := map[string]bool{}
	for _, e := range readAPI(t, d).Env {
		if seen[e.Name] {
			t.Errorf("api.yaml sets %s twice", e.Name)
		}
		seen[e.Name] = true
		if strings.HasPrefix(e.Name, settings.EnvPrefix+"_") && !keys[e.Name] {
			t.Errorf("api.yaml sets %s, which is not a config key, so it is ignored", e.Name)
		}
	}
}

// TestDevAPIRunsTheKubernetesDriverAndHub loads api.yaml's literal env
// through the settings and pins the harness settings IMM-2095 deploys, and
// that the hub's listen port, the containerPort the harness NetworkPolicy
// allows, the Service and the advertised address all agree.
func TestDevAPIRunsTheKubernetesDriverAndHub(t *testing.T) {
	forEachEnvSerial(t, checkAPIRunsTheKubernetesDriverAndHub)
}

func checkAPIRunsTheKubernetesDriverAndHub(t *testing.T, d deployEnv) {
	for _, k := range settingKeys() {
		t.Setenv(settings.Env(k), "")
	}
	for k, v := range apiEnv(t, d) {
		// types-set-by-pipeline (IMM-3053) and the harness CLI image's
		// @sha256:set-by-pipeline (IMM-3086) are placeholders the pipeline
		// renders; the settings refuse them as they stand.
		// HUDDLE_EGRESS_PROXY_URL is set with the proxy on, and then needs
		// the key, which comes from a Secret this loader does not read
		// (IMM-3318); the chart tests cover the pair.
		if k == settings.Env(settings.EgressProxyURLKey) {
			continue
		}
		if k == settings.Env(settings.HubAdvertiseAddrKey) {
			// Kubernetes expands $(POD_IP) from the downward API; stand in a pod IP.
			v = strings.ReplaceAll(v, "$(POD_IP)", "10.42.0.7")
		}
		if strings.HasPrefix(k, settings.EnvPrefix+"_") && !strings.Contains(v, "$(") && v != "types-set-by-pipeline" && !strings.HasSuffix(v, "@sha256:set-by-pipeline") {
			t.Setenv(k, v)
		}
	}
	set := &settings.Set{}
	app.NewRootCmd(app.Options{
		Name: "huddle-go", EnvPrefix: settings.EnvPrefix, CookiePrefix: "huddle",
		Roles: roles.Roles(), Resources: roles.Resources(), Settings: set.Declare,
	})
	cfg, err := set.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RuntimeDriver != settings.RuntimeKubernetes || cfg.AgentsNamespace != d.agentsNS ||
		cfg.KubeImageRepo != settings.DefaultKubeImageRepo || cfg.KubeHubNamespace != d.ns ||
		cfg.KubeHubPodLabels != "app.kubernetes.io/name=huddle-go-api" ||
		cfg.KubeProviderEgress != "160.79.104.0/23:443" ||
		// The fixture has the egress proxy on (IMM-3319): the launch's policy
		// names the proxy Service and the API gets no provider /32 pin.
		// chart_egressproxy_test.go pins the proxy-off values.
		cfg.KubePrivateProviderEgress != "" || cfg.KubeEgressProxy != d.ns+":3128" ||
		cfg.KubeEgressFloorCIDRs != "10.0.0.0/8,10.96.0.0/12,172.16.0.0/12,192.168.77.10/32,192.168.77.67/32,192.168.77.68/32,192.168.77.69/32" {
		t.Errorf("%s runtime config = %+v", d.name, cfg)
	}

	api := readAPI(t, d)
	hubPort := api.ContainerPorts["hub"]
	if hubPort != 9090 || cfg.KubeHubPort != hubPort {
		t.Errorf("hub containerPort %d, HUDDLE_RUNTIME_KUBERNETES_HUB_PORT %d; want both 9090", hubPort, cfg.KubeHubPort)
	}
	if _, p, err := net.SplitHostPort(cfg.HubListenAddr); err != nil || p != strconv.Itoa(hubPort) {
		t.Errorf("HUDDLE_HUB_LISTEN_ADDR %q does not listen on the hub containerPort %d", cfg.HubListenAddr, hubPort)
	}
	svc := api.ServicePorts["hub"]
	if svc[1] != "hub" {
		t.Errorf("Service hub port targets %q, want the hub containerPort", svc[1])
	}
	// IMM-3454: each replica advertises its own pod IP (downward API) on the hub port.
	if cfg.HubAdvertiseAddr != "10.42.0.7:9090" {
		t.Errorf("HUDDLE_HUB_ADVERTISE_ADDR = %q, want the pod IP on the hub port", cfg.HubAdvertiseAddr)
	}
	if raw := apiEnv(t, d)["HUDDLE_HUB_ADVERTISE_ADDR"]; raw != "$(POD_IP):9090" {
		t.Errorf("HUDDLE_HUB_ADVERTISE_ADDR template = %q, want $(POD_IP):9090", raw)
	}
	podIPIdx, advIdx := -1, -1
	for i, e := range api.Env {
		switch e.Name {
		case "POD_IP":
			podIPIdx = i
			var vf struct {
				FieldRef struct {
					FieldPath string `yaml:"fieldPath"`
				} `yaml:"fieldRef"`
			}
			if err := e.ValueFrom.Decode(&vf); err != nil || vf.FieldRef.FieldPath != "status.podIP" {
				t.Errorf("POD_IP valueFrom = %+v (%v), want fieldRef status.podIP", vf, err)
			}
		case "HUDDLE_HUB_ADVERTISE_ADDR":
			advIdx = i
		}
	}
	if podIPIdx < 0 || advIdx < podIPIdx {
		t.Errorf("POD_IP at %d must precede HUDDLE_HUB_ADVERTISE_ADDR at %d for $(POD_IP) to expand", podIPIdx, advIdx)
	}
}

// TestAPIConfiguresTheFilesBroker (IMM-2450): the API reaches the broker's
// Service in the agents namespace and reads the token from Secret
// huddle-files-token key token, optional so the pod starts before the owner
// has created the Secret (the files routes then answer 503, see
// cmd/huddle-go TestFilesBrokerURLWithoutTokenStaysDisabled).
func TestAPIConfiguresTheFilesBroker(t *testing.T) {
	t.Parallel()
	forEachEnv(t, checkAPIConfiguresTheFilesBroker)
}

func checkAPIConfiguresTheFilesBroker(t *testing.T, d deployEnv) {
	if got, want := apiEnv(t, d)["HUDDLE_FILES_BROKER_URL"], "http://huddle-files."+d.agentsNS+".svc.cluster.local"; got != want {
		t.Errorf("HUDDLE_FILES_BROKER_URL = %q, want %q (the broker Service huddle-files, port 80)", got, want)
	}
	n := 0
	for _, e := range readAPI(t, d).Env {
		if e.Name != "HUDDLE_FILES_TOKEN" {
			continue
		}
		n++
		var from struct {
			Ref struct {
				Name     string `yaml:"name"`
				Key      string `yaml:"key"`
				Optional *bool  `yaml:"optional"`
			} `yaml:"secretKeyRef"`
		}
		if err := e.ValueFrom.Decode(&from); err != nil {
			t.Fatal(err)
		}
		if e.Value != "" || from.Ref.Name != "huddle-files-token" || from.Ref.Key != "token" {
			t.Errorf("HUDDLE_FILES_TOKEN = value %q, ref %+v; want only Secret huddle-files-token key token", e.Value, from.Ref)
		}
		if from.Ref.Optional == nil || !*from.Ref.Optional {
			t.Errorf("HUDDLE_FILES_TOKEN secretKeyRef is not optional: the API pod would not start before the Secret exists")
		}
	}
	if n != 1 {
		t.Errorf("api.yaml sets HUDDLE_FILES_TOKEN %d times, want once", n)
	}
}

// TestAPIConfiguresInvitationEmail (IMM-2690): the SES credential comes from
// Secret huddle-go-ses-invitations, optional so the pod starts before the
// owner has created it (invitations then show "email not configured"), and
// the sign-in link's public address is set.
func TestAPIConfiguresInvitationEmail(t *testing.T) {
	t.Parallel()
	forEachEnv(t, checkAPIConfiguresInvitationEmail)
}

func checkAPIConfiguresInvitationEmail(t *testing.T, d deployEnv) {
	if apiEnv(t, d)["HUDDLE_PUBLIC_URL"] == "" {
		t.Errorf("HUDDLE_PUBLIC_URL is not set: invitation emails would have no sign-in link")
	}
	wantKey := map[string]string{"HUDDLE_SES_ACCESS_KEY_ID": "access-key-id", "HUDDLE_SES_SECRET_ACCESS_KEY": "secret-access-key"}
	seen := map[string]int{}
	for _, e := range readAPI(t, d).Env {
		key, ok := wantKey[e.Name]
		if !ok {
			continue
		}
		seen[e.Name]++
		var from struct {
			Ref struct {
				Name     string `yaml:"name"`
				Key      string `yaml:"key"`
				Optional *bool  `yaml:"optional"`
			} `yaml:"secretKeyRef"`
		}
		if err := e.ValueFrom.Decode(&from); err != nil {
			t.Fatal(err)
		}
		if e.Value != "" || from.Ref.Name != "huddle-go-ses-invitations" || from.Ref.Key != key {
			t.Errorf("%s = value %q, ref %+v; want only Secret huddle-go-ses-invitations key %s", e.Name, e.Value, from.Ref, key)
		}
		if from.Ref.Optional == nil || !*from.Ref.Optional {
			t.Errorf("%s secretKeyRef is not optional: the API pod would not start before the Secret exists", e.Name)
		}
	}
	for name := range wantKey {
		if seen[name] != 1 {
			t.Errorf("api.yaml sets %s %d times, want once", name, seen[name])
		}
	}
}

// TestAPIReplicaForwardingObjects pins the headless Service and the API to API
// policy that run forwarding (IMM-3456) needs, in dev and prod.
func TestAPIReplicaForwardingObjects(t *testing.T) {
	t.Parallel()
	for _, e := range []deployEnv{devEnv, prodEnv} {
		data, err := chartManifest(e.dir + "/api.yaml")
		if err != nil {
			t.Fatal(err)
		}
		var svc, pol bool
		dec := yaml.NewDecoder(bytes.NewReader(data))
		for {
			var doc struct {
				Kind     string `yaml:"kind"`
				Metadata struct {
					Name string `yaml:"name"`
				} `yaml:"metadata"`
				Spec struct {
					ClusterIP   string   `yaml:"clusterIP"`
					PolicyTypes []string `yaml:"policyTypes"`
					PodSelector struct {
						MatchLabels map[string]string `yaml:"matchLabels"`
					} `yaml:"podSelector"`
					Selector map[string]any `yaml:"selector"`
					Ports    []struct {
						Name string `yaml:"name"`
						Port int    `yaml:"port"`
					} `yaml:"ports"`
					Ingress []struct {
						From []struct {
							PodSelector struct {
								MatchLabels map[string]string `yaml:"matchLabels"`
							} `yaml:"podSelector"`
						} `yaml:"from"`
						Ports []struct {
							Port int `yaml:"port"`
						} `yaml:"ports"`
					} `yaml:"ingress"`
				} `yaml:"spec"`
			}
			if err := dec.Decode(&doc); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				t.Fatal(err)
			}
			if doc.Metadata.Name != "huddle-go-api-replicas" {
				continue
			}
			const api = "huddle-go-api"
			switch doc.Kind {
			case "Service":
				svc = true
				if doc.Spec.ClusterIP != "None" || doc.Spec.Selector["app.kubernetes.io/name"] != api ||
					len(doc.Spec.Ports) != 1 || doc.Spec.Ports[0].Port != 8080 {
					t.Errorf("%s: replicas Service = %+v, want headless on the API pods, port 8080", e.dir, doc.Spec)
				}
			case "NetworkPolicy":
				pol = true
				in := doc.Spec.Ingress
				if doc.Spec.PodSelector.MatchLabels["app.kubernetes.io/name"] != api || len(in) < 2 ||
					len(in[0].From) != 1 || in[0].From[0].PodSelector.MatchLabels["app.kubernetes.io/name"] != api ||
					len(in[0].Ports) != 1 || in[0].Ports[0].Port != 8080 {
					t.Errorf("%s: replicas policy = %+v, want API pods to API pods on 8080", e.dir, doc.Spec)
				}
				// The policy must not isolate the API from its other callers.
				if len(in[1].From) != 0 || len(in[1].Ports) != 0 {
					t.Errorf("%s: second ingress rule = %+v, want the allow-all rule", e.dir, in[1])
				}
			}
		}
		if !svc || !pol {
			t.Errorf("%s: api.yaml lacks the replicas Service (%v) or policy (%v)", e.dir, svc, pol)
		}
	}
}
