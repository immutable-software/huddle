package kube

import (
	"context"
	"time"

	"go.uber.org/zap"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/andrewmyhre/huddle/harness/runtime"
)

// ShellPlacer is the session shell manager as the launch sees it (IMM-3425,
// docs/design/session-shell.md, placement). /repos is ReadWriteOnce, so the
// agent and a shell of its session must share a node.
type ShellPlacer interface {
	// ShellNode is the node a live shell of the session is on, "" for none.
	ShellNode(ctx context.Context, sessionID string) string
	// CloseOtherNodes closes the session's shells on any node but node.
	CloseOtherNodes(ctx context.Context, sessionID, node string) error
}

// SetShellPlacer makes launches prefer the node of the session's shell pod
// and close shells the agent did not land beside. nil turns it off.
func (d *Driver) SetShellPlacer(p ShellPlacer) {
	if p == nil {
		d.shells.Store(nil)
		return
	}
	d.shells.Store(&p)
}

// shellPlacer is the placer a launch of spec uses, nil when there is none or
// the launch has no session or no volumes of its own.
func (d *Driver) shellPlacer(spec runtime.Spec) ShellPlacer {
	p := d.shells.Load()
	if p == nil || spec.Scratch || spec.SessionID == "" {
		return nil
	}
	return *p
}

func (d *Driver) shellNode(ctx context.Context, spec runtime.Spec) string {
	if p := d.shellPlacer(spec); p != nil {
		return p.ShellNode(ctx, spec.SessionID)
	}
	return ""
}

// preferNode adds a PREFERRED hostname term to the pod: the scheduler favours
// the node but still places the pod elsewhere when it cannot go there, which
// harness admission allows (a required term it does not).
func preferNode(pod *corev1.Pod, node string) {
	if pod.Spec.Affinity == nil {
		pod.Spec.Affinity = &corev1.Affinity{}
	}
	if pod.Spec.Affinity.NodeAffinity == nil {
		pod.Spec.Affinity.NodeAffinity = &corev1.NodeAffinity{}
	}
	na := pod.Spec.Affinity.NodeAffinity
	na.PreferredDuringSchedulingIgnoredDuringExecution = append(na.PreferredDuringSchedulingIgnoredDuringExecution, corev1.PreferredSchedulingTerm{
		Weight: preferredWeight,
		Preference: corev1.NodeSelectorTerm{MatchExpressions: []corev1.NodeSelectorRequirement{{
			Key: HostnameLabel, Operator: corev1.NodeSelectorOpIn, Values: []string{node},
		}}},
	})
}

// closeShellsWhenPlaced waits (in the background, at most the start deadline)
// for the agent pod to get a node and closes the session's shells on any
// other ("the agent started on another node").
func (d *Driver) closeShellsWhenPlaced(name string, spec runtime.Spec) {
	placer := d.shellPlacer(spec)
	if placer == nil {
		return
	}
	// replica-unsafe: IMM-3459 placement caps are counted per process, so the cap is N times larger
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), d.deadline)
		defer cancel()
		tick := time.NewTicker(d.poll)
		defer tick.Stop()
		for {
			cctx, ccancel := context.WithTimeout(ctx, d.timeout)
			p, err := d.client.CoreV1().Pods(d.ns).Get(cctx, name, metav1.GetOptions{})
			ccancel()
			switch {
			case apierrors.IsNotFound(err):
				return
			case err == nil && p.Spec.NodeName != "":
				if err := placer.CloseOtherNodes(ctx, spec.SessionID, p.Spec.NodeName); err != nil {
					d.log.Warn("kube: closing session shells on other nodes failed", zap.String("pod", name), zap.Error(err))
				}
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
}
