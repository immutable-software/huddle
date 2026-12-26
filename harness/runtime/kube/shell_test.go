package kube

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	hr "github.com/andrewmyhre/huddle/harness/runtime"
	"github.com/andrewmyhre/huddle/harness/shellpod"
)

const (
	shSession  = "22222222-3333-4444-8555-666666666666"
	shSession2 = "33333333-3333-4444-8555-666666666666"
	shShellImg = "192.168.77.10:30500/huddle-go-shell@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

type shellRig struct {
	m     *ShellManager
	cs    *fake.Clientset
	d     *Driver
	plans atomic.Int32
	now   atomic.Int64 // unix nanoseconds
	cfg   ShellConfig
}

func (r *shellRig) at() time.Time { return time.Unix(0, r.now.Load()) }

// newShellRig is a manager over a fake cluster whose pods are ready (with an
// IP) the moment they are created.
func newShellRig(t *testing.T, mut func(*ShellConfig)) *shellRig {
	t.Helper()
	d, cs, _ := newDriver(t)
	return rigOn(t, d, cs, mut)
}

func rigOn(t *testing.T, d *Driver, cs *fake.Clientset, mut func(*ShellConfig)) *shellRig {
	t.Helper()
	r := &shellRig{cs: cs, d: d}
	r.now.Store(time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC).UnixNano())
	cs.PrependReactor("create", "pods", func(a k8stesting.Action) (bool, runtime.Object, error) {
		p := a.(k8stesting.CreateAction).GetObject().(*corev1.Pod)
		p.Status = corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.1.2.3", Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}
		return false, nil, nil
	})
	r.cfg = ShellConfig{
		Image:        shShellImg,
		APINamespace: "huddle-go-dev",
		Poll:         time.Millisecond, ReadyTimeout: time.Second,
		Now: r.at,
		Planner: func(_ context.Context, req shellpod.Request) (ShellPlan, error) {
			r.plans.Add(1)
			s := spec()
			s.SessionID = req.SessionID
			s.ProjectID = req.ProjectID
			s.Env = map[string]string{"AWS_PROFILE": "ci", "HOME": "/root", "HUDDLE_SHELL_TOKEN": "forged"}
			return ShellPlan{Env: s.Env, Spec: s}, nil
		},
	}
	if mut != nil {
		mut(&r.cfg)
	}
	m, err := NewShellManager(d, r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	r.m = m
	return r
}

func shReq(user string) shellpod.Request {
	return shellpod.Request{OrgID: "o", ProjectID: project, SessionID: shSession, UserID: user}
}

func podNames(t *testing.T, cs *fake.Clientset) []string {
	t.Helper()
	l, err := cs.CoreV1().Pods(ns).List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, p := range l.Items {
		out = append(out, p.Name)
	}
	return out
}

func TestShellBuildShape(t *testing.T) {
	r := newShellRig(t, nil)
	req := shReq("user-1")
	s := spec()
	s.SessionID = shSession
	s.Env = map[string]string{"AWS_PROFILE": "ci", "HOME": "/root", "HUDDLE_SHELL_TOKEN": "forged", "HUDDLE_SHELL_DIR": "/x"}
	pod, sec, np := r.m.Build(ShellPlan{Env: s.Env, Spec: s, WorkDir: "/repos/huddle"}, req, "node-a", "tok")
	name := ShellName(shSession, "user-1")
	if pod.Name != name || sec.Name != name || np.Name != name || len(name) != len("shell-")+20 {
		t.Fatalf("names %s %s %s", pod.Name, sec.Name, np.Name)
	}
	if pod.Labels[ComponentLabel] != ShellComponentValue || pod.Labels[SessionLabel] != shSession || pod.Labels[ShellLabel] != name[len("shell-"):] || pod.Labels[LaunchLabel] != "" {
		t.Errorf("labels %v", pod.Labels)
	}
	c := pod.Spec.Containers[0]
	if len(pod.Spec.Containers) != 1 || c.Name != "shell" || len(c.Command) != 1 || c.Command[0] != "/shell/huddle-shell" || c.WorkingDir != "/repos/huddle" {
		t.Errorf("container %+v", c)
	}
	if len(c.EnvFrom) != 1 || c.EnvFrom[0].SecretRef.Name != name {
		t.Errorf("envFrom %+v", c.EnvFrom)
	}
	for _, e := range c.Env {
		if e.ValueFrom != nil || e.Name == "HUDDLE_HUB_ADDR" || e.Name == "HUDDLE_LAUNCH_ID" {
			t.Errorf("env %+v", e)
		}
	}
	if len(pod.Spec.InitContainers) != 1 || pod.Spec.InitContainers[0].Name != "shell-server" || pod.Spec.InitContainers[0].Image != shShellImg {
		t.Errorf("init %+v", pod.Spec.InitContainers)
	}
	if got := c.Resources.Requests.Cpu().String(); got != "100m" {
		t.Errorf("cpu request %s", got)
	}
	if got := c.Resources.Requests.Memory().String(); got != "256Mi" {
		t.Errorf("memory request %s", got)
	}
	var shellRO bool
	for _, m := range c.VolumeMounts {
		if m.Name == "shell" && m.MountPath == "/shell" && m.ReadOnly {
			shellRO = true
		}
	}
	if !shellRO {
		t.Error("the shell volume is not mounted read-only at /shell")
	}
	if pod.Spec.ServiceAccountName != "proj-"+project || *pod.Spec.AutomountServiceAccountToken {
		t.Errorf("service account %q automount %v", pod.Spec.ServiceAccountName, *pod.Spec.AutomountServiceAccountToken)
	}
	sc := c.SecurityContext
	if !*sc.RunAsNonRoot || *sc.RunAsUser != UID || *sc.AllowPrivilegeEscalation || !*sc.ReadOnlyRootFilesystem {
		t.Errorf("security context %+v", sc)
	}
	for _, v := range pod.Spec.Volumes {
		if v.PersistentVolumeClaim != nil && len(v.PersistentVolumeClaim.ClaimName) > 12 && v.PersistentVolumeClaim.ClaimName[:12] == "claude-auth-" {
			t.Errorf("shell mounts a subscription claim %s", v.PersistentVolumeClaim.ClaimName)
		}
	}
	if nodeOfPod(pod) != "node-a" {
		t.Errorf("node %q", nodeOfPod(pod))
	}
	if pod2, _, _ := r.m.Build(ShellPlan{Env: s.Env, Spec: s}, req, "", "tok"); nodeOfPod(pod2) != "" {
		t.Error("an unpinned shell has a required node")
	}
	if pod.Annotations[ShellUserAnnotation] != "user-1" {
		t.Errorf("annotations %v", pod.Annotations)
	}
	if string(sec.Data["AWS_PROFILE"]) != "ci" || string(sec.Data["HUDDLE_SHELL_TOKEN"]) != "tok" || sec.Data["HOME"] != nil || sec.Data["HUDDLE_SHELL_DIR"] != nil || sec.Immutable == nil || !*sec.Immutable {
		t.Errorf("secret keys: %d", len(sec.Data))
	}
	if np.Spec.PodSelector.MatchLabels[ShellLabel] != name[len("shell-"):] || len(np.Spec.Ingress) != 1 ||
		np.Spec.Ingress[0].From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "huddle-go-dev" ||
		np.Spec.Ingress[0].Ports[0].Port.IntValue() != 7681 {
		t.Errorf("network policy %+v", np.Spec)
	}
}

func TestShellEnsureCreatesAndReuses(t *testing.T) {
	r := newShellRig(t, nil)
	ctx := context.Background()
	ep, err := r.m.Ensure(ctx, shReq("u1"))
	if err != nil {
		t.Fatal(err)
	}
	if ep.URL != "ws://10.1.2.3:7681/shell" || len(ep.Token) != 64 {
		t.Fatalf("endpoint %+v", ep)
	}
	name := ShellName(shSession, "u1")
	if _, err := r.cs.CoreV1().Secrets(ns).Get(ctx, name, metav1.GetOptions{}); err != nil {
		t.Errorf("secret: %v", err)
	}
	if _, err := r.cs.NetworkingV1().NetworkPolicies(ns).Get(ctx, name, metav1.GetOptions{}); err != nil {
		t.Errorf("network policy: %v", err)
	}
	if _, err := r.cs.CoreV1().ServiceAccounts(ns).Get(ctx, "proj-"+project, metav1.GetOptions{}); err != nil {
		t.Errorf("service account: %v", err)
	}
	ep2, err := r.m.Ensure(ctx, shReq("u1"))
	if err != nil || ep2 != ep || r.plans.Load() != 1 {
		t.Errorf("second ensure %+v %v, plans %d", ep2, err, r.plans.Load())
	}
	// Another person gets their own pod.
	if _, err := r.m.Ensure(ctx, shReq("u2")); err != nil {
		t.Fatal(err)
	}
	if n := len(podNames(t, r.cs)); n != 2 {
		t.Errorf("%d pods", n)
	}
}

func TestShellEnsurePinsToTheAgentsNode(t *testing.T) {
	r := newShellRig(t, nil)
	ctx := context.Background()
	agent := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "harness-x", Namespace: ns, Labels: map[string]string{
			PartOfLabel: PartOfValue, ComponentLabel: ComponentValue, SessionLabel: shSession}},
		Spec:   corev1.PodSpec{NodeName: "node-b"},
		Status: corev1.PodStatus{Phase: corev1.PodRunning},
	}
	if _, err := r.cs.CoreV1().Pods(ns).Create(ctx, agent, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.Ensure(ctx, shReq("u1")); err != nil {
		t.Fatal(err)
	}
	p, _ := r.cs.CoreV1().Pods(ns).Get(ctx, ShellName(shSession, "u1"), metav1.GetOptions{})
	if nodeOfPod(p) != "node-b" {
		t.Errorf("shell node %q", nodeOfPod(p))
	}
}

func TestShellCaps(t *testing.T) {
	r := newShellRig(t, func(c *ShellConfig) { c.Max, c.MaxPerUser, c.MaxPerProject = 3, 2, 2 })
	ctx := context.Background()
	busy := func(req shellpod.Request, why string) {
		t.Helper()
		before := len(podNames(t, r.cs))
		_, err := r.m.Ensure(ctx, req)
		var se *ShellError
		if !errors.Is(err, ErrShellBusy) || !errors.As(err, &se) || se.Reason == "" {
			t.Fatalf("%s: %v", why, err)
		}
		if len(podNames(t, r.cs)) != before {
			t.Errorf("%s: a pod was created", why)
		}
	}
	other := func(user, sess, proj string) shellpod.Request {
		return shellpod.Request{ProjectID: proj, SessionID: sess, UserID: user}
	}
	for _, req := range []shellpod.Request{shReq("u1"), other("u1", shSession2, project)} {
		if _, err := r.m.Ensure(ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	busy(other("u1", "44444444-3333-4444-8555-666666666666", project), "per user")
	busy(other("u2", "55555555-3333-4444-8555-666666666666", project), "per project")
	otherProject := "1b6c2a1e-6c8f-4a52-9a43-3f1d2e7c9b10"
	if _, err := r.m.Ensure(ctx, other("u2", "66666666-3333-4444-8555-666666666666", otherProject)); err != nil {
		t.Fatal(err)
	}
	busy(other("u3", "77777777-3333-4444-8555-666666666666", otherProject), "global")
	// A shell that is already there is not refused when the cap is full.
	if _, err := r.m.Ensure(ctx, shReq("u1")); err != nil {
		t.Errorf("existing shell at the cap: %v", err)
	}
	// Closing one frees a slot.
	if err := r.m.Close(ctx, shSession); err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.Ensure(ctx, other("u3", "77777777-3333-4444-8555-666666666666", otherProject)); err != nil {
		t.Errorf("after close: %v", err)
	}
}

func TestShellAdoptAfterRestart(t *testing.T) {
	r := newShellRig(t, nil)
	ctx := context.Background()
	ep, err := r.m.Ensure(ctx, shReq("u1"))
	if err != nil {
		t.Fatal(err)
	}
	// A new API process over the same cluster: nothing to adopt, the pod list
	// is the state (IMM-3459).
	r2 := rigOn(t, r.d, r.cs, func(c *ShellConfig) { c.Max, c.MaxPerUser = 1, 1 })
	// The existing shell counts against the caps.
	if _, err := r2.m.Ensure(ctx, shellpod.Request{ProjectID: project, SessionID: shSession2, UserID: "u1"}); !errors.Is(err, ErrShellBusy) {
		t.Fatalf("adopted shell not counted: %v", err)
	}
	// The same person reattaches to the same pod and token: nothing new is made.
	ep2, err := r2.m.Ensure(ctx, shReq("u1"))
	if err != nil || ep2 != ep {
		t.Fatalf("re-adopt %+v %v, want %+v", ep2, err, ep)
	}
	if n := len(podNames(t, r.cs)); n != 1 {
		t.Errorf("%d pods", n)
	}
	// With no adopt call, an Ensure still adopts the pod it finds.
	r3 := rigOn(t, r.d, r.cs, nil)
	ep3, err := r3.m.Ensure(ctx, shReq("u1"))
	if err != nil || ep3 != ep || len(podNames(t, r.cs)) != 1 {
		t.Errorf("ensure without adopt %+v %v", ep3, err)
	}
}

func TestShellReplacesAPodThatDiffers(t *testing.T) {
	r := newShellRig(t, nil)
	ctx := context.Background()
	if _, err := r.m.Ensure(ctx, shReq("u1")); err != nil {
		t.Fatal(err)
	}
	r2 := rigOn(t, r.d, r.cs, func(c *ShellConfig) {
		c.Image = "192.168.77.10:30500/huddle-go-shell@sha256:ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"
	})
	if _, err := r2.m.Ensure(ctx, shReq("u1")); !errors.Is(err, ErrShellStarting) {
		t.Fatalf("a pod from another image: %v", err)
	}
	if n := len(podNames(t, r.cs)); n != 0 {
		t.Errorf("the stale pod was kept (%d)", n)
	}
	if _, err := r2.m.Ensure(ctx, shReq("u1")); err != nil {
		t.Errorf("retry: %v", err)
	}
}

func TestShellSweep(t *testing.T) {
	r := newShellRig(t, nil)
	ctx := context.Background()
	for _, u := range []string{"u1", "u2", "u3"} {
		if _, err := r.m.Ensure(ctx, shReq(u)); err != nil {
			t.Fatal(err)
		}
	}
	release := r.m.Hold(shReq("u1"))
	advance := func(d time.Duration) { r.now.Add(int64(d)) }
	advance(9 * time.Minute)
	if got, _ := r.m.Sweep(ctx); len(got) != 0 {
		t.Fatalf("reaped early: %v", got)
	}
	r.m.Ensure(ctx, shReq("u3"))               // used again: its clock restarts
	r.m.touch(ctx, ShellName(shSession, "u1")) // the held socket's heartbeat
	advance(2 * time.Minute)
	got, err := r.m.Sweep(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != ShellName(shSession, "u2") {
		t.Fatalf("idle reap: %v", got)
	}
	// The released one starts its idle clock at the release.
	release()
	release() // idempotent
	advance(9 * time.Minute)
	if got, _ := r.m.Sweep(ctx); len(got) != 1 || got[0] != ShellName(shSession, "u3") {
		t.Fatalf("second reap: %v", got)
	}
	advance(2 * time.Minute)
	if got, _ := r.m.Sweep(ctx); len(got) != 1 || got[0] != ShellName(shSession, "u1") {
		t.Fatalf("third reap: %v", got)
	}
	if n := len(podNames(t, r.cs)); n != 0 {
		t.Errorf("%d pods left", n)
	}
	// The pod's Secret and NetworkPolicy go with it.
	if l, _ := r.cs.CoreV1().Secrets(ns).List(ctx, metav1.ListOptions{}); len(l.Items) != 0 {
		t.Errorf("%d secrets left", len(l.Items))
	}
}

func TestShellSweepMaxAgeEndedAndUnknown(t *testing.T) {
	r := newShellRig(t, func(c *ShellConfig) { c.MaxAge = time.Hour })
	ctx := context.Background()
	if _, err := r.m.Ensure(ctx, shReq("u1")); err != nil {
		t.Fatal(err)
	}
	release := r.m.Hold(shReq("u1")) // held: only the age reaps it
	defer release()
	name := ShellName(shSession, "u1")
	p, _ := r.cs.CoreV1().Pods(ns).Get(ctx, name, metav1.GetOptions{})
	p.CreationTimestamp = metav1.NewTime(r.at().Add(-30 * time.Minute))
	r.cs.CoreV1().Pods(ns).Update(ctx, p, metav1.UpdateOptions{})
	if got, _ := r.m.Sweep(ctx); len(got) != 0 {
		t.Fatalf("held and young: %v", got)
	}
	r.now.Add(int64(45 * time.Minute))
	if got, _ := r.m.Sweep(ctx); len(got) != 1 {
		t.Fatalf("max age: %v", got)
	}

	// An ended pod is reaped at once.
	if _, err := r.m.Ensure(ctx, shReq("u2")); err != nil {
		t.Fatal(err)
	}
	p, _ = r.cs.CoreV1().Pods(ns).Get(ctx, ShellName(shSession, "u2"), metav1.GetOptions{})
	p.Status.Phase = corev1.PodFailed
	r.cs.CoreV1().Pods(ns).Update(ctx, p, metav1.UpdateOptions{})
	if got, _ := r.m.Sweep(ctx); len(got) != 1 {
		t.Fatalf("ended: %v", got)
	}

	// A pod another manager made is reaped once idle by its annotation.
	r2 := newShellRig(t, nil)
	if _, err := r2.m.Ensure(ctx, shReq("u3")); err != nil {
		t.Fatal(err)
	}
	r3 := rigOn(t, r2.d, r2.cs, nil)
	if got, _ := r3.m.Sweep(ctx); len(got) != 0 {
		t.Fatalf("young: %v", got)
	}
	r3.now.Add(int64(11 * time.Minute))
	if got, _ := r3.m.Sweep(ctx); len(got) != 1 {
		t.Fatalf("unknown pod: %v", got)
	}
}

func TestShellClose(t *testing.T) {
	r := newShellRig(t, nil)
	ctx := context.Background()
	for _, req := range []shellpod.Request{shReq("u1"), shReq("u2"), {ProjectID: project, SessionID: shSession2, UserID: "u1"}} {
		if _, err := r.m.Ensure(ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.m.Close(ctx, shSession); err != nil {
		t.Fatal(err)
	}
	if got := podNames(t, r.cs); len(got) != 1 || got[0] != ShellName(shSession2, "u1") {
		t.Fatalf("pods after close: %v", got)
	}
	if l, _ := r.cs.NetworkingV1().NetworkPolicies(ns).List(ctx, metav1.ListOptions{}); len(l.Items) != 1 {
		t.Errorf("%d network policies", len(l.Items))
	}
	if err := r.m.Close(ctx, shSession); err != nil {
		t.Errorf("closing none: %v", err)
	}
	// A closed shell starts afresh.
	if _, err := r.m.Ensure(ctx, shReq("u1")); err != nil {
		t.Errorf("ensure after close: %v", err)
	}
}

func TestShellCloseOtherNodes(t *testing.T) {
	r := newShellRig(t, nil)
	ctx := context.Background()
	for _, u := range []string{"u1", "u2"} {
		if _, err := r.m.Ensure(ctx, shReq(u)); err != nil {
			t.Fatal(err)
		}
	}
	for u, node := range map[string]string{"u1": "node-a", "u2": "node-b"} {
		p, _ := r.cs.CoreV1().Pods(ns).Get(ctx, ShellName(shSession, u), metav1.GetOptions{})
		p.Spec.NodeName = node
		r.cs.CoreV1().Pods(ns).Update(ctx, p, metav1.UpdateOptions{})
	}
	if err := r.m.CloseOtherNodes(ctx, shSession, "node-a"); err != nil {
		t.Fatal(err)
	}
	if got := podNames(t, r.cs); len(got) != 1 || got[0] != ShellName(shSession, "u1") {
		t.Errorf("pods: %v", got)
	}
}

func TestShellEnsureFailures(t *testing.T) {
	r := newShellRig(t, func(c *ShellConfig) {
		c.Planner = func(context.Context, shellpod.Request) (ShellPlan, error) { return ShellPlan{}, errors.New("db down") }
	})
	if _, err := r.m.Ensure(context.Background(), shReq("u1")); !errors.Is(err, ErrShellCreate) {
		t.Errorf("planner error: %v", err)
	}
	// A failed start leaves no slot behind.
	if len(r.m.flights) != 0 || len(podNames(t, r.cs)) != 0 {
		t.Error("a start or a pod kept after a failed start")
	}
	if _, err := r.m.Ensure(context.Background(), shellpod.Request{SessionID: "x"}); !errors.Is(err, ErrShellCreate) {
		t.Errorf("bad request: %v", err)
	}
	// A pod that never becomes ready times out as "starting".
	d, cs, _ := newDriver(t)
	r2 := &shellRig{}
	m, _ := NewShellManager(d, ShellConfig{Image: shShellImg, APINamespace: "x", Poll: time.Millisecond, ReadyTimeout: 20 * time.Millisecond,
		Planner: func(_ context.Context, req shellpod.Request) (ShellPlan, error) {
			s := spec()
			r2.plans.Add(1)
			return ShellPlan{Spec: s}, nil
		}})
	_ = cs
	if _, err := m.Ensure(context.Background(), shReq("u1")); !errors.Is(err, ErrShellStarting) {
		t.Errorf("never ready: %v", err)
	}
}

var _ = hr.Spec{}

// TestStartPrefersTheShellsNode: with a shell of the session on node-a, the
// agent pod carries a preferred (never required) hostname term for it, and
// one without a shell or for another session does not (IMM-3425).
func TestStartPrefersTheShellsNode(t *testing.T) {
	d, cs, _ := newDriver(t)
	r := rigOn(t, d, cs, nil)
	d.SetShellPlacer(r.m)
	ctx := context.Background()
	if _, err := r.m.Ensure(ctx, shReq("u1")); err != nil {
		t.Fatal(err)
	}
	sh, _ := cs.CoreV1().Pods(ns).Get(ctx, ShellName(shSession, "u1"), metav1.GetOptions{})
	sh.Spec.NodeName = "node-a"
	cs.CoreV1().Pods(ns).Update(ctx, sh, metav1.UpdateOptions{})

	s := spec()
	s.SessionID = shSession
	h, err := d.Start(ctx, "aaaa1111", s, dial())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Stop(ctx)
	p, err := cs.CoreV1().Pods(ns).Get(ctx, ObjectName("aaaa1111"), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	na := p.Spec.Affinity.NodeAffinity
	if na.RequiredDuringSchedulingIgnoredDuringExecution != nil {
		t.Error("the agent's node affinity must not be required")
	}
	var got []string
	for _, pt := range na.PreferredDuringSchedulingIgnoredDuringExecution {
		for _, e := range pt.Preference.MatchExpressions {
			if e.Key == HostnameLabel && e.Operator == corev1.NodeSelectorOpIn {
				got = append(got, e.Values...)
			}
		}
	}
	if len(got) != 1 || got[0] != "node-a" {
		t.Errorf("preferred hostnames = %v, want [node-a]", got)
	}

	// Another session: no term.
	s2 := spec()
	s2.SessionID = shSession2
	h2, err := d.Start(ctx, "bbbb2222", s2, dial())
	if err != nil {
		t.Fatal(err)
	}
	defer h2.Stop(ctx)
	p2, _ := cs.CoreV1().Pods(ns).Get(ctx, ObjectName("bbbb2222"), metav1.GetOptions{})
	if a := p2.Spec.Affinity; a != nil && a.NodeAffinity != nil {
		t.Errorf("another session's pod has node affinity: %+v", a.NodeAffinity)
	}
}

// TestStartClosesShellsOnOtherNodes: once the agent pod has a node, the
// session's shells on other nodes are closed and those beside it stay.
func TestStartClosesShellsOnOtherNodes(t *testing.T) {
	d, cs, _ := newDriver(t)
	r := rigOn(t, d, cs, nil)
	d.SetShellPlacer(r.m)
	ctx := context.Background()
	for u, node := range map[string]string{"u1": "node-a", "u2": "node-b"} {
		if _, err := r.m.Ensure(ctx, shReq(u)); err != nil {
			t.Fatal(err)
		}
		p, _ := cs.CoreV1().Pods(ns).Get(ctx, ShellName(shSession, u), metav1.GetOptions{})
		p.Spec.NodeName = node
		cs.CoreV1().Pods(ns).Update(ctx, p, metav1.UpdateOptions{})
	}
	// The scheduler puts the agent on node-a the moment it is created.
	cs.PrependReactor("create", "pods", func(a k8stesting.Action) (bool, runtime.Object, error) {
		p := a.(k8stesting.CreateAction).GetObject().(*corev1.Pod)
		if p.Labels[SessionLabel] == shSession && p.Labels[ShellLabel] == "" {
			p.Spec.NodeName = "node-a"
		}
		return false, nil, nil
	})
	s := spec()
	s.SessionID = shSession
	h, err := d.Start(ctx, "cccc3333", s, dial())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Stop(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for {
		sh, _ := cs.CoreV1().Pods(ns).Get(ctx, ShellName(shSession, "u2"), metav1.GetOptions{})
		if sh == nil || sh.Name == "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the shell on node-b was not closed; pods: %v", podNames(t, cs))
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := cs.CoreV1().Pods(ns).Get(ctx, ShellName(shSession, "u1"), metav1.GetOptions{}); err != nil {
		t.Errorf("the shell beside the agent was closed: %v", err)
	}
}

func TestShellNode(t *testing.T) {
	r := newShellRig(t, nil)
	ctx := context.Background()
	if n := r.m.ShellNode(ctx, shSession); n != "" {
		t.Errorf("no shell: node %q", n)
	}
	if _, err := r.m.Ensure(ctx, shReq("u1")); err != nil {
		t.Fatal(err)
	}
	if n := r.m.ShellNode(ctx, shSession); n != "" {
		t.Errorf("unplaced shell: node %q", n)
	}
	p, _ := r.cs.CoreV1().Pods(ns).Get(ctx, ShellName(shSession, "u1"), metav1.GetOptions{})
	p.Spec.NodeName = "node-z"
	r.cs.CoreV1().Pods(ns).Update(ctx, p, metav1.UpdateOptions{})
	if n := r.m.ShellNode(ctx, shSession); n != "node-z" {
		t.Errorf("node = %q", n)
	}
	if n := r.m.ShellNode(ctx, shSession2); n != "" {
		t.Errorf("other session: node %q", n)
	}
}

// sharedLock is one lock for several managers, as the Postgres advisory lock
// is for several replicas.
type sharedLock struct{ mu sync.Mutex }

func (l *sharedLock) run(ctx context.Context, fn func(context.Context) error) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return fn(ctx)
}

// Two managers (two replicas) over one cluster and one lock: the caps are
// exact however the requests are spread across them.
func TestShellCapsExactAcrossManagers(t *testing.T) {
	r1 := newShellRig(t, nil)
	lock := &sharedLock{}
	mut := func(c *ShellConfig) { c.Max, c.MaxPerUser, c.MaxPerProject, c.CreateLock = 4, 2, 4, lock.run }
	r1 = rigOn(t, r1.d, r1.cs, mut)
	r2 := rigOn(t, r1.d, r1.cs, mut)
	ctx := context.Background()
	var ok, busy atomic.Int32
	var wg sync.WaitGroup
	sessions := []string{shSession, shSession2, "44444444-3333-4444-8555-666666666666", "55555555-3333-4444-8555-666666666666"}
	for i, user := range []string{"u1", "u2", "u3"} {
		for j, sess := range sessions {
			m := r1.m
			if (i+j)%2 == 1 {
				m = r2.m
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := m.Ensure(ctx, shellpod.Request{ProjectID: project, SessionID: sess, UserID: user})
				switch {
				case err == nil:
					ok.Add(1)
				case errors.Is(err, ErrShellBusy):
					busy.Add(1)
				default:
					t.Errorf("ensure: %v", err)
				}
			}()
		}
	}
	wg.Wait()
	if ok.Load() != 4 || busy.Load() != 8 {
		t.Fatalf("ok %d busy %d, want 4 and 8", ok.Load(), busy.Load())
	}
	if n := len(podNames(t, r1.cs)); n != 4 {
		t.Fatalf("%d pods, want 4", n)
	}
	per := map[string]int{}
	l, _ := r1.cs.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{})
	for _, p := range l.Items {
		per[p.Annotations[ShellUserAnnotation]]++
	}
	for u, n := range per {
		if n > 2 {
			t.Errorf("%s has %d shells, the per-user cap is 2", u, n)
		}
	}
}

// A shell one manager holds is not idle for another manager's sweep: the
// idle clock is the pod's annotation, not a process's memory.
func TestShellIdleClockIsSharedAcrossManagers(t *testing.T) {
	r1 := newShellRig(t, nil)
	r2 := rigOn(t, r1.d, r1.cs, nil)
	ctx := context.Background()
	if _, err := r1.m.Ensure(ctx, shReq("u1")); err != nil {
		t.Fatal(err)
	}
	r1.now.Add(int64(9 * time.Minute))
	release := r1.m.Hold(shReq("u1")) // stamps the annotation now, on r1's clock
	defer release()
	r2.now.Store(r1.now.Load() + int64(2*time.Minute)) // r2: 11 minutes after creation
	if got, _ := r2.m.Sweep(ctx); len(got) != 0 {
		t.Fatalf("a shell attached on another replica was reaped: %v", got)
	}
	r2.now.Add(int64(9 * time.Minute)) // 11 minutes after the attach
	if got, _ := r2.m.Sweep(ctx); len(got) != 1 {
		t.Fatalf("idle by the annotation: %v", got)
	}
}

// Hold refreshes the annotation on its own while the socket is open.
func TestShellHoldHeartbeat(t *testing.T) {
	r := newShellRig(t, func(c *ShellConfig) { c.HeartbeatEvery = 2 * time.Millisecond })
	ctx := context.Background()
	if _, err := r.m.Ensure(ctx, shReq("u1")); err != nil {
		t.Fatal(err)
	}
	name := ShellName(shSession, "u1")
	release := r.m.Hold(shReq("u1"))
	r.now.Add(int64(time.Minute))
	want := r.at().UTC().Format(time.RFC3339Nano)
	deadline := time.Now().Add(5 * time.Second)
	for {
		p, _ := r.cs.CoreV1().Pods(ns).Get(ctx, name, metav1.GetOptions{})
		if p.Annotations[ShellLastAttachedAnnotation] == want {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the heartbeat did not refresh the annotation (%q, want %q)", p.Annotations[ShellLastAttachedAnnotation], want)
		}
		time.Sleep(time.Millisecond)
	}
	release()
	release()
}

// IMM-3621: a shell pod does not inherit the driver's required node affinity
// (the shell policy admits only preferred terms and one hostname pin).
func TestShellPodDropsRequiredNodes(t *testing.T) {
	t.Parallel()
	d, _ := newDriverWith(t, func(o *Options) {
		o.PreferredNodes = "a NotIn x"
		o.RequiredNodes = "a NotIn x"
	})
	if na := d.Pod(launch, spec(), dial()).Spec.Affinity.NodeAffinity; na.RequiredDuringSchedulingIgnoredDuringExecution == nil {
		t.Fatal("fixture: the agent pod has no required affinity")
	}
	m, err := NewShellManager(d, ShellConfig{Image: shShellImg, APINamespace: "x",
		Planner: func(context.Context, shellpod.Request) (ShellPlan, error) { return ShellPlan{}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	req := shReq("u1")
	for _, node := range []string{"", "node-a"} {
		pod, _, _ := m.Build(ShellPlan{Spec: spec()}, req, node, "tok")
		na := pod.Spec.Affinity.NodeAffinity
		if len(na.PreferredDuringSchedulingIgnoredDuringExecution) != 1 {
			t.Errorf("node %q: preferred terms = %+v, want the one kept", node, na.PreferredDuringSchedulingIgnoredDuringExecution)
		}
		if got := nodeOfPod(pod); got != node {
			t.Errorf("node %q: pinned to %q", node, got)
		}
		if node == "" && na.RequiredDuringSchedulingIgnoredDuringExecution != nil {
			t.Errorf("shell pod kept the required affinity: %+v", na.RequiredDuringSchedulingIgnoredDuringExecution)
		}
	}
}
