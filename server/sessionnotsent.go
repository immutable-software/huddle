package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"

	"github.com/andrewmyhre/go-web-base/core/logging"
	"github.com/andrewmyhre/huddle/db/sqlc"
)

// Messages the agent never receives (IMM-3353).
//
// A participant who may post to a conversation but may not run its model (a
// conversation on its owner's Claude subscription, the sender not the owner,
// and no share: checkSubscriptionSend) still sends to the chat. The message
// is stored with agent_delivery not_sent, shown and streamed to everyone like
// any other, and answered 201. It is never delivered to the harness and
// starts no turn, now or later:
//
//   - with a run in flight here it goes to the run's accept loop, which stores
//     it (acceptNotSent) and never makes it one of the run's prompts, the only
//     messages the run sends;
//   - otherwise it is inserted directly, settled (not queued), without a
//     resume: nothing is launched for it;
//   - the resume of queued messages and the sweep that resumes sessions with
//     queued messages read only queued rows, and the table's check keeps a
//     not_sent row from ever being queued, started or consumed.
//
// A project token is still refused (403), and the owner, or anyone once the
// owner shares the subscription, sends as before.

// errNotSentExtras refuses what only the agent would use on a message the agent
// never receives.
func errNotSentExtras(field string) error {
	return huma.Error422UnprocessableEntity("this message goes to the chat but not to the agent (only the owner of the Claude subscription can run this conversation's model), so it cannot carry "+field, &huma.ErrorDetail{
		Location: "body." + field, Message: field + " is only for a message the agent receives",
	})
}

// sendNotSent posts in's message to row's chat without sending it to the
// agent, for reason. k is its idempotency key, already checked against the
// messages the session holds.
func (a *SessionAPI) sendNotSent(ctx context.Context, row sqlc.Session, in *SendConversationMessageInput, by string, k keyedSend, reason string) (*SendConversationMessageOutput, error) {
	switch {
	case len(in.Body.Attachments) > 0:
		return nil, errNotSentExtras("attachments")
	case len(in.Body.OutputSchema) > 0 && string(in.Body.OutputSchema) != "null":
		return nil, errNotSentExtras("output_schema")
	case in.Body.Temperature != nil:
		return nil, errNotSentExtras("temperature")
	case in.Body.Fresh:
		return nil, errNotSentExtras("fresh")
	}
	if strings.TrimSpace(in.Body.Message) == "" {
		return nil, huma.Error422UnprocessableEntity("message must not be blank")
	}
	id := uuidString(row.ID)
	reread := func() error {
		var err error
		if row, err = a.q.GetSession(ctx, row.ID); errors.Is(err, pgx.ErrNoRows) {
			return errNoSuchSession()
		} else if err != nil {
			return a.internal(ctx, "read session", err)
		}
		return nil
	}
	for range sessionSendRounds {
		if r := a.runner.activeSession(id); r != nil {
			res, handed, err := r.sendTaken(ctx, labPromptReq{text: in.Body.Message, author: by, keyed: k, notSent: reason})
			if err == nil {
				err = res.err
			}
			switch {
			case errors.Is(err, errIdempotencyMismatch):
				return nil, idempotencyMismatch()
			case err == nil && res.replay != nil:
				return a.messageReplayed(ctx, row, *res.replay), nil
			case errors.Is(err, errLabRunEnded):
				select {
				case <-r.finished:
				case <-ctx.Done():
					return nil, huma.Error503ServiceUnavailable("the conversation is still ending; try again")
				}
				if err := reread(); err != nil {
					return nil, err
				}
				continue
			case err != nil && handed:
				return nil, huma.Error503ServiceUnavailable("the request ended before the message was stored; it may have been, so read the conversation's messages before sending it again")
			case err != nil:
				return nil, huma.Error503ServiceUnavailable("the message was not sent; try again")
			case res.notSent == nil:
				return nil, a.internal(ctx, "post a message not sent to the agent", errors.New("the run gave no message"))
			}
			return a.notSentPosted(ctx, row, *res.notSent), nil
		}
		// A resume here is under way: once its run is in flight the message
		// goes to it.
		if ch := a.runner.resumingC(id); ch != nil {
			select {
			case <-ch:
			case <-ctx.Done():
				return nil, huma.Error503ServiceUnavailable("the conversation is still starting; try again")
			}
			if err := reread(); err != nil {
				return nil, err
			}
			continue
		}
		m, replay, err := a.storeNotSent(ctx, row, in.Body.Message, by, k, reason)
		switch {
		case errors.Is(err, errResumeBusy):
			if err := reread(); err != nil {
				return nil, err
			}
			continue
		case err != nil:
			return nil, err
		case replay != nil:
			return a.messageReplayed(ctx, row, *replay), nil
		}
		return a.notSentPosted(ctx, row, m), nil
	}
	return nil, huma.Error409Conflict(errSessionBusy.Error())
}

// storeNotSent inserts a message not sent to the agent into row, a session
// with no run here, under the resume guard so that no resume here launches
// meanwhile: a launch reads the stored messages after its claim, and the
// insert is fenced on row's generation, so either the launch numbers after
// this message or the insert stores nothing and the caller tries again
// (errResumeBusy). Nothing is launched or resumed.
func (a *SessionAPI) storeNotSent(ctx context.Context, row sqlc.Session, text, by string, k keyedSend, reason string) (ConversationMessage, *ConversationMessage, error) {
	id := uuidString(row.ID)
	done, ok := a.runner.beginResume(id)
	if !ok {
		return ConversationMessage{}, nil, errResumeBusy
	}
	defer done()
	if a.runner.activeSession(id) != nil {
		return ConversationMessage{}, nil, errResumeBusy
	}
	switch {
	case sessionInFlightStatus(row.Status):
		// In flight on another server, whose run numbers the messages.
		return ConversationMessage{}, nil, huma.Error409Conflict(errRunningElsewhere.Error())
	case !sessionResumable(row.Status):
		return ConversationMessage{}, nil, huma.Error409Conflict(errSessionEnded.Error() + " (" + row.Status + ") and takes no more messages")
	}
	msgs, err := a.q.ListSessionMessages(ctx, row.ID)
	if err != nil {
		return ConversationMessage{}, nil, a.internal(ctx, "list session messages", err)
	}
	if k.key != "" {
		m, found, err := storedKeyed(msgs, k, a.runner.now())
		switch {
		case err != nil:
			return ConversationMessage{}, nil, idempotencyMismatch()
		case found:
			cm := maskQueued(row, m)
			return ConversationMessage{}, &cm, nil
		}
	}
	n := int32(1)
	for _, m := range msgs {
		n = max(n, m.N+1)
	}
	now := a.runner.now()
	arg := sqlc.InsertSessionMessageParams{
		SessionID: row.ID, Generation: row.Generation, N: n, PromptID: fmt.Sprintf("conv-%s-%d", id, n), Prompt: text,
		SentAt: pgtype.Timestamptz{Time: now, Valid: true}, CreatedBy: by,
		IdempotencyKey: pgtype.Text{String: k.key, Valid: k.key != ""}, RequestHash: k.hash,
		AgentDelivery: AgentDeliveryNotSent, AgentDeliveryReason: reason,
	}
	stored, err := a.q.InsertSessionMessage(ctx, arg)
	switch {
	case isUniqueViolation(err) || (err == nil && stored == 0):
		// Another message took the number, or a launch elsewhere moved the
		// generation since row was read: read it again and retry.
		return ConversationMessage{}, nil, errResumeBusy
	case err != nil:
		return ConversationMessage{}, nil, a.internal(ctx, "store a message not sent to the agent", err)
	}
	return ConversationMessage{
		N: int(n), PromptID: arg.PromptID, Message: text, SentAt: now, CompletedAt: &now,
		CreatedBy: by, AgentDelivery: AgentDeliveryNotSent, AgentDeliveryReason: reason,
	}, nil, nil
}

// notSentPosted is the 201 of a message posted to the chat and not sent to
// the agent; the session's streams are woken so every participant sees it.
func (a *SessionAPI) notSentPosted(ctx context.Context, row sqlc.Session, m ConversationMessage) *SendConversationMessageOutput {
	a.log.Info("session message posted, not sent to the agent",
		zap.String("scope", logging.ScopeAPI),
		zap.String("request_id", RequestIDFromContext(ctx)),
		zap.String("session_id", uuidString(row.ID)),
		zap.Int("n", m.N), zap.String("reason", m.AgentDeliveryReason))
	a.wakeStream(uuidString(row.ID))
	out := &SendConversationMessageOutput{Status: http.StatusCreated}
	out.Body.Message = m
	return out
}
