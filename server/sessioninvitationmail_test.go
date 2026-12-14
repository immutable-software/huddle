package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
	huddlemail "github.com/andrewmyhre/huddle/mail"
)

// The inviter's confirmation (IMM-3321): the message, and what the invite
// paths send, over the participants rig and its in-memory store.

func TestSessionInviteConfirmationRender(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 13, 9, 5, 0, 0, time.UTC)
	t.Run("one invitee", func(t *testing.T) {
		subject, text, htmlBody := SessionInviteConfirmation{
			Invitees: []string{"Bob Brown"}, Session: "Roadmap", Project: "Web", Organization: "Acme",
			Link: "https://huddle.example.org/?session=abc", At: at,
		}.Render()
		if subject != "You invited Bob Brown to Roadmap" {
			t.Errorf("subject = %q", subject)
		}
		for _, want := range []string{
			"You invited Bob Brown to the session Roadmap in the project Web (organization Acme) on Huddle at 09:05 UTC on 13 December 2026.",
			"Open the session: https://huddle.example.org/?session=abc",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("text lacks %q:\n%s", want, text)
			}
		}
		for _, want := range []string{
			"<strong>Bob Brown</strong>", "<strong>Roadmap</strong>", "<strong>Web</strong>", "<strong>Acme</strong>",
			`<a href="https://huddle.example.org/?session=abc">Open the session</a>`,
		} {
			if !strings.Contains(htmlBody, want) {
				t.Errorf("html lacks %q:\n%s", want, htmlBody)
			}
		}
		if strings.Contains(htmlBody, "<ul>") || strings.Contains(text, "- ") {
			t.Errorf("one invitee should not be listed:\n%s", text)
		}
	})
	t.Run("several invitees", func(t *testing.T) {
		subject, text, htmlBody := SessionInviteConfirmation{
			Invitees: []string{"Bob", "Carol", "Pam"}, Session: "Roadmap", Project: "Web", Organization: "Acme", At: at,
		}.Render()
		if subject != "You invited 3 people to Roadmap" {
			t.Errorf("subject = %q", subject)
		}
		if !strings.Contains(text, "- Bob\n- Carol\n- Pam\n") {
			t.Errorf("text does not list the three:\n%s", text)
		}
		if !strings.Contains(htmlBody, "<li>Carol</li>") || !strings.Contains(htmlBody, "<ul>") {
			t.Errorf("html does not list the three:\n%s", htmlBody)
		}
		if strings.Contains(text, "Open the session") || strings.Contains(htmlBody, "<a ") {
			t.Errorf("no link was given, but the message has one:\n%s", text)
		}
	})
	t.Run("escaping and line breaks", func(t *testing.T) {
		subject, text, htmlBody := SessionInviteConfirmation{
			Invitees: []string{"Eve <script>\nalert(1)</script>"}, Session: "A & B \"quoted\"\r\nBcc: evil@example.org",
			Project: "<b>P</b>", Organization: "O\nBcc: x@example.org", Link: "https://huddle.example.org/?a=1&b=<2>", At: at,
		}.Render()
		if strings.ContainsAny(subject, "\r\n") {
			t.Errorf("subject has a line break: %q", subject)
		}
		if strings.Contains(htmlBody, "<script>") || strings.Contains(htmlBody, "<b>P</b>") {
			t.Errorf("html has raw markup:\n%s", htmlBody)
		}
		for _, want := range []string{"&lt;script&gt; alert(1)&lt;/script&gt;", "A &amp; B &#34;quoted&#34;", "&lt;b&gt;P&lt;/b&gt;",
			`href="https://huddle.example.org/?a=1&amp;b=&lt;2&gt;"`} {
			if !strings.Contains(htmlBody, want) {
				t.Errorf("html lacks %q:\n%s", want, htmlBody)
			}
		}
		if !strings.Contains(subject, "Eve <script>") || strings.Contains(subject, "\n") {
			t.Errorf("subject = %q: the name is one line, not escaped (the header is not HTML)", subject)
		}
		for _, line := range strings.Split(text, "\n") {
			if strings.HasPrefix(line, "Bcc:") {
				t.Errorf("a value started a line of the text: %q", line)
			}
		}
	})
	t.Run("no names, no title", func(t *testing.T) {
		subject, _, _ := SessionInviteConfirmation{Invitees: []string{" "}, At: at}.Render()
		if subject != "You invited a person to a session" {
			t.Errorf("subject = %q", subject)
		}
	})
}

func TestSessionInvitationEmailRender(t *testing.T) {
	t.Parallel()
	t.Run("content", func(t *testing.T) {
		subject, text, htmlBody := SessionInvitationEmail{
			Inviter: "Alice Ames", Session: "Roadmap", Project: "Web", Organization: "Acme",
			Link: "https://huddle.example.org/?session=abc",
		}.Render()
		if subject != "Alice Ames invited you to Roadmap" {
			t.Errorf("subject = %q", subject)
		}
		for _, want := range []string{
			"Alice Ames invited you to the session Roadmap in the project Web (organization Acme) on Huddle.",
			"Open the session: https://huddle.example.org/?session=abc",
			"The invitation shows at the top of your sessions list on Huddle",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("text lacks %q:\n%s", want, text)
			}
		}
		for _, want := range []string{
			"<strong>Roadmap</strong>", "<strong>Web</strong>", "<strong>Acme</strong>",
			`<a href="https://huddle.example.org/?session=abc">Open the session</a>`,
			"The invitation shows at the top of your sessions list on Huddle",
		} {
			if !strings.Contains(htmlBody, want) {
				t.Errorf("html lacks %q:\n%s", want, htmlBody)
			}
		}
	})
	t.Run("no link and no names", func(t *testing.T) {
		subject, text, htmlBody := SessionInvitationEmail{Project: "Web", Organization: "Acme"}.Render()
		if subject != "Someone invited you to a session" {
			t.Errorf("subject = %q", subject)
		}
		if strings.Contains(text, "Open the session:") || strings.Contains(htmlBody, "<a ") {
			t.Errorf("no public address, yet a link:\n%s", text)
		}
	})
	t.Run("escaping", func(t *testing.T) {
		subject, text, htmlBody := SessionInvitationEmail{
			Inviter: "<b>Mal</b>\r\nBcc: x@example.org", Session: "<script>alert(1)</script>", Project: "Web & \"co\"", Organization: "Acme",
			Link: "https://huddle.example.org/?session=a&b=\"c\"",
		}.Render()
		if strings.ContainsAny(subject, "\r\n") || strings.ContainsAny(text, "\r") {
			t.Errorf("a line break leaked:\nsubject %q\n%s", subject, text)
		}
		if strings.Contains(htmlBody, "<script>") || strings.Contains(htmlBody, "<b>Mal") {
			t.Errorf("markup not escaped:\n%s", htmlBody)
		}
		for _, want := range []string{"&lt;script&gt;", "&lt;b&gt;Mal&lt;/b&gt;", "Web &amp; &#34;co&#34;", "a&amp;b=&#34;c&#34;"} {
			if !strings.Contains(htmlBody, want) {
				t.Errorf("html lacks %q:\n%s", want, htmlBody)
			}
		}
	})
}

// sentTo is the emails in sent addressed to one recipient.
func sentTo(sent []huddlemail.Message, to string) []huddlemail.Message {
	var out []huddlemail.Message
	for _, m := range sent {
		if slices.Contains(m.To, to) {
			out = append(out, m)
		}
	}
	return out
}

// inviteSendSender is the sender the send tests use: it records what it was
// given, and whether the invited person's row was already stored when it ran.
type inviteSendSender struct {
	rig          *partRig
	session      pgtype.UUID
	user         string
	storedAtSend bool
	sent         []huddlemail.Message
}

func (s *inviteSendSender) Send(_ context.Context, m huddlemail.Message) (string, error) {
	s.rig.db.mu.Lock()
	p, ok := s.rig.db.participants[readKey{s.user, s.session}]
	s.rig.db.mu.Unlock()
	s.storedAtSend = ok && p.State == ParticipantInvited
	s.sent = append(s.sent, m)
	return "fake", nil
}

// newInviteMailRig is the participants rig with an organization for the
// project, the people's addresses, and an email backend that is found and
// enabled as the arguments say. It returns the sender the backend uses.
func newSessionInviteRig(t *testing.T, found, enabled bool, sender huddlemail.Sender) *partRig {
	t.Helper()
	rig := newPartRig(t)
	pid, err := parseUUID(rig.project)
	if err != nil {
		t.Fatal(err)
	}
	orgID, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	rig.db.mu.Lock()
	if rig.db.orgs == nil {
		rig.db.orgs = map[pgtype.UUID]sqlc.Organization{}
	}
	rig.db.orgs[orgID] = sqlc.Organization{ID: orgID, Slug: "acme", Name: "Acme"}
	p := rig.db.projects[pid]
	p.OrganizationID, p.Name, p.Slug = orgID, "Web", "web"
	rig.db.projects[pid] = p
	rig.db.users = map[string]sqlc.User{
		alice: {Subject: alice, Name: "Alice Ames", Email: "alice@example.org"},
		bob:   {Subject: bob, Name: "Bob Brown", Email: "bob@example.org"},
		carol: {Subject: carol, Name: "Carol Cole", Email: "carol@example.org"},
		pam:   {Subject: pam, Name: "Pam Pike", Email: "pam@example.org"},
	}
	rig.db.mu.Unlock()
	rig.api.WithInviteConfirmations(func(context.Context, pgtype.UUID) (huddlemail.Sender, huddlemail.Identity, []string, bool, bool, error) {
		return sender, huddlemail.Identity{Address: "huddle@mail.example.org"}, []string{"sekrit-key"}, found, enabled, nil
	}, "https://huddle.example.org/")
	rig.inviteDone = make(chan struct{}, 64)
	rig.api.inviteSendDone = func() { rig.inviteDone <- struct{}{} }
	return rig
}

// awaitInviteEmails waits until n invite confirmations have been attempted.
// The sends run in the background, so a test waits here before it reads what
// was sent; the timeout only bounds a test that is wrong.
func (rig *partRig) awaitInviteEmails(t *testing.T, n int) {
	t.Helper()
	for range n {
		select {
		case <-rig.inviteDone:
		case <-time.After(10 * time.Second):
			t.Fatal("the invite confirmation was never attempted")
		}
	}
}

// gatedSender holds every Send until release is called, and says when a Send
// has been reached. It is how a test shows a stalled backend.
type gatedSender struct {
	inner   huddlemail.Sender
	entered chan struct{}
	gate    chan struct{}
	once    sync.Once
}

func newGatedSender(inner huddlemail.Sender) *gatedSender {
	return &gatedSender{inner: inner, entered: make(chan struct{}, 8), gate: make(chan struct{})}
}

func (s *gatedSender) Send(ctx context.Context, m huddlemail.Message) (string, error) {
	s.entered <- struct{}{}
	<-s.gate
	return s.inner.Send(ctx, m)
}

func (s *gatedSender) release() { s.once.Do(func() { close(s.gate) }) }

// GetUsersBySubject is the fake's people, the ones a test sets.
func (m *memConvDB) GetUsersBySubject(_ context.Context, subjects []string) ([]sqlc.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []sqlc.User
	for _, s := range subjects {
		if u, ok := m.users[s]; ok {
			out = append(out, u)
		}
	}
	return out, nil
}

func TestInviteEmailsTheInviterOnce(t *testing.T) {
	t.Parallel()
	fake := &huddlemail.Fake{}
	rig := newSessionInviteRig(t, true, true, fake)
	id := rig.started(t)
	if rec := rig.invite(t, alice, id, bob); rec.Code != http.StatusCreated {
		t.Fatalf("invite = %d: %s", rec.Code, rec.Body)
	}
	rig.awaitInviteEmails(t, 1)
	sent := fake.Sent()
	if len(sent) != 2 {
		t.Fatalf("sent %d emails, want 2: one to the inviter, one to the invitee", len(sent))
	}
	inviter := sentTo(sent, "alice@example.org")
	if len(inviter) != 1 {
		t.Fatalf("sent %d emails to the inviter, want 1", len(inviter))
	}
	m := inviter[0]
	if m.From.Email != "huddle@mail.example.org" || m.From.Name != "Huddle" {
		t.Errorf("from %+v: want the organization's address", m.From)
	}
	if !strings.HasPrefix(m.Subject, "You invited Bob Brown to ") {
		t.Errorf("subject = %q", m.Subject)
	}
	if !strings.Contains(m.Text, "Open the session: https://huddle.example.org/?session="+id) {
		t.Errorf("text lacks the session's link:\n%s", m.Text)
	}
	invitee := sentTo(sent, "bob@example.org")
	if len(invitee) != 1 {
		t.Fatalf("sent %d emails to the invitee, want 1", len(invitee))
	}
	if !strings.HasPrefix(invitee[0].Subject, "Alice Ames invited you to ") {
		t.Errorf("invitee subject = %q", invitee[0].Subject)
	}
	if !strings.Contains(invitee[0].Text, "Open the session: https://huddle.example.org/?session="+id) {
		t.Errorf("invitee text lacks the session's link:\n%s", invitee[0].Text)
	}
	// Inviting the same person again changes nothing, so nothing is sent.
	if rec := rig.invite(t, alice, id, bob); rec.Code != http.StatusCreated {
		t.Fatalf("second invite = %d: %s", rec.Code, rec.Body)
	}
	if n := len(fake.Sent()); n != 2 {
		t.Errorf("a repeat of a live invitation sent %d emails in all, want still 2", n)
	}
}

func TestInviteWithoutAMailBackendSendsNothing(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name           string
		found, enabled bool
		noInviterEmail bool
		noInviteeEmail bool
		// wantTo is who is still emailed: the inviter, the invitee, or both.
		wantTo []string
	}{
		{name: "no backend", found: false, enabled: false},
		{name: "backend switched off", found: true, enabled: false},
		{name: "inviter has no address", found: true, enabled: true, noInviterEmail: true, wantTo: []string{bob}},
		{name: "invitee has no address", found: true, enabled: true, noInviteeEmail: true, wantTo: []string{alice}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fake := &huddlemail.Fake{}
			rig := newSessionInviteRig(t, tc.found, tc.enabled, fake)
			if tc.noInviterEmail || tc.noInviteeEmail {
				rig.db.mu.Lock()
				who := alice
				if tc.noInviteeEmail {
					who = bob
				}
				u := rig.db.users[who]
				u.Email = ""
				rig.db.users[who] = u
				rig.db.mu.Unlock()
			}
			id := rig.started(t)
			if rec := rig.invite(t, alice, id, bob); rec.Code != http.StatusCreated {
				t.Fatalf("invite = %d, want the invite to succeed: %s", rec.Code, rec.Body)
			}
			if got := states(rig.participants(t, alice, id)); !slices.Contains(got, bob+":invited") {
				t.Errorf("participants = %v: bob is not invited", got)
			}
			rig.awaitInviteEmails(t, 1)
			sent := fake.Sent()
			if len(sent) != len(tc.wantTo) {
				t.Errorf("sent %d emails, want %d", len(sent), len(tc.wantTo))
			}
			for _, who := range tc.wantTo {
				if n := len(sentTo(sent, map[string]string{alice: "alice@example.org", bob: "bob@example.org"}[who])); n != 1 {
					t.Errorf("sent %d emails to %s, want 1", n, who)
				}
			}
		})
	}
}

func TestFailedSendStillInvites(t *testing.T) {
	t.Parallel()
	fake := &huddlemail.Fake{Err: errors.New("ses: 503 secret-ish detail")}
	rig := newSessionInviteRig(t, true, true, fake)
	id := rig.started(t)
	if rec := rig.invite(t, alice, id, bob); rec.Code != http.StatusCreated {
		t.Fatalf("invite = %d, want 201 though the email failed: %s", rec.Code, rec.Body)
	}
	rig.awaitInviteEmails(t, 1)
	if got := states(rig.participants(t, alice, id)); !slices.Contains(got, bob+":invited") {
		t.Errorf("participants = %v: the invitation was not stored", got)
	}
}

func TestFailedInviteSendsNothing(t *testing.T) {
	t.Parallel()
	fake := &huddlemail.Fake{}
	rig := newSessionInviteRig(t, true, true, fake)
	id := rig.started(t)
	// dave is not a member of the project, so the invite is refused.
	if rec := rig.invite(t, alice, id, dave); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invite of a non-member = %d, want 422: %s", rec.Code, rec.Body)
	}
	// bob is not a participant, so he may not invite.
	if rec := rig.invite(t, bob, id, carol); rec.Code != http.StatusForbidden {
		t.Fatalf("invite by a stranger = %d, want 403: %s", rec.Code, rec.Body)
	}
	if n := len(fake.Sent()); n != 0 {
		t.Errorf("refused invites sent %d emails, want none", n)
	}
}

func TestInviteEmailIsSentAfterTheInvitationIsStored(t *testing.T) {
	t.Parallel()
	sender := &inviteSendSender{user: bob}
	rig := newSessionInviteRig(t, true, true, sender)
	sender.rig = rig
	id := rig.started(t)
	sender.session, _ = parseUUID(id)
	if rec := rig.invite(t, alice, id, bob); rec.Code != http.StatusCreated {
		t.Fatalf("invite = %d: %s", rec.Code, rec.Body)
	}
	rig.awaitInviteEmails(t, 1)
	if len(sender.sent) != 2 {
		t.Fatalf("sent %d emails, want 2: the inviter's and the invitee's", len(sender.sent))
	}
	if !sender.storedAtSend {
		t.Errorf("the email was sent before the invitation was stored")
	}
}

func TestMentionsEmailOneConfirmationForAllNewInvitees(t *testing.T) {
	t.Parallel()
	fake := &huddlemail.Fake{}
	rig := newSessionInviteRig(t, true, true, fake)
	id := rig.started(t)
	b, _ := json.Marshal(map[string]any{"message": "look at this @carol @pam", "mentions": []string{carol, pam}})
	if rec := rig.sendAs(t, alice, id, string(b)); rec.Code != http.StatusAccepted {
		t.Fatalf("send with mentions = %d: %s", rec.Code, rec.Body)
	}
	rig.awaitInviteEmails(t, 1)
	sent := fake.Sent()
	if len(sent) != 3 {
		t.Fatalf("sent %d emails, want 3: one confirmation and one invitation each to the two invitees", len(sent))
	}
	confirm := sentTo(sent, "alice@example.org")
	if len(confirm) != 1 {
		t.Fatalf("sent %d emails to the sender of the message, want one confirmation", len(confirm))
	}
	m := confirm[0]
	if want := "You invited 2 people to "; !strings.HasPrefix(m.Subject, want) {
		t.Errorf("subject = %q, want it to start %q", m.Subject, want)
	}
	if !strings.Contains(m.Text, "- Carol Cole\n- Pam Pike\n") {
		t.Errorf("text does not list the two invitees:\n%s", m.Text)
	}
	for _, to := range []string{"carol@example.org", "pam@example.org"} {
		got := sentTo(sent, to)
		if len(got) != 1 {
			t.Errorf("sent %d emails to %s, want one invitation", len(got), to)
			continue
		}
		if !strings.HasPrefix(got[0].Subject, "Alice Ames invited you to ") {
			t.Errorf("invitation to %s: subject %q", to, got[0].Subject)
		}
	}
}

// A stalled email backend must not delay the reply: the invite, and the
// message that mentions a person, return while the send is still held.
func TestSlowSendDoesNotDelayTheReply(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		do   func(t *testing.T, rig *partRig, id string) int
		want int
	}{
		{"invite", func(t *testing.T, rig *partRig, id string) int {
			return rig.invite(t, alice, id, bob).Code
		}, http.StatusCreated},
		{"message with a mention", func(t *testing.T, rig *partRig, id string) int {
			b, _ := json.Marshal(map[string]any{"message": "hi @bob", "mentions": []string{bob}})
			return rig.sendAs(t, alice, id, string(b)).Code
		}, http.StatusAccepted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fake := &huddlemail.Fake{}
			gate := newGatedSender(fake)
			rig := newSessionInviteRig(t, true, true, gate)
			t.Cleanup(gate.release) // runs before the rig waits for the sends
			id := rig.started(t)
			if code := tc.do(t, rig, id); code != tc.want {
				t.Fatalf("status = %d, want %d", code, tc.want)
			}
			select {
			case <-gate.entered:
			case <-time.After(10 * time.Second):
				t.Fatal("the email was never sent")
			}
			if n := len(fake.Sent()); n != 0 {
				t.Fatalf("sent %d emails before the backend was released, want 0", n)
			}
			gate.release()
			rig.awaitInviteEmails(t, 1)
			if n := len(fake.Sent()); n != 2 {
				t.Errorf("sent %d emails, want 2 once released: the confirmation and the invitation", n)
			}
		})
	}
}
