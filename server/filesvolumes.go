package server

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/files/broker"
	"github.com/andrewmyhre/huddle/files/volumepods"
	kv "github.com/andrewmyhre/huddle/volumes"
)

// Browsing other volumes (IMM-3316, option 2 of docs/files-broker.md). The
// files routes take an optional volume=<name>; the API resolves the name to
// the project's own claim, from the same claim list the storage view reads,
// never from a claim name the caller supplies. Only the project files volume
// and the project's extra volumes of class nfs are browsable: the broker
// mounts one export, and an nfs claim's folder sits under it. Read-only comes
// from the claim's access modes; the broker's mount itself is read-write.

// ProjectFilesVolumesPath lists the volumes the files routes can name.
const ProjectFilesVolumesPath = ProjectFilesPath + "/volumes"

// DefaultFilesVolume is the name the project files volume is listed under. A
// volume=files always means it.
const DefaultFilesVolume = "files"

// FilesVolume is one volume in the list.
type FilesVolume struct {
	Name        string   `json:"name" doc:"The name to send as volume. The project files volume is \"files\"; an extra volume has its own name."`
	Size        string   `json:"size" doc:"The size the claim asked for, such as 5Gi; empty when the claim does not exist yet."`
	Class       string   `json:"class" doc:"The claim's storage class; empty when it asked for none."`
	AccessModes []string `json:"access_modes" nullable:"false" doc:"The claim's access modes, such as ReadWriteMany."`
	ReadOnly    bool     `json:"read_only" doc:"True when the claim's access modes are read-only only (ReadOnlyMany). Writes to it are refused with 403."`
	Default     bool     `json:"default" doc:"True for the project files volume, which the files routes serve when volume is omitted."`
	Browsable   bool     `json:"browsable" doc:"True when the files routes can serve it: the project files volume, extra volumes of class nfs and, where the server runs per-volume broker pods, other bound extra volumes. Naming any other volume is a 409."`
	// pod is true when a per-volume broker pod serves it (IMM-3320).
	pod    bool
	Reason string `json:"reason,omitempty" required:"false" doc:"Why the volume is not browsable; empty when it is."`
}

// FilesVolumesOutput is the response of GET .../files/volumes.
type FilesVolumesOutput struct {
	Body struct {
		Volumes []FilesVolume `json:"volumes" nullable:"false" doc:"The project files volume first, then the project's extra volumes by name."`
	}
}

// FilesVolumesInput names a project.
type FilesVolumesInput struct {
	ProjectID string `path:"projectID" doc:"The project's id or its slug."`
}

// FilesVolumeResolver turns a route's volume parameter into the files
// broker's project key. The empty volume is the project files volume and
// needs no lookup.
type FilesVolumeResolver interface {
	ResolveVolume(ctx context.Context, project, volume string) (ResolvedVolume, error)
}

// ResolvedVolume is a volume the files routes may serve.
type ResolvedVolume struct {
	// Key is the broker's project key (broker.VolumeKey; the plain project
	// id for the files volume).
	Key      string
	ReadOnly bool
}

// FilesVolumesAPI lists and resolves a project's volumes.
type FilesVolumesAPI struct {
	inspect kv.StorageInspector
	pods    VolumePods
	log     *zap.Logger
}

// VolumePods starts (or reuses) the broker pod of one volume and returns when
// it is ready (files/volumepods, IMM-3320).
type VolumePods interface {
	Ensure(ctx context.Context, s volumepods.Spec) error
}

// WithPods makes volumes of any class browsable through per-volume broker
// pods. Without it only nfs volumes are.
func (a *FilesVolumesAPI) WithPods(p VolumePods) *FilesVolumesAPI {
	a.pods = p
	return a
}

// NewFilesVolumesAPI returns the handler and resolver. inspect may be nil
// (no cluster): the list answers 503 and a named volume cannot be resolved.
func NewFilesVolumesAPI(i kv.StorageInspector, log *zap.Logger) *FilesVolumesAPI {
	if log == nil {
		log = zap.NewNop()
	}
	return &FilesVolumesAPI{inspect: i, log: log}
}

var _ FilesVolumeResolver = (*FilesVolumesAPI)(nil)

func unavailableVolumes() error {
	return huma.Error503ServiceUnavailable("volumes are not available on this server")
}

// volumeReadOnly is true when the claim has access modes and all are read-only.
func volumeReadOnly(modes []string) bool {
	if len(modes) == 0 {
		return false
	}
	for _, m := range modes {
		if m != "ReadOnlyMany" {
			return false
		}
	}
	return true
}

// filesVolumes builds the list for project from its claims.
func filesVolumes(project string, claims []kv.ClaimInfo) []FilesVolume {
	return filesVolumesWith(project, claims, false)
}

// filesVolumesWith is filesVolumes with pods true when per-volume broker pods
// serve the volumes that are not of class nfs.
func filesVolumesWith(project string, claims []kv.ClaimInfo, pods bool) []FilesVolume {
	def := FilesVolume{Name: DefaultFilesVolume, AccessModes: []string{}, Default: true, Browsable: true}
	var extras []FilesVolume
	prefix := kv.ExtraClaim(project, "")
	for _, c := range claims {
		v := FilesVolume{Size: c.RequestedSize, Class: c.StorageClass, AccessModes: nonNilStrings(c.AccessModes), ReadOnly: volumeReadOnly(c.AccessModes)}
		switch {
		case c.Name == kv.FilesClaim(project):
			v.Name, v.Default, v.Browsable = DefaultFilesVolume, true, true
			def = v
		case c.Role == kv.RoleVolume && strings.HasPrefix(c.Name, prefix):
			v.Name = strings.TrimPrefix(c.Name, prefix)
			switch {
			case v.Name == DefaultFilesVolume:
				v.Reason = "its name is taken by the project files volume"
			case c.StorageClass != kv.DefaultFilesStorageClass && !pods:
				v.Reason = "the files service reaches only volumes of class " + kv.DefaultFilesStorageClass + ", and this one is " + classText(c.StorageClass)
			case c.Phase != "Bound":
				v.Reason = "the volume is not bound yet"
			default:
				v.Browsable = true
				v.pod = c.StorageClass != kv.DefaultFilesStorageClass
			}
			extras = append(extras, v)
		}
	}
	// claims arrive sorted by role then name; keep that order for extras.
	return append([]FilesVolume{def}, extras...)
}

func classText(c string) string {
	if c == "" {
		return "the cluster default"
	}
	return c
}

// List is GET /api/v1/projects/{projectID}/files/volumes.
func (a *FilesVolumesAPI) List(ctx context.Context, in *FilesVolumesInput) (*FilesVolumesOutput, error) {
	project, claims, err := a.claims(ctx, in.ProjectID)
	if err != nil {
		return nil, err
	}
	out := &FilesVolumesOutput{}
	out.Body.Volumes = filesVolumesWith(project, claims, a.pods != nil)
	return out, nil
}

func (a *FilesVolumesAPI) claims(ctx context.Context, id string) (string, []kv.ClaimInfo, error) {
	if a == nil || a.inspect == nil {
		return "", nil, unavailableVolumes()
	}
	u, err := parseProjectID(id)
	if err != nil {
		return "", nil, err
	}
	project := uuidString(u)
	cctx, cancel := context.WithTimeout(ctx, storageTimeout)
	defer cancel()
	claims, err := a.inspect.ProjectStorage(cctx, project)
	if err != nil {
		a.log.Warn("read volumes failed", zap.String("request_id", RequestIDFromContext(ctx)), zap.Error(err))
		return "", nil, huma.Error502BadGateway("the cluster's storage could not be read; try again")
	}
	return project, claims, nil
}

// ResolveVolume implements FilesVolumeResolver. An unknown name is 404, a
// volume the files service cannot reach 409 with the reason. Only the
// project's own claims are looked at.
func (a *FilesVolumesAPI) ResolveVolume(ctx context.Context, id, volume string) (ResolvedVolume, error) {
	u, err := parseProjectID(id)
	if err != nil {
		return ResolvedVolume{}, err
	}
	project := uuidString(u)
	if volume == "" || volume == DefaultFilesVolume {
		if volume == "" {
			return ResolvedVolume{Key: project}, nil
		}
		// An explicit "files" is the default volume; its read-only comes from its claim when it exists.
		ro := false
		if a != nil && a.inspect != nil {
			if _, claims, err := a.claims(ctx, id); err == nil {
				for _, v := range filesVolumes(project, claims) {
					if v.Default {
						ro = v.ReadOnly
					}
				}
			}
		}
		return ResolvedVolume{Key: project, ReadOnly: ro}, nil
	}
	if !kv.ValidVolumeName(volume) {
		return ResolvedVolume{}, huma.Error404NotFound("no such volume")
	}
	project, claims, err := a.claims(ctx, id)
	if err != nil {
		return ResolvedVolume{}, err
	}
	for _, v := range filesVolumesWith(project, claims, a.pods != nil) {
		if v.Default || v.Name != volume {
			continue
		}
		if !v.Browsable {
			return ResolvedVolume{}, huma.NewError(http.StatusConflict, "this volume cannot be browsed: "+v.Reason)
		}
		if v.pod {
			return a.podVolume(ctx, project, v, claims)
		}
		return ResolvedVolume{Key: broker.VolumeKey(project, v.Name), ReadOnly: v.ReadOnly}, nil
	}
	return ResolvedVolume{}, huma.Error404NotFound("no such volume")
}

// podVolume makes sure the volume's broker pod runs and returns its key.
func (a *FilesVolumesAPI) podVolume(ctx context.Context, project string, v FilesVolume, claims []kv.ClaimInfo) (ResolvedVolume, error) {
	spec := volumepods.Spec{Project: project, Volume: v.Name, ReadOnly: v.ReadOnly, AccessModes: v.AccessModes}
	for _, c := range claims {
		if c.Name == kv.ExtraClaim(project, v.Name) {
			spec.Mounts, spec.PinnedNodes = c.Mounts, c.PinnedNodes
		}
	}
	if err := a.pods.Ensure(ctx, spec); err != nil {
		var pe *volumepods.Error
		switch {
		case errors.As(err, &pe) && errors.Is(err, volumepods.ErrRefused):
			return ResolvedVolume{}, huma.NewError(http.StatusConflict, "this volume cannot be browsed: "+pe.Reason)
		case errors.As(err, &pe) && errors.Is(err, volumepods.ErrCreate):
			a.log.Error("volume broker pod failed", zap.String("request_id", RequestIDFromContext(ctx)), zap.String("volume", v.Name), zap.Error(err))
			return ResolvedVolume{}, huma.Error502BadGateway("the volume's files service could not be started")
		case errors.As(err, &pe):
			return ResolvedVolume{}, huma.Error503ServiceUnavailable("the volume's files service is not ready: " + pe.Reason)
		default:
			a.log.Warn("volume broker pod wait ended", zap.String("request_id", RequestIDFromContext(ctx)), zap.String("volume", v.Name), zap.Error(err))
			return ResolvedVolume{}, huma.Error503ServiceUnavailable("the volume's files service is not ready; retry")
		}
	}
	return ResolvedVolume{Key: volumepods.KeyPrefix + broker.VolumeKey(project, v.Name), ReadOnly: v.ReadOnly}, nil
}

// errVolumeReadOnly is the answer to a write to a read-only volume.
func errVolumeReadOnly() error { return huma.Error403Forbidden("this volume is read-only") }

// resolveFilesVolume is the broker key for a route's volume. The empty
// volume is the project files volume and needs no resolver (today's
// behaviour). write asks for a writable volume.
func resolveFilesVolume(ctx context.Context, r FilesVolumeResolver, project, volume string, write bool) (string, error) {
	if volume == "" {
		return project, nil
	}
	if r == nil {
		return "", unavailableVolumes()
	}
	v, err := r.ResolveVolume(ctx, project, volume)
	if err != nil {
		return "", err
	}
	if write && v.ReadOnly {
		return "", errVolumeReadOnly()
	}
	return v.Key, nil
}
