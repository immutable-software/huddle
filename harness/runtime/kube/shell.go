package kube

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/andrewmyhre/huddle/harness/runtime"
	"github.com/andrewmyhre/huddle/harness/shellpod"
	"github.com/andrewmyhre/huddle/volumes"
)

// The session shell pod manager (IMM-3405, docs/design/session-shell.md
// sections 1 and 2): one pod per person per session that runs the PTY server
// (cmd/huddle-shell) in the session's own image, on the session's volumes,
// ServiceAccount and egress, with the env the launch planner's shell kind
// gives it. The pod, its Secret and its NetworkPolicy are built from the
// driver's own builders, so the security context, the token volume, the
// claims and the egress shapes are the agent's, and the admission policy
// (charts/huddle-platform/templates/agents-policy.yaml) that admits it is the
// same one the tests evaluate the built objects against.

// Names of a shell pod's parts.
const (
	// ShellComponentValue is app.kubernetes.io/component of a shell pod and its
	// NetworkPolicy; the harness-pods policy skips it.
	ShellComponentValue = "session-shell"
	// ShellLabel carries the 20 hex of the pod's name.
	ShellLabel = "huddle-go/shell"
	// TypeShell is huddle-go/type of a shell pod.
	TypeShell = "shell"
	// ShellUserAnnotation records who the pod belongs to, so a restarted API
	// can count the per-user cap.
	ShellUserAnnotation = "huddle-go/shell-user"
	// ShellLastAttachedAnnotation is when a socket was last attached to the
	// pod (RFC 3339, UTC): set at creation and by every Ensure, and patched
	// every HeartbeatEvery while a socket is open (Hold). It is the pod's idle
	// clock, in the cluster, so every replica and the leader's reaper agree
	// (IMM-3459, docs/design/multiple-replicas.md A18, A19).
	ShellLastAttachedAnnotation = "huddle-go/last-attached"
	// ShellContainerName and ShellInitName are the pod's containers.
	ShellContainerName = "shell"
	ShellInitName      = "shell-server"
	// ShellVolume is the read-only emptyDir the init container fills.
	ShellVolume = "shell"
	// ShellDir is where it is mounted, and ShellCommand the server in it.
	ShellDir     = "/shell"
	ShellCommand = ShellDir + "/huddle-shell"
	// ShellPort is the PTY server's port.
	ShellPort int32 = 7681
	// ShellTokenEnv is the variable the server reads its bearer token from;
	// the server removes it, and every HUDDLE_SHELL_* name, from the shell.
	ShellTokenEnv = "HUDDLE_SHELL_TOKEN"
	// ShellVolumeSize limits the shell emptyDir (one static binary).
	ShellVolumeSize = "64Mi"
	// ShellCPURequest and ShellMemoryRequest are the shell container's
	// requests: the policy allows at most these.
	ShellCPURequest    = "100m"
	ShellMemoryRequest = "256Mi"
)

// HostnameLabel is the node label a shell pod's required affinity names.
const HostnameLabel = "kubernetes.io/hostname"

// Defaults of ShellConfig.
const (
	DefaultShellMax          = 4
	DefaultShellMaxPerUser   = 2
	DefaultShellIdle         = 10 * time.Minute
	DefaultShellMaxAge       = 8 * time.Hour
	DefaultShellSweepEvery   = time.Minute
	DefaultShellReadyTimeout = 90 * time.Second
	DefaultShellPoll         = 500 * time.Millisecond
	// DefaultShellHeartbeat is how often an open socket refreshes the pod's
	// last-attached annotation: well inside the idle time.
	DefaultShellHeartbeat = 30 * time.Second
)

// The failures the route maps to statuses.
var (
	// ErrShellBusy: a cap is reached (503 with the reason).
	ErrShellBusy = errors.New("too many session shells")
	// ErrShellStarting: the pod is not ready yet or is going away (503, retry).
	ErrShellStarting = errors.New("session shell is starting")
	// ErrShellCreate: the cluster refused or failed to make the pod (502).
	ErrShellCreate = errors.New("session shell could not be started")
)

// ShellError is a failure with a reason that is safe to show the caller.
type ShellError struct {
	Kind   error
	Reason string
}

func (e *ShellError) Error() string { return e.Kind.Error() + ": " + e.Reason }
func (e *ShellError) Unwrap() error { return e.Kind }

func shellStarting(reason string) error { return &ShellError{ErrShellStarting, reason} }

// ShellPlan is what the launch planner's shell kind decides for a shell
// (server.ShellPlan): the env, and the launch spec the driver reads for the
// image, project, session, mounts, repository workspace and egress. It holds
// secrets: never log it.
type ShellPlan struct {
	Env  map[string]string
	Spec runtime.Spec
	// WorkDir is the session's working directory (the harness's cwd, such as
	// /repos/<repo>). Empty: /repos with a repository workspace, else
	// /workspace.
	WorkDir string
}

// ShellPlanner reads the session's plan afresh for req.
type ShellPlanner func(ctx context.Context, req shellpod.Request) (ShellPlan, error)

// ShellConfig configures a ShellManager.
type ShellConfig struct {
	// Planner builds the plan for a request. Required.
	Planner ShellPlanner
	// Image is the shell server's image by digest
	// (<registry>/huddle-go-shell@sha256:...), the init container's. Required.
	Image string
	// APINamespace and APIPodLabels select the API's pods, the one ingress
	// peer. Labels default to app.kubernetes.io/name=huddle-go-api.
	APINamespace string
	APIPodLabels map[string]string

	// Max caps live shells, MaxPerUser one person's and MaxPerProject one
	// project's. A request over a cap is ErrShellBusy.
	Max, MaxPerUser, MaxPerProject int
	// Idle is how long a shell with no attached socket lives (Hold), MaxAge
	// its life whatever happens.
	Idle, MaxAge time.Duration
	SweepEvery   time.Duration
	ReadyTimeout time.Duration
	Poll         time.Duration
	// HeartbeatEvery is how often Hold patches the last-attached annotation.
	HeartbeatEvery time.Duration
	// CreateLock runs fn while holding a lock every replica shares (a
	// Postgres advisory lock), so the caps counted from the pod list are
	// exact across replicas: the count and the create happen inside it. Nil
	// is a lock of this process only, right for one replica and tests.
	CreateLock func(ctx context.Context, fn func(ctx context.Context) error) error

	// Now and NewToken are for tests.
	Now      func() time.Time
	NewToken func() string
}

// ShellManager builds, places, adopts and reaps session shell pods. It is
// safe for concurrent use and implements shellpod.Manager. It keeps no
// registry of shells: the pod list is the state (caps, adoption), the
// last-attached annotation is the idle clock, and a second manager on the
// same cluster sees exactly what this one does (IMM-3459).
type ShellManager struct {
	d   *Driver
	cfg ShellConfig

	localLock sync.Mutex

	// flights shares one start between concurrent callers for one pod in this
	// process. It is not state: an entry lives only while its start runs.
	fmu     sync.Mutex
	flights map[string]*shellFlight
}

type shellFlight struct {
	done chan struct{}
	ep   shellpod.Endpoint
	err  error
}

var _ shellpod.Manager = (*ShellManager)(nil)

// NewShellManager returns a manager that builds shell pods with d.
func NewShellManager(d *Driver, cfg ShellConfig) (*ShellManager, error) {
	if d == nil || cfg.Planner == nil || cfg.Image == "" || cfg.APINamespace == "" {
		return nil, errors.New("kube: a shell manager needs a driver, a planner, the shell image and the API namespace")
	}
	if cfg.Max <= 0 {
		cfg.Max = DefaultShellMax
	}
	if cfg.MaxPerUser <= 0 {
		cfg.MaxPerUser = DefaultShellMaxPerUser
	}
	if cfg.MaxPerProject <= 0 {
		cfg.MaxPerProject = cfg.Max
	}
	if cfg.Idle <= 0 {
		cfg.Idle = DefaultShellIdle
	}
	if cfg.MaxAge <= 0 {
		cfg.MaxAge = DefaultShellMaxAge
	}
	if cfg.SweepEvery <= 0 {
		cfg.SweepEvery = DefaultShellSweepEvery
	}
	if cfg.ReadyTimeout <= 0 {
		cfg.ReadyTimeout = DefaultShellReadyTimeout
	}
	if cfg.Poll <= 0 {
		cfg.Poll = DefaultShellPoll
	}
	if len(cfg.APIPodLabels) == 0 {
		cfg.APIPodLabels = map[string]string{"app.kubernetes.io/name": "huddle-go-api"}
	}
	if cfg.HeartbeatEvery <= 0 {
		cfg.HeartbeatEvery = DefaultShellHeartbeat
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.NewToken == nil {
		cfg.NewToken = func() string {
			b := make([]byte, 32)
			_, _ = rand.Read(b)
			return hex.EncodeToString(b)
		}
	}
	m := &ShellManager{d: d, cfg: cfg, flights: map[string]*shellFlight{}}
	if cfg.CreateLock == nil {
		m.cfg.CreateLock = func(ctx context.Context, fn func(context.Context) error) error {
			m.localLock.Lock()
			defer m.localLock.Unlock()
			return fn(ctx)
		}
	}
	return m, nil
}

// ShellName is the shell pod's, Secret's and NetworkPolicy's name:
// shell-<20 hex of sha256(session id / user id)>. The name is the lock.
func ShellName(sessionID, userID string) string {
	sum := sha256.Sum256([]byte(sessionID + "/" + userID))
	return "shell-" + hex.EncodeToString(sum[:])[:20]
}

func shellSelector() string {
	return PartOfLabel + "=" + PartOfValue + "," + ComponentLabel + "=" + ShellComponentValue
}

func (m *ShellManager) pods() interface {
	Create(context.Context, *corev1.Pod, metav1.CreateOptions) (*corev1.Pod, error)
	Get(context.Context, string, metav1.GetOptions) (*corev1.Pod, error)
	List(context.Context, metav1.ListOptions) (*corev1.PodList, error)
} {
	return m.d.client.CoreV1().Pods(m.d.ns)
}

// Build makes the shell's pod, Secret and NetworkPolicy for plan, to be
// created together. node pins the pod to that node (the agent's, because the
// repos claim is ReadWriteOnce); empty schedules freely. The objects are the
// driver's own for the session, turned into a shell as the design says, and
// are what the admission policy is tested against.
func (m *ShellManager) Build(plan ShellPlan, req shellpod.Request, node, token string) (*corev1.Pod, *corev1.Secret, *networkingv1.NetworkPolicy) {
	d := m.d
	name := ShellName(req.SessionID, req.UserID)
	hash := strings.TrimPrefix(name, "shell-")
	spec := plan.Spec
	spec.LaunchKind = ""
	spec.HarnessCLIImage = ""
	spec.SubscriptionID = ""
	spec.SessionID = req.SessionID
	spec.ProjectID = req.ProjectID

	retag := func(l map[string]string) {
		delete(l, LaunchLabel)
		l[ComponentLabel] = ShellComponentValue
		l[TypeLabel] = TypeShell
		l[ShellLabel] = hash
		l[SessionLabel] = req.SessionID
	}

	pod := d.Pod(name, spec, runtime.DialInfo{})
	pod.Name = name
	retag(pod.Labels)
	pod.Annotations = map[string]string{ShellUserAnnotation: req.UserID, ShellLastAttachedAnnotation: m.stamp()}
	size := resource.MustParse(ShellVolumeSize)
	pod.Spec.Volumes = append(pod.Spec.Volumes, corev1.Volume{Name: ShellVolume, VolumeSource: corev1.VolumeSource{
		EmptyDir: &corev1.EmptyDirVolumeSource{SizeLimit: &size}}})
	c := &pod.Spec.Containers[0]
	c.Name = ShellContainerName
	c.Command = []string{ShellCommand}
	c.WorkingDir = shellWorkDir(plan, spec)
	c.EnvFrom = []corev1.EnvFromSource{{SecretRef: &corev1.SecretEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: name}}}}
	c.Env = []corev1.EnvVar{{Name: "HOME", Value: HomeDir}}
	c.Ports = []corev1.ContainerPort{{Name: "pty", ContainerPort: ShellPort, Protocol: corev1.ProtocolTCP}}
	limits := d.resourcesFor(spec.Resources).Limits
	requests := corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(ShellCPURequest), corev1.ResourceMemory: resource.MustParse(ShellMemoryRequest)}
	for k, v := range requests {
		if l, ok := limits[k]; ok && l.Cmp(v) < 0 {
			requests[k] = l.DeepCopy()
		}
	}
	c.Resources = corev1.ResourceRequirements{Requests: requests, Limits: limits}
	c.VolumeMounts = append(c.VolumeMounts, corev1.VolumeMount{Name: ShellVolume, MountPath: ShellDir, ReadOnly: true})
	// The init container runs the image's own default command, which copies
	// the server into the volume (docs/session-shell-server.md).
	pod.Spec.InitContainers = []corev1.Container{{
		Name:            ShellInitName,
		Image:           m.cfg.Image,
		ImagePullPolicy: corev1.PullIfNotPresent,
		SecurityContext: c.SecurityContext.DeepCopy(),
		VolumeMounts:    []corev1.VolumeMount{{Name: ShellVolume, MountPath: ShellDir}},
		Resources: corev1.ResourceRequirements{
			Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("50m"), corev1.ResourceMemory: resource.MustParse("32Mi")},
			Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("200m"), corev1.ResourceMemory: resource.MustParse("64Mi")},
		},
	}}
	// IMM-3621: the driver's required node affinity keeps big agents off small
	// nodes; a shell asks for 32Mi, and the shell policy admits only the
	// preferred terms and the one hostname pin below.
	if a := pod.Spec.Affinity; a != nil && a.NodeAffinity != nil {
		a.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution = nil
	}
	if node != "" {
		a := pod.Spec.Affinity
		if a == nil {
			a = &corev1.Affinity{}
			pod.Spec.Affinity = a
		}
		if a.NodeAffinity == nil {
			a.NodeAffinity = &corev1.NodeAffinity{}
		}
		a.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution = &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{{
			MatchExpressions: []corev1.NodeSelectorRequirement{{Key: HostnameLabel, Operator: corev1.NodeSelectorOpIn, Values: []string{node}}}}}}
	}

	data := make(map[string][]byte, len(plan.Env)+1)
	for k, v := range plan.Env {
		if !reserved[k] && !strings.HasPrefix(k, "HUDDLE_SHELL_") {
			data[k] = []byte(v)
		}
	}
	data[ShellTokenEnv] = []byte(token)
	sec := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: d.ns, Labels: copyMap(pod.Labels)},
		Type:       corev1.SecretTypeOpaque,
		Immutable:  ptr(true),
		Data:       data,
	}

	np := d.NetworkPolicy(name, spec)
	np.Name = name
	np.Annotations = nil
	retag(np.Labels)
	delete(np.Labels, SessionLabel)
	np.Spec.PodSelector.MatchLabels = map[string]string{ShellLabel: hash}
	tcp := corev1.ProtocolTCP
	np.Spec.Ingress = []networkingv1.NetworkPolicyIngressRule{{
		From: []networkingv1.NetworkPolicyPeer{{
			NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": m.cfg.APINamespace}},
			PodSelector:       &metav1.LabelSelector{MatchLabels: copyMap(m.cfg.APIPodLabels)},
		}},
		Ports: []networkingv1.NetworkPolicyPort{{Protocol: &tcp, Port: ptr(intstr.FromInt32(ShellPort))}},
	}}
	return pod, sec, np
}

func shellWorkDir(plan ShellPlan, spec runtime.Spec) string {
	switch {
	case plan.WorkDir != "":
		return plan.WorkDir
	case spec.RepoWorkspace != nil:
		return volumes.SessionReposPath
	}
	return WorkDir
}

// Ensure returns a ready shell for the session and person, creating or
// adopting its pod. Concurrent callers in this process for one pod share one
// start, which a caller's cancelled context does not stop (the pod is
// shared). Over a cap it fails with ErrShellBusy. Adopting a pod another
// replica made is a read of the cluster.
func (m *ShellManager) Ensure(ctx context.Context, req shellpod.Request) (shellpod.Endpoint, error) {
	if !volumes.ValidProjectID(req.ProjectID) || !volumes.ValidProjectID(req.SessionID) || req.UserID == "" {
		return shellpod.Endpoint{}, &ShellError{ErrShellCreate, "the request needs a project, a session and a user"}
	}
	name := ShellName(req.SessionID, req.UserID)
	m.fmu.Lock()
	f := m.flights[name]
	if f == nil {
		f = &shellFlight{done: make(chan struct{})}
		m.flights[name] = f
		go func(ctx context.Context) {
			f.ep, _, f.err = m.bring(ctx, req)
			if f.err == nil {
				m.touch(ctx, name)
			}
			m.fmu.Lock()
			delete(m.flights, name)
			m.fmu.Unlock()
			close(f.done)
		}(context.WithoutCancel(ctx))
	}
	m.fmu.Unlock()
	select {
	case <-f.done:
		return f.ep, f.err
	case <-ctx.Done():
		return shellpod.Endpoint{}, ctx.Err()
	}
}

func (m *ShellManager) stamp() string { return m.cfg.Now().UTC().Format(time.RFC3339Nano) }

// touch sets the pod's last-attached annotation to now. A failure (the pod is
// gone, the API is slow) is ignored: the next heartbeat tries again, and a
// pod that stays unmarked is only reaped after the idle time.
func (m *ShellManager) touch(ctx context.Context, name string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	patch := []byte(`{"metadata":{"annotations":{"` + ShellLastAttachedAnnotation + `":"` + m.stamp() + `"}}}`)
	_, _ = m.d.client.CoreV1().Pods(m.d.ns).Patch(ctx, name, types.MergePatchType, patch, metav1.PatchOptions{})
}

// shellLive reports whether p counts against the caps: not ended, not going
// away.
func shellLive(p *corev1.Pod) bool {
	return p.DeletionTimestamp == nil && p.Status.Phase != corev1.PodFailed && p.Status.Phase != corev1.PodSucceeded
}

// capReason is why req may not start the shell name, or "", counted from the
// cluster's pod list. A pod that already exists is no new shell.
func (m *ShellManager) capReason(ctx context.Context, req shellpod.Request, name string) (string, error) {
	l, err := m.pods().List(ctx, metav1.ListOptions{LabelSelector: shellSelector()})
	if err != nil {
		return "", err
	}
	var total, user, project int
	for i := range l.Items {
		p := &l.Items[i]
		if p.Name == name {
			return "", nil
		}
		if !shellLive(p) {
			continue
		}
		total++
		if p.Annotations[ShellUserAnnotation] == req.UserID {
			user++
		}
		if p.Labels[ProjectLabel] == req.ProjectID {
			project++
		}
	}
	switch {
	case total >= m.cfg.Max:
		return fmt.Sprintf("%d shells are open, the limit; close one or wait for one to go idle", m.cfg.Max), nil
	case project >= m.cfg.MaxPerProject:
		return fmt.Sprintf("this project has %d shells open, its limit", m.cfg.MaxPerProject), nil
	case user >= m.cfg.MaxPerUser:
		return fmt.Sprintf("you have %d shells open, the limit; close one first", m.cfg.MaxPerUser), nil
	}
	return "", nil
}

// createCapped creates pod when the caps allow it, counting and creating
// under the create lock so two replicas cannot both take the last place.
func (m *ShellManager) createCapped(ctx context.Context, req shellpod.Request, pod *corev1.Pod) (*corev1.Pod, error) {
	var created *corev1.Pod
	err := m.cfg.CreateLock(ctx, func(ctx context.Context) error {
		reason, err := m.capReason(ctx, req, pod.Name)
		if err != nil {
			return &ShellError{ErrShellCreate, "the cluster's shells could not be counted"}
		}
		if reason != "" {
			return &ShellError{ErrShellBusy, reason}
		}
		created, err = m.pods().Create(ctx, pod, metav1.CreateOptions{})
		return err
	})
	return created, err
}

// agentNode is the node the session's running agent pod is on, "" when there
// is none or it is not placed yet.
func (m *ShellManager) agentNode(ctx context.Context, sessionID string) string {
	l, err := m.pods().List(ctx, metav1.ListOptions{LabelSelector: selector + "," + SessionLabel + "=" + sessionID})
	if err != nil {
		return ""
	}
	for i := range l.Items {
		p := &l.Items[i]
		if p.DeletionTimestamp == nil && p.Spec.NodeName != "" && p.Status.Phase != corev1.PodFailed && p.Status.Phase != corev1.PodSucceeded {
			return p.Spec.NodeName
		}
	}
	return ""
}

// bring creates or adopts the pod and waits until it is ready.
func (m *ShellManager) bring(ctx context.Context, req shellpod.Request) (shellpod.Endpoint, types.UID, error) {
	d := m.d
	// An existing pod that is ready and built from this server's shell image
	// is adopted as it is, without planning again: adoption is a read.
	if cur, err := m.pods().Get(ctx, ShellName(req.SessionID, req.UserID), metav1.GetOptions{}); err == nil &&
		shellLive(cur) && shellReady(cur) && len(cur.Spec.InitContainers) == 1 && cur.Spec.InitContainers[0].Image == m.cfg.Image {
		ep, err := m.endpoint(ctx, cur)
		return ep, cur.UID, err
	}
	plan, err := m.cfg.Planner(ctx, req)
	if err != nil {
		return shellpod.Endpoint{}, "", &ShellError{ErrShellCreate, "the session's environment could not be built"}
	}
	spec := plan.Spec
	spec.ProjectID, spec.SessionID = req.ProjectID, req.SessionID
	name := ShellName(req.SessionID, req.UserID)
	if err := d.validate(name, spec); err != nil {
		return shellpod.Endpoint{}, "", &ShellError{ErrShellCreate, "the session's launch settings are not valid for a shell"}
	}
	if d.vols != nil && !spec.Scratch {
		if err := d.vols.Provision(ctx, spec.ProjectID); err != nil {
			return shellpod.Endpoint{}, "", &ShellError{ErrShellCreate, "the project's volumes could not be provisioned"}
		}
		mounted, err := d.provisionRepoWorkspace(ctx, spec)
		if err != nil {
			return shellpod.Endpoint{}, "", &ShellError{ErrShellCreate, "the session's repository workspace could not be provisioned"}
		}
		if !mounted {
			spec.RepoWorkspace = nil
		}
	}
	plan.Spec = spec
	if err := d.EnsureServiceAccount(ctx, spec.ProjectID); err != nil {
		return shellpod.Endpoint{}, "", &ShellError{ErrShellCreate, "the project's service account could not be made"}
	}
	token := m.cfg.NewToken()
	pod, sec, np := m.Build(plan, req, m.agentNode(ctx, req.SessionID), token)
	created, err := m.createCapped(ctx, req, pod)
	var se *ShellError
	switch {
	case errors.As(err, &se):
		return shellpod.Endpoint{}, "", se
	case err == nil:
		owner := ownerRef(created)
		np.OwnerReferences = []metav1.OwnerReference{owner}
		sec.OwnerReferences = []metav1.OwnerReference{owner}
		if _, err := d.client.NetworkingV1().NetworkPolicies(d.ns).Create(ctx, np, metav1.CreateOptions{}); err != nil {
			_ = d.deleteAll(context.WithoutCancel(ctx), name)
			return shellpod.Endpoint{}, "", &ShellError{ErrShellCreate, "the cluster refused the shell's network policy"}
		}
		if _, err := d.client.CoreV1().Secrets(d.ns).Create(ctx, sec, metav1.CreateOptions{}); err != nil {
			_ = d.deleteAll(context.WithoutCancel(ctx), name)
			return shellpod.Endpoint{}, "", &ShellError{ErrShellCreate, "the cluster refused the shell's secret"}
		}
	case apierrors.IsAlreadyExists(err):
		// Adopted only when it is what would be created now.
		cur, gerr := m.pods().Get(ctx, name, metav1.GetOptions{})
		if gerr != nil {
			return shellpod.Endpoint{}, "", shellStarting("the shell is changing; retry")
		}
		if cur.DeletionTimestamp != nil {
			return shellpod.Endpoint{}, "", shellStarting("the previous shell is shutting down; retry")
		}
		if cur.Status.Phase == corev1.PodFailed || cur.Status.Phase == corev1.PodSucceeded || shellDiffers(cur, pod) {
			_ = d.deleteAll(context.WithoutCancel(ctx), name)
			return shellpod.Endpoint{}, "", shellStarting("the shell is being replaced; retry")
		}
	case apierrors.IsForbidden(err) && strings.Contains(err.Error(), "exceeded quota"):
		return shellpod.Endpoint{}, "", &ShellError{ErrShellBusy, "the cluster has no room for another pod now; retry"}
	default:
		return shellpod.Endpoint{}, "", &ShellError{ErrShellCreate, "the cluster refused the shell"}
	}
	return m.waitReady(ctx, name)
}

// waitReady waits for the pod to be ready and reads its token from its Secret.
func (m *ShellManager) waitReady(ctx context.Context, name string) (shellpod.Endpoint, types.UID, error) {
	deadline := time.NewTimer(m.cfg.ReadyTimeout)
	defer deadline.Stop()
	// replica-safe: a bounded wait for one pod's readiness, read from the cluster; it owns no shared state
	tick := time.NewTicker(m.cfg.Poll)
	defer tick.Stop()
	for {
		p, err := m.pods().Get(ctx, name, metav1.GetOptions{})
		switch {
		case err == nil:
			if p.Status.Phase == corev1.PodFailed {
				_ = m.d.deleteAll(context.WithoutCancel(ctx), name)
				return shellpod.Endpoint{}, "", shellStarting("the shell failed; retry")
			}
			if shellReady(p) {
				ep, err := m.endpoint(ctx, p)
				return ep, p.UID, err
			}
		case apierrors.IsNotFound(err):
			return shellpod.Endpoint{}, "", shellStarting("the shell went away; retry")
		}
		select {
		case <-deadline.C:
			return shellpod.Endpoint{}, "", shellStarting("it did not become ready in time; retry")
		case <-tick.C:
		case <-ctx.Done():
			return shellpod.Endpoint{}, "", ctx.Err()
		}
	}
}

func shellReady(p *corev1.Pod) bool {
	if p.Status.Phase != corev1.PodRunning || p.Status.PodIP == "" {
		return false
	}
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.PodReady {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}

// endpoint is where the ready pod p listens, with the token its Secret holds.
func (m *ShellManager) endpoint(ctx context.Context, p *corev1.Pod) (shellpod.Endpoint, error) {
	s, err := m.d.client.CoreV1().Secrets(m.d.ns).Get(ctx, p.Name, metav1.GetOptions{})
	if err != nil || len(s.Data[ShellTokenEnv]) == 0 {
		// A shell whose token cannot be read is of no use: replace it.
		_ = m.d.deleteAll(context.WithoutCancel(ctx), p.Name)
		return shellpod.Endpoint{}, shellStarting("the shell's credentials could not be read; retry")
	}
	return shellpod.Endpoint{
		URL:   "ws://" + net.JoinHostPort(p.Status.PodIP, strconv.Itoa(int(ShellPort))) + "/shell",
		Token: string(s.Data[ShellTokenEnv]),
	}, nil
}

// shellDiffers is true when the existing pod would serve differently from the
// wanted one: its labels, images or node.
func shellDiffers(cur, want *corev1.Pod) bool {
	for k, v := range want.Labels {
		if cur.Labels[k] != v {
			return true
		}
	}
	if len(cur.Spec.Containers) != 1 || len(cur.Spec.InitContainers) != 1 ||
		cur.Spec.Containers[0].Image != want.Spec.Containers[0].Image ||
		cur.Spec.InitContainers[0].Image != want.Spec.InitContainers[0].Image {
		return true
	}
	if n := nodeOfPod(want); n != "" && nodeOfPod(cur) != n {
		return true
	}
	return false
}

// nodeOfPod is the one node a pod's required node affinity names, "" for none.
func nodeOfPod(p *corev1.Pod) string {
	a := p.Spec.Affinity
	if a == nil || a.NodeAffinity == nil || a.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution == nil {
		return ""
	}
	for _, t := range a.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms {
		for _, r := range t.MatchExpressions {
			if r.Key == HostnameLabel && r.Operator == corev1.NodeSelectorOpIn && len(r.Values) == 1 {
				return r.Values[0]
			}
		}
	}
	return ""
}

// Hold marks the shell of req attached (a socket is open) until the returned
// function is called: it patches the pod's last-attached annotation now and
// every HeartbeatEvery (the socket heartbeat), and once more on release, so
// the leader's idle sweep, whichever replica it runs on, leaves the pod alone
// while a socket is open and counts the idle time from the release.
func (m *ShellManager) Hold(req shellpod.Request) func() {
	name := ShellName(req.SessionID, req.UserID)
	ctx := context.Background()
	m.touch(ctx, name)
	stop := make(chan struct{})
	finished := make(chan struct{})
	// replica-safe: heartbeats the pod's last-attached annotation in the cluster, which the leader's sweep reads
	go func() {
		defer close(finished)
		t := time.NewTicker(m.cfg.HeartbeatEvery)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				m.touch(ctx, name)
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(stop)
			<-finished
			m.touch(ctx, name)
		})
	}
}

// Close deletes every shell pod of the session, with its Secret and
// NetworkPolicy. A session with none is not an error.
func (m *ShellManager) Close(ctx context.Context, sessionID string) error {
	l, err := m.pods().List(ctx, metav1.ListOptions{LabelSelector: shellSelector() + "," + SessionLabel + "=" + sessionID})
	if err != nil {
		return fmt.Errorf("kube: list shells: %w", err)
	}
	return m.deleteShells(ctx, l.Items)
}

// CloseOtherNodes deletes the session's shells that are pinned to a node
// other than node, for an agent that started there (the repos claim is
// ReadWriteOnce, so the two cannot share it). The launch calls it.
func (m *ShellManager) CloseOtherNodes(ctx context.Context, sessionID, node string) error {
	l, err := m.pods().List(ctx, metav1.ListOptions{LabelSelector: shellSelector() + "," + SessionLabel + "=" + sessionID})
	if err != nil {
		return fmt.Errorf("kube: list shells: %w", err)
	}
	var other []corev1.Pod
	for _, p := range l.Items {
		if n := p.Spec.NodeName; n != "" && n != node {
			other = append(other, p)
		}
	}
	return m.deleteShells(ctx, other)
}

func (m *ShellManager) deleteShells(ctx context.Context, pods []corev1.Pod) error {
	var errs []error
	for i := range pods {
		if err := m.d.deleteAll(ctx, pods[i].Name); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// lastAttached is when a socket was last attached to p: its annotation, else
// the pod's creation (a pod from before the annotation existed). The zero
// time means neither is known.
func lastAttached(p *corev1.Pod) time.Time {
	if t, err := time.Parse(time.RFC3339Nano, p.Annotations[ShellLastAttachedAnnotation]); err == nil {
		return t
	}
	return p.CreationTimestamp.Time
}

// Sweep deletes shells idle (no socket attached for the idle time, by the
// last-attached annotation), older than the maximum age, or ended. It returns
// the pods it deleted. It reads only the cluster, so it is the same on every
// replica; Run it on the leader alone (db.RunAsLeader) so two replicas do not
// both delete.
func (m *ShellManager) Sweep(ctx context.Context) ([]string, error) {
	l, err := m.pods().List(ctx, metav1.ListOptions{LabelSelector: shellSelector()})
	if err != nil {
		return nil, fmt.Errorf("kube: list shells: %w", err)
	}
	now := m.cfg.Now()
	var reaped []string
	for i := range l.Items {
		p := &l.Items[i]
		ended := p.Status.Phase == corev1.PodFailed || p.Status.Phase == corev1.PodSucceeded
		old := !p.CreationTimestamp.IsZero() && now.Sub(p.CreationTimestamp.Time) > m.cfg.MaxAge
		last := lastAttached(p)
		idle := !last.IsZero() && now.Sub(last) > m.cfg.Idle
		if !ended && !old && !idle {
			continue
		}
		if p.DeletionTimestamp == nil {
			if err := m.d.deleteAll(ctx, p.Name); err != nil {
				continue
			}
		}
		reaped = append(reaped, p.Name)
	}
	return reaped, nil
}

// Run sweeps until ctx ends. It does not elect a leader: the caller does.
func (m *ShellManager) Run(ctx context.Context, warn func(error)) {
	// leader: shell-sweep lock (the caller runs this under db.RunAsLeader); the idle clock is the pod's last-attached annotation, which every replica stamps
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

// ShellNode is the node one of the session's live shells is on (where it
// runs, else the node its affinity pins it to), "" for none (IMM-3425).
func (m *ShellManager) ShellNode(ctx context.Context, sessionID string) string {
	l, err := m.pods().List(ctx, metav1.ListOptions{LabelSelector: shellSelector() + "," + SessionLabel + "=" + sessionID})
	if err != nil {
		return ""
	}
	for i := range l.Items {
		p := &l.Items[i]
		if p.DeletionTimestamp != nil || p.Status.Phase == corev1.PodFailed || p.Status.Phase == corev1.PodSucceeded {
			continue
		}
		if p.Spec.NodeName != "" {
			return p.Spec.NodeName
		}
		if n := nodeOfPod(p); n != "" {
			return n
		}
	}
	return ""
}
