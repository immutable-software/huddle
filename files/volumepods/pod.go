// Package volumepods starts a files broker pod for one volume on demand and
// reaps it when idle (IMM-3320, docs/files-broker.md "Per-volume broker
// pods"). The pod runs the shared broker's image with the volume's claim
// mounted where broker.FolderOf expects the folder, so the broker and its
// wire protocol are unchanged.
package volumepods

import (
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/andrewmyhre/huddle/files/broker"
)

// Names the admission policy (charts/huddle-platform, <prefix>-volume-broker-pods)
// and the chart's NetworkPolicy match. Change them together.
const (
	PodPrefix      = "fvol-"
	NameLabel      = "app.kubernetes.io/name"
	NameValue      = "huddle-files-volume"
	ComponentLabel = "app.kubernetes.io/component"
	ComponentValue = "volume-broker"
	ProjectLabel   = "huddle-go/project"
	VolumeLabel    = "huddle-go/volume"
	// LastUsedAnnotation is when any replica last used the pod (RFC 3339);
	// the leader reaps by it.
	LastUsedAnnotation       = "huddle-go/last-used"
	DefaultSecret            = "huddle-files-token"
	Port                     = 8081
	hostnameLabel            = "kubernetes.io/hostname"
	containerName            = "files"
	claimVolume              = "claim"
	brokerUID          int64 = 10001
)

// KeyPrefix marks a project key as served by a volume pod. The resolver adds
// it; the dispatcher strips it, so the broker never sees it.
const KeyPrefix = "vp:"

// Selector selects every broker pod this package makes.
const Selector = ComponentLabel + "=" + ComponentValue

func ptr[T any](v T) *T { return &v }

// Pod is the pod for spec, on node when node is not empty.
func (m *Manager) pod(s Spec, node string) *corev1.Pod {
	mountPath := "/data/" + s.Claim()
	p := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:        s.PodName(),
			Namespace:   m.cfg.Namespace,
			Annotations: map[string]string{LastUsedAnnotation: m.cfg.Now().UTC().Format(time.RFC3339)},
			Labels: map[string]string{
				NameLabel: NameValue, ComponentLabel: ComponentValue,
				ProjectLabel: s.Project, VolumeLabel: s.Volume,
				"app.kubernetes.io/part-of": "huddle-go",
			},
		},
		Spec: corev1.PodSpec{
			RestartPolicy:                corev1.RestartPolicyAlways,
			AutomountServiceAccountToken: ptr(false),
			EnableServiceLinks:           ptr(false),
			SecurityContext: &corev1.PodSecurityContext{
				RunAsNonRoot:        ptr(true),
				RunAsUser:           ptr(brokerUID),
				RunAsGroup:          ptr(brokerUID),
				FSGroup:             ptr(brokerUID),
				FSGroupChangePolicy: ptr(corev1.FSGroupChangeOnRootMismatch),
				SeccompProfile:      &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
			},
			Containers: []corev1.Container{{
				Name:  containerName,
				Image: m.cfg.Image,
				Env: []corev1.EnvVar{
					{Name: "HUDDLE_FILES_ROOT", Value: "/data"},
					{Name: "HUDDLE_FILES_LOG_LEVEL", Value: "info"},
					{Name: "HUDDLE_FILES_TOKEN", ValueFrom: &corev1.EnvVarSource{
						SecretKeyRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: m.cfg.SecretName}, Key: "token"}}},
				},
				Ports: []corev1.ContainerPort{{Name: "http", ContainerPort: Port}},
				ReadinessProbe: &corev1.Probe{
					ProbeHandler:  corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: "/healthz", Port: intstr.FromString("http")}},
					PeriodSeconds: 2,
				},
				LivenessProbe: &corev1.Probe{
					ProbeHandler:        corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: "/healthz", Port: intstr.FromString("http")}},
					InitialDelaySeconds: 5, PeriodSeconds: 10, FailureThreshold: 3,
				},
				Resources: corev1.ResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("50m"), corev1.ResourceMemory: resource.MustParse("64Mi"), corev1.ResourceEphemeralStorage: resource.MustParse("16Mi")},
					Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m"), corev1.ResourceMemory: resource.MustParse("256Mi"), corev1.ResourceEphemeralStorage: resource.MustParse("128Mi")},
				},
				SecurityContext: &corev1.SecurityContext{
					AllowPrivilegeEscalation: ptr(false),
					ReadOnlyRootFilesystem:   ptr(true),
					Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
				},
				VolumeMounts: []corev1.VolumeMount{{Name: claimVolume, MountPath: mountPath, ReadOnly: s.ReadOnly}},
			}},
			Volumes: []corev1.Volume{{Name: claimVolume, VolumeSource: corev1.VolumeSource{
				PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: s.Claim(), ReadOnly: s.ReadOnly}}}},
		},
	}
	if node != "" {
		p.Spec.Affinity = &corev1.Affinity{NodeAffinity: &corev1.NodeAffinity{
			RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{{
				MatchExpressions: []corev1.NodeSelectorRequirement{{Key: hostnameLabel, Operator: corev1.NodeSelectorOpIn, Values: []string{node}}},
			}}}}}
	}
	return p
}

// Pod builds the pod the manager would create (tests and the admission test).
func (m *Manager) Pod(s Spec, node string) *corev1.Pod { return m.pod(s, node) }

// keyOf is the broker's project key for the pod's volume.
func keyOf(p *corev1.Pod) (string, bool) {
	proj, vol := p.Labels[ProjectLabel], p.Labels[VolumeLabel]
	if proj == "" || vol == "" {
		return "", false
	}
	return broker.VolumeKey(proj, vol), true
}

// podReady reports a Ready pod with an IP.
func podReady(p *corev1.Pod) bool {
	if p.Status.PodIP == "" || p.Status.Phase != corev1.PodRunning {
		return false
	}
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.PodReady {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}
