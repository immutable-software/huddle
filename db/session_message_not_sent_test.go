package db

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	sqlc "github.com/andrewmyhre/huddle/db/sqlc"
)

// TestNotSentMessageNeverDelivered (IMM-3353, migration 000136): a message
// stored with agent_delivery not_sent is settled at insert (not queued,
// completed_at its sent_at), the resume sweep never lists its session for it,
// and the table's check refuses every write that would deliver it: started,
// consumed, or queued again. An ordinary message is unchanged.
func TestNotSentMessageNeverDelivered(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pool := conversationPool(t)
	q := sqlc.New(pool)
	project := testUUID(t, "99999999-9999-4999-8999-999999993353")
	newProject(t, pool, project, "notsent")
	conv := newTestUUID(t, 3353)
	createConversation(t, q, pool, conv, project, "running")

	sent := time.Now().UTC().Truncate(time.Microsecond)
	msg := func(n int32, delivery, reason string) sqlc.InsertSessionMessageParams {
		return sqlc.InsertSessionMessageParams{
			SessionID: conv, Generation: 1, N: n, PromptID: "p", Prompt: "hi",
			SentAt: pgtype.Timestamptz{Time: sent, Valid: true}, CreatedBy: "u1",
			AgentDelivery: delivery, AgentDeliveryReason: reason,
		}
	}
	if _, err := q.InsertSessionMessage(ctx, msg(1, "", "")); err != nil {
		t.Fatal(err)
	}
	if n, err := q.InsertSessionMessage(ctx, msg(2, "not_sent", "subscription_owner_only")); err != nil || n != 1 {
		t.Fatalf("insert not sent = %d, %v", n, err)
	}
	ms, err := q.ListSessionMessages(ctx, conv)
	if err != nil || len(ms) != 2 {
		t.Fatalf("messages = %+v, %v", ms, err)
	}
	if m := ms[0]; !m.Queued || m.CompletedAt.Valid || m.AgentDelivery != "" {
		t.Errorf("ordinary message = %+v, want queued and open", m)
	}
	if m := ms[1]; m.Queued || !m.CompletedAt.Time.Equal(sent) || m.AgentDelivery != "not_sent" || m.AgentDeliveryReason != "subscription_owner_only" {
		t.Errorf("not sent message = %+v, want settled at sent_at", m)
	}

	// Refused by the check: a reason without the mark, the mark without one,
	// an unknown value.
	for i, bad := range []sqlc.InsertSessionMessageParams{
		msg(3, "", "subscription_owner_only"), msg(4, "not_sent", ""), msg(5, "later", "x"),
	} {
		if _, err := q.InsertSessionMessage(ctx, bad); sqlState(err) != "23514" {
			t.Errorf("bad insert %d = %v, want a check violation", i, err)
		}
	}

	// Never started, consumed or queued again.
	if _, err := q.StartSessionMessage(ctx, sqlc.StartSessionMessageParams{SessionID: conv, Generation: 1, N: 2, TurnID: "t"}); sqlState(err) != "23514" {
		t.Errorf("start = %v, want a check violation", err)
	}
	if _, err := q.ConsumeSessionMessage(ctx, sqlc.ConsumeSessionMessageParams{SessionID: conv, Generation: 1, N: 2, ConsumedAt: pgtype.Timestamptz{Time: sent, Valid: true}}); sqlState(err) != "23514" {
		t.Errorf("consume = %v, want a check violation", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE session_messages SET queued = true WHERE session_id = $1 AND n = 2`, conv); sqlState(err) != "23514" {
		t.Errorf("queue again = %v, want a check violation", err)
	}

	// The resume sweep: idle with only the not-sent message open lists nothing.
	if _, err := q.CompleteSessionMessage(ctx, sqlc.CompleteSessionMessageParams{SessionID: conv, Generation: 1, N: 1, TurnID: "t1",
		CompletedAt: pgtype.Timestamptz{Time: sent, Valid: true}, Success: pgtype.Bool{Bool: true, Valid: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE sessions SET status = 'idle' WHERE id = $1`, conv); err != nil {
		t.Fatal(err)
	}
	ids, err := q.ListSessionsWithQueuedMessages(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if id == conv {
			t.Error("the sweep lists a session whose only open message is not sent to the agent")
		}
	}
}
