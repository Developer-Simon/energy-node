package hostapi

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
)

// hacsRepoRe is the owner/name shape of a GitHub repository.
var hacsRepoRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

// handleHACS answers GET /api/ha-ports/hacs?q=<text> with the search in the
// HACS directory, the HACS builds of the node and their update hints.
func (s *Server) handleHACS(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", r.Method)
		return
	}
	if !s.requireConnection(w) {
		return
	}
	view, err := s.opts.Backend.HACS(r.Context(), r.URL.Query().Get("q"))
	if err != nil {
		writeBackendError(w, err)
		return
	}
	if view == nil {
		writeError(w, http.StatusNotFound, "NO_PACKAGE", "")
		return
	}
	if view.Results == nil {
		view.Results = []HACSEntry{}
	}
	view.Builds = normalizeBuilds(view.Builds)
	if view.Updates == nil {
		view.Updates = map[string]string{}
	}
	writeJSON(w, http.StatusOK, view)
}

// handleHACSBuild answers POST /api/ha-ports/hacs/build with the report of one
// probe build of a HACS repository. The repository may be given as owner/name
// or as a github.com URL. It runs synchronously.
func (s *Server) handleHACSBuild(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", r.Method)
		return
	}
	if !s.requireConnection(w) {
		return
	}
	var body struct {
		Repo   string  `json:"repo"`
		Ref    *string `json:"ref"`
		Domain *string `json:"domain"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error())
		return
	}
	repo, ok := hacsRepo(body.Repo)
	if !ok {
		writeError(w, http.StatusBadRequest, "BAD_REQUEST", "repo")
		return
	}
	req := HACSBuildRequest{Repo: repo}
	if body.Ref != nil {
		req.Ref = *body.Ref
	}
	if body.Domain != nil {
		req.Domain = *body.Domain
	}
	report, err := s.opts.Backend.BuildHACS(r.Context(), req)
	if err != nil {
		writeBackendError(w, err)
		return
	}
	if report == nil {
		writeError(w, http.StatusInternalServerError, "BACKEND_ERROR", "kein Bericht")
		return
	}
	normalizeReport(report)
	writeJSON(w, http.StatusOK, report)
}

// hacsRepo returns the owner/name of a repository given as owner/name or as
// https://github.com/owner/name, with an optional trailing slash or .git.
func hacsRepo(raw string) (string, bool) {
	repo := strings.TrimSpace(raw)
	repo = strings.TrimPrefix(repo, "https://github.com/")
	repo = strings.TrimSuffix(strings.TrimSuffix(repo, "/"), ".git")
	if !hacsRepoRe.MatchString(repo) {
		return "", false
	}
	return repo, true
}

// normalizeReport makes the lists of a report non-nil, so they go out as [].
func normalizeReport(rep *ExpertReport) {
	if rep.Warnings == nil {
		rep.Warnings = []string{}
	}
	if rep.MissingNames == nil {
		rep.MissingNames = []string{}
	}
	if rep.Domains == nil {
		rep.Domains = []string{}
	}
}

// normalizeBuilds returns the builds with non-nil lists, never nil itself.
func normalizeBuilds(builds map[string]ExpertReport) map[string]ExpertReport {
	if builds == nil {
		return map[string]ExpertReport{}
	}
	for domain, rep := range builds {
		normalizeReport(&rep)
		builds[domain] = rep
	}
	return builds
}
