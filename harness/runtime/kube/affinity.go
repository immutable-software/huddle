package kube

import (
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

// preferredWeight is the weight of every preferred node term (IMM-3205).
const preferredWeight = 100

// ParsePreferredNodes reads the preferred node affinity setting (IMM-3205):
// terms separated by ";", each `key Operator v1,v2`. The operators are In and
// NotIn (values required) and Exists and DoesNotExist (no values). Each term
// becomes one PREFERRED scheduling term of weight 100: the scheduler favours
// matching nodes but still places the pod elsewhere when none fits, so a
// term never makes a pod unschedulable. Empty input returns nil. Any
// malformed term is an error, so a typo refuses startup instead of silently
// doing nothing.
func ParsePreferredNodes(s string) (*corev1.Affinity, error) {
	reqs, err := parseNodeRequirements(s, "preferred")
	if err != nil || len(reqs) == 0 {
		return nil, err
	}
	var terms []corev1.PreferredSchedulingTerm
	for _, req := range reqs {
		terms = append(terms, corev1.PreferredSchedulingTerm{
			Weight:     preferredWeight,
			Preference: corev1.NodeSelectorTerm{MatchExpressions: []corev1.NodeSelectorRequirement{req}},
		})
	}
	return &corev1.Affinity{NodeAffinity: &corev1.NodeAffinity{PreferredDuringSchedulingIgnoredDuringExecution: terms}}, nil
}

// ParseRequiredNodes reads the required node affinity setting (IMM-3621), in
// the same `key Operator v1,v2` syntax as ParsePreferredNodes. Every term is a
// match expression of ONE required node selector term, so they are ANDed: a
// node must satisfy all of them. A pod no node satisfies stays Pending, which
// is the point: unlike the preferred form it can never land on an excluded
// node. Empty input returns nil.
func ParseRequiredNodes(s string) (*corev1.NodeSelector, error) {
	reqs, err := parseNodeRequirements(s, "required")
	if err != nil || len(reqs) == 0 {
		return nil, err
	}
	return &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{{MatchExpressions: reqs}}}, nil
}

// buildAffinity combines both settings into one pod affinity, nil when both
// are empty.
func buildAffinity(preferred, required string) (*corev1.Affinity, error) {
	a, err := ParsePreferredNodes(preferred)
	if err != nil {
		return nil, err
	}
	r, err := ParseRequiredNodes(required)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return a, nil
	}
	if a == nil {
		a = &corev1.Affinity{NodeAffinity: &corev1.NodeAffinity{}}
	}
	a.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution = r
	return a, nil
}

// parseNodeRequirements parses terms separated by ";" into node selector
// requirements. kind names the setting in errors.
func parseNodeRequirements(s, kind string) ([]corev1.NodeSelectorRequirement, error) {
	var out []corev1.NodeSelectorRequirement
	for _, raw := range strings.Split(s, ";") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		f := strings.Fields(raw)
		if len(f) < 2 || len(f) > 3 {
			return nil, fmt.Errorf("%s node term %q: want `key Operator v1,v2`", kind, raw)
		}
		if errs := validation.IsQualifiedName(f[0]); len(errs) > 0 {
			return nil, fmt.Errorf("%s node term %q: key: %s", kind, raw, strings.Join(errs, "; "))
		}
		req := corev1.NodeSelectorRequirement{Key: f[0], Operator: corev1.NodeSelectorOperator(f[1])}
		switch req.Operator {
		case corev1.NodeSelectorOpIn, corev1.NodeSelectorOpNotIn:
			if len(f) != 3 {
				return nil, fmt.Errorf("%s node term %q: %s needs values", kind, raw, f[1])
			}
			for _, v := range strings.Split(f[2], ",") {
				if v == "" {
					return nil, fmt.Errorf("%s node term %q: empty value", kind, raw)
				}
				if errs := validation.IsValidLabelValue(v); len(errs) > 0 {
					return nil, fmt.Errorf("%s node term %q: value %q: %s", kind, raw, v, strings.Join(errs, "; "))
				}
				req.Values = append(req.Values, v)
			}
		case corev1.NodeSelectorOpExists, corev1.NodeSelectorOpDoesNotExist:
			if len(f) != 2 {
				return nil, fmt.Errorf("%s node term %q: %s takes no values", kind, raw, f[1])
			}
		default:
			return nil, fmt.Errorf("%s node term %q: operator %q is not In, NotIn, Exists or DoesNotExist", kind, raw, f[1])
		}
		out = append(out, req)
	}
	return out, nil
}
