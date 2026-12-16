package volumepods

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/andrewmyhre/huddle/files/broker"
)

// election is a fake leader lock shared by managers: the first to ask leads
// until its fn ends; the others block until their context ends.
type election struct {
	mu      sync.Mutex
	leading bool
}

func (e *election) lead(ctx context.Context, fn func(context.Context) error) error {
	e.mu.Lock()
	if e.leading {
		e.mu.Unlock()
		<-ctx.Done()
		return nil
	}
	e.leading = true
	e.mu.Unlock()
	err := fn(ctx)
	e.mu.Lock()
	e.leading = false
	e.mu.Unlock()
	return err
}

// twoManagers is two managers over one clientset, one lock and one election.
func twoManagers(t *testing.T, mut func(*Config)) (a, b *fixture) {
	t.Helper()
	var mu sync.Mutex
	el := &election{}
	a = newFixture(t, func(c *Config) {
		c.Lock = func(ctx context.Context, fn func(context.Context) error) error {
			mu.Lock()
			defer mu.Unlock()
			return fn(ctx)
		}
		c.Lead = el.lead
		c.SweepEvery = 2 * time.Millisecond
		if mut != nil {
			mut(c)
		}
	})
	b = &fixture{kube: a.kube, clk: a.clk}
	cfg := a.m.cfg
	m, err := New(a.kube, cfg)
	if err != nil {
		t.Fatal(err)
	}
	b.m = m
	return a, b
}

func TestTwoManagersMakeNoDuplicateBrokerPods(t *testing.T) {
	a, b := twoManagers(t, nil)
	ctx := context.Background()
	var wg sync.WaitGroup
	for _, f := range []*fixture{a, b, a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := f.m.Ensure(ctx, spec("data")); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if ps := a.pods(t); len(ps) != 1 {
		t.Fatalf("pods = %d, want 1", len(ps))
	}
	for _, f := range []*fixture{a, b} {
		if _, err := f.m.ClientFor(brokerKey("data")); err != nil {
			t.Errorf("a manager has no client for the shared pod: %v", err)
		}
	}
}

func brokerKey(vol string) string { return broker.VolumeKey(proj, vol) }

func TestCapIsExactAcrossManagers(t *testing.T) {
	a, b := twoManagers(t, func(c *Config) { c.MaxPods = 2 })
	ctx := context.Background()
	var busy, ok atomic.Int32
	var wg sync.WaitGroup
	for i, v := range []string{"v1", "v2", "v3", "v4", "v5", "v6"} {
		f := a
		if i%2 == 1 {
			f = b
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			switch err := f.m.Ensure(ctx, spec(v)); {
			case err == nil:
				ok.Add(1)
			case errors.Is(err, ErrBusy):
				busy.Add(1)
			default:
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if ok.Load() != 2 || busy.Load() != 4 || len(a.pods(t)) != 2 {
		t.Errorf("ok=%d busy=%d pods=%d, want 2, 4, 2", ok.Load(), busy.Load(), len(a.pods(t)))
	}
}

func TestOnlyTheLeaderReaps(t *testing.T) {
	a, b := twoManagers(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := a.m.Ensure(ctx, spec("data")); err != nil {
		t.Fatal(err)
	}
	a.clk.add(DefaultTTL + time.Minute)
	var wg sync.WaitGroup
	for _, f := range []*fixture{a, b} {
		wg.Add(1)
		go func() { defer wg.Done(); f.m.Run(ctx, nil) }()
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(a.pods(t)) != 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	cancel()
	wg.Wait()
	if n := len(a.pods(t)); n != 0 {
		t.Fatalf("%d pods left, the leader should have reaped the idle one", n)
	}
	sa, sb := a.m.sweeps.Load(), b.m.sweeps.Load()
	if (sa == 0) == (sb == 0) {
		t.Errorf("sweeps a=%d b=%d: exactly one manager must sweep", sa, sb)
	}
}

func TestUseOnOneManagerKeepsThePodFromTheOthersLeader(t *testing.T) {
	a, b := twoManagers(t, nil)
	ctx := context.Background()
	for _, f := range []*fixture{a, b} {
		if err := f.m.Ensure(ctx, spec("data")); err != nil {
			t.Fatal(err)
		}
	}
	a.clk.add(4 * time.Minute)
	if err := b.m.Ensure(ctx, spec("data")); err != nil { // b uses it
		t.Fatal(err)
	}
	waitStamp(t, a, "fvol-"+proj+"-data", a.clk.now())
	a.clk.add(2 * time.Minute) // 6 minutes since create, 2 since b's use
	if r, err := a.m.Sweep(ctx); err != nil || len(r) != 0 {
		t.Fatalf("a reaped %v, %v a pod b just used", r, err)
	}
}

func waitStamp(t *testing.T, f *fixture, name string, want time.Time) {
	t.Helper()
	for i := 0; i < 1000; i++ {
		p, err := f.kube.CoreV1().Pods("agents").Get(context.Background(), name, metav1.GetOptions{})
		if err == nil && p.Annotations[LastUsedAnnotation] == want.UTC().Format(time.RFC3339) {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("the last-used stamp was not written")
}

func TestAdoptionAfterRestart(t *testing.T) {
	a, _ := twoManagers(t, nil)
	ctx := context.Background()
	if err := a.m.Ensure(ctx, spec("data")); err != nil {
		t.Fatal(err)
	}
	// A restarted process: a new manager on the same cluster, no memory.
	m, err := New(a.kube, a.m.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Ensure(ctx, spec("data")); err != nil {
		t.Fatalf("Ensure after restart: %v", err)
	}
	if ps := a.pods(t); len(ps) != 1 {
		t.Errorf("pods = %d, the restarted manager must adopt, not add", len(ps))
	}
	if _, err := m.ClientFor(brokerKey("data")); err != nil {
		t.Errorf("ClientFor after adoption: %v", err)
	}
	// The annotation, not process memory, carries the idle clock across it.
	a.clk.add(DefaultTTL + time.Minute)
	if r, _ := m.Sweep(ctx); len(r) != 1 {
		t.Errorf("a restarted leader did not reap an idle adopted pod: %v", r)
	}
}
