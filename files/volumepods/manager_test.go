package volumepods

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/andrewmyhre/huddle/files/broker"
	"github.com/andrewmyhre/huddle/files/brokerclient"
	kv "github.com/andrewmyhre/huddle/volumes"
)

const (
	proj  = "0b6c2a1e-6c8f-4a52-9a43-3f1d2e7c9b10"
	token = "0123456789abcdef0123456789abcdef0123456789abcdef"
	image = "reg.example/huddle-go-files@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// fixture is a manager over a fake clientset whose pods become Ready with an
// IP when created (the kubelet's part), unless stuck is set.
type fixture struct {
	m       *Manager
	kube    *fake.Clientset
	clk     *clock
	creates atomic.Int32
	stuck   atomic.Bool
}

func newFixture(t *testing.T, mut func(*Config), objs ...runtime.Object) *fixture {
	t.Helper()
	f := &fixture{kube: fake.NewClientset(objs...), clk: &clock{t: time.Unix(1_700_000_000, 0)}}
	f.kube.PrependReactor("create", "pods", func(a k8stesting.Action) (bool, runtime.Object, error) {
		p := a.(k8stesting.CreateAction).GetObject().(*corev1.Pod)
		p.UID = types.UID(fmt.Sprintf("uid-%d", f.creates.Add(1)))
		if !f.stuck.Load() {
			p.Status = corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.1.2.3", Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}
		}
		return false, nil, nil
	})
	cfg := Config{Namespace: "agents", Image: image, Token: token, Now: f.clk.now, Poll: time.Millisecond, ReadyTimeout: 150 * time.Millisecond,
		NewClient: func(u, tok string) (*brokerclient.Client, error) {
			return brokerclient.New(brokerclient.Config{BaseURL: u, Token: tok})
		}}
	if mut != nil {
		mut(&cfg)
	}
	m, err := New(f.kube, cfg)
	if err != nil {
		t.Fatal(err)
	}
	f.m = m
	return f
}

func spec(vol string) Spec {
	return Spec{Project: proj, Volume: vol, AccessModes: []string{"ReadWriteMany"}}
}

func (f *fixture) pods(t *testing.T) []corev1.Pod {
	t.Helper()
	l, err := f.kube.CoreV1().Pods("agents").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return l.Items
}

func TestEnsureCreatesTheVolumePodAndReusesIt(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	if err := f.m.Ensure(ctx, spec("data")); err != nil {
		t.Fatal(err)
	}
	if err := f.m.Ensure(ctx, spec("data")); err != nil {
		t.Fatal(err)
	}
	if n := f.creates.Load(); n != 1 {
		t.Errorf("%d pods created, want 1 shared", n)
	}
	ps := f.pods(t)
	if len(ps) != 1 || ps[0].Name != "fvol-"+proj+"-data" {
		t.Fatalf("pods = %v", ps)
	}
	if _, err := f.m.ClientFor(broker.VolumeKey(proj, "data")); err != nil {
		t.Errorf("ClientFor: %v", err)
	}
	if _, err := f.m.ClientFor(broker.VolumeKey(proj, "other")); !errors.Is(err, ErrStarting) {
		t.Errorf("ClientFor for a volume with no pod = %v, want ErrStarting", err)
	}
}

func TestConcurrentCallersShareOneStart(t *testing.T) {
	f := newFixture(t, nil)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := f.m.Ensure(context.Background(), spec("data")); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if n := f.creates.Load(); n != 1 {
		t.Errorf("%d creates for 8 callers, want 1", n)
	}
}

func TestPodShape(t *testing.T) {
	f := newFixture(t, nil)
	s := spec("data")
	s.ReadOnly = true
	p := f.m.Pod(s, "node-a")
	c := p.Spec.Containers[0]
	if c.VolumeMounts[0].MountPath != "/data/project-"+proj+"-vol-data" || !c.VolumeMounts[0].ReadOnly || !p.Spec.Volumes[0].PersistentVolumeClaim.ReadOnly {
		t.Errorf("mount = %+v, volume = %+v", c.VolumeMounts, p.Spec.Volumes)
	}
	if p.Spec.Volumes[0].PersistentVolumeClaim.ClaimName != kv.ExtraClaim(proj, "data") {
		t.Errorf("claim = %q", p.Spec.Volumes[0].PersistentVolumeClaim.ClaimName)
	}
	if got := p.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms[0].MatchExpressions[0].Values; len(got) != 1 || got[0] != "node-a" {
		t.Errorf("affinity = %v", got)
	}
	if *p.Spec.AutomountServiceAccountToken || !*p.Spec.SecurityContext.RunAsNonRoot {
		t.Error("pod must run non-root with no token")
	}
	// The mount lands where the broker looks for the volume's folder.
	folder, err := broker.FolderOf(broker.VolumeKey(proj, "data"))
	if err != nil || "/data/"+folder != c.VolumeMounts[0].MountPath {
		t.Errorf("FolderOf = %q, %v; mount %q", folder, err, c.VolumeMounts[0].MountPath)
	}
	if w := f.m.Pod(spec("data"), ""); w.Spec.Affinity != nil || w.Spec.Volumes[0].PersistentVolumeClaim.ReadOnly {
		t.Error("a writable volume with no node must have no affinity and no read-only flag")
	}
}

func TestSweepReapsIdlePodsOnly(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	for _, v := range []string{"busy", "idle"} {
		if err := f.m.Ensure(ctx, spec(v)); err != nil {
			t.Fatal(err)
		}
	}
	f.clk.add(4 * time.Minute)
	if err := f.m.Ensure(ctx, spec("busy")); err != nil { // used again
		t.Fatal(err)
	}
	waitStamp(t, f, "fvol-"+proj+"-busy", f.clk.now()) // the use is written to the pod
	f.clk.add(2 * time.Minute)
	reaped, err := f.m.Sweep(ctx)
	if err != nil || len(reaped) != 1 || reaped[0] != "fvol-"+proj+"-idle" {
		t.Fatalf("reaped %v, %v; want only the idle volume", reaped, err)
	}
	if ps := f.pods(t); len(ps) != 1 || ps[0].Name != "fvol-"+proj+"-busy" {
		t.Errorf("pods left = %v", ps)
	}
	// Ensure after a reap starts a fresh pod.
	if err := f.m.Ensure(ctx, spec("idle")); err != nil {
		t.Fatal(err)
	}
	if n := f.creates.Load(); n != 3 {
		t.Errorf("%d creates, want 3", n)
	}
}

func TestSweepAdoptsPodsItDidNotStart(t *testing.T) {
	orphan := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "fvol-" + proj + "-old", Namespace: "agents",
		Labels: map[string]string{ComponentLabel: ComponentValue, ProjectLabel: proj, VolumeLabel: "old"}}}
	f := newFixture(t, nil, orphan)
	ctx := context.Background()
	if r, _ := f.m.Sweep(ctx); len(r) != 0 {
		t.Fatalf("a pod seen for the first time was reaped: %v", r)
	}
	f.clk.add(DefaultTTL + time.Second)
	if r, _ := f.m.Sweep(ctx); len(r) != 1 {
		t.Errorf("an orphan one TTL after first seen was not reaped: %v", r)
	}
}

func TestStuckPodIsLeftAndRetried(t *testing.T) {
	f := newFixture(t, nil)
	f.stuck.Store(true)
	err := f.m.Ensure(context.Background(), spec("data"))
	if !errors.Is(err, ErrStarting) {
		t.Fatalf("err = %v, want ErrStarting", err)
	}
	if len(f.pods(t)) != 1 {
		t.Error("the pod must be left for the next call")
	}
	// The kubelet catches up; the next call adopts the same pod.
	p, _ := f.kube.CoreV1().Pods("agents").Get(context.Background(), "fvol-"+proj+"-data", metav1.GetOptions{})
	p.Status = corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.1.2.3", Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}
	if _, err := f.kube.CoreV1().Pods("agents").UpdateStatus(context.Background(), p, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := f.m.Ensure(context.Background(), spec("data")); err != nil {
		t.Fatalf("second call: %v", err)
	}
	if n := f.creates.Load(); n != 2 { // second create hit AlreadyExists
		t.Errorf("creates = %d", n)
	}
}

func TestCapOnLivePods(t *testing.T) {
	f := newFixture(t, func(c *Config) { c.MaxPods = 1 })
	if err := f.m.Ensure(context.Background(), spec("a")); err != nil {
		t.Fatal(err)
	}
	if err := f.m.Ensure(context.Background(), spec("b")); !errors.Is(err, ErrBusy) {
		t.Errorf("err = %v, want ErrBusy", err)
	}
}

func TestPlacement(t *testing.T) {
	run := func(node, phase string) kv.ClaimMount {
		return kv.ClaimMount{Pod: "harness-x", Node: node, Phase: phase}
	}
	rwo := []string{"ReadWriteOnce"}
	cases := []struct {
		name    string
		s       Spec
		node    string
		refused bool
	}{
		{"rwx anywhere", Spec{AccessModes: []string{"ReadWriteMany"}, Mounts: []kv.ClaimMount{run("n1", "Running")}}, "", false},
		{"rwo free", Spec{AccessModes: rwo}, "", false},
		{"rwo held by a session joins its node", Spec{AccessModes: rwo, Mounts: []kv.ClaimMount{run("n1", "Running")}}, "n1", false},
		{"rwo finished pod ignored", Spec{AccessModes: rwo, Mounts: []kv.ClaimMount{run("n1", "Succeeded")}}, "", false},
		{"rwo own broker ignored", Spec{AccessModes: rwo, Mounts: []kv.ClaimMount{{Pod: "fvol-x", Node: "n2", Phase: "Running"}}}, "", false},
		{"rwo node-local volume", Spec{AccessModes: rwo, PinnedNodes: []string{"n3"}}, "n3", false},
		{"rwo on two nodes refused", Spec{AccessModes: rwo, Mounts: []kv.ClaimMount{run("n1", "Running"), run("n2", "Running")}}, "", true},
		{"rwo held on another node than the volume is pinned to", Spec{AccessModes: rwo, PinnedNodes: []string{"n3"}, Mounts: []kv.ClaimMount{run("n1", "Running")}}, "", true},
		{"rwo held by an unscheduled pod refused", Spec{AccessModes: rwo, Mounts: []kv.ClaimMount{run("", "Pending")}}, "", true},
		{"rwop held refused", Spec{AccessModes: []string{"ReadWriteOncePod"}, Mounts: []kv.ClaimMount{run("n1", "Running")}}, "", true},
		{"rwop free", Spec{AccessModes: []string{"ReadWriteOncePod"}}, "", false},
	}
	for _, c := range cases {
		node, err := Placement(c.s)
		if c.refused != errors.Is(err, ErrRefused) || (err != nil && !c.refused) || node != c.node {
			t.Errorf("%s: node %q, err %v; want node %q refused %v", c.name, node, err, c.node, c.refused)
		}
	}
}

func TestEnsureRefusesRWOOnAnotherNodeWithoutCreatingAPod(t *testing.T) {
	f := newFixture(t, nil)
	s := spec("data")
	s.AccessModes = []string{"ReadWriteOncePod"}
	s.Mounts = []kv.ClaimMount{{Pod: "harness-1", Node: "n1", Phase: "Running"}}
	err := f.m.Ensure(context.Background(), s)
	var pe *Error
	if !errors.Is(err, ErrRefused) || !errors.As(err, &pe) || pe.Reason == "" {
		t.Fatalf("err = %v, want a refusal with a reason", err)
	}
	if f.creates.Load() != 0 || len(f.pods(t)) != 0 {
		t.Error("a refused volume must not create a pod")
	}
}

func TestEnsurePutsTheBrokerOnTheSessionsNode(t *testing.T) {
	f := newFixture(t, nil)
	s := spec("data")
	s.AccessModes = []string{"ReadWriteOnce"}
	s.Mounts = []kv.ClaimMount{{Pod: "harness-1", Node: "n1", Phase: "Running"}}
	if err := f.m.Ensure(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if v := f.pods(t)[0].Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms[0].MatchExpressions[0].Values; v[0] != "n1" {
		t.Errorf("node = %v", v)
	}
}

func TestReleaseAndDrop(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	_ = f.m.Ensure(ctx, spec("a"))
	_ = f.m.Ensure(ctx, spec("b"))
	ca, _ := f.m.ClientFor(broker.VolumeKey(proj, "a"))
	f.m.Drop(ctx, broker.VolumeKey(proj, "a"), ca)
	if len(f.pods(t)) != 1 {
		t.Errorf("Drop left %d pods", len(f.pods(t)))
	}
	if err := f.m.Release(ctx, proj); err != nil || len(f.pods(t)) != 0 {
		t.Errorf("Release: %v, %d pods left", err, len(f.pods(t)))
	}
	if _, err := f.m.ClientFor(broker.VolumeKey(proj, "b")); err == nil {
		t.Error("a released volume still has a client")
	}
}

func TestDispatcherSendsPodKeysToThePod(t *testing.T) {
	f := newFixture(t, nil)
	if err := f.m.Ensure(context.Background(), spec("data")); err != nil {
		t.Fatal(err)
	}
	shared, err := brokerclient.New(brokerclient.Config{BaseURL: "http://127.0.0.1:1", Token: token})
	if err != nil {
		t.Fatal(err)
	}
	d := NewDispatcher(shared, f.m)
	c, key, pod, err := d.pick(KeyPrefix + broker.VolumeKey(proj, "data"))
	if err != nil || !pod || key != broker.VolumeKey(proj, "data") || c == shared {
		t.Errorf("pod key: client shared=%v key=%q pod=%v err=%v", c == shared, key, pod, err)
	}
	if c, key, pod, _ := d.pick(proj); pod || c != shared || key != proj {
		t.Error("a plain project key must go to the shared broker")
	}
	if _, _, _, err := d.pick(KeyPrefix + broker.VolumeKey(proj, "gone")); !errors.Is(err, ErrStarting) {
		t.Errorf("a pod key with no pod = %v, want ErrStarting", err)
	}
}

// deleteOptions records the options of each pod delete.
func (f *fixture) deleteOptions() (names []string, opts []metav1.DeleteOptions) {
	for _, a := range f.kube.Actions() {
		if d, ok := a.(k8stesting.DeleteActionImpl); ok && a.GetResource().Resource == "pods" {
			names = append(names, d.GetName())
			opts = append(opts, d.DeleteOptions)
		}
	}
	return
}

func TestDropDeletesWithAUIDPreconditionAndOnlyForTheCurrentClient(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	if err := f.m.Ensure(ctx, spec("a")); err != nil {
		t.Fatal(err)
	}
	key := broker.VolumeKey(proj, "a")
	c, _ := f.m.ClientFor(key)
	other, _ := brokerclient.New(brokerclient.Config{BaseURL: "http://127.0.0.1:1", Token: token})
	f.m.Drop(ctx, key, other) // a stale client: nothing happens
	if len(f.pods(t)) != 1 {
		t.Fatal("a stale client's failure deleted the current pod")
	}
	f.m.Drop(ctx, key, c)
	if len(f.pods(t)) != 0 {
		t.Fatal("Drop left the pod")
	}
	_, opts := f.deleteOptions()
	if len(opts) != 1 || opts[0].Preconditions == nil || opts[0].Preconditions.UID == nil || *opts[0].Preconditions.UID != "uid-1" {
		t.Errorf("delete options = %+v, want a UID precondition uid-1", opts)
	}
}

func TestDropLeavesAPodThatReplacedTheOne(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	if err := f.m.Ensure(ctx, spec("a")); err != nil {
		t.Fatal(err)
	}
	key := broker.VolumeKey(proj, "a")
	c, _ := f.m.ClientFor(key)
	// The pod was replaced (new UID) while the cached client still points at the old one.
	name := "fvol-" + proj + "-a"
	p, _ := f.kube.CoreV1().Pods("agents").Get(ctx, name, metav1.GetOptions{})
	p.UID = "replacement"
	if _, err := f.kube.CoreV1().Pods("agents").Update(ctx, p, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	f.m.Drop(ctx, key, c)
	if len(f.pods(t)) != 1 {
		t.Fatal("Drop deleted the replacement pod")
	}
	if _, err := f.m.ClientFor(key); err == nil {
		t.Error("the stale entry was kept")
	}
	// The next Ensure adopts the replacement and builds a client for it.
	if err := f.m.Ensure(ctx, spec("a")); err != nil {
		t.Fatal(err)
	}
	if c2, err := f.m.ClientFor(key); err != nil || c2 == c {
		t.Errorf("client not rebuilt: %v", err)
	}
}

func TestReleaseClaimsStopsOnlyThePodsHoldingThem(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	_ = f.m.Ensure(ctx, spec("a"))
	_ = f.m.Ensure(ctx, spec("b"))
	if err := f.m.ReleaseClaims(ctx, proj, nil); err != nil || len(f.pods(t)) != 2 {
		t.Fatalf("no claims must release nothing: %v, %d pods", err, len(f.pods(t)))
	}
	if err := f.m.ReleaseClaims(ctx, proj, []string{kv.ExtraClaim(proj, "a")}); err != nil {
		t.Fatal(err)
	}
	ps := f.pods(t)
	if len(ps) != 1 || ps[0].Labels[VolumeLabel] != "b" {
		t.Fatalf("pods left = %v", ps)
	}
	if _, err := f.m.ClientFor(broker.VolumeKey(proj, "a")); err == nil {
		t.Error("a released volume still has a client")
	}
	// Another project's pod with the same volume name is not touched.
	if err := f.m.ReleaseClaims(ctx, "11111111-1111-4111-8111-111111111111", []string{kv.ExtraClaim(proj, "b")}); err != nil || len(f.pods(t)) != 1 {
		t.Errorf("another project's release removed a pod: %v", err)
	}
}

func TestReleaseClaimsWaitsForTheDeletionAndFailsWhenItDoesNot(t *testing.T) {
	f := newFixture(t, func(c *Config) { c.ReleaseWait = 40 * time.Millisecond })
	ctx := context.Background()
	_ = f.m.Ensure(ctx, spec("a"))
	// A pod that lingers (finalizer): the delete is accepted and the pod stays.
	f.kube.PrependReactor("delete", "pods", func(k8stesting.Action) (bool, runtime.Object, error) { return true, nil, nil })
	err := f.m.ReleaseClaims(ctx, proj, []string{kv.ExtraClaim(proj, "a")})
	var pe *Error
	if !errors.As(err, &pe) || !errors.Is(err, ErrStarting) || pe.Reason == "" {
		t.Fatalf("err = %v, want an ErrStarting with a reason", err)
	}
}

func TestAdoptionReplacesAPodThatIsNotWhatWouldBeCreated(t *testing.T) {
	name := "fvol-" + proj + "-a"
	for label, mut := range map[string]func(*corev1.Pod){
		"image": func(p *corev1.Pod) {
			p.Spec.Containers[0].Image = "evil.example/x@sha256:" + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		},
		"label":   func(p *corev1.Pod) { p.Labels[ProjectLabel] = "11111111-1111-4111-8111-111111111111" },
		"node":    func(p *corev1.Pod) { p.Spec.Affinity = nil },
		"claim":   func(p *corev1.Pod) { p.Spec.Volumes[0].PersistentVolumeClaim.ClaimName = "other" },
		"nolabel": func(p *corev1.Pod) { delete(p.Labels, ComponentLabel) },
	} {
		t.Run(label, func(t *testing.T) {
			f := newFixture(t, nil)
			s := spec("a")
			s.AccessModes = []string{"ReadWriteOnce"}
			s.PinnedNodes = []string{"n1"}
			p := f.m.Pod(s, "n1")
			mut(p)
			p.Status = corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.9.9.9", Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}
			if _, err := f.kube.CoreV1().Pods("agents").Create(context.Background(), p, metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			err := f.m.Ensure(context.Background(), s)
			if !errors.Is(err, ErrStarting) {
				t.Fatalf("err = %v, want ErrStarting (being replaced)", err)
			}
			if got, _ := f.kube.CoreV1().Pods("agents").Get(context.Background(), name, metav1.GetOptions{}); got != nil && got.Status.PodIP == "10.9.9.9" {
				t.Fatal("the foreign pod was adopted")
			}
			if err := f.m.Ensure(context.Background(), s); err != nil {
				t.Fatalf("after the replacement: %v", err)
			}
		})
	}
}

func TestAdoptionKeepsAMatchingPod(t *testing.T) {
	f := newFixture(t, nil)
	s := spec("a")
	p := f.m.Pod(s, "")
	p.Status = corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.9.9.9", Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}
	if _, err := f.kube.CoreV1().Pods("agents").Create(context.Background(), p, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := f.m.Ensure(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if n, _ := f.deleteOptions(); len(n) != 0 {
		t.Errorf("a matching pod was deleted: %v", n)
	}
}
