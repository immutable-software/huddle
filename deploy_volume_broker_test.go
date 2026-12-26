package huddle

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/andrewmyhre/huddle/files/volumepods"
	kv "github.com/andrewmyhre/huddle/volumes"
)

// IMM-3320: the per-volume files broker pods the API starts (files/volumepods,
// docs/files-broker.md). The charts render the policy, the quota and the
// NetworkPolicy only with filesBroker.perVolumePods; these tests render both
// charts with it on and off, and evaluate the policy against the pod the
// manager really builds.

func helmWith(t *testing.T, chart, extra string) string {
	t.Helper()
	args := []string{"template", "huddle", "charts/" + chart, "-f", "charts/" + chart + "/values-dev.yaml", "-f", "-", "--set", extra}
	if chart == "huddle" {
		args = append(args, "-n", devEnv.ns)
	}
	cmd := exec.Command("helm", args...)
	cmd.Stdin = strings.NewReader(deployFixtureValues())
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("helm %v: %v: %s", args, err, stderr.String())
	}
	return string(out)
}

func volumePodPolicies(t *testing.T) map[string]*compiled {
	t.Helper()
	return loadPoliciesFrom(t, []byte(helmWith(t, "huddle-platform", "filesBroker.perVolumePods=true")))
}

const volBrokerPolicy = "huddle-go-api-volume-broker-pods"

func volumeBrokerPod(t *testing.T, readOnly bool, node string) *corev1.Pod {
	t.Helper()
	m, err := volumepods.New(fake.NewClientset(), volumepods.Config{
		Namespace: celAgentsNS, Token: strings.Repeat("t", 40),
		Image: deployFixture["HUDDLE_REGISTRY"] + "/huddle-go-files@sha256:" + celDigestHex,
	})
	if err != nil {
		t.Fatal(err)
	}
	return defaulted(m.Pod(volumepods.Spec{Project: celProject, Volume: "data", ReadOnly: readOnly}, node))
}

func TestVolumeBrokerObjectsAreRenderedOnlyWithTheFlag(t *testing.T) {
	t.Parallel()
	off := helmWith(t, "huddle-platform", "filesBroker.perVolumePods=false,sessionShell.enabled=false")
	for _, s := range []string{"volume-broker", "not-a-volume-broker"} {
		if strings.Contains(off, s) {
			t.Errorf("platform chart with the flag off renders %q", s)
		}
	}
	if !strings.Contains(off, `pods: "21"`) {
		t.Error("quota with the flag off must be unchanged")
	}
	on := helmWith(t, "huddle-platform", "filesBroker.perVolumePods=true,sessionShell.enabled=false")
	for _, s := range []string{"name: huddle-go-api-volume-broker-pods", "not-a-volume-broker", `pods: "25"`, "requests.cpu: 5250m", "requests.memory: 102720Mi"} {
		if !strings.Contains(on, s) {
			t.Errorf("platform chart with the flag on lacks %q", s)
		}
	}
	// The Role gains nothing: the verbs the API needs are already there.
	if strings.Count(off, "kind: Role\n") != strings.Count(on, "kind: Role\n") {
		t.Error("the flag must not add a Role")
	}
	app := helmWith(t, "huddle", "filesBroker.perVolumePods=false")
	if strings.Contains(app, "HUDDLE_FILES_VOLUME_POD_IMAGE") || strings.Contains(app, "huddle-files-volume") {
		t.Error("app chart with the flag off renders per-volume objects")
	}
	app = helmWith(t, "huddle", "filesBroker.perVolumePods=true")
	for _, s := range []string{"HUDDLE_FILES_VOLUME_POD_MAX", `value: "4"`, "HUDDLE_FILES_VOLUME_POD_IMAGE", "name: huddle-files-volume", "huddle-go-files@sha256:set-by-pipeline"} {
		if !strings.Contains(app, s) {
			t.Errorf("app chart with the flag on lacks %q", s)
		}
	}
}

func TestVolumeBrokerPolicyAdmitsTheManagersPod(t *testing.T) {
	t.Parallel()
	ps := volumePodPolicies(t)
	p := ps[volBrokerPolicy]
	if p == nil {
		t.Fatal("policy missing")
	}
	mustAllow(t, "writable volume", p.eval(t, "CREATE", celAPIUser, volumeBrokerPod(t, false, ""), nil))
	mustAllow(t, "read-only volume", p.eval(t, "CREATE", celAPIUser, volumeBrokerPod(t, true, ""), nil))
	mustAllow(t, "pinned to a node", p.eval(t, "CREATE", celAPIUser, volumeBrokerPod(t, false, "node-a"), nil))
	// Matches only the API's volume broker pods.
	if v := p.eval(t, "CREATE", "someone-else", volumeBrokerPod(t, false, ""), nil); v.matched {
		t.Error("the policy matched a requester other than the API")
	}
	if v := p.eval(t, "CREATE", celAPIUser, defaulted(celPod(t)), nil); v.matched {
		t.Error("the policy matched a harness pod")
	}
	// A harness pod is still judged by the harness policy; a volume broker
	// pod is skipped by it (and so judged by the policy above alone).
	hp := ps["huddle-go-api-harness-pods"]
	if v := hp.eval(t, "CREATE", celAPIUser, volumeBrokerPod(t, false, ""), nil); v.matched {
		t.Error("the harness policy still matches a volume broker pod")
	}
	mustAllow(t, "harness pod", hp.eval(t, "CREATE", celAPIUser, defaulted(celPod(t)), nil))
	// Without the label the pod is a harness pod to the harness policy, which refuses it.
	un := volumeBrokerPod(t, false, "")
	delete(un.Labels, "app.kubernetes.io/component")
	mustRefuse(t, "unlabelled broker pod", hp.eval(t, "CREATE", celAPIUser, un, nil))
}

func TestVolumeBrokerPolicyRefusesMutants(t *testing.T) {
	t.Parallel()
	p := volumePodPolicies(t)[volBrokerPolicy]
	privileged := true
	for name, mut := range map[string]func(*corev1.Pod){
		"another project's claim": func(p *corev1.Pod) {
			p.Spec.Volumes[0].PersistentVolumeClaim.ClaimName = "project-" + celOther + "-vol-data"
		},
		"the shared export": func(p *corev1.Pod) { p.Spec.Volumes[0].PersistentVolumeClaim.ClaimName = celRootClaim },
		"project files claim": func(p *corev1.Pod) {
			p.Spec.Volumes[0].PersistentVolumeClaim.ClaimName = "project-" + celProject + "-files"
		},
		"a second claim": func(p *corev1.Pod) {
			p.Spec.Volumes = append(p.Spec.Volumes, corev1.Volume{Name: "x", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "project-" + celProject + "-vol-data"}}})
		},
		"hostPath": func(p *corev1.Pod) {
			p.Spec.Volumes = append(p.Spec.Volumes, corev1.Volume{Name: "h", VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: "/"}}})
		},
		"mounted elsewhere":               func(p *corev1.Pod) { p.Spec.Containers[0].VolumeMounts[0].MountPath = "/data" },
		"mount writable, claim read-only": func(p *corev1.Pod) { p.Spec.Volumes[0].PersistentVolumeClaim.ReadOnly = true },
		"wrong name":                      func(p *corev1.Pod) { p.Name = "fvol-" + celOther + "-data" },
		"wrong volume label":              func(p *corev1.Pod) { p.Labels["huddle-go/volume"] = "other" },
		"bad project label":               func(p *corev1.Pod) { p.Labels["huddle-go/project"] = "not-a-uuid" },
		"image by tag": func(p *corev1.Pod) {
			p.Spec.Containers[0].Image = deployFixture["HUDDLE_REGISTRY"] + "/huddle-go-files:latest"
		},
		"another image":           func(p *corev1.Pod) { p.Spec.Containers[0].Image = "evil.example/x@sha256:" + celDigestHex },
		"second container":        func(p *corev1.Pod) { p.Spec.Containers = append(p.Spec.Containers, p.Spec.Containers[0]) },
		"init container":          func(p *corev1.Pod) { p.Spec.InitContainers = []corev1.Container{p.Spec.Containers[0]} },
		"privileged":              func(p *corev1.Pod) { p.Spec.Containers[0].SecurityContext.Privileged = &privileged },
		"root":                    func(p *corev1.Pod) { *p.Spec.SecurityContext.RunAsNonRoot = false },
		"host network":            func(p *corev1.Pod) { p.Spec.HostNetwork = true },
		"service account token":   func(p *corev1.Pod) { *p.Spec.AutomountServiceAccountToken = true },
		"another service account": func(p *corev1.Pod) { p.Spec.ServiceAccountName = "huddle-go-api" },
		"command":                 func(p *corev1.Pod) { p.Spec.Containers[0].Command = []string{"sh"} },
		"envFrom":                 func(p *corev1.Pod) { p.Spec.Containers[0].EnvFrom = []corev1.EnvFromSource{{}} },
		"other env": func(p *corev1.Pod) {
			p.Spec.Containers[0].Env = append(p.Spec.Containers[0].Env, corev1.EnvVar{Name: "X", Value: "1"})
		},
		"another secret": func(p *corev1.Pod) {
			for i := range p.Spec.Containers[0].Env {
				if e := &p.Spec.Containers[0].Env[i]; e.ValueFrom != nil {
					e.ValueFrom.SecretKeyRef.Name = "huddle-go-postgres"
				}
			}
		},
		"other root":    func(p *corev1.Pod) { p.Spec.Containers[0].Env[0].Value = "/" },
		"node name":     func(p *corev1.Pod) { p.Spec.NodeName = "n1" },
		"node selector": func(p *corev1.Pod) { p.Spec.NodeSelector = map[string]string{"a": "b"} },
		"pod affinity":  func(p *corev1.Pod) { p.Spec.Affinity = &corev1.Affinity{PodAffinity: &corev1.PodAffinity{}} },
		"affinity on another key": func(p *corev1.Pod) {
			p.Spec.Affinity = &corev1.Affinity{NodeAffinity: &corev1.NodeAffinity{RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{{
				MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "disk", Operator: corev1.NodeSelectorOpIn, Values: []string{"ssd"}}}}}}}}
		},
		"affinity on two nodes": func(p *corev1.Pod) {
			p.Spec.Affinity = &corev1.Affinity{NodeAffinity: &corev1.NodeAffinity{RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{{
				MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "kubernetes.io/hostname", Operator: corev1.NodeSelectorOpIn, Values: []string{"a", "b"}}}}}}}}
		},
		"toleration": func(p *corev1.Pod) {
			p.Spec.Tolerations = append(p.Spec.Tolerations, corev1.Toleration{Key: "dedicated", Operator: corev1.TolerationOpExists})
		},
		"priority class": func(p *corev1.Pod) { p.Spec.PriorityClassName = "system-node-critical" },
		"no limits":      func(p *corev1.Pod) { p.Spec.Containers[0].Resources.Limits = nil },
		"no ephemeral-storage limit": func(p *corev1.Pod) {
			delete(p.Spec.Containers[0].Resources.Limits, corev1.ResourceEphemeralStorage)
		},
		"sysctl": func(p *corev1.Pod) {
			p.Spec.SecurityContext.Sysctls = []corev1.Sysctl{{Name: "net.ipv4.ip_local_port_range", Value: "1024 65535"}}
		},
		"supplemental groups": func(p *corev1.Pod) { p.Spec.SecurityContext.SupplementalGroups = []int64{0} },
		"subPath":             func(p *corev1.Pod) { p.Spec.Containers[0].VolumeMounts[0].SubPath = "other" },
		"subPathExpr":         func(p *corev1.Pod) { p.Spec.Containers[0].VolumeMounts[0].SubPathExpr = "$(POD_NAME)" },
		"emptyDir without a size limit": func(p *corev1.Pod) {
			p.Spec.Volumes = append(p.Spec.Volumes, corev1.Volume{Name: "scratch", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}})
		},
	} {
		pod := volumeBrokerPod(t, false, "")
		mut(pod)
		mustRefuse(t, name, p.eval(t, "CREATE", celAPIUser, pod, nil))
	}
	// An emptyDir is fine when it is bounded.
	lim := resource.MustParse("16Mi")
	bounded := volumeBrokerPod(t, false, "")
	bounded.Spec.Volumes = append(bounded.Spec.Volumes, corev1.Volume{Name: "scratch", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{SizeLimit: &lim}}})
	mustAllow(t, "emptyDir with a size limit", p.eval(t, "CREATE", celAPIUser, bounded, nil))
	// And the read-only claim with a writable mount.
	ro := volumeBrokerPod(t, true, "")
	ro.Spec.Containers[0].VolumeMounts[0].ReadOnly = false
	mustRefuse(t, "claim read-only, mount writable", p.eval(t, "CREATE", celAPIUser, ro, nil))
}

// The claim a pod mounts is the one the volumes package names.
func TestVolumeBrokerClaimIsTheExtraClaim(t *testing.T) {
	t.Parallel()
	if got, want := volumeBrokerPod(t, false, "").Spec.Volumes[0].PersistentVolumeClaim.ClaimName, kv.ExtraClaim(celProject, "data"); got != want {
		t.Errorf("claim %q, want %q", got, want)
	}
}

// Per-volume pods keep their bookkeeping in one API process: the chart refuses
// more than one replica with the flag on, and still allows it with the flag off.
func TestVolumeBrokerPodsNeedASingleAPIReplica(t *testing.T) {
	t.Parallel()
	run := func(sets ...string) (string, error) {
		args := []string{"template", "huddle", "charts/huddle", "-f", "charts/huddle/values-dev.yaml", "-f", "-", "-n", devEnv.ns}
		for _, s := range sets {
			args = append(args, "--set", s)
		}
		cmd := exec.Command("helm", args...)
		cmd.Stdin = strings.NewReader(deployFixtureValues())
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		return string(out) + stderr.String(), err
	}
	if out, err := run("filesBroker.perVolumePods=true", "api.replicas=2"); err != nil {
		t.Errorf("two replicas with the flag on refused (IMM-3467): %v %s", err, out)
	}
	if out, err := run("filesBroker.perVolumePods=true", "api.replicas=1", "filesBroker.maxVolumePods=7"); err != nil || !strings.Contains(out, `HUDDLE_FILES_VOLUME_POD_MAX, value: "7"`) {
		t.Errorf("one replica with the flag on: %v, max not rendered", err)
	}
	if out, err := run("filesBroker.perVolumePods=false", "api.replicas=2"); err != nil {
		t.Errorf("two replicas with the flag off refused: %v %s", err, out)
	}
}

// IMM-3387: prod turns the per-volume broker pods on, dev leaves them off.
// The rendered charts are the ground truth: prod holds the admission policy and
// binding, the volume NetworkPolicy, the quota growth and the API's pod image
// setting, on one API replica and one shared pod cap; dev holds none of it.
func TestPerVolumeBrokersAreOnInProdAndOffInDev(t *testing.T) {
	t.Parallel()
	has := func(env, kind, name string) bool {
		objs, err := envObjects(env)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range objs {
			md, _ := o["metadata"].(map[string]any)
			if o["kind"] == kind && md["name"] == name {
				return true
			}
		}
		return false
	}
	for _, c := range []struct {
		env, policy string
		on          bool
	}{{"prod", "huddle-go-prod-api-volume-broker-pods", true}, {"dev", "huddle-go-api-volume-broker-pods", false}} {
		for _, k := range [][2]string{
			{"ValidatingAdmissionPolicy", c.policy}, {"ValidatingAdmissionPolicyBinding", c.policy},
			{"NetworkPolicy", "huddle-files-volume"},
		} {
			if got := has(c.env, k[0], k[1]); got != c.on {
				t.Errorf("%s renders %s %s = %v, want %v", c.env, k[0], k[1], got, c.on)
			}
		}
		d := map[string]deployEnv{"prod": prodEnv, "dev": devEnv}[c.env]
		env := apiEnv(t, d)
		img, hasImg := env["HUDDLE_FILES_VOLUME_POD_IMAGE"]
		_, hasMax := env["HUDDLE_FILES_VOLUME_POD_MAX"]
		if hasImg != c.on || hasMax != c.on || (c.on && !strings.Contains(img, "@sha256:")) {
			t.Errorf("%s API env: HUDDLE_FILES_VOLUME_POD_IMAGE=%q (set %v), POD_MAX set %v, want set %v and a digest", c.env, img, hasImg, hasMax, c.on)
		}
		if c.on && env["HUDDLE_FILES_VOLUME_POD_MAX"] != "4" {
			t.Errorf("%s HUDDLE_FILES_VOLUME_POD_MAX = %q, want 4 (the platform quota's maxVolumePods)", c.env, env["HUDDLE_FILES_VOLUME_POD_MAX"])
		}
	}
	// The quota: 21 pods without the flag, 25 with it (maxVolumePods 4).
	// Prod has the volume brokers (21 + 4); dev and prod both have the 4 session
	// shell pods (IMM-3410): dev 21 + 4 = 25, prod 21 + 4 + 4 = 29.
	for env, pods := range map[string]string{"dev": "25", "prod": "29"} {
		if !strings.Contains(mustChartManifest(t, env+"/agents-namespace.yaml"), "pods: \""+pods+"\"") {
			t.Errorf("%s agents quota is not %s pods", env, pods)
		}
	}
	// IMM-3467, IMM-3470: dev and prod both run two API replicas (owner
	// decision after the dev soak).
	for env, n := range map[string]string{"dev": "2", "prod": "2"} {
		if !strings.Contains(mustChartManifest(t, env+"/api.yaml"), "replicas: "+n+"\n") {
			t.Errorf("%s api is not on %s replicas", env, n)
		}
	}
	// The two prod values files agree on the flag and the cap.
	read := func(f string) (bool, int) {
		var v struct {
			FilesBroker struct {
				PerVolumePods bool `yaml:"perVolumePods"`
				MaxVolumePods int  `yaml:"maxVolumePods"`
			} `yaml:"filesBroker"`
		}
		if err := yaml.Unmarshal([]byte(mustRead(t, f)), &v); err != nil {
			t.Fatal(err)
		}
		return v.FilesBroker.PerVolumePods, v.FilesBroker.MaxVolumePods
	}
	ap, am := read("charts/huddle/values-prod.yaml")
	pp, pm := read("charts/huddle-platform/values-prod.yaml")
	if !ap || !pp || am != pm || am != 4 {
		t.Errorf("prod filesBroker: app (%v, %d), platform (%v, %d), want both on with maxVolumePods 4", ap, am, pp, pm)
	}
}
