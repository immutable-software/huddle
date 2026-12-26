package huddle

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/andrewmyhre/huddle/harness/runtime"
	"github.com/andrewmyhre/huddle/harness/runtime/kube"
	"github.com/andrewmyhre/huddle/harness/shellpod"
	"github.com/andrewmyhre/huddle/integrations"
	"github.com/andrewmyhre/huddle/volumes"
)

// IMM-3406: admission, the NetworkPolicy shape, the apiserver selector, the
// quota and the flag for the session shell pods (IMM-3396,
// docs/design/session-shell.md section 1). The charts render all of it only
// with sessionShell.enabled; these tests render both charts with it on and
// off, and evaluate the policies against a shell pod and NetworkPolicy built
// the way the design specifies: the driver's own pod and policy for the
// session, turned into a shell. The pod manager (IMM-3405) builds the real
// ones, and sessionShellPod and sessionShellNetpol call it,
// as deploy_volume_broker_test.go calls files/volumepods.

const (
	shellPolicy  = "huddle-go-api-session-shell-pods"
	shellSession = "22222222-3333-4444-8555-666666666666"
	shellPort    = 7681
)

// shellPolicies are the dev platform chart's policies with the flag on.
func shellPolicies(t *testing.T) map[string]*compiled {
	t.Helper()
	ps := loadPoliciesFrom(t, []byte(helmWith(t, "huddle-platform", "sessionShell.enabled=true")))
	for _, n := range []string{shellPolicy, "huddle-go-api-harness-pods", "huddle-go-api-harness-netpols"} {
		if ps[n] == nil {
			t.Fatalf("policy %s missing with the flag on", n)
		}
	}
	return ps
}

// shellSpec is a session launch with every volume a shell shares: the files
// and sessions claims, the session's repository workspace and a read-only
// project volume.
func shellSpec() runtime.Spec {
	s := celSpec()
	s.SessionID = shellSession
	s.RepoWorkspace = &runtime.RepoWorkspace{}
	s.Mounts = []integrations.Mount{{Name: "data", ClaimName: volumes.ExtraClaim(celProject, "data"), Path: "/mnt/data", ReadOnly: true}}
	return s
}

// shellManager is the pod manager (IMM-3405) over the dev deploy's driver.
func shellManager(t *testing.T) *kube.ShellManager {
	t.Helper()
	m, err := kube.NewShellManager(celDriver(t), kube.ShellConfig{
		Image:        deployFixture["HUDDLE_REGISTRY"] + "/huddle-go-shell@sha256:" + celDigestHex,
		APINamespace: devEnv.ns,
		Planner: func(context.Context, shellpod.Request) (kube.ShellPlan, error) {
			return kube.ShellPlan{}, errors.New("not used: the tests call Build")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func shellRequest() shellpod.Request {
	return shellpod.Request{OrgID: "o", ProjectID: celProject, SessionID: shellSession, UserID: "user-1"}
}

func shellPlan() kube.ShellPlan {
	return kube.ShellPlan{Env: map[string]string{"AWS_PROFILE": "ci"}, Spec: shellSpec(), WorkDir: "/repos/huddle"}
}

// sessionShellPod is the pod the manager builds for the session, as admission
// sees it. node pins it to the agent's node (the ReadWriteOnce repos claim);
// empty schedules freely.
func sessionShellPod(t *testing.T, node string) *corev1.Pod {
	t.Helper()
	p, _, _ := shellManager(t).Build(shellPlan(), shellRequest(), node, "token")
	return defaulted(p)
}

// sessionShellNetpol is the manager's NetworkPolicy for the session's shell.
func sessionShellNetpol(t *testing.T) *networkingv1.NetworkPolicy {
	t.Helper()
	_, _, n := shellManager(t).Build(shellPlan(), shellRequest(), "", "token")
	return n
}

// shellHash is the 20 hex of the test shell's name.
var shellHash = strings.TrimPrefix(kube.ShellName(shellSession, "user-1"), "shell-")

func ptrTo[T any](v T) *T { return &v }

// helmWithAll is helmWith with several --set values.
func helmWithAll(t *testing.T, chart string, sets ...string) string {
	t.Helper()
	return helmWith(t, chart, strings.Join(sets, ","))
}

func TestSessionShellPolicyAdmitsTheShellPod(t *testing.T) {
	t.Parallel()
	ps := shellPolicies(t)
	p := ps[shellPolicy]
	mustAllow(t, "shell pod", p.eval(t, "CREATE", celAPIUser, sessionShellPod(t, ""), nil))
	mustAllow(t, "shell pod on the agent's node", p.eval(t, "CREATE", celAPIUser, sessionShellPod(t, "node-a"), nil))
	if a := sessionShellPod(t, "").Spec.Affinity; a == nil || a.NodeAffinity == nil || len(a.NodeAffinity.PreferredDuringSchedulingIgnoredDuringExecution) == 0 {
		t.Error("the fixture carries no preferred node affinity, so the policy's admission of one is untested")
	}
	// The image rule is the harness one: a catalog image by digest passes too.
	cat := sessionShellPod(t, "")
	cat.Spec.Containers[0].Image = deployFixture["HUDDLE_REGISTRY"] + "/huddle-go-harness-toolbox@sha256:" + celDigestHex
	mustAllow(t, "catalog image", p.eval(t, "CREATE", celAPIUser, cat, nil))
	// No declared port, and a smaller request, are fine.
	np := sessionShellPod(t, "")
	np.Spec.Containers[0].Ports = nil
	np.Spec.Containers[0].Resources.Requests[corev1.ResourceCPU] = resource.MustParse("50m")
	np.Spec.Containers[0].Resources.Requests[corev1.ResourceMemory] = resource.MustParse("0.125Gi")
	mustAllow(t, "no port, smaller requests", p.eval(t, "CREATE", celAPIUser, np, nil))

	// Matches only the API's shell pods.
	if v := p.eval(t, "CREATE", "someone-else", sessionShellPod(t, ""), nil); v.matched {
		t.Error("the shell policy matched a requester other than the API")
	}
	if v := p.eval(t, "CREATE", celAPIUser, defaulted(celPod(t)), nil); v.matched {
		t.Error("the shell policy matched a harness pod")
	}
	// The harness policy skips a shell pod and still judges a harness pod.
	hp := ps["huddle-go-api-harness-pods"]
	if v := hp.eval(t, "CREATE", celAPIUser, sessionShellPod(t, ""), nil); v.matched {
		t.Error("the harness policy still matches a shell pod")
	}
	mustAllow(t, "harness pod with the flag on", hp.eval(t, "CREATE", celAPIUser, defaulted(celPod(t)), nil))
	// Without the label the pod is a harness pod to the harness policy, which refuses it.
	un := sessionShellPod(t, "")
	delete(un.Labels, "app.kubernetes.io/component")
	mustRefuse(t, "unlabelled shell pod", hp.eval(t, "CREATE", celAPIUser, un, nil))
	// With the flag off the harness policy has no skip: a shell pod is refused.
	off := loadPoliciesFrom(t, []byte(helmWith(t, "huddle-platform", "sessionShell.enabled=false")))
	if off[shellPolicy] != nil {
		t.Error("the shell policy renders with the flag off")
	}
	mustRefuse(t, "shell pod, flag off", off["huddle-go-api-harness-pods"].eval(t, "CREATE", celAPIUser, sessionShellPod(t, ""), nil))
}

func TestSessionShellPolicyRefusesMutants(t *testing.T) {
	t.Parallel()
	p := shellPolicies(t)[shellPolicy]
	yes, no := true, false
	root := int64(0)
	ctr := func(p *corev1.Pod) *corev1.Container { return &p.Spec.Containers[0] }
	ini := func(p *corev1.Pod) *corev1.Container { return &p.Spec.InitContainers[0] }
	claim := func(name string) func(*corev1.Pod) {
		return func(p *corev1.Pod) {
			p.Spec.Volumes = append(p.Spec.Volumes, corev1.Volume{Name: "x", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: name}}})
		}
	}
	vol := func(p *corev1.Pod, name string) *corev1.Volume {
		for i := range p.Spec.Volumes {
			if p.Spec.Volumes[i].Name == name {
				return &p.Spec.Volumes[i]
			}
		}
		t.Fatalf("no volume %s", name)
		return nil
	}
	mount := func(c *corev1.Container, name string) *corev1.VolumeMount {
		for i := range c.VolumeMounts {
			if c.VolumeMounts[i].Name == name {
				return &c.VolumeMounts[i]
			}
		}
		t.Fatalf("no mount %s", name)
		return nil
	}
	for name, mut := range map[string]func(*corev1.Pod){
		// Identity.
		"wrong name":         func(p *corev1.Pod) { p.Name = "shell-ffffffffffffffffffff" },
		"harness name":       func(p *corev1.Pod) { p.Name = "harness-" + shellHash },
		"short hash":         func(p *corev1.Pod) { p.Labels["huddle-go/shell"] = "0123"; p.Name = "shell-0123" },
		"no shell label":     func(p *corev1.Pod) { delete(p.Labels, "huddle-go/shell") },
		"no session label":   func(p *corev1.Pod) { delete(p.Labels, "huddle-go/session") },
		"bad session label":  func(p *corev1.Pod) { p.Labels["huddle-go/session"] = "not-a-uuid" },
		"bad project label":  func(p *corev1.Pod) { p.Labels["huddle-go/project"] = "not-a-uuid" },
		"launch label":       func(p *corev1.Pod) { p.Labels["huddle-go/launch"] = shellHash },
		"subscription label": func(p *corev1.Pod) { p.Labels["huddle-go/subscription"] = celOther },
		// Image and containers.
		"image other repo":      func(p *corev1.Pod) { ctr(p).Image = "docker.io/library/busybox:1" },
		"image under no prefix": func(p *corev1.Pod) { ctr(p).Image = deployFixture["HUDDLE_REGISTRY"] + "/other@sha256:" + celDigestHex },
		"catalog image by tag":  func(p *corev1.Pod) { ctr(p).Image = deployFixture["HUDDLE_REGISTRY"] + "/huddle-go-harness-toolbox:1" },
		"second container":      func(p *corev1.Pod) { p.Spec.Containers = append(p.Spec.Containers, p.Spec.Containers[0]) },
		"no init container":     func(p *corev1.Pod) { p.Spec.InitContainers = nil },
		"two init containers":   func(p *corev1.Pod) { p.Spec.InitContainers = append(p.Spec.InitContainers, p.Spec.InitContainers[0]) },
		"init renamed":          func(p *corev1.Pod) { ini(p).Name = "harness-cli" },
		"init image by tag":     func(p *corev1.Pod) { ini(p).Image = deployFixture["HUDDLE_REGISTRY"] + "/huddle-go-shell:latest" },
		"init image other repo": func(p *corev1.Pod) {
			ini(p).Image = deployFixture["HUDDLE_REGISTRY"] + "/huddle-go-harness-claude@sha256:" + celDigestHex
		},
		"init mounts files": func(p *corev1.Pod) {
			ini(p).VolumeMounts = append(ini(p).VolumeMounts, corev1.VolumeMount{Name: "files", MountPath: "/w"})
		},
		"init reads the secret":  func(p *corev1.Pod) { ini(p).EnvFrom = []corev1.EnvFromSource{secretEnvFrom(p.Name)} },
		"init env":               func(p *corev1.Pod) { ini(p).Env = []corev1.EnvVar{{Name: "X", Value: "1"}} },
		"init port":              func(p *corev1.Pod) { ini(p).Ports = []corev1.ContainerPort{{ContainerPort: 80}} },
		"init privileged":        func(p *corev1.Pod) { ini(p).SecurityContext.Privileged = &yes },
		"init no limits":         func(p *corev1.Pod) { ini(p).Resources.Limits = nil },
		"init requests too much": func(p *corev1.Pod) { ini(p).Resources.Requests[corev1.ResourceMemory] = resource.MustParse("512Mi") },
		// The command and the shell volume.
		"no command":              func(p *corev1.Pod) { ctr(p).Command = nil },
		"command bash":            func(p *corev1.Pod) { ctr(p).Command = []string{"bash"} },
		"command with an arg":     func(p *corev1.Pod) { ctr(p).Command = []string{"/shell/huddle-shell", "-x"} },
		"args":                    func(p *corev1.Pod) { ctr(p).Args = []string{"-c", "id"} },
		"shell mount writable":    func(p *corev1.Pod) { mount(ctr(p), "shell").ReadOnly = false },
		"shell mounted elsewhere": func(p *corev1.Pod) { mount(ctr(p), "shell").MountPath = "/opt" },
		"shell not mounted": func(p *corev1.Pod) {
			c := ctr(p)
			c.VolumeMounts = c.VolumeMounts[:len(c.VolumeMounts)-1]
		},
		"shell volume a claim": func(p *corev1.Pod) {
			vol(p, "shell").VolumeSource = corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "project-" + celProject + "-files"}}
		},
		"shell emptyDir unbounded": func(p *corev1.Pod) { vol(p, "shell").EmptyDir.SizeLimit = nil },
		"lifecycle hook": func(p *corev1.Pod) {
			ctr(p).Lifecycle = &corev1.Lifecycle{PostStart: &corev1.LifecycleHandler{Exec: &corev1.ExecAction{Command: []string{"sh"}}}}
		},
		"exec probe": func(p *corev1.Pod) {
			ctr(p).LivenessProbe = &corev1.Probe{ProbeHandler: corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: []string{"sh"}}}}
		},
		"other port": func(p *corev1.Pod) { ctr(p).Ports[0].ContainerPort = 22 },
		"host port":  func(p *corev1.Pod) { ctr(p).Ports[0].HostPort = shellPort },
		"udp port":   func(p *corev1.Pod) { ctr(p).Ports[0].Protocol = corev1.ProtocolUDP },
		"two ports":  func(p *corev1.Pod) { ctr(p).Ports = append(ctr(p).Ports, ctr(p).Ports[0]) },
		"block device": func(p *corev1.Pod) {
			ctr(p).VolumeDevices = []corev1.VolumeDevice{{Name: "files", DevicePath: "/dev/x"}}
		},
		// Env and Secrets.
		"no envFrom":      func(p *corev1.Pod) { ctr(p).EnvFrom = nil },
		"another secret":  func(p *corev1.Pod) { ctr(p).EnvFrom = []corev1.EnvFromSource{secretEnvFrom(celOtherLaunch)} },
		"the files token": func(p *corev1.Pod) { ctr(p).EnvFrom = []corev1.EnvFromSource{secretEnvFrom(celFilesToken)} },
		"two envFrom":     func(p *corev1.Pod) { ctr(p).EnvFrom = append(ctr(p).EnvFrom, secretEnvFrom(p.Name)) },
		"envFrom prefix":  func(p *corev1.Pod) { ctr(p).EnvFrom[0].Prefix = "X_" },
		"envFrom configMap": func(p *corev1.Pod) {
			ctr(p).EnvFrom = []corev1.EnvFromSource{{ConfigMapRef: &corev1.ConfigMapEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: p.Name}}}}
		},
		"valueFrom secret": func(p *corev1.Pod) {
			setEnvFrom(p, "HOME", &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: celFilesToken}, Key: "token"}})
		},
		// Pod security.
		"pod runAsNonRoot false": func(p *corev1.Pod) { p.Spec.SecurityContext.RunAsNonRoot = &no },
		"pod uid 0":              func(p *corev1.Pod) { p.Spec.SecurityContext.RunAsUser = &root },
		"pod gid 0":              func(p *corev1.Pod) { p.Spec.SecurityContext.RunAsGroup = &root },
		"pod seccomp unconfined": func(p *corev1.Pod) { p.Spec.SecurityContext.SeccompProfile.Type = corev1.SeccompProfileTypeUnconfined },
		"sysctl": func(p *corev1.Pod) {
			p.Spec.SecurityContext.Sysctls = []corev1.Sysctl{{Name: "net.ipv4.ip_local_port_range", Value: "1024 65535"}}
		},
		"supplemental groups":  func(p *corev1.Pod) { p.Spec.SecurityContext.SupplementalGroups = []int64{0} },
		"host network":         func(p *corev1.Pod) { p.Spec.HostNetwork = true },
		"host pid":             func(p *corev1.Pod) { p.Spec.HostPID = true },
		"host ipc":             func(p *corev1.Pod) { p.Spec.HostIPC = true },
		"shared pid namespace": func(p *corev1.Pod) { p.Spec.ShareProcessNamespace = &yes },
		"service links on":     func(p *corev1.Pod) { p.Spec.EnableServiceLinks = &yes },
		"service links unset":  func(p *corev1.Pod) { p.Spec.EnableServiceLinks = nil },
		"privileged":           func(p *corev1.Pod) { ctr(p).SecurityContext.Privileged = &yes },
		"privilege escalation": func(p *corev1.Pod) { ctr(p).SecurityContext.AllowPrivilegeEscalation = &yes },
		"writable root":        func(p *corev1.Pod) { ctr(p).SecurityContext.ReadOnlyRootFilesystem = &no },
		"container uid 0":      func(p *corev1.Pod) { ctr(p).SecurityContext.RunAsUser = &root },
		"container gid 0":      func(p *corev1.Pod) { ctr(p).SecurityContext.RunAsGroup = &root },
		"capability kept":      func(p *corev1.Pod) { ctr(p).SecurityContext.Capabilities.Drop = nil },
		"capability added": func(p *corev1.Pod) {
			ctr(p).SecurityContext.Capabilities.Add = []corev1.Capability{"NET_ADMIN"}
		},
		// Identity in the cluster.
		"automounted token":       func(p *corev1.Pod) { p.Spec.AutomountServiceAccountToken = &yes },
		"default service account": func(p *corev1.Pod) { p.Spec.ServiceAccountName, p.Spec.DeprecatedServiceAccount = "default", "default" },
		"another project's account": func(p *corev1.Pod) {
			p.Spec.ServiceAccountName, p.Spec.DeprecatedServiceAccount = "proj-"+celOther, "proj-"+celOther
		},
		"the API's account": func(p *corev1.Pod) {
			p.Spec.ServiceAccountName, p.Spec.DeprecatedServiceAccount = "huddle-go-api", "huddle-go-api"
		},
		"no token volume": func(p *corev1.Pod) {
			var vs []corev1.Volume
			for _, v := range p.Spec.Volumes {
				if v.Name != "kube-api-access" {
					vs = append(vs, v)
				}
			}
			p.Spec.Volumes = vs
		},
		"token for a day": func(p *corev1.Pod) {
			for _, s := range vol(p, "kube-api-access").Projected.Sources {
				if s.ServiceAccountToken != nil {
					s.ServiceAccountToken.ExpirationSeconds = ptrTo(int64(86400))
				}
			}
		},
		// Volumes.
		"another project's files":  claim("project-" + celOther + "-files"),
		"another project's volume": claim("project-" + celOther + "-vol-data"),
		"another session's repos":  claim("session-" + celOther + "-repos"),
		"a subscription's auth":    claim("claude-auth-" + celOther),
		"the shared export":        claim(celRootClaim),
		"volume name too long":     claim("project-" + celProject + "-vol-abcdefghijklmnop"),
		"hostPath": func(p *corev1.Pod) {
			p.Spec.Volumes = append(p.Spec.Volumes, corev1.Volume{Name: "h", VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: "/"}}})
		},
		"secret volume": func(p *corev1.Pod) {
			p.Spec.Volumes = append(p.Spec.Volumes, corev1.Volume{Name: "s", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: celFilesToken}}})
		},
		"unbounded emptyDir": func(p *corev1.Pod) {
			p.Spec.Volumes = append(p.Spec.Volumes, corev1.Volume{Name: "scratch", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}})
		},
		"read-only claim mounted writable": func(p *corev1.Pod) { mount(ctr(p), "vol-data").ReadOnly = false },
		"subPath":                          func(p *corev1.Pod) { mount(ctr(p), "files").SubPath = "other" },
		"subPathExpr":                      func(p *corev1.Pod) { mount(ctr(p), "files").SubPathExpr = "$(POD_NAME)" },
		// Resources.
		"no limits":           func(p *corev1.Pod) { ctr(p).Resources.Limits = nil },
		"no cpu limit":        func(p *corev1.Pod) { delete(ctr(p).Resources.Limits, corev1.ResourceCPU) },
		"no requests":         func(p *corev1.Pod) { ctr(p).Resources.Requests = nil },
		"cpu request 250m":    func(p *corev1.Pod) { ctr(p).Resources.Requests[corev1.ResourceCPU] = resource.MustParse("250m") },
		"memory request 3Gi":  func(p *corev1.Pod) { ctr(p).Resources.Requests[corev1.ResourceMemory] = resource.MustParse("3Gi") },
		"memory request 257M": func(p *corev1.Pod) { ctr(p).Resources.Requests[corev1.ResourceMemory] = resource.MustParse("257Mi") },
		// Placement.
		"node name":     func(p *corev1.Pod) { p.Spec.NodeName = "n1" },
		"node selector": func(p *corev1.Pod) { p.Spec.NodeSelector = map[string]string{"a": "b"} },
		"pod affinity":  func(p *corev1.Pod) { p.Spec.Affinity.PodAffinity = &corev1.PodAffinity{} },
		"affinity on another key": func(p *corev1.Pod) {
			p.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution = &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{{
				MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "disk", Operator: corev1.NodeSelectorOpIn, Values: []string{"ssd"}}}}}}
		},
		"affinity on two nodes": func(p *corev1.Pod) {
			p.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution = &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{{
				MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "kubernetes.io/hostname", Operator: corev1.NodeSelectorOpIn, Values: []string{"a", "b"}}}}}}
		},
		"affinity NotIn": func(p *corev1.Pod) {
			p.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution = &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{{
				MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "kubernetes.io/hostname", Operator: corev1.NodeSelectorOpNotIn, Values: []string{"a"}}}}}}
		},
		"toleration": func(p *corev1.Pod) {
			p.Spec.Tolerations = append(p.Spec.Tolerations, corev1.Toleration{Key: "dedicated", Operator: corev1.TolerationOpExists})
		},
		"priority class": func(p *corev1.Pod) { p.Spec.PriorityClassName = "system-node-critical" },
		"runtime class":  func(p *corev1.Pod) { p.Spec.RuntimeClassName = ptrTo("kata") },
		"scheduler":      func(p *corev1.Pod) { p.Spec.SchedulerName = "other" },
	} {
		pod := sessionShellPod(t, "node-a")
		mut(pod)
		mustRefuse(t, name, p.eval(t, "CREATE", celAPIUser, pod, nil))
	}
}

func TestSessionShellNetpolIsAdmittedOnlyWithTheFlag(t *testing.T) {
	t.Parallel()
	np := shellPolicies(t)["huddle-go-api-harness-netpols"]
	mustAllow(t, "shell policy", np.eval(t, "CREATE", celAPIUser, sessionShellNetpol(t), nil))
	mustAllow(t, "shell policy update", np.eval(t, "UPDATE", celAPIUser, sessionShellNetpol(t), sessionShellNetpol(t)))
	mustAllow(t, "shell policy delete", np.eval(t, "DELETE", celAPIUser, nil, sessionShellNetpol(t)))
	// The driver's harness policies are judged as before.
	mustAllow(t, "harness policy, flag on", np.eval(t, "CREATE", celAPIUser, celNetpol(t), nil))
	mustAllow(t, "harness policy update, flag on", np.eval(t, "UPDATE", celAPIUser, celNetpol(t), celNetpol(t)))
	withIngress := celNetpol(t)
	withIngress.Spec.Ingress = sessionShellNetpol(t).Spec.Ingress
	mustRefuse(t, "harness policy with the shell's ingress", np.eval(t, "CREATE", celAPIUser, withIngress, nil))

	tcp, udp := corev1.ProtocolTCP, corev1.ProtocolUDP
	ing := func(n *networkingv1.NetworkPolicy) *networkingv1.NetworkPolicyIngressRule { return &n.Spec.Ingress[0] }
	for name, mut := range map[string]func(*networkingv1.NetworkPolicy){
		"no ingress":        func(n *networkingv1.NetworkPolicy) { n.Spec.Ingress = nil },
		"two ingress rules": func(n *networkingv1.NetworkPolicy) { n.Spec.Ingress = append(n.Spec.Ingress, n.Spec.Ingress[0]) },
		"from anywhere":     func(n *networkingv1.NetworkPolicy) { ing(n).From = nil },
		"two peers":         func(n *networkingv1.NetworkPolicy) { ing(n).From = append(ing(n).From, ing(n).From[0]) },
		"another namespace": func(n *networkingv1.NetworkPolicy) {
			ing(n).From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] = "huddle-go-agents"
		},
		"any namespace": func(n *networkingv1.NetworkPolicy) { ing(n).From[0].NamespaceSelector = nil },
		"another pod": func(n *networkingv1.NetworkPolicy) {
			ing(n).From[0].PodSelector.MatchLabels["app.kubernetes.io/name"] = "huddle-go-ui"
		},
		"any pod":         func(n *networkingv1.NetworkPolicy) { ing(n).From[0].PodSelector = nil },
		"extra pod label": func(n *networkingv1.NetworkPolicy) { ing(n).From[0].PodSelector.MatchLabels["x"] = "y" },
		"pod expressions": func(n *networkingv1.NetworkPolicy) {
			ing(n).From[0].PodSelector.MatchExpressions = []metav1.LabelSelectorRequirement{{Key: "x", Operator: "Exists"}}
		},
		"ipBlock source": func(n *networkingv1.NetworkPolicy) {
			ing(n).From = []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "0.0.0.0/0"}}}
		},
		"every port":   func(n *networkingv1.NetworkPolicy) { ing(n).Ports = nil },
		"other port":   func(n *networkingv1.NetworkPolicy) { ing(n).Ports[0].Port = ptrTo(intstr.FromInt32(22)) },
		"named port":   func(n *networkingv1.NetworkPolicy) { ing(n).Ports[0].Port = ptrTo(intstr.FromString("pty")) },
		"udp":          func(n *networkingv1.NetworkPolicy) { ing(n).Ports[0].Protocol = &udp },
		"a port range": func(n *networkingv1.NetworkPolicy) { ing(n).Ports[0].EndPort = ptrTo(int32(7700)) },
		"two ports": func(n *networkingv1.NetworkPolicy) {
			ing(n).Ports = append(ing(n).Ports, networkingv1.NetworkPolicyPort{Protocol: &tcp, Port: ptrTo(intstr.FromInt32(22))})
		},
		"selects by launch": func(n *networkingv1.NetworkPolicy) {
			n.Spec.PodSelector.MatchLabels = map[string]string{"huddle-go/launch": shellHash}
		},
		"selects two labels": func(n *networkingv1.NetworkPolicy) { n.Spec.PodSelector.MatchLabels["huddle-go/project"] = celProject },
		"selects every pod":  func(n *networkingv1.NetworkPolicy) { n.Spec.PodSelector.MatchLabels = nil },
		"name mismatch":      func(n *networkingv1.NetworkPolicy) { n.Name = "shell-ffffffffffffffffffff" },
		"harness name":       func(n *networkingv1.NetworkPolicy) { n.Name = "harness-" + shellHash },
		"other component":    func(n *networkingv1.NetworkPolicy) { n.Labels["app.kubernetes.io/component"] = "volume-broker" },
		"no egress type": func(n *networkingv1.NetworkPolicy) {
			n.Spec.PolicyTypes = []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}
		},
		"egress to a private host": func(n *networkingv1.NetworkPolicy) {
			n.Spec.Egress = append(n.Spec.Egress, networkingv1.NetworkPolicyEgressRule{
				To:    []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "10.0.0.5/32"}}},
				Ports: []networkingv1.NetworkPolicyPort{{Protocol: &tcp, Port: ptrTo(intstr.FromInt32(22))}}})
		},
	} {
		n := sessionShellNetpol(t)
		mut(n)
		mustRefuse(t, name, np.eval(t, "CREATE", celAPIUser, n, nil))
	}
	// An update may not move a policy between harness and shell.
	mustRefuse(t, "harness updated into a shell", np.eval(t, "UPDATE", celAPIUser, sessionShellNetpol(t), celNetpol(t)))
	mustRefuse(t, "shell updated into a harness", np.eval(t, "UPDATE", celAPIUser, celNetpol(t), sessionShellNetpol(t)))
	other := sessionShellNetpol(t)
	other.Labels["app.kubernetes.io/component"] = "files-broker"
	mustRefuse(t, "another policy deleted", np.eval(t, "DELETE", celAPIUser, nil, other))

	// With the flag off a shell policy is refused outright.
	off := loadPoliciesFrom(t, []byte(helmWith(t, "huddle-platform", "sessionShell.enabled=false")))["huddle-go-api-harness-netpols"]
	mustRefuse(t, "shell policy, flag off", off.eval(t, "CREATE", celAPIUser, sessionShellNetpol(t), nil))
	mustRefuse(t, "shell policy delete, flag off", off.eval(t, "DELETE", celAPIUser, nil, sessionShellNetpol(t)))
}

// The shell's ingress names the API's real pods: the label the api Deployment
// carries and its namespace.
func TestSessionShellIngressNamesTheAPIPods(t *testing.T) {
	t.Parallel()
	dep := envObj(t, "dev", "Deployment", devEnv.ns, "huddle-go-api")
	labels, _, _ := podLabelsAndPorts(dep)
	if labels["app.kubernetes.io/name"] != "huddle-go-api" {
		t.Errorf("api pod labels %v lack app.kubernetes.io/name=huddle-go-api, which the shell ingress rule names", labels)
	}
}

func TestSessionShellObjectsAreRenderedOnlyWithTheFlag(t *testing.T) {
	t.Parallel()
	off := helmWith(t, "huddle-platform", "sessionShell.enabled=false")
	for _, s := range []string{"session-shell", "huddle-go-shell", "isShell"} {
		if strings.Contains(off, s) {
			t.Errorf("platform chart with the flag off renders %q", s)
		}
	}
	for _, s := range []string{`pods: "21"`, "requests.cpu: 5050m", "requests.memory: 102464Mi"} {
		if !strings.Contains(off, s) {
			t.Errorf("quota with the flag off lacks %q (unchanged)", s)
		}
	}
	on := helmWith(t, "huddle-platform", "sessionShell.enabled=true")
	for _, s := range []string{
		"name: huddle-go-api-session-shell-pods", "policyName: huddle-go-api-session-shell-pods", "not-a-session-shell", "name: isShell",
		`pods: "25"`, "requests.cpu: 5450m", "requests.memory: 103488Mi",
		"r.ports[0].port == 7681",
	} {
		if !strings.Contains(on, s) {
			t.Errorf("platform chart with the flag on lacks %q", s)
		}
	}
	if strings.Count(off, "kind: Role\n") != strings.Count(on, "kind: Role\n") || strings.Count(off, "kind: ClusterRole\n") != strings.Count(on, "kind: ClusterRole\n") {
		t.Error("the flag must not add RBAC: the API's Role already covers pods, secrets and networkpolicies")
	}
	// The cap moves the quota: 4 shells by default, 6 here.
	six := helmWithAll(t, "huddle-platform", "sessionShell.enabled=true", "sessionShell.maxShells=6")
	for _, s := range []string{`pods: "27"`, "requests.cpu: 5650m", "requests.memory: 104000Mi"} {
		if !strings.Contains(six, s) {
			t.Errorf("quota with maxShells 6 lacks %q", s)
		}
	}
	// Both features on add up.
	both := helmWithAll(t, "huddle-platform", "sessionShell.enabled=true", "filesBroker.perVolumePods=true")
	for _, s := range []string{`pods: "29"`, "requests.cpu: 5650m", "requests.memory: 103744Mi", "not-a-session-shell", "not-a-volume-broker"} {
		if !strings.Contains(both, s) {
			t.Errorf("platform chart with both flags lacks %q", s)
		}
	}

	app := helmWith(t, "huddle", "sessionShell.enabled=false")
	if strings.Contains(app, "HUDDLE_SHELL_MAX") {
		t.Error("app chart with the flag off renders HUDDLE_SHELL_MAX")
	}
	app = helmWith(t, "huddle", "sessionShell.enabled=true")
	if !strings.Contains(app, `HUDDLE_SHELL_MAX, value: "4"`) {
		t.Error("app chart with the flag on lacks HUDDLE_SHELL_MAX 4")
	}
}

// The apiserver CiliumNetworkPolicy selects the shell pods too with the flag
// on, and only harness pods with it off (pinned exactly elsewhere).
func TestSessionShellReachesTheAPIServer(t *testing.T) {
	t.Parallel()
	cnp := func(out string) map[string]any {
		dec := yaml.NewDecoder(strings.NewReader(out))
		for {
			var o map[string]any
			if err := dec.Decode(&o); err != nil {
				t.Fatal("no CiliumNetworkPolicy rendered")
			}
			if o["kind"] == "CiliumNetworkPolicy" {
				return o
			}
		}
	}
	on := cnp(helmWith(t, "huddle-platform", "sessionShell.enabled=true"))
	if got := fmt.Sprint(nested(on, "spec", "endpointSelector")); got != "map[matchExpressions:[map[key:app.kubernetes.io/component operator:In values:[harness session-shell]]]]" {
		t.Errorf("flag on: endpointSelector = %s", got)
	}
	off := cnp(helmWith(t, "huddle-platform", "sessionShell.enabled=false"))
	if got := fmt.Sprint(nested(off, "spec", "endpointSelector")); got != "map[matchLabels:map[app.kubernetes.io/component:harness]]" {
		t.Errorf("flag off: endpointSelector = %s", got)
	}
	// The shell pod carries the label the selector names.
	if sessionShellPod(t, "").Labels["app.kubernetes.io/component"] != "session-shell" {
		t.Error("the shell pod is not labelled component=session-shell")
	}
}

// IMM-3467: the shell is replica-safe, so two replicas render with the flag
// on. The guard mechanism stays: a flag listed in api.replicaUnsafeFlags
// refuses more than one replica with the shared message.
func TestSessionShellAllowsTwoAPIReplicas(t *testing.T) {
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
	if out, err := run("sessionShell.enabled=true", "api.replicas=2"); err != nil {
		t.Errorf("two replicas with the shell on refused: %v %s", err, out)
	}
	if out, err := run("sessionShell.enabled=true", "api.replicas=1", "sessionShell.maxShells=3"); err != nil || !strings.Contains(out, `HUDDLE_SHELL_MAX, value: "3"`) {
		t.Errorf("one replica with the flag on: %v, max not rendered", err)
	}
	// A flag added to the unsafe list fails the render with more than one replica.
	const list = "api.replicaUnsafeFlags={sessionShell.enabled}"
	if out, err := run(list, "sessionShell.enabled=true", "api.replicas=2"); err == nil || !strings.Contains(out, "sessionShell.enabled needs a single API replica") {
		t.Errorf("a listed flag with two replicas rendered (err %v): %s", err, out)
	}
	if out, err := run(list, "sessionShell.enabled=true", "api.replicas=1"); err != nil {
		t.Errorf("a listed flag with one replica refused: %v %s", err, out)
	}
	if out, err := run(list, "sessionShell.enabled=false", "api.replicas=2"); err != nil {
		t.Errorf("a listed flag that is off refused: %v %s", err, out)
	}
}

// The flag is on in dev (IMM-3410) and in prod (owner, 2026-12-26), in both charts, and the
// two charts agree on it and on the cap: each chart's values.yaml under each env's
// values file, and what the charts render (the platform's policy exactly when
// the API gets HUDDLE_SHELL_MAX).
func TestSessionShellIsOnInDevAndProdAndEqualInBothCharts(t *testing.T) {
	t.Parallel()
	type shellValues struct {
		SessionShell struct {
			Enabled   *bool `yaml:"enabled"`
			MaxShells *int  `yaml:"maxShells"`
		} `yaml:"sessionShell"`
	}
	read := func(chart, env string) (bool, int) {
		var on bool
		var max int
		for _, f := range []string{"charts/" + chart + "/values.yaml", "charts/" + chart + "/values-" + env + ".yaml"} {
			var v shellValues
			if err := yaml.Unmarshal([]byte(mustRead(t, f)), &v); err != nil {
				t.Fatal(err)
			}
			if v.SessionShell.Enabled != nil {
				on = *v.SessionShell.Enabled
			}
			if v.SessionShell.MaxShells != nil {
				max = *v.SessionShell.MaxShells
			}
		}
		return on, max
	}
	for _, env := range []string{"dev", "prod"} {
		wantOn := true
		ao, am := read("huddle", env)
		po, pm := read("huddle-platform", env)
		if ao != wantOn || po != wantOn {
			t.Errorf("%s: sessionShell.enabled is app %v, platform %v; want %v in both", env, ao, po, wantOn)
		}
		if ao != po || am != pm || am != 4 {
			t.Errorf("%s: sessionShell app (%v, %d), platform (%v, %d), want equal with maxShells 4", env, ao, am, po, pm)
		}
		objs, err := envObjects(env)
		if err != nil {
			t.Fatal(err)
		}
		policy := false
		for _, o := range objs {
			md, _ := o["metadata"].(map[string]any)
			if name, _ := md["name"].(string); o["kind"] == "ValidatingAdmissionPolicy" && strings.HasSuffix(name, "-session-shell-pods") {
				policy = true
			}
		}
		_, apiMax := apiEnv(t, map[string]deployEnv{"dev": devEnv, "prod": prodEnv}[env])["HUDDLE_SHELL_MAX"]
		if policy != wantOn || apiMax != wantOn {
			t.Errorf("%s renders the shell policy %v and HUDDLE_SHELL_MAX %v; want both %v", env, policy, apiMax, wantOn)
		}
	}
}

// The inventory: dev (flag on since IMM-3410) holds exactly sessionShellItems
// beyond the flag-off render ("devshelloff"), and every one is in the
// inventory, so an object added under the flag is pinned by a test.
func TestSessionShellInventory(t *testing.T) {
	t.Parallel()
	dev, err := envObjects("devshelloff")
	if err != nil {
		t.Fatal(err)
	}
	on, err := envObjects("dev")
	if err != nil {
		t.Fatal(err)
	}
	base := map[string]bool{}
	for _, o := range dev {
		base[appKey(o)] = true
	}
	sel, err := chartSelect("dev", "session-shell.yaml")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{}
	for _, o := range sel {
		want[appKey(o)] = true
	}
	for _, o := range on {
		if k := appKey(o); !base[k] && !want[k] {
			t.Errorf("dev renders %s, which neither the flag-off render nor sessionShellItems holds", k)
		}
	}
	for k := range want {
		if base[k] {
			t.Errorf("%s is in sessionShellItems but dev renders it with the flag off (devshelloff)", k)
		}
	}
	if len(want) != len(sessionShellItems) || len(want) != 2 {
		t.Errorf("sessionShellItems selects %d objects, want the policy and its binding", len(want))
	}
}

// IMM-3410: the browser's WebSocket to the shell reaches the API through the
// ingress with timeouts long enough to hold it and no buffering, on its one
// anchored path only, and through the UI nginx with the upgrade headers.
const shellWSPath = "/api/v1/projects/[^/]+/sessions/[^/]+/shell$"

func TestSessionShellIngressAllowsLongWebSockets(t *testing.T) {
	for _, env := range []string{"dev", "prod"} {
		sel, err := chartSelect(env, "ingress-shell.yaml")
		if err != nil || len(sel) != 1 {
			t.Fatalf("%s: %v (%d objects)", env, err, len(sel))
		}
		md, _ := sel[0]["metadata"].(map[string]any)
		ann, _ := md["annotations"].(map[string]any)
		for k, want := range map[string]string{
			"nginx.ingress.kubernetes.io/use-regex":               "true",
			"nginx.ingress.kubernetes.io/proxy-read-timeout":      "3600",
			"nginx.ingress.kubernetes.io/proxy-send-timeout":      "3600",
			"nginx.ingress.kubernetes.io/proxy-buffering":         "off",
			"nginx.ingress.kubernetes.io/proxy-request-buffering": "off",
		} {
			if got := fmt.Sprint(ann[k]); got != want {
				t.Errorf("%s: annotation %s = %q, want %q", env, k, got, want)
			}
		}
		rules := fmt.Sprint(nested(sel[0], "spec", "rules"))
		if strings.Count(rules, "path:") != 1 || !strings.Contains(rules, "path:"+shellWSPath) {
			t.Errorf("%s: shell ingress rules = %s, want exactly the anchored shell path", env, rules)
		}
		// The main ingress keeps its default timeouts: the long ones are for
		// this path only.
		main, err := chartSelect(env, "ingress.yaml")
		if err != nil {
			t.Fatal(err)
		}
		mmd, _ := main[0]["metadata"].(map[string]any)
		if a, _ := mmd["annotations"].(map[string]any); a["nginx.ingress.kubernetes.io/proxy-read-timeout"] != nil {
			t.Errorf("%s: the main ingress carries a read timeout", env)
		}
	}
}

func TestUINginxPassesTheShellWebSocket(t *testing.T) {
	conf := readFile(t, "deploy/ui-nginx.conf")
	_, rest, ok := strings.Cut(conf, "location ~ ^/api/v1/projects/[^/]+/sessions/[^/]+/shell$ {")
	if !ok {
		t.Fatal("ui-nginx.conf has no location for the shell path")
	}
	body, _, _ := strings.Cut(rest, "\n    }")
	for _, want := range []string{
		"proxy_http_version 1.1;",
		"proxy_set_header Upgrade $http_upgrade;",
		`proxy_set_header Connection "upgrade";`,
		"proxy_read_timeout 3600s;",
		"proxy_send_timeout 3600s;",
		"proxy_buffering off;",
		"proxy_request_buffering off;",
		"include /etc/nginx/ui-security-headers.conf;",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("shell location lacks %q", want)
		}
	}
	if strings.Contains(body, "proxy_pass http://huddle-go-ui") || !strings.Contains(body, "proxy_pass http://huddle-go-api:8080;") {
		t.Error("the shell location must proxy to the API")
	}
}
