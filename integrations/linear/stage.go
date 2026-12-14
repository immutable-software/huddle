package linear

import "strings"

// Stage is the coarse stage of a session's linked Linear issue (IMM-3367,
// docs/design/linear-integration.md section 3). The header pip is coloured by
// it.
type Stage string

const (
	StageTodo       Stage = "todo"
	StageInProgress Stage = "in_progress"
	StageBlocked    Stage = "blocked"
	StageInReview   Stage = "in_review"
	StageDone       Stage = "done"
	StageCanceled   Stage = "canceled"
)

// Stages lists every stage, in workflow order.
var Stages = []Stage{StageTodo, StageInProgress, StageBlocked, StageInReview, StageDone, StageCanceled}

// Valid reports whether s is one of the known stages.
func (s Stage) Valid() bool {
	for _, k := range Stages {
		if s == k {
			return true
		}
	}
	return false
}

// StageOf maps a Linear workflow state to a stage. overrides maps a state
// name to a stage (the organization's stage_overrides); a name matches
// case-insensitively and ignoring surrounding space, and an override always
// wins, whatever the state's type. Without one, the type decides: backlog,
// triage and unstarted are todo, completed is done, canceled is canceled, and
// started is in_review when the name contains "review", blocked when it
// contains "block", otherwise in_progress ("block" is checked first, so
// "Blocked in review" reads blocked). The name rules apply only to started
// states. An unknown or empty type has no stage: ok is false (the caller shows
// the plain key).
func StageOf(stateType, stateName string, overrides map[string]Stage) (Stage, bool) {
	name := strings.ToLower(strings.TrimSpace(stateName))
	if name != "" {
		for k, v := range overrides {
			if v.Valid() && strings.ToLower(strings.TrimSpace(k)) == name {
				return v, true
			}
		}
	}
	switch strings.ToLower(strings.TrimSpace(stateType)) {
	case "triage", "backlog", "unstarted":
		return StageTodo, true
	case "started":
		switch {
		case strings.Contains(name, "block"):
			return StageBlocked, true
		case strings.Contains(name, "review"):
			return StageInReview, true
		}
		return StageInProgress, true
	case "completed":
		return StageDone, true
	case "canceled", "cancelled":
		return StageCanceled, true
	}
	return "", false
}
