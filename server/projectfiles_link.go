package server

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"
)

// Project file links (IMM-2447). A person pastes or shares
// /files/{project}/{path...}, so the URL does not advertise an API call. The
// route answers exactly what GET .../files/content does: same permission
// (ProjectFiles: Read in the project, checked by the guard), same headers, CSP
// and inline allow-list (both go through openFile and streamFile).
//
// {project} is an id or a slug. The guard resolves a slug as it does for every
// project route: in the organization named by the Huddle-Organization header
// or the organization query parameter, else the signed-in caller's only one.
// A browser link carries no header, so a slug works there with
// ?organization=..., and an id always works.
//
// One URL for people and tools (IMM-3480): a browser navigation gets the
// stable chromeless view of the file (IMM-2685), which mints a view token and
// redirects (302) to /view/{token}/{path} (projectfiles_view.go); curl, a
// bearer-token request and anything without fetch metadata get the bytes.
// ?raw=1 and ?view=1 override. The UI copies the slug form with
// ?organization=<org slug>, which needs no header.
const (
	// ProjectFileLinkPrefix is the first path segment of a link. "files" is a
	// reserved slug for that reason (reservedSlugs).
	ProjectFileLinkPrefix = "/files"
	// ProjectFileLinkPath is the chi pattern of a link; the path is the
	// wildcard.
	ProjectFileLinkPath = ProjectFileLinkPrefix + "/{" + ProjectIDParam + "}/*"
)

// linkVary names the request headers the answer depends on (IMM-3480).
const linkVary = "Accept, Sec-Fetch-Mode, Sec-Fetch-Dest"

// wantsView decides whether a link request gets the rendered view or the raw
// bytes (IMM-3480). ?raw=1 always means raw and ?view=1 always view. Otherwise
// a browser navigation (Sec-Fetch-Mode: navigate, Sec-Fetch-Dest: document, or
// an Accept that prefers text/html over */*) gets the view, and anything else
// (curl's */*, no fetch metadata, a subresource load) the bytes. A bearer-token
// request is never a view: view tokens are for people, and a tool that sends
// a token wants the file.
func wantsView(r *http.Request) bool {
	q := r.URL.Query()
	if q.Get("raw") == "1" {
		return false
	}
	if q.Get("view") == "1" {
		return true
	}
	if _, ok := SessionFromContext(r.Context()); !ok {
		return false
	}
	h := r.Header
	if strings.HasPrefix(strings.ToLower(h.Get("Authorization")), "bearer ") {
		return false
	}
	if mode := h.Get("Sec-Fetch-Mode"); mode != "" {
		return mode == "navigate" && h.Get("Sec-Fetch-Dest") != "iframe" && h.Get("Sec-Fetch-Dest") != "embed" && h.Get("Sec-Fetch-Dest") != "object"
	}
	if h.Get("Sec-Fetch-Dest") == "document" {
		return true
	}
	return acceptPrefersHTML(h.Get("Accept"))
}

// acceptPrefersHTML reports whether an Accept header names text/html (or
// application/xhtml+xml) with a quality at least that of every other range
// and above any */* entry, so curl's */* and a script's application/json
// stay raw.
func acceptPrefersHTML(accept string) bool {
	htmlQ, wildQ := -1.0, -1.0
	for _, part := range strings.Split(accept, ",") {
		mt, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		mt = strings.ToLower(strings.TrimSpace(mt))
		q := 1.0
		for _, p := range strings.Split(params, ";") {
			if k, v, ok := strings.Cut(strings.TrimSpace(p), "="); ok && strings.EqualFold(k, "q") {
				if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
					q = f
				}
			}
		}
		switch mt {
		case "text/html", "application/xhtml+xml":
			if q > htmlQ {
				htmlQ = q
			}
		case "*/*":
			if q > wildQ {
				wildQ = q
			}
		}
	}
	return htmlQ > 0 && htmlQ > wildQ
}

// LinkHandler serves GET /files/{project}/{path...}. The guard has already
// run (RegisterHandler), and has rewritten a slug to the project's id in the
// route params.
func (a *ProjectFilesAPI) LinkHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		// The wildcard is the raw path when the client escaped anything, so
		// the file path is cut from the decoded URL path instead: after
		// /files/ and one segment, which holds no slash.
		rest := strings.TrimPrefix(r.URL.Path, ProjectFileLinkPrefix+"/")
		_, p, _ := strings.Cut(rest, "/")
		project := chi.URLParam(r, ProjectIDParam)
		w.Header().Set("Vary", linkVary)
		if wantsView(r) {
			a.viewRedirect(w, r, project, p)
			return
		}
		f, err := a.openFile(ctx, project, p, r.Header.Get("Range"), r.Header.Get("If-Range"), false)
		if err != nil {
			status, detail := http.StatusInternalServerError, "the request failed"
			if se, ok := err.(huma.StatusError); ok {
				status, detail = se.GetStatus(), se.Error()
			}
			writeProblem(w, status, detail)
			return
		}
		a.streamFile(ctx, f, w.Header().Set, w.WriteHeader, w)
	})
}
