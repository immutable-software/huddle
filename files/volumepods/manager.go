package volumepods

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/andrewmyhre/huddle/files/broker"
	"github.com/andrewmyhre/huddle/files/brokerclient"
)

// Defaults of Config.
const (
	DefaultTTL          = 5 * time.Minute
	DefaultSweepEvery   = time.Minute
	DefaultReadyTimeout = 90 * time.Second
	DefaultPoll         = 500 * time.Millisecond
	DefaultMaxPods      = 4
)

// Config configures a Manager.
type Config struct {
	// Namespace is the agents namespace, where the claims are.
	Namespace string
	// Image is the broker image by digest (repository@sha256:...).
	Image string
	// Token is the broker bearer token, the same the shared broker takes.
	Token string
	// SecretName is the Secret (key token) the pod reads it from.
	SecretName string

	TTL, SweepEvery, ReadyTimeout, Poll time.Duration
	// MaxPods caps live broker pods; a request for one more is ErrBusy.
	MaxPods int

	// Now and NewClient are for tests.
	Now       func() time.Time
	NewClient func(baseURL, token string) (*brokerclient.Client, error)
}

type entry struct {
	done   chan struct{} // closed when the start finished
	client *brokerclient.Client
	err    error
	last   time.Time
	pod    string
}

// Manager starts, shares and reaps per-volume broker pods. Safe for
// concurrent use.
type Manager struct {
	cfg  Config
	kube kubernetes.Interface

	mu      sync.Mutex
	entries map[string]*entry
	// seen is when the sweep first saw a pod this process did not start.
	seen map[string]time.Time
}

// New returns a manager. Namespace, Image and a Token of any length are
// required.
func New(c kubernetes.Interface, cfg Config) (*Manager, error) {
	if c == nil || cfg.Namespace == "" || cfg.Image == "" || cfg.Token == "" {
		return nil, errors.New("volumepods: a client, namespace, image and token are required")
	}
	if cfg.SecretName == "" {
		cfg.SecretName = DefaultSecret
	}
	if cfg.TTL <= 0 {
		cfg.TTL = DefaultTTL
	}
	if cfg.SweepEvery <= 0 {
		cfg.SweepEvery = DefaultSweepEvery
	}
	if cfg.ReadyTimeout <= 0 {
		cfg.ReadyTimeout = DefaultReadyTimeout
	}
	if cfg.Poll <= 0 {
		cfg.Poll = DefaultPoll
	}
	if cfg.MaxPods <= 0 {
		cfg.MaxPods = DefaultMaxPods
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.NewClient == nil {
		cfg.NewClient = func(u, tok string) (*brokerclient.Client, error) {
			return brokerclient.New(brokerclient.Config{BaseURL: u, Token: tok})
		}
	}
	return &Manager{cfg: cfg, kube: c, entries: map[string]*entry{}, seen: map[string]time.Time{}}, nil
}

// Ensure makes sure a ready broker pod serves the volume, starting one when
// there is none, and marks it used. Concurrent callers for one volume share
// one start. The start is not cancelled by a caller's context (the pod is
// shared), but a caller stops waiting when its context ends.
func (m *Manager) Ensure(ctx context.Context, s Spec) error {
	key := broker.VolumeKey(s.Project, s.Volume)
	m.mu.Lock()
	e := m.entries[key]
	if e != nil {
		select {
		case <-e.done:
			if e.err == nil {
				e.last = m.cfg.Now()
				m.mu.Unlock()
				return nil
			}
			delete(m.entries, key)
			e = nil
		default:
		}
	}
	if e == nil {
		if len(m.entries) >= m.cfg.MaxPods {
			m.mu.Unlock()
			return &Error{ErrBusy, "try again when another volume's browsing has gone idle"}
		}
		e = &entry{done: make(chan struct{}), last: m.cfg.Now(), pod: s.PodName()}
		m.entries[key] = e
		go m.start(context.WithoutCancel(ctx), key, e, s)
	}
	m.mu.Unlock()
	select {
	case <-e.done:
		return e.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// start runs once per entry.
func (m *Manager) start(ctx context.Context, key string, e *entry, s Spec) {
	c, err := m.bring(ctx, s)
	m.mu.Lock()
	if err != nil {
		e.err = err
		if m.entries[key] == e {
			delete(m.entries, key)
		}
	} else {
		e.client = c
		e.last = m.cfg.Now()
		delete(m.seen, e.pod)
	}
	m.mu.Unlock()
	close(e.done)
}

func (m *Manager) pods() interface {
	Create(context.Context, *corev1.Pod, metav1.CreateOptions) (*corev1.Pod, error)
	Get(context.Context, string, metav1.GetOptions) (*corev1.Pod, error)
	Delete(context.Context, string, metav1.DeleteOptions) error
	List(context.Context, metav1.ListOptions) (*corev1.PodList, error)
} {
	return m.kube.CoreV1().Pods(m.cfg.Namespace)
}

// bring creates (or adopts) the pod and waits until it is ready.
func (m *Manager) bring(ctx context.Context, s Spec) (*brokerclient.Client, error) {
	node, err := Placement(s)
	if err != nil {
		return nil, err
	}
	want := m.pod(s, node)
	_, err = m.pods().Create(ctx, want, metav1.CreateOptions{})
	switch {
	case err == nil:
	case apierrors.IsAlreadyExists(err):
		cur, gerr := m.pods().Get(ctx, want.Name, metav1.GetOptions{})
		if gerr != nil {
			return nil, starting("the volume's files service is changing; retry")
		}
		if cur.DeletionTimestamp != nil {
			return nil, starting("the volume's previous files service is shutting down; retry")
		}
		if cur.Status.Phase == corev1.PodFailed || cur.Status.Phase == corev1.PodSucceeded || differs(cur, want) {
			_ = m.pods().Delete(ctx, cur.Name, metav1.DeleteOptions{})
			return nil, starting("the volume's files service is being replaced; retry")
		}
	default:
		return nil, &Error{ErrCreate, "the cluster refused it"}
	}
	deadline := time.NewTimer(m.cfg.ReadyTimeout)
	defer deadline.Stop()
	tick := time.NewTicker(m.cfg.Poll)
	defer tick.Stop()
	var last *corev1.Pod
	for {
		p, gerr := m.pods().Get(ctx, want.Name, metav1.GetOptions{})
		switch {
		case gerr == nil:
			last = p
			if p.Status.Phase == corev1.PodFailed {
				_ = m.pods().Delete(ctx, p.Name, metav1.DeleteOptions{})
				return nil, starting("the volume's files service failed; retry")
			}
			if podReady(p) {
				c, cerr := m.cfg.NewClient("http://"+net.JoinHostPort(p.Status.PodIP, strconv.Itoa(Port)), m.cfg.Token)
				if cerr != nil {
					return nil, &Error{ErrCreate, "the files service address is not usable"}
				}
				return c, nil
			}
		case apierrors.IsNotFound(gerr):
			return nil, starting("the volume's files service went away; retry")
		}
		select {
		case <-deadline.C:
			return nil, starting("it did not become ready in time" + waitingReason(last) + "; retry")
		case <-tick.C:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// differs is true when the existing pod would serve the volume differently
// from the wanted one (its read-only setting or its node).
func differs(cur, want *corev1.Pod) bool {
	ro := func(p *corev1.Pod) bool {
		for _, v := range p.Spec.Volumes {
			if v.PersistentVolumeClaim != nil {
				return v.PersistentVolumeClaim.ReadOnly
			}
		}
		return false
	}
	return ro(cur) != ro(want)
}

func waitingReason(p *corev1.Pod) string {
	if p == nil {
		return ""
	}
	if p.Status.Phase == corev1.PodPending && p.Spec.NodeName == "" {
		return " (waiting to be scheduled)"
	}
	for _, c := range p.Status.ContainerStatuses {
		if c.State.Waiting != nil && c.State.Waiting.Reason != "" {
			return " (" + c.State.Waiting.Reason + ")"
		}
	}
	return ""
}

// ClientFor returns the client of a volume's running pod and marks it used.
// key is broker.VolumeKey (the KeyPrefix already stripped). A volume with no
// ready pod is ErrStarting: the pod was reaped between Ensure and use.
func (m *Manager) ClientFor(key string) (*brokerclient.Client, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.entries[key]
	if e != nil {
		select {
		case <-e.done:
			if e.err == nil {
				e.last = m.cfg.Now()
				return e.client, nil
			}
		default:
		}
	}
	return nil, starting("the volume's files service was stopped while idle; retry")
}

// Touch marks the volume used (a streaming body read).
func (m *Manager) Touch(key string) {
	m.mu.Lock()
	if e := m.entries[key]; e != nil {
		e.last = m.cfg.Now()
	}
	m.mu.Unlock()
}

// Drop forgets a volume's pod and deletes it, after a transport failure, so
// the next request starts a fresh one.
func (m *Manager) Drop(ctx context.Context, key string) {
	m.mu.Lock()
	e := m.entries[key]
	delete(m.entries, key)
	m.mu.Unlock()
	if e != nil {
		_ = m.pods().Delete(ctx, e.pod, metav1.DeleteOptions{})
	}
}

// Release stops every broker pod of a project (for a session launch that
// needs a ReadWriteOnce claim on another node).
func (m *Manager) Release(ctx context.Context, project string) error {
	l, err := m.pods().List(ctx, metav1.ListOptions{LabelSelector: Selector + "," + ProjectLabel + "=" + project})
	if err != nil {
		return fmt.Errorf("list volume brokers: %w", err)
	}
	var first error
	for i := range l.Items {
		p := &l.Items[i]
		if k, ok := keyOf(p); ok {
			m.mu.Lock()
			delete(m.entries, k)
			m.mu.Unlock()
		}
		if err := m.pods().Delete(ctx, p.Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) && first == nil {
			first = err
		}
	}
	return first
}

// Sweep deletes broker pods idle longer than the TTL. A pod this process did
// not start is adopted: its idle time counts from when it was first seen.
// It returns the pods it deleted.
func (m *Manager) Sweep(ctx context.Context) ([]string, error) {
	l, err := m.pods().List(ctx, metav1.ListOptions{LabelSelector: Selector})
	if err != nil {
		return nil, fmt.Errorf("list volume brokers: %w", err)
	}
	now := m.cfg.Now()
	var reaped []string
	live := map[string]bool{}
	for i := range l.Items {
		p := &l.Items[i]
		live[p.Name] = true
		key, ok := keyOf(p)
		m.mu.Lock()
		e := m.entries[key]
		var idle time.Duration
		starting := false
		switch {
		case ok && e != nil:
			select {
			case <-e.done:
				idle = now.Sub(e.last)
			default:
				starting = true
			}
		default:
			first, known := m.seen[p.Name]
			if !known {
				m.seen[p.Name] = now
				first = now
			}
			idle = now.Sub(first)
		}
		m.mu.Unlock()
		if starting || idle <= m.cfg.TTL {
			continue
		}
		if err := m.pods().Delete(ctx, p.Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			continue
		}
		m.mu.Lock()
		if e != nil && m.entries[key] == e {
			delete(m.entries, key)
		}
		delete(m.seen, p.Name)
		m.mu.Unlock()
		reaped = append(reaped, p.Name)
	}
	m.mu.Lock()
	for name := range m.seen {
		if !live[name] {
			delete(m.seen, name)
		}
	}
	m.mu.Unlock()
	return reaped, nil
}

// Run sweeps until ctx ends.
func (m *Manager) Run(ctx context.Context, warn func(error)) {
	t := time.NewTicker(m.cfg.SweepEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if _, err := m.Sweep(ctx); err != nil && warn != nil {
				warn(err)
			}
		}
	}
}
