package server

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/danielgtaylor/huma/v2"

	"github.com/andrewmyhre/huddle/files/broker"
	"github.com/andrewmyhre/huddle/files/volumepods"
	kv "github.com/andrewmyhre/huddle/volumes"
)

type fakePods struct {
	specs []volumepods.Spec
	err   error
}

func (f *fakePods) Ensure(_ context.Context, s volumepods.Spec) error {
	f.specs = append(f.specs, s)
	return f.err
}

func podsResolver(t *testing.T, claims []kv.ClaimInfo, p *fakePods) *FilesVolumesAPI {
	t.Helper()
	return NewFilesVolumesAPI(&fakeVolumeClaims{claims: claims}, nil).WithPods(p)
}

func TestPodsMakeOtherClassesBrowsable(t *testing.T) {
	t.Parallel()
	// Off: longhorn is listed, not browsable. On: browsable, nfs unchanged.
	for _, v := range filesVolumes(filesProj, volClaims(filesProj)) {
		if v.Name == "fast" && v.Browsable {
			t.Fatal("without pods a longhorn volume must not be browsable")
		}
	}
	vols := filesVolumesWith(filesProj, volClaims(filesProj), true)
	by := map[string]FilesVolume{}
	for _, v := range vols {
		by[v.Name] = v
	}
	if v := by["fast"]; !v.Browsable || v.Reason != "" || !v.pod {
		t.Errorf("fast with pods = %+v", v)
	}
	if v := by["data"]; !v.Browsable || v.pod {
		t.Errorf("nfs data must stay on the shared broker: %+v", v)
	}
	if v := by["new"]; v.Browsable {
		t.Errorf("an unbound volume must not be browsable: %+v", v)
	}
}

func TestResolveVolumeStartsThePodForNonNFS(t *testing.T) {
	t.Parallel()
	claims := volClaims(filesProj)
	for i := range claims {
		if claims[i].Name == kv.ExtraClaim(filesProj, "fast") {
			claims[i].Mounts = []kv.ClaimMount{{Pod: "harness-1", Node: "n1", Phase: "Running"}}
		}
	}
	p := &fakePods{}
	r, err := podsResolver(t, claims, p).ResolveVolume(context.Background(), filesProj, "fast")
	if err != nil {
		t.Fatal(err)
	}
	if want := volumepods.KeyPrefix + broker.VolumeKey(filesProj, "fast"); r.Key != want || r.ReadOnly {
		t.Errorf("resolved %+v, want key %q", r, want)
	}
	if len(p.specs) != 1 || p.specs[0].Volume != "fast" || len(p.specs[0].Mounts) != 1 || p.specs[0].AccessModes[0] != "ReadWriteOnce" {
		t.Errorf("spec = %+v", p.specs)
	}
	// nfs volumes need no pod.
	p.specs = nil
	r, err = podsResolver(t, volClaims(filesProj), p).ResolveVolume(context.Background(), filesProj, "data")
	if err != nil || r.Key != broker.VolumeKey(filesProj, "data") || len(p.specs) != 0 {
		t.Errorf("nfs: %+v, %v, specs %v", r, err, p.specs)
	}
}

func TestResolveVolumeMapsPodErrors(t *testing.T) {
	t.Parallel()
	cases := map[error]int{
		&volumepods.Error{Kind: volumepods.ErrRefused, Reason: "in use"}: http.StatusConflict,
		&volumepods.Error{Kind: volumepods.ErrStarting, Reason: "wait"}:  http.StatusServiceUnavailable,
		&volumepods.Error{Kind: volumepods.ErrBusy, Reason: "wait"}:      http.StatusServiceUnavailable,
		&volumepods.Error{Kind: volumepods.ErrCreate, Reason: "refused"}: http.StatusBadGateway,
		errors.New("context deadline exceeded"):                          http.StatusServiceUnavailable,
	}
	for in, want := range cases {
		_, err := podsResolver(t, volClaims(filesProj), &fakePods{err: in}).ResolveVolume(context.Background(), filesProj, "fast")
		var he huma.StatusError
		if !errors.As(err, &he) || he.GetStatus() != want {
			t.Errorf("%v: got %v, want status %d", in, err, want)
		}
	}
}

func TestPodVolumeReadOnlyIsKept(t *testing.T) {
	t.Parallel()
	claims := []kv.ClaimInfo{{Name: kv.ExtraClaim(filesProj, "ro"), Role: kv.RoleVolume, StorageClass: "longhorn", AccessModes: []string{"ReadOnlyMany"}, Phase: "Bound"}}
	p := &fakePods{}
	r, err := podsResolver(t, claims, p).ResolveVolume(context.Background(), filesProj, "ro")
	if err != nil || !r.ReadOnly || !p.specs[0].ReadOnly {
		t.Errorf("%+v, %v, %+v", r, err, p.specs)
	}
	if _, err := resolveFilesVolume(context.Background(), podsResolver(t, claims, p), filesProj, "ro", true); err == nil {
		t.Error("a write to a read-only pod volume must be refused")
	}
}
