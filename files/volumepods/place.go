package volumepods

import (
	"fmt"
	"slices"
	"strings"

	kv "github.com/andrewmyhre/huddle/volumes"
)

// Spec is what the manager needs to serve one volume: the claim's identity
// and what the cluster says about it right now. The API builds it from the
// storage view (volumes.ClaimInfo), never from caller input.
type Spec struct {
	Project string
	Volume  string
	// ReadOnly mounts the claim read-only (ReadOnlyMany alone).
	ReadOnly    bool
	AccessModes []string
	// Mounts are the pods that mount the claim now; PinnedNodes are the nodes
	// its bound volume can only be used from (node-local volumes).
	Mounts      []kv.ClaimMount
	PinnedNodes []string
}

// Claim is the claim the pod mounts.
func (s Spec) Claim() string { return kv.ExtraClaim(s.Project, s.Volume) }

// PodName is the pod's name. It is the per-volume lock: a second create is
// AlreadyExists.
func (s Spec) PodName() string { return PodPrefix + s.Project + "-" + s.Volume }

func (s Spec) hasMode(m string) bool { return slices.Contains(s.AccessModes, m) }

// Placement says which node the broker pod must run on: "" for any node, or
// the one node a ReadWriteOnce claim is attached to or pinned to. It refuses
// (an *Error of kind ErrRefused) what no placement can serve.
//
// A RWX or ROX claim attaches on any node. A RWO claim attaches to one node:
// when a session pod already mounts it the broker joins that node (RWO is per
// node, not per pod). ReadWriteOncePod allows one pod in all, so it is
// refused while a pod holds it.
func Placement(s Spec) (string, error) {
	if s.hasMode("ReadWriteMany") || s.hasMode("ReadOnlyMany") {
		return "", nil
	}
	var nodes []string
	var holders []string
	for _, m := range s.Mounts {
		if strings.HasPrefix(m.Pod, PodPrefix) || (m.Phase != "Running" && m.Phase != "Pending") {
			continue
		}
		holders = append(holders, m.Pod)
		if m.Node == "" {
			return "", refuse("the volume is used by a session that is not scheduled yet; try again in a moment")
		}
		if !slices.Contains(nodes, m.Node) {
			nodes = append(nodes, m.Node)
		}
	}
	if s.hasMode("ReadWriteOncePod") && len(holders) > 0 {
		return "", refuse(fmt.Sprintf("the volume can be used by one pod only and %s holds it; stop that session and try again", holders[0]))
	}
	switch len(nodes) {
	case 0:
		if len(s.PinnedNodes) == 1 {
			return s.PinnedNodes[0], nil
		}
		return "", nil
	case 1:
		if len(s.PinnedNodes) > 0 && !slices.Contains(s.PinnedNodes, nodes[0]) {
			return "", refuse("the volume is in use on a node it cannot be browsed from; stop the session and try again")
		}
		return nodes[0], nil
	default:
		return "", refuse("the volume is in use by sessions on more than one node; stop one and try again")
	}
}
