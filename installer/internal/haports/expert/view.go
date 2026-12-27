package expert

import (
	"time"

	"github.com/Developer-Simon/energy-node-installer/internal/haports/hacs"
	"github.com/Developer-Simon/energy-node-installer/internal/selection"
	"github.com/Developer-Simon/energy-node-webui/hostapi"
)

// hacsResultLimit caps the search results the web UI gets.
const hacsResultLimit = 50

// ReportView copies a builder report into the web UI view. Its lists are never
// nil, and Source is nil for builds that do not come from HACS.
func ReportView(rep *Report) hostapi.ExpertReport {
	view := hostapi.ExpertReport{
		Status: rep.Status, Domain: rep.Domain, Reason: rep.Reason, Detail: rep.Detail,
		Warnings: rep.Warnings, MissingNames: rep.MissingNames, Pretest: rep.Pretest,
		IssueURL: rep.IssueURL, PortDir: rep.PortDir, DevicesHint: DevicesHintView(rep.DevicesHint),
		Stale: rep.Stale, Domains: rep.Domains, PollingHint: PollingHintView(rep.PollingHint),
	}
	if rep.Source != nil {
		view.Source = &hostapi.ExpertReportSource{
			Kind: rep.Source.Kind, Repo: rep.Source.Repo, Listed: rep.Source.Listed, Ref: rep.Source.Ref,
			Commit: rep.Source.Commit, Release: rep.Source.Release, ArchiveSHA256: rep.Source.ArchiveSHA256,
			License: rep.Source.License,
		}
	}
	if view.Warnings == nil {
		view.Warnings = []string{}
	}
	if view.MissingNames == nil {
		view.MissingNames = []string{}
	}
	if view.Domains == nil {
		view.Domains = []string{}
	}
	return view
}

// HACSOffer is the HACS view for the web UI. dir is nil when the directory is
// not available, then the results and the update hints stay empty. builds are
// the HACS builds of the node by domain. An update hint is set where the
// directory has a newer version than the build.
func HACSOffer(status string, dir *hacs.Directory, query string, builds map[string]Report) hostapi.HACSView {
	view := hostapi.HACSView{
		Status:  status,
		Results: []hostapi.HACSEntry{},
		Builds:  make(map[string]hostapi.ExpertReport, len(builds)),
		Updates: map[string]string{},
	}
	for domain, rep := range builds {
		view.Builds[domain] = ReportView(&rep)
	}
	if dir == nil {
		return view
	}
	view.Stale = dir.Stale
	view.FetchedAt = dir.FetchedAt.UTC().Format(time.RFC3339)
	for _, e := range dir.Search(query, hacsResultLimit) {
		topics := e.Topics
		if topics == nil {
			topics = []string{}
		}
		view.Results = append(view.Results, hostapi.HACSEntry{
			Repo: e.Repo, Domain: e.Domain, Name: e.Name, Description: e.Description, Stars: e.Stars,
			LastVersion: e.LastVersion, LastCommit: e.LastCommit, Topics: topics,
		})
	}
	for domain, rep := range builds {
		if rep.Source == nil {
			continue
		}
		entry, ok := dir.Find(rep.Source.Repo)
		if !ok {
			continue
		}
		src := selection.ExpertSource{Kind: "hacs", Repo: rep.Source.Repo, Commit: rep.Source.Commit}
		if hint := UpdateHint(entry, src, &rep); hint != "" {
			view.Updates[domain] = hint
		}
	}
	return view
}
