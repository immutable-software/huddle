package server

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db/sqlc"
	huddlemail "github.com/andrewmyhre/huddle/mail"
)

// The inviter's confirmation and the invitee's invitation (IMM-3321). When
// someone invites people to a session, the person who invited them is emailed
// what they did, and each newly invited person is emailed that they were
// invited, through the organization's email backend (Huddle Mail's sender).
// They hold no token: the link is the session's page, which only a
// participant can open.

// SessionInviteConfirmation is what the confirmation says.
type SessionInviteConfirmation struct {
	// Invitees are the names of the people invited by one action, one or
	// more, in the order they were invited. An empty name reads "a person".
	Invitees []string
	// Session is the session's title; empty reads "a session".
	Session string
	// Project and Organization are the names the session belongs to.
	Project      string
	Organization string
	// Link is the session's address, or "" when the instance has none.
	Link string
	// At is when the invitation was made, shown in UTC.
	At time.Time
}

// Render returns the subject, the plain text and the HTML of the message.
// Every interpolated value is escaped in the HTML and stripped of line
// breaks everywhere. One invitee is named in the subject; several are
// counted there and listed in the body.
func (m SessionInviteConfirmation) Render() (subject, text, htmlBody string) {
	names := make([]string, 0, len(m.Invitees))
	for _, n := range m.Invitees {
		n = cleanLine(n)
		if n == "" {
			n = "a person"
		}
		names = append(names, n)
	}
	several := len(names) > 1
	session := cleanLine(m.Session)
	if session == "" {
		session = "a session"
	}
	project, org, link := cleanLine(m.Project), cleanLine(m.Organization), cleanLine(m.Link)
	when := m.At.UTC().Format("15:04 UTC on 2 January 2006")

	invited := "a person"
	if len(names) > 0 {
		invited = names[0]
	}
	if several {
		invited = fmt.Sprintf("%d people", len(names))
	}
	subject = fmt.Sprintf("You invited %s to %s", invited, session)

	text = fmt.Sprintf("You invited %s to the session %s in the project %s (organization %s) on Huddle at %s.\n\n",
		invited, session, project, org, when)
	htmlBody = "<p>You invited <strong>" + html.EscapeString(invited) + "</strong> to the session <strong>" + html.EscapeString(session) +
		"</strong> in the project <strong>" + html.EscapeString(project) + "</strong> (organization <strong>" + html.EscapeString(org) +
		"</strong>) on Huddle at " + html.EscapeString(when) + ".</p>\n"
	if several {
		list := ""
		for _, n := range names {
			text += "- " + n + "\n"
			list += "<li>" + html.EscapeString(n) + "</li>\n"
		}
		text += "\n"
		htmlBody += "<ul>\n" + list + "</ul>\n"
	}
	if link != "" {
		text += "Open the session: " + link + "\n"
		htmlBody += "<p><a href=\"" + html.EscapeString(link) + "\">Open the session</a></p>\n"
	}
	return subject, text, htmlBody
}

// SessionInvitationEmail is what an invitee is told: someone invited them to a
// session (IMM-3321).
type SessionInvitationEmail struct {
	// Inviter is the name of the person who invited them; empty reads "Someone".
	Inviter string
	// Session is the session's title; empty reads "a session".
	Session string
	// Project and Organization are the names the session belongs to.
	Project      string
	Organization string
	// Link is the session's address, or "" when the instance has none.
	Link string
}

// Render returns the subject, the plain text and the HTML of the message.
// Every interpolated value is escaped in the HTML and stripped of line
// breaks everywhere.
func (m SessionInvitationEmail) Render() (subject, text, htmlBody string) {
	inviter := cleanLine(m.Inviter)
	if inviter == "" {
		inviter = "Someone"
	}
	session := cleanLine(m.Session)
	if session == "" {
		session = "a session"
	}
	project, org, link := cleanLine(m.Project), cleanLine(m.Organization), cleanLine(m.Link)
	subject = fmt.Sprintf("%s invited you to %s", inviter, session)

	text = fmt.Sprintf("%s invited you to the session %s in the project %s (organization %s) on Huddle.\n\n",
		inviter, session, project, org)
	htmlBody = "<p>" + html.EscapeString(inviter) + " invited you to the session <strong>" + html.EscapeString(session) +
		"</strong> in the project <strong>" + html.EscapeString(project) + "</strong> (organization <strong>" + html.EscapeString(org) +
		"</strong>) on Huddle.</p>\n"
	if link != "" {
		text += "Open the session: " + link + "\n\n"
		htmlBody += "<p><a href=\"" + html.EscapeString(link) + "\">Open the session</a></p>\n"
	}
	text += "To join, open the session. The invitation shows at the top of your sessions list on Huddle, where you can join it or dismiss it.\n"
	htmlBody += "<p>To join, open the session. The invitation shows at the top of your sessions list on Huddle, where you can join it or dismiss it.</p>\n"
	return subject, text, htmlBody
}

// WithInviteConfirmations sets the emails of a session invite (IMM-3321): the
// inviter's confirmation and the invitee's invitation. senders is the
// organization's email backend (OrganizationEmailAPI.SenderFor) and publicURL
// the instance's address for the session's link. Without it no email is sent.
func (a *SessionAPI) WithInviteConfirmations(senders HuddleMailSenders, publicURL string) *SessionAPI {
	a.inviteSenders, a.publicURL = senders, publicURL
	return a
}

// confirmInvites emails by, the person who invited targets to row just now,
// a confirmation (IMM-3321): one email for the whole action. Each target who
// was newly invited is emailed an invitation, one email each. It never fails
// the invitation, which is already stored: nothing is sent, and it is logged,
// when the organization has no enabled email backend. A person with no
// address is not emailed, and a failed send is logged. Links to the session
// as the UI does (sessionHref in ui/src/lib/sessions.ts); with no public
// address the messages have no link.
//
// The sends run in the background, so a stalled backend cannot delay the
// reply to the invite or the message that mentioned them. They are tracked by
// the runner (SessionAPI.Wait), as the goal kick is, and they get copies of
// what they read: nothing from the request is used after this returns.
func (a *SessionAPI) confirmInvites(ctx context.Context, row sqlc.Session, by string, targets []string) {
	if a.inviteSenders == nil || len(targets) == 0 {
		return
	}
	bg := context.WithoutCancel(ctx)
	targets = append([]string(nil), targets...)
	a.runner.wg.Add(1)
	go func() {
		defer a.runner.wg.Done()
		defer func() {
			if r := recover(); r != nil {
				a.log.Error("session invitation email: the send panicked", zap.String("session_id", uuidString(row.ID)), zap.Any("panic", r))
			}
			if a.inviteSendDone != nil {
				a.inviteSendDone()
			}
		}()
		a.sendInviteEmails(bg, row, by, targets)
	}()
}

// sendInviteEmails builds and sends the emails of confirmInvites: the
// inviter's confirmation, then one invitation to each invitee with an address.
func (a *SessionAPI) sendInviteEmails(ctx context.Context, row sqlc.Session, by string, targets []string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), invitationEmailTimeout)
	defer cancel()
	sid := zap.String("session_id", uuidString(row.ID))
	project, err := a.q.GetProject(ctx, row.ProjectID)
	if err != nil {
		a.log.Warn("session invitation email not sent: read the project failed", sid, zap.Error(err))
		return
	}
	sender, ident, secrets, found, enabled, err := a.inviteSenders(ctx, project.OrganizationID)
	switch {
	case err != nil:
		a.log.Warn("session invitation email not sent: open the email backend failed", sid,
			zap.String("error", huddlemail.Redact(err, secrets...)))
		return
	case !found:
		a.log.Info("session invitation email not sent: the organization has no email backend", sid)
		return
	case !enabled:
		a.log.Info("session invitation email not sent: the organization's email backend is switched off", sid)
		return
	}
	org, err := a.q.GetOrganization(ctx, project.OrganizationID)
	if err != nil {
		a.log.Warn("session invitation email not sent: read the organization failed", sid, zap.Error(err))
		return
	}
	users, err := a.q.GetUsersBySubject(ctx, append([]string{by}, targets...))
	if err != nil {
		a.log.Warn("session invitation email not sent: read the people failed", sid, zap.Error(err))
		return
	}
	names := map[string]string{}
	emails := map[string]string{}
	for _, u := range users {
		names[u.Subject] = u.Name
		emails[u.Subject] = u.Email
	}
	from, err := ident.AddressFor(project.Slug, org.Slug)
	if err != nil {
		a.log.Warn("session invitation email not sent: choose the sender address failed", sid, zap.Error(err))
		return
	}
	link := ""
	if a.publicURL != "" {
		link = strings.TrimSuffix(a.publicURL, "/") + "/?session=" + url.QueryEscape(uuidString(row.ID))
	}
	send := func(to string, subject, text, htmlBody string) {
		if _, err := sender.Send(ctx, huddlemail.Message{
			From: huddlemail.Address{Name: "Huddle", Email: from}, To: []string{to},
			Subject: subject, Text: text, HTML: htmlBody,
		}); err != nil {
			a.log.Warn("session invitation email not sent: the backend did not send", sid,
				zap.String("error", huddlemail.Redact(err, secrets...)))
		}
	}

	if emails[by] == "" {
		a.log.Info("session invitation email not sent: the inviter has no email address", sid)
	} else {
		invitees := make([]string, 0, len(targets))
		for _, t := range targets {
			invitees = append(invitees, names[t])
		}
		subject, text, htmlBody := SessionInviteConfirmation{
			Invitees: invitees, Session: row.Title, Project: project.Name, Organization: org.Name, Link: link, At: time.Now(),
		}.Render()
		send(emails[by], subject, text, htmlBody)
	}
	for _, t := range targets {
		if emails[t] == "" {
			a.log.Info("session invitation email not sent: the invitee has no email address", sid, zap.String("user_id", t))
			continue
		}
		subject, text, htmlBody := SessionInvitationEmail{
			Inviter: names[by], Session: row.Title, Project: project.Name, Organization: org.Name, Link: link,
		}.Render()
		send(emails[t], subject, text, htmlBody)
	}
}
