package server

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/andrewmyhre/huddle/db"
	hr "github.com/andrewmyhre/huddle/harness/runtime"
	"github.com/andrewmyhre/huddle/harness/runtime/kube"
	"github.com/andrewmyhre/huddle/harness/shellpod"
)

// IMM-3459 (plan row P9): two replicas, one cluster and one database. These
// need the test Postgres (HUDDLE_TEST_DATABASE_URL, CI).

const (
	clProject  = "1b6c2a1e-6c8f-4a52-9a43-3f1d2e7c9b10"
	clShellKey = int64(0x7e57c0de01)
	clLeadKey  = int64(0x7e57c0de02)
)

var clSessions = []string{
	"22222222-3333-4444-8555-666666666666", "33333333-3333-4444-8555-666666666666",
	"44444444-3333-4444-8555-666666666666", "55555555-3333-4444-8555-666666666666",
}

// replicaPool is a second process's pool onto the same database. It copies the
// pool's config: pool.Config().ConnString() is the original DSN, which names
// the server's maintenance database, not this test's cloned one, so a pool
// built from it would not share advisory locks or NOTIFY with the first.
func replicaPool(t *testing.T, pool *pgxpool.Pool) *pgxpool.Pool {
	t.Helper()
	p, err := pgxpool.NewWithConfig(context.Background(), pool.Config().Copy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

// shellReplica is one API process's shell manager over a shared fake cluster,
// locking through its own pool.
func shellReplica(t *testing.T, cs *fake.Clientset, pool *pgxpool.Pool, now func() time.Time, mut func(*kube.ShellConfig)) *kube.ShellManager {
	t.Helper()
	d, err := kube.New(kube.Options{
		Client: cs, Namespace: "agents", ImageRepo: "registry.invalid/harness",
		Hub:       kube.HubPeer{Namespace: "hub", PodLabels: map[string]string{"app": "api"}, Port: 9090},
		Providers: []kube.Endpoint{{CIDR: "160.79.104.0/23", Port: 443}},
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := kube.ShellConfig{
		Image:        "registry.invalid/shell@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		APINamespace: "hub", Max: 4, MaxPerUser: 2, Poll: time.Millisecond, ReadyTimeout: 5 * time.Second,
		SweepEvery: 10 * time.Millisecond, Now: now,
		CreateLock: func(ctx context.Context, fn func(context.Context) error) error {
			return db.WithAdvisoryXactLock(ctx, pool, clShellKey, fn)
		},
		Planner: func(_ context.Context, req shellpod.Request) (kube.ShellPlan, error) {
			return kube.ShellPlan{Spec: hr.Spec{HarnessKind: "claude-agent-sdk", ProjectID: req.ProjectID, SessionID: req.SessionID,
				Image: "registry.invalid/harness:abc", Env: map[string]string{"HOME": "/root"}}}, nil
		},
	}
	if mut != nil {
		mut(&cfg)
	}
	m, err := kube.NewShellManager(d, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func readyOnCreate(cs *fake.Clientset) {
	cs.PrependReactor("create", "pods", func(a k8stesting.Action) (bool, runtime.Object, error) {
		p := a.(k8stesting.CreateAction).GetObject().(*corev1.Pod)
		p.Status = corev1.PodStatus{Phase: corev1.PodRunning, PodIP: "10.1.2.3", Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}
		return false, nil, nil
	})
}

// The caps (2 per user, 4 in all) hold exactly when requests arrive on two
// replicas at once, because the count and the create sit under one advisory
// lock.
func TestShellCapsExactAcrossReplicasDB(t *testing.T) {
	t.Parallel()
	pool := testDBPool(t)
	cs := fake.NewClientset()
	readyOnCreate(cs)
	a := shellReplica(t, cs, pool, time.Now, nil)
	b := shellReplica(t, cs, replicaPool(t, pool), time.Now, nil)

	var ok, busy atomic.Int32
	var wg sync.WaitGroup
	for i, user := range []string{"u1", "u2", "u3"} {
		for j, sess := range clSessions {
			m := a
			if (i+j)%2 == 1 {
				m = b
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := m.Ensure(context.Background(), shellpod.Request{ProjectID: clProject, SessionID: sess, UserID: user})
				switch {
				case err == nil:
					ok.Add(1)
				case errors.Is(err, kube.ErrShellBusy):
					busy.Add(1)
				default:
					t.Errorf("ensure: %v", err)
				}
			}()
		}
	}
	wg.Wait()
	l, _ := cs.CoreV1().Pods("agents").List(context.Background(), metav1.ListOptions{})
	if ok.Load() != 4 || busy.Load() != 8 || len(l.Items) != 4 {
		t.Fatalf("ok %d busy %d pods %d, want 4, 8 and 4", ok.Load(), busy.Load(), len(l.Items))
	}
	per := map[string]int{}
	for _, p := range l.Items {
		per[p.Annotations[kube.ShellUserAnnotation]]++
	}
	for u, n := range per {
		if n > 2 {
			t.Errorf("%s has %d shells, the cap is 2", u, n)
		}
	}
	// A pod the other replica made is adopted by a read.
	for _, p := range l.Items {
		if _, err := b.Ensure(context.Background(), shellpod.Request{ProjectID: clProject, SessionID: p.Labels[kube.SessionLabel], UserID: p.Annotations[kube.ShellUserAnnotation]}); err != nil {
			t.Errorf("adopt %s: %v", p.Name, err)
		}
	}
	if l2, _ := cs.CoreV1().Pods("agents").List(context.Background(), metav1.ListOptions{}); len(l2.Items) != 4 {
		t.Errorf("adopting made pods: %d", len(l2.Items))
	}
}

// Of two replicas running the reaper under db.RunAsLeader, one leads and
// sweeps; the shell it reaps is the one idle by its annotation, and the
// shell the other replica's socket keeps fresh stays.
func TestShellReapOnlyByLeaderDB(t *testing.T) {
	t.Parallel()
	pool := testDBPool(t)
	cs := fake.NewClientset()
	readyOnCreate(cs)
	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	now := func() time.Time { return time.Unix(0, clock.Load()) }
	poolB := replicaPool(t, pool)
	a := shellReplica(t, cs, pool, now, nil)
	b := shellReplica(t, cs, poolB, now, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	idle := shellpod.Request{ProjectID: clProject, SessionID: clSessions[0], UserID: "u1"}
	held := shellpod.Request{ProjectID: clProject, SessionID: clSessions[1], UserID: "u2"}
	for _, r := range []shellpod.Request{idle, held} {
		if _, err := a.Ensure(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	// 11 minutes on: replica B holds a socket (its heartbeat stamps now).
	clock.Add(int64(11 * time.Minute))
	release := b.Hold(held)
	defer release()

	var leading atomic.Int32
	var wg sync.WaitGroup
	for _, c := range []struct {
		m *kube.ShellManager
		p *pgxpool.Pool
	}{{a, pool}, {b, poolB}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = db.RunAsLeader(ctx, c.p, clLeadKey, func(lctx context.Context) error {
				leading.Add(1)
				c.m.Run(lctx, nil)
				return nil
			})
		}()
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		l, _ := cs.CoreV1().Pods("agents").List(ctx, metav1.ListOptions{})
		if len(l.Items) == 1 {
			if l.Items[0].Annotations[kube.ShellUserAnnotation] != "u2" {
				t.Fatalf("the wrong shell was reaped: %s", l.Items[0].Name)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d pods, want the idle one reaped", len(l.Items))
		}
		time.Sleep(20 * time.Millisecond)
	}
	if n := leading.Load(); n != 1 {
		t.Errorf("%d replicas reaped, want exactly the leader", n)
	}
	cancel()
	wg.Wait()
}

// A new socket for a shell on replica B ends the one replica A holds, over
// the shared listener, and leaves B's own socket alone.
func TestShellDisplacementAcrossReplicasDB(t *testing.T) {
	t.Parallel()
	pool := testDBPool(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mk := func(p *pgxpool.Pool) (*SessionShellAPI, *db.Listener) {
		l := db.NewListener(p, db.ListenerOptions{})
		s := newSessionShell(nil, SessionShellOptions{}).WithListener(l)
		go func() { _ = l.Run(ctx, nil) }()
		return s, l
	}
	sa, _ := mk(pool)
	sb, _ := mk(replicaPool(t, pool))

	reasonA := make(chan string, 4)
	reasonB := make(chan string, 4)
	ea, _, ok := sa.lim.acquire("u1", clSessions[0], 2, 4, func(r string) { reasonA <- r })
	if !ok {
		t.Fatal("A refused")
	}
	_ = ea
	time.Sleep(20 * time.Millisecond)
	eb, _, ok := sb.lim.acquire("u1", clSessions[0], 2, 4, func(r string) { reasonB <- r })
	if !ok {
		t.Fatal("B refused")
	}
	// The announcement is a hint that is lost while the listener connects:
	// repeat it until A's socket is told.
	deadline := time.Now().Add(15 * time.Second)
	for {
		sb.announce(clSessions[0], eb)
		select {
		case r := <-reasonA:
			if r != "displaced" {
				t.Fatalf("A's socket ended with %q", r)
			}
			select {
			case r := <-reasonB:
				t.Fatalf("B's own socket ended with %q", r)
			default:
			}
			return
		case <-time.After(100 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatal("A's socket was never displaced")
		}
	}
}
