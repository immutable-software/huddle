package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// The organization secrets API (IMM-3572) over an in-memory store, through a
// router with the permissions cmd/huddle-go registers the routes with
// (cmd/huddle-go/organizationsecrets_test.go pins them). The Postgres half is
// organizationsecrets_db_test.go.

var (
	orgSecretsRead   = Permission{Resource: OrganizationSecrets, Verb: Read}
	orgSecretsCreate = Permission{Resource: OrganizationSecrets, Verb: Create}
	orgSecretsDelete = Permission{Resource: OrganizationSecrets, Verb: Delete}
)

type memOrgSecretRow struct {
	id                   pgtype.UUID
	org                  pgtype.UUID
	name                 string
	ciphertext           []byte
	createdBy, updatedBy string
	at                   time.Time
}

type memOrgSecretStore struct {
	mu        sync.Mutex
	orgs      map[pgtype.UUID]bool
	rows      []memOrgSecretRow
	audit     []sqlc.InsertOrganizationAuditEventParams
	failAudit bool
}

func (m *memOrgSecretStore) ListOrganizationSecretNames(_ context.Context, org pgtype.UUID) ([]sqlc.ListOrganizationSecretNamesRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []sqlc.ListOrganizationSecretNamesRow
	for _, r := range m.rows {
		if r.org == org {
			ts := pgtype.Timestamptz{Time: r.at, Valid: true}
			out = append(out, sqlc.ListOrganizationSecretNamesRow{ID: r.id, Name: r.name, CreatedBy: r.createdBy, UpdatedBy: r.updatedBy, CreatedAt: ts, UpdatedAt: ts})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (m *memOrgSecretStore) ListOrganizationSecretValues(_ context.Context, org pgtype.UUID) ([]sqlc.ListOrganizationSecretValuesRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []sqlc.ListOrganizationSecretValuesRow
	for _, r := range m.rows {
		if r.org == org {
			out = append(out, sqlc.ListOrganizationSecretValuesRow{ID: r.id, Name: r.name, ValueCiphertext: r.ciphertext})
		}
	}
	return out, nil
}

func (m *memOrgSecretStore) inTx(_ context.Context, fn func(organizationSecretTx) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	tx := &memOrgSecretTx{m: m, rows: append([]memOrgSecretRow(nil), m.rows...), audit: append([]sqlc.InsertOrganizationAuditEventParams(nil), m.audit...)}
	if err := fn(tx); err != nil {
		return err
	}
	m.rows, m.audit = tx.rows, tx.audit
	return nil
}

type memOrgSecretTx struct {
	m     *memOrgSecretStore
	rows  []memOrgSecretRow
	audit []sqlc.InsertOrganizationAuditEventParams
}

func (t *memOrgSecretTx) LockOrganizationForSecrets(_ context.Context, id pgtype.UUID) (pgtype.UUID, error) {
	if !t.m.orgs[id] {
		return pgtype.UUID{}, pgx.ErrNoRows
	}
	return id, nil
}

func (t *memOrgSecretTx) GetOrganizationSecretID(_ context.Context, a sqlc.GetOrganizationSecretIDParams) (pgtype.UUID, error) {
	for _, r := range t.rows {
		if r.org == a.OrganizationID && r.name == a.Name {
			return r.id, nil
		}
	}
	return pgtype.UUID{}, pgx.ErrNoRows
}

func (t *memOrgSecretTx) CountOrganizationSecrets(_ context.Context, org pgtype.UUID) (int64, error) {
	var n int64
	for _, r := range t.rows {
		if r.org == org {
			n++
		}
	}
	return n, nil
}

func (t *memOrgSecretTx) InsertOrganizationSecret(_ context.Context, a sqlc.InsertOrganizationSecretParams) error {
	t.rows = append(t.rows, memOrgSecretRow{id: a.ID, org: a.OrganizationID, name: a.Name, ciphertext: a.ValueCiphertext,
		createdBy: a.CreatedBy, updatedBy: a.CreatedBy, at: time.Now()})
	return nil
}

func (t *memOrgSecretTx) ReplaceOrganizationSecret(_ context.Context, a sqlc.ReplaceOrganizationSecretParams) (int64, error) {
	for i := range t.rows {
		if t.rows[i].id == a.ID && t.rows[i].org == a.OrganizationID {
			t.rows[i].ciphertext, t.rows[i].updatedBy = a.ValueCiphertext, a.UpdatedBy
			return 1, nil
		}
	}
	return 0, nil
}

func (t *memOrgSecretTx) DeleteOrganizationSecret(_ context.Context, a sqlc.DeleteOrganizationSecretParams) (int64, error) {
	for i, r := range t.rows {
		if r.org == a.OrganizationID && r.name == a.Name {
			t.rows = append(t.rows[:i:i], t.rows[i+1:]...)
			return 1, nil
		}
	}
	return 0, nil
}

func (t *memOrgSecretTx) InsertOrganizationAuditEvent(_ context.Context, a sqlc.InsertOrganizationAuditEventParams) error {
	if t.m.failAudit {
		return errors.New("audit write failed")
	}
	t.audit = append(t.audit, a)
	return nil
}

type orgSecretRig struct {
	store  *memOrgSecretStore
	api    *OrganizationSecretAPI
	authz  *domainGrants
	h      http.Handler
	logs   *lockedLog
	org    pgtype.UUID
	other  pgtype.UUID
	bodies []string
}

func newOrgSecretRig(t *testing.T) *orgSecretRig {
	t.Helper()
	rig := &orgSecretRig{store: &memOrgSecretStore{orgs: map[pgtype.UUID]bool{}}, authz: &domainGrants{}, logs: &lockedLog{}}
	for _, p := range []*pgtype.UUID{&rig.org, &rig.other} {
		id, err := newUUID()
		if err != nil {
			t.Fatal(err)
		}
		rig.store.orgs[id] = true
		*p = id
	}
	log := zap.New(zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()), zapcore.AddSync(rig.logs), zapcore.DebugLevel))
	rig.api = &OrganizationSecretAPI{store: rig.store, box: testBox(t), authz: rig.authz, log: log}
	rig.grantIn(rig.org, orgSecretsRead, orgSecretsCreate, organizationSecretsPatch, orgSecretsDelete)
	r := NewRouter("t", "0").WithAuth(newMemStore(), rig.authz).WithLog(log)
	for _, err := range []error{
		Register(r, op(http.MethodGet, OrganizationSecretsPath, InOrganization(orgSecretsRead)), rig.api.List),
		Register(r, op(http.MethodPut, OrganizationSecretPath, InOrganization(orgSecretsCreate)), rig.api.Set),
		Register(r, op(http.MethodDelete, OrganizationSecretPath, InOrganization(orgSecretsDelete)), rig.api.Delete),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	rig.h = mustBuild(t, r, log)
	t.Cleanup(func() {
		rig.store.mu.Lock()
		var all strings.Builder
		for _, r := range rig.store.rows {
			all.WriteString(r.name + string(r.ciphertext) + r.createdBy + r.updatedBy)
		}
		for _, e := range rig.store.audit {
			all.WriteString(e.Actor + e.Kind + e.Action + e.Subject)
		}
		rig.store.mu.Unlock()
		if strings.Contains(strings.Join(rig.bodies, "\n")+rig.logs.String()+all.String(), secretValue) {
			t.Error("an organization secret value was served, logged or stored in plain text")
		}
	})
	return rig
}

// grantIn sets the caller's permissions to exactly perms in org.
func (rig *orgSecretRig) grantIn(org pgtype.UUID, perms ...Permission) {
	m := map[string]bool{}
	for _, p := range perms {
		m["|"+organizationDomainOf(uuidString(org))+"|"+string(p.Resource)+"|"+string(p.Verb)] = true
	}
	rig.authz.setScoped(m)
}

func (rig *orgSecretRig) path(tmpl, name string) string {
	return strings.NewReplacer("{"+OrganizationIDParam+"}", uuidString(rig.org), "{name}", name).Replace(tmpl)
}

func (rig *orgSecretRig) do(method, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.AddCookie(&http.Cookie{Name: SessionCookie, Value: testSessionID})
	rig.h.ServeHTTP(rec, req)
	rig.bodies = append(rig.bodies, rec.Body.String())
	return rec
}

func (rig *orgSecretRig) set(name, value string) *httptest.ResponseRecorder {
	return rig.do(http.MethodPut, rig.path(OrganizationSecretPath, name), valueBody(value))
}

func (rig *orgSecretRig) list(t *testing.T) []OrganizationSecret {
	t.Helper()
	rec := rig.do(http.MethodGet, rig.path(OrganizationSecretsPath, ""), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d: %s", rec.Code, rec.Body)
	}
	var out ListOrganizationSecretsOutput
	if err := json.Unmarshal(rec.Body.Bytes(), &out.Body); err != nil {
		t.Fatal(err)
	}
	return out.Body.Secrets
}

// TestOrganizationSecretsAreWriteOnly: set, replace, list and delete; the
// sealed value round-trips through OpenValues only, and no answer, log line,
// audit row or stored byte carries it (the rig's cleanup checks).
func TestOrganizationSecretsAreWriteOnly(t *testing.T) {
	t.Parallel()
	rig := newOrgSecretRig(t)
	if rec := rig.set("TV_URL", secretValue); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"created":true`) {
		t.Fatalf("set = %d: %s", rec.Code, rec.Body)
	}
	if rec := rig.set("TV_URL", secretValue+"-2"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"created":false`) {
		t.Fatalf("replace = %d: %s", rec.Code, rec.Body)
	}
	rig.set("MOVIES_URL", secretValue+"-m")
	got := rig.list(t)
	if len(got) != 2 || got[0].Name != "MOVIES_URL" || got[1].Name != "TV_URL" || !got[1].ValueSet || got[1].CreatedBy == "" {
		t.Errorf("list = %+v", got)
	}
	// The sealed round trip.
	env, err := rig.api.OpenValues(context.Background(), rig.org)
	if err != nil || env["TV_URL"] != secretValue+"-2" || env["MOVIES_URL"] != secretValue+"-m" {
		t.Fatalf("OpenValues = %v, %v", env, err)
	}
	for _, r := range rig.store.rows {
		if strings.Contains(string(r.ciphertext), secretValue) {
			t.Error("the ciphertext holds the plain value")
		}
	}
	// The audit rows carry names only.
	var audit []string
	for _, e := range rig.store.audit {
		audit = append(audit, e.Kind+" "+e.Action+" "+e.Subject)
	}
	want := []string{"secret set TV_URL", "secret replace TV_URL", "secret set MOVIES_URL"}
	if strings.Join(audit, ",") != strings.Join(want, ",") {
		t.Errorf("audit = %q, want %q", audit, want)
	}
	if rec := rig.do(http.MethodDelete, rig.path(OrganizationSecretPath, "TV_URL"), ""); rec.Code != http.StatusNoContent {
		t.Errorf("delete = %d: %s", rec.Code, rec.Body)
	}
	if rec := rig.do(http.MethodDelete, rig.path(OrganizationSecretPath, "TV_URL"), ""); rec.Code != http.StatusNotFound {
		t.Errorf("second delete = %d", rec.Code)
	}
	if rec := rig.do(http.MethodGet, rig.path(OrganizationSecretPath, "MOVIES_URL"), ""); rec.Code < 400 || strings.Contains(rec.Body.String(), secretValue) {
		t.Errorf("a GET of one secret = %d: %s (there is no such route)", rec.Code, rec.Body)
	}
}

// TestOrganizationSecretPermissions: reading names needs Read, a new name
// Create, a replace Patch too, a delete Delete; another organization's grant
// reaches nothing here; a token and a missing session are refused.
func TestOrganizationSecretPermissions(t *testing.T) {
	t.Parallel()
	rig := newOrgSecretRig(t)
	rig.set("TV_URL", secretValue)
	// A manager reads the names and writes nothing.
	rig.grantIn(rig.org, orgSecretsRead)
	if s := rig.list(t); len(s) != 1 {
		t.Errorf("list with Read = %+v", s)
	}
	if rec := rig.set("NEW_NAME", secretValue); rec.Code != http.StatusForbidden {
		t.Errorf("set with Read only = %d", rec.Code)
	}
	if rec := rig.do(http.MethodDelete, rig.path(OrganizationSecretPath, "TV_URL"), ""); rec.Code != http.StatusForbidden {
		t.Errorf("delete with Read only = %d", rec.Code)
	}
	// Create without Patch: a new name only.
	rig.grantIn(rig.org, orgSecretsCreate)
	if rec := rig.set("OTHER_URL", secretValue); rec.Code != http.StatusOK {
		t.Errorf("create with Create = %d: %s", rec.Code, rec.Body)
	}
	if rec := rig.set("TV_URL", "replaced-without-patch"); rec.Code != http.StatusForbidden {
		t.Errorf("replace without Patch = %d", rec.Code)
	}
	if env, _ := rig.api.OpenValues(context.Background(), rig.org); env["TV_URL"] != secretValue {
		t.Error("a refused replace changed the value")
	}
	// Nothing: refused by the guard.
	rig.grantIn(rig.org)
	if rec := rig.do(http.MethodGet, rig.path(OrganizationSecretsPath, ""), ""); rec.Code != http.StatusForbidden {
		t.Errorf("list with nothing = %d", rec.Code)
	}
	// Another organization's grant does not reach this one.
	rig.grantIn(rig.other, orgSecretsRead, orgSecretsCreate, organizationSecretsPatch, orgSecretsDelete)
	if rec := rig.set("TV_URL", "other-org"); rec.Code != http.StatusForbidden {
		t.Errorf("set with another organization's grant = %d", rec.Code)
	}
	// No session (a token cannot reach it): the handlers refuse.
	ctx := context.Background()
	if _, err := rig.api.Set(ctx, &SetOrganizationSecretInput{OrgID: uuidString(rig.org), Name: "X_URL"}); err == nil || !strings.Contains(err.Error(), "signed-in user") {
		t.Errorf("Set without a session = %v", err)
	}
	if _, err := rig.api.Delete(ctx, &OrganizationSecretInput{OrgID: uuidString(rig.org), Name: "TV_URL"}); err == nil || !strings.Contains(err.Error(), "signed-in user") {
		t.Errorf("Delete without a session = %v", err)
	}
	// An unknown organization is 404 on a write.
	rig.grantIn(rig.org, orgSecretsCreate)
	rec := rig.do(http.MethodPut, strings.NewReplacer("{orgID}", "00000000-0000-4000-8000-000000000000", "{name}", "X_URL").Replace(OrganizationSecretPath), valueBody(secretValue))
	if rec.Code != http.StatusForbidden && rec.Code != http.StatusNotFound {
		t.Errorf("set in an unknown organization = %d", rec.Code)
	}
}

// TestOrganizationSecretNameAndValueRules: the same refusals as a project's,
// none quoting a value, and the cap of 50.
func TestOrganizationSecretNameAndValueRules(t *testing.T) {
	t.Parallel()
	rig := newOrgSecretRig(t)
	for _, name := range []string{"lower", "1STARTS_DIGIT", "HOME", "HUDDLE_X", "ANTHROPIC_KEY", "CLAUDE_X", "LD_PRELOAD", "NODE_OPTIONS", strings.Repeat("A", 65)} {
		rec := rig.set(name, secretValue)
		if rec.Code != http.StatusUnprocessableEntity && rec.Code != http.StatusBadRequest {
			t.Errorf("name %q = %d, want a refusal", name, rec.Code)
		}
	}
	for _, v := range []string{"", strings.Repeat("x", maxSecretValue+1), "a\x00b"} {
		if rec := rig.set("OK_NAME", v); rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("value of %d bytes = %d, want 422", len(v), rec.Code)
		}
	}
	if len(rig.store.rows) != 0 {
		t.Error("a refused write stored a row")
	}
	for i := 0; i < maxProjectSecrets; i++ {
		if rec := rig.set(fmt.Sprintf("S_%02d", i), secretValue); rec.Code != http.StatusOK {
			t.Fatalf("secret %d = %d: %s", i, rec.Code, rec.Body)
		}
	}
	if rec := rig.set("ONE_TOO_MANY", secretValue); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("the 51st secret = %d, want 422", rec.Code)
	}
	// A replace at the cap still works.
	if rec := rig.set(rig.list(t)[0].Name, secretValue+"-new"); rec.Code != http.StatusOK {
		t.Errorf("replace at the cap = %d: %s", rec.Code, rec.Body)
	}
}

// TestOrganizationSecretAuditIsTheSameTransaction: a failed audit write
// leaves no secret behind.
func TestOrganizationSecretAuditIsTheSameTransaction(t *testing.T) {
	t.Parallel()
	rig := newOrgSecretRig(t)
	rig.store.failAudit = true
	if rec := rig.set("TV_URL", secretValue); rec.Code != http.StatusInternalServerError {
		t.Errorf("set with a failing audit = %d", rec.Code)
	}
	if len(rig.store.rows) != 0 {
		t.Error("the secret was stored although its audit row failed")
	}
}

// TestOrganizationSecretBoundToItsRow: a ciphertext moved to another row, an
// organization or a name does not open, and a project secret's does not
// open as an organization's.
func TestOrganizationSecretBoundToItsRow(t *testing.T) {
	t.Parallel()
	rig := newOrgSecretRig(t)
	rig.set("TV_URL", secretValue)
	rig.set("MOVIES_URL", secretValue+"-m")
	rows := rig.store.rows
	rows[0].ciphertext = rows[1].ciphertext
	if _, err := rig.api.OpenValues(context.Background(), rig.org); err == nil || strings.Contains(err.Error(), secretValue) {
		t.Errorf("OpenValues with a swapped ciphertext = %v", err)
	}
	id, org := rows[1].id, rig.org
	sealed, _ := rig.api.box.Seal([]byte("x"), orgSecretAAD(id, org, "MOVIES_URL"))
	for name, aad := range map[string][]byte{
		"another organization": orgSecretAAD(id, rig.other, "MOVIES_URL"),
		"another name":         orgSecretAAD(id, org, "OTHER"),
		"a project secret's":   secretAAD(id, org, "MOVIES_URL"),
	} {
		if _, err := rig.api.box.Open(sealed, aad); err == nil {
			t.Errorf("a ciphertext opened under the additional data of %s", name)
		}
	}
}
