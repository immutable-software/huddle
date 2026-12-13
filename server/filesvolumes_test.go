package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/andrewmyhre/huddle/files/broker"
	kv "github.com/andrewmyhre/huddle/volumes"
)

const otherFilesProj = "ffffffff-0b0a-4908-8706-050403020100"

// fakeVolumeClaims answers ProjectStorage from a fixed set of claims, whatever
// project is asked; a test names claims of one project or of another.
type fakeVolumeClaims struct {
	claims []kv.ClaimInfo
	err    error
}

func (f *fakeVolumeClaims) ProjectStorage(_ context.Context, project string) ([]kv.ClaimInfo, error) {
	return f.claims, f.err
}

func (f *fakeVolumeClaims) SessionStorage(context.Context, string, string) ([]kv.ClaimInfo, error) {
	return nil, errors.New("not used")
}

func volClaims(project string) []kv.ClaimInfo {
	return []kv.ClaimInfo{
		{Name: kv.FilesClaim(project), Role: kv.RoleFiles, StorageClass: "nfs", AccessModes: []string{"ReadWriteMany"}, RequestedSize: "10Gi", Phase: "Bound"},
		{Name: kv.SessionsClaim(project), Role: kv.RoleSessions, StorageClass: "longhorn", Phase: "Bound"},
		{Name: kv.ExtraClaim(project, "data"), Role: kv.RoleVolume, StorageClass: "nfs", AccessModes: []string{"ReadWriteMany"}, RequestedSize: "5Gi", Phase: "Bound"},
		{Name: kv.ExtraClaim(project, "ref"), Role: kv.RoleVolume, StorageClass: "nfs", AccessModes: []string{"ReadOnlyMany"}, RequestedSize: "1Gi", Phase: "Bound"},
		{Name: kv.ExtraClaim(project, "fast"), Role: kv.RoleVolume, StorageClass: "longhorn", AccessModes: []string{"ReadWriteOnce"}, RequestedSize: "2Gi", Phase: "Bound"},
		{Name: kv.ExtraClaim(project, "new"), Role: kv.RoleVolume, StorageClass: "nfs", AccessModes: []string{"ReadWriteMany"}, RequestedSize: "2Gi", Phase: "Pending"},
		// A claim of another project that somehow appears: never served.
		{Name: kv.ExtraClaim(otherFilesProj, "data"), Role: kv.RoleVolume, StorageClass: "nfs", AccessModes: []string{"ReadWriteMany"}, Phase: "Bound"},
	}
}

func TestFilesVolumesList(t *testing.T) {
	t.Parallel()
	vols := filesVolumes(filesProj, volClaims(filesProj))
	byName := map[string]FilesVolume{}
	for _, v := range vols {
		byName[v.Name] = v
	}
	if len(vols) != 5 || vols[0].Name != "files" || !vols[0].Default || !vols[0].Browsable || vols[0].Size != "10Gi" {
		t.Fatalf("list = %+v", vols)
	}
	if v := byName["data"]; !v.Browsable || v.ReadOnly || v.Default || v.Class != "nfs" || v.Size != "5Gi" {
		t.Errorf("data = %+v", v)
	}
	if v := byName["ref"]; !v.Browsable || !v.ReadOnly {
		t.Errorf("ref = %+v", v)
	}
	if v := byName["fast"]; v.Browsable || !strings.Contains(v.Reason, "longhorn") {
		t.Errorf("fast = %+v", v)
	}
	if v := byName["new"]; v.Browsable || v.Reason == "" {
		t.Errorf("new = %+v", v)
	}
	if _, ok := byName["pvc"]; ok || len(byName) != 5 {
		t.Errorf("another project's claim listed: %v", byName)
	}
	// The default volume is listed even before its claim exists.
	if d := filesVolumes(filesProj, nil); len(d) != 1 || !d[0].Default || !d[0].Browsable {
		t.Errorf("empty = %+v", d)
	}
	if !volumeReadOnly([]string{"ReadOnlyMany"}) || volumeReadOnly([]string{"ReadOnlyMany", "ReadWriteMany"}) || volumeReadOnly(nil) {
		t.Error("volumeReadOnly")
	}
}

func TestResolveVolume(t *testing.T) {
	t.Parallel()
	a := NewFilesVolumesAPI(&fakeVolumeClaims{claims: volClaims(filesProj)}, nil)
	ctx := context.Background()
	for _, c := range []struct {
		volume   string
		key      string
		readOnly bool
		status   int
	}{
		{"", filesProj, false, 0},
		{"files", filesProj, false, 0},
		{"data", broker.VolumeKey(filesProj, "data"), false, 0},
		{"ref", broker.VolumeKey(filesProj, "ref"), true, 0},
		{"fast", "", false, http.StatusConflict},
		{"new", "", false, http.StatusConflict},
		{"nope", "", false, http.StatusNotFound},
		// Never a claim name or a path.
		{kv.ExtraClaim(filesProj, "data"), "", false, http.StatusNotFound},
		{"../data", "", false, http.StatusNotFound},
		{"data~x", "", false, http.StatusNotFound},
		{"Data", "", false, http.StatusNotFound},
	} {
		got, err := a.ResolveVolume(ctx, filesProj, c.volume)
		if c.status != 0 {
			var se interface{ GetStatus() int }
			if !errors.As(err, &se) || se.GetStatus() != c.status {
				t.Errorf("volume %q: err = %v, want %d", c.volume, err, c.status)
			}
			continue
		}
		if err != nil || got.Key != c.key || got.ReadOnly != c.readOnly {
			t.Errorf("volume %q = %+v, %v; want %s ro=%v", c.volume, got, err, c.key, c.readOnly)
		}
	}
	// A volume of another project (claims of this project only) is unknown.
	b := NewFilesVolumesAPI(&fakeVolumeClaims{claims: volClaims(otherFilesProj)}, nil)
	if _, err := b.ResolveVolume(ctx, filesProj, "data"); err == nil {
		t.Error("another project's volume resolved")
	}
	// No cluster: a named volume is a 503, the default still resolves.
	n := NewFilesVolumesAPI(nil, nil)
	if _, err := n.ResolveVolume(ctx, filesProj, "data"); err == nil {
		t.Error("resolved without a cluster")
	}
	if got, err := resolveFilesVolume(ctx, nil, filesProj, "", true); err != nil || got != filesProj {
		t.Errorf("default with no resolver = %q, %v", got, err)
	}
	if _, err := resolveFilesVolume(ctx, nil, filesProj, "data", false); err == nil {
		t.Error("named volume with no resolver")
	}
}

func volumesRouter(t *testing.T, reader ProjectFileReader, files FilesWriter) http.Handler {
	t.Helper()
	res := NewFilesVolumesAPI(&fakeVolumeClaims{claims: volClaims(filesProj)}, nil)
	r := NewRouter("t", "0").WithAuth(newMemStore(), allowAll{})
	read := NewProjectFilesAPI(reader, nil).WithVolumes(res)
	w := NewFilesWriteAPI(files, nil).WithVolumes(res)
	any := InProject(Permission{Resource: ProjectFiles, Verb: Read})
	for _, err := range []error{
		Register(r, Operation{OperationID: "vols", Method: http.MethodGet, Path: ProjectFilesVolumesPath, Permission: any}, res.List),
		Register(r, Operation{OperationID: "list", Method: http.MethodGet, Path: ProjectFilesPath, Permission: any}, read.ListFiles),
		Register(r, Operation{OperationID: "view", Method: http.MethodGet, Path: ProjectFileContentPath, Permission: any}, read.ViewFile),
		Register(r, Operation{OperationID: "up", Method: http.MethodPost, Path: FilesUploadPath, Permission: any, FileBody: true}, w.Upload),
		Register(r, Operation{OperationID: "rep", Method: http.MethodPut, Path: FilesUploadPath, Permission: any, FileBody: true}, w.Replace),
		Register(r, Operation{OperationID: "mk", Method: http.MethodPost, Path: FilesMkdirPath, Permission: any}, w.Mkdir),
		Register(r, Operation{OperationID: "mv", Method: http.MethodPost, Path: FilesMovePath, Permission: any, DefaultStatus: http.StatusNoContent}, w.Move),
		Register(r, Operation{OperationID: "rm", Method: http.MethodDelete, Path: FilesEntryPath, Permission: any, DefaultStatus: http.StatusNoContent}, w.DeleteEntry),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	return mustBuild(t, r, nil)
}

func volReq(h http.Handler, method, target, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, "/api/v1/projects/"+filesProj+"/files"+target, strings.NewReader(body))
	req.ContentLength = int64(len(body))
	req.AddCookie(&http.Cookie{Name: SessionCookie, Value: testSessionID})
	h.ServeHTTP(rec, req)
	return rec
}

func TestFilesVolumeRoutes(t *testing.T) {
	t.Parallel()
	rd := &fakeReadFiles{list: func(string, string) (*broker.ListResponse, error) { return &broker.ListResponse{}, nil }}
	wr := &fakeFiles{}
	h := volumesRouter(t, rd, wr)

	rec := volReq(h, http.MethodGet, "/volumes", "")
	var out struct{ Volumes []FilesVolume }
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil || len(out.Volumes) != 5 {
		t.Fatalf("volumes = %d %s", rec.Code, rec.Body)
	}

	// Default unchanged: no volume names the plain project id.
	if rec := volReq(h, http.MethodGet, "", ""); rec.Code != 200 {
		t.Fatalf("list default = %d %s", rec.Code, rec.Body)
	}
	if rec := volReq(h, http.MethodGet, "?volume=data&path=sub", ""); rec.Code != 200 {
		t.Fatalf("list data = %d %s", rec.Code, rec.Body)
	}
	if got := strings.Join(rd.calls, "|"); got != "list "+filesProj+" |list "+filesProj+"~data sub" {
		t.Errorf("list calls = %s", got)
	}
	for _, c := range []struct {
		q    string
		want int
	}{{"?volume=fast", 409}, {"?volume=nope", 404}, {"?volume=" + kv.ExtraClaim(filesProj, "data"), 404}} {
		if rec := volReq(h, http.MethodGet, c.q, ""); rec.Code != c.want {
			t.Errorf("list %s = %d, want %d: %s", c.q, rec.Code, c.want, rec.Body)
		}
	}
	if rec := volReq(h, http.MethodGet, "?volume=fast", ""); !strings.Contains(rec.Body.String(), "longhorn") {
		t.Errorf("409 gives no reason: %s", rec.Body)
	}
	if rec := volReq(h, http.MethodGet, "/content?volume=fast&path=a", ""); rec.Code != 409 {
		t.Errorf("view fast = %d", rec.Code)
	}

	// Every write route refuses a read-only volume before the broker is
	// called, and a writable one reaches the broker with the volume's key.
	writes := []struct{ method, target string }{
		{http.MethodPost, "/content?path=a.txt&volume="},
		{http.MethodPut, "/content?path=a.txt&overwrite=true&volume="},
		{http.MethodPost, "/mkdir?path=d&volume="},
		{http.MethodPost, "/move?from=a&to=b&volume="},
		{http.MethodDelete, "/entry?path=a&volume="},
	}
	for _, c := range writes {
		rec := volReq(h, c.method, c.target+"ref", "x")
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "this volume is read-only") {
			t.Errorf("%s %s ref = %d %s", c.method, c.target, rec.Code, rec.Body)
		}
		if rec := volReq(h, c.method, c.target+"fast", "x"); rec.Code != http.StatusConflict {
			t.Errorf("%s %s fast = %d", c.method, c.target, rec.Code)
		}
	}
	if got := wr.called(); len(got) != 0 {
		t.Fatalf("a refused write reached the broker: %v", got)
	}
	for _, c := range writes {
		if rec := volReq(h, c.method, c.target+"data", "x"); rec.Code >= 300 {
			t.Errorf("%s %s data = %d %s", c.method, c.target, rec.Code, rec.Body)
		}
		if rec := volReq(h, c.method, strings.TrimSuffix(c.target, "&volume="), "x"); rec.Code >= 300 {
			t.Errorf("%s %s default = %d %s", c.method, c.target, rec.Code, rec.Body)
		}
	}
	vol, def := 0, 0
	for _, c := range wr.called() {
		switch {
		case strings.Contains(c, filesProj+"~data"):
			vol++
		case strings.Contains(c, filesProj) && !strings.Contains(c, "~"):
			def++
		}
	}
	if vol != 5 || def != 5 {
		t.Errorf("broker calls volume=%d default=%d: %v", vol, def, wr.called())
	}
}
