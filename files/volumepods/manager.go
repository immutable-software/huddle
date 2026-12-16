package volumepods

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"

	"github.com/andrewmyhre/huddle/files/broker"
	"github.com/andrewmyhre/huddle/files/brokerclient"
	kv "github.com/andrewmyhre/huddle/volumes"
)

// Defaults of Config.
const (
	DefaultTTL          = 5 * time.Minute
	DefaultSweepEvery   = time.Minute
	DefaultReadyTimeout = 90 * time.Second
	DefaultPoll         = 500 * time.Millisecond
	DefaultReleaseWait  = 30 * time.Second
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
	// ReleaseWait bounds how long a release waits for deleted pods to be gone.
	ReleaseWait time.Duration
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
	// uid is the UID of the pod the client talks to: a delete is held to it,
	// so a newer pod of the same name is never removed by mistake.
	uid types.UID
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
	if cfg.ReleaseWait <= 0 {
		cfg.ReleaseWait = DefaultReleaseWait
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
	c, uid, err := m.bring(ctx, s)
	m.mu.Lock()
	if err != nil {
		e.err = err
		if m.entries[key] == e {
			delete(m.entries, key)
		}
	} else {
		e.client = c
		e.uid = uid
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

// del deletes the pod named name, held to uid when it is known so that a pod
// that replaced it is left alone.
func (m *Manager) del(ctx context.Context, name string, uid types.UID) error {
	o := metav1.DeleteOptions{}
	if uid != "" {
		o.Preconditions = &metav1.Preconditions{UID: &uid}
	}
	return m.pods().Delete(ctx, name, o)
}

// bring creates (or adopts) the pod and waits until it is ready. It returns
// the client and the UID of the pod it talks to.
func (m *Manager) bring(ctx context.Context, s Spec) (*brokerclient.Client, types.UID, error) {
	node, err := Placement(s)
	if err != nil {
		return nil, "", err
	}
	want := m.pod(s, node)
	_, err = m.pods().Create(ctx, want, metav1.CreateOptions{})
	switch {
	case err == nil:
	case apierrors.IsAlreadyExists(err):
		cur, gerr := m.pods().Get(ctx, want.Name, metav1.GetOptions{})
		if gerr != nil {
			return nil, "", starting("the volume's files service is changing; retry")
		}
		if cur.DeletionTimestamp != nil {
			return nil, "", starting("the volume's previous files service is shutting down; retry")
		}
		// An existing pod is adopted only when it is exactly what would be
		// created now: anything else (a pod left by another version, or made
		// by hand under this name) is replaced.
		if cur.Status.Phase == corev1.PodFailed || cur.Status.Phase == corev1.PodSucceeded || differs(cur, want) {
			_ = m.del(ctx, cur.Name, cur.UID)
			return nil, "", starting("the volume's files service is being replaced; retry")
		}
	default:
		return nil, "", &Error{ErrCreate, "the cluster refused it"}
	}
	deadline := time.NewTimer(m.cfg.ReadyTimeout)
	defer deadline.Stop()
	// replica-unsafe: IMM-3460 the pod cap and idle clock are per process, so another replica can reap a broker pod
	tick := time.NewTicker(m.cfg.Poll)
	defer tick.Stop()
	var last *corev1.Pod
	for {
		p, gerr := m.pods().Get(ctx, want.Name, metav1.GetOptions{})
		switch {
		case gerr == nil:
			last = p
			if p.Status.Phase == corev1.PodFailed {
				_ = m.del(ctx, p.Name, p.UID)
				return nil, "", starting("the volume's files service failed; retry")
			}
			if podReady(p) {
				c, cerr := m.cfg.NewClient("http://"+net.JoinHostPort(p.Status.PodIP, strconv.Itoa(Port)), m.cfg.Token)
				if cerr != nil {
					return nil, "", &Error{ErrCreate, "the files service address is not usable"}
				}
				return c, p.UID, nil
			}
		case apierrors.IsNotFound(gerr):
			return nil, "", starting("the volume's files service went away; retry")
		}
		select {
		case <-deadline.C:
			return nil, "", starting("it did not become ready in time" + waitingReason(last) + "; retry")
		case <-tick.C:
		case <-ctx.Done():
			return nil, "", ctx.Err()
		}
	}
}

// differs is true when the existing pod would serve the volume differently
// from the wanted one: its labels, image, claim, read-only setting or node.
func differs(cur, want *corev1.Pod) bool {
	for k, v := range want.Labels {
		if cur.Labels[k] != v {
			return true
		}
	}
	if len(cur.Spec.Containers) != 1 || len(want.Spec.Containers) != 1 ||
		len(cur.Spec.InitContainers) != 0 || cur.Spec.Containers[0].Image != want.Spec.Containers[0].Image {
		return true
	}
	claim := func(p *corev1.Pod) (name string, ro bool) {
		for _, v := range p.Spec.Volumes {
			if v.PersistentVolumeClaim != nil {
				return v.PersistentVolumeClaim.ClaimName, v.PersistentVolumeClaim.ReadOnly
			}
		}
		return "", false
	}
	cn, cro := claim(cur)
	wn, wro := claim(want)
	if cn != wn || cro != wro {
		return true
	}
	return nodeOf(cur) != nodeOf(want)
}

// nodeOf is the one node a pod's required node affinity names, "" for none.
func nodeOf(p *corev1.Pod) string {
	a := p.Spec.Affinity
	if a == nil || a.NodeAffinity == nil || a.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution == nil {
		return ""
	}
	for _, t := range a.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms {
		for _, r := range t.MatchExpressions {
			if r.Key == hostnameLabel && r.Operator == corev1.NodeSelectorOpIn && len(r.Values) == 1 {
				return r.Values[0]
			}
		}
	}
	return ""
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

// Drop forgets a volume's pod after a transport failure of c, so the next
// request starts a fresh one. It acts only when c is still the volume's
// client (a request that failed on an older client must not remove the newer
// pod). The pod is read again first: if it is gone, or is a different pod
// than the client was built for, only the cache entry is forgotten (the next
// request builds a client for the new pod); otherwise the pod is deleted,
// held to its UID.
func (m *Manager) Drop(ctx context.Context, key string, c *brokerclient.Client) {
	m.mu.Lock()
	e := m.entries[key]
	if e == nil || e.client != c {
		m.mu.Unlock()
		return
	}
	delete(m.entries, key)
	m.mu.Unlock()
	cur, err := m.pods().Get(ctx, e.pod, metav1.GetOptions{})
	if err != nil || (e.uid != "" && cur.UID != e.uid) {
		return
	}
	_ = m.del(ctx, e.pod, cur.UID)
}

// Release stops every broker pod of a project.
func (m *Manager) Release(ctx context.Context, project string) error {
	return m.release(ctx, project, nil)
}

// ReleaseClaims stops the project's broker pods that hold one of claims and
// waits (at most Config.ReleaseWait) until they are gone, for a session launch
// that is about to mount them: a ReadWriteOnce claim cannot attach to the
// session's node while an idle broker pod holds it on another (Multi-Attach).
// It does not know the session's node, so it always releases; the broker
// comes back on demand. A failure carries a reason safe to show.
func (m *Manager) ReleaseClaims(ctx context.Context, project string, claims []string) error {
	if len(claims) == 0 {
		return nil
	}
	return m.release(ctx, project, claims)
}

// release deletes the project's broker pods (those holding one of claims when
// claims is not nil) and, when claims is not nil, waits for them to be gone.
func (m *Manager) release(ctx context.Context, project string, claims []string) error {
	l, err := m.pods().List(ctx, metav1.ListOptions{LabelSelector: Selector + "," + ProjectLabel + "=" + project})
	if err != nil {
		return &Error{ErrCreate, "the volume files services could not be listed"}
	}
	var first error
	var gone []corev1.Pod
	for i := range l.Items {
		p := &l.Items[i]
		if claims != nil && !holds(p, claims) {
			continue
		}
		if k, ok := keyOf(p); ok {
			m.mu.Lock()
			delete(m.entries, k)
			m.mu.Unlock()
		}
		if err := m.del(ctx, p.Name, p.UID); err != nil && !apierrors.IsNotFound(err) {
			if first == nil {
				first = err
			}
			continue
		}
		gone = append(gone, *p)
	}
	if claims == nil {
		return first
	}
	if first != nil {
		return &Error{ErrCreate, "a volume files service holding the volume could not be stopped"}
	}
	deadline := time.NewTimer(m.cfg.ReleaseWait)
	defer deadline.Stop()
	// replica-unsafe: IMM-3460 release waits on pods this process started; other replicas do not see its clock or cap
	tick := time.NewTicker(m.cfg.Poll)
	defer tick.Stop()
	for len(gone) > 0 {
		rest := gone[:0]
		for _, p := range gone {
			cur, err := m.pods().Get(ctx, p.Name, metav1.GetOptions{})
			if apierrors.IsNotFound(err) || (err == nil && cur.UID != p.UID) {
				continue
			}
			rest = append(rest, p)
		}
		gone = rest
		if len(gone) == 0 {
			return nil
		}
		select {
		case <-deadline.C:
			return starting("a volume files service holding " + gone[0].Labels[VolumeLabel] + " did not stop in time; try again")
		case <-tick.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// holds reports whether the broker pod mounts one of claims.
func holds(p *corev1.Pod, claims []string) bool {
	if proj, vol := p.Labels[ProjectLabel], p.Labels[VolumeLabel]; proj != "" && vol != "" && slices.Contains(claims, kv.ExtraClaim(proj, vol)) {
		return true
	}
	for _, v := range p.Spec.Volumes {
		if v.PersistentVolumeClaim != nil && slices.Contains(claims, v.PersistentVolumeClaim.ClaimName) {
			return true
		}
	}
	return false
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
		if err := m.del(ctx, p.Name, p.UID); err != nil && !apierrors.IsNotFound(err) {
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
	// replica-unsafe: IMM-3460 the sweep reaps by this process's idle clock, so it can reap a pod another replica just used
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
