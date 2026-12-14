package linear

import "testing"

func TestStageOf(t *testing.T) {
	ov := map[string]Stage{"QA": StageInReview, "Waiting": StageBlocked, "bad": "nonsense"}
	cases := []struct {
		name, typ, state string
		ov               map[string]Stage
		want             Stage
		ok               bool
	}{
		{"backlog", "backlog", "Backlog", nil, StageTodo, true},
		{"triage", "triage", "Triage", nil, StageTodo, true},
		{"unstarted", "unstarted", "Todo", nil, StageTodo, true},
		{"started plain", "started", "In Progress", nil, StageInProgress, true},
		{"started blocked", "started", "Blocked", nil, StageBlocked, true},
		{"started block lower", "started", "blocked by infra", nil, StageBlocked, true},
		{"started review", "started", "In Review", nil, StageInReview, true},
		{"started code review upper", "started", "CODE REVIEW", nil, StageInReview, true},
		{"block beats review", "started", "Blocked in review", nil, StageBlocked, true},
		{"started empty name", "started", "", nil, StageInProgress, true},
		{"completed", "completed", "Done", nil, StageDone, true},
		{"completed name ignored", "completed", "Blocked", nil, StageDone, true},
		{"unstarted name ignored", "unstarted", "In Review", nil, StageTodo, true},
		{"canceled", "canceled", "Canceled", nil, StageCanceled, true},
		{"cancelled spelling", "cancelled", "Duplicate", nil, StageCanceled, true},
		{"type case and space", " Started ", "Review", nil, StageInReview, true},
		{"unknown type", "paused", "Paused", nil, "", false},
		{"empty type", "", "In Progress", nil, "", false},
		{"empty everything", "", "", nil, "", false},
		{"override exact", "started", "QA", ov, StageInReview, true},
		{"override case-insensitive", "started", "qa", ov, StageInReview, true},
		{"override beats type", "completed", "Waiting", ov, StageBlocked, true},
		{"override beats name rule", "started", "waiting", map[string]Stage{"Waiting": StageDone}, StageDone, true},
		{"override applies to unknown type", "", "QA", ov, StageInReview, true},
		{"override is exact, not substring", "started", "QA pass", ov, StageInProgress, true},
		{"invalid override value ignored", "started", "bad", ov, StageInProgress, true},
		{"empty name no override", "started", "", map[string]Stage{"": StageDone}, StageInProgress, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := StageOf(c.typ, c.state, c.ov)
			if got != c.want || ok != c.ok {
				t.Fatalf("StageOf(%q, %q) = %q, %v; want %q, %v", c.typ, c.state, got, ok, c.want, c.ok)
			}
		})
	}
}
