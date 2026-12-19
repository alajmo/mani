package dao

import (
	"github.com/alajmo/mani/core/provider/gitlab"
)

// ProjectFromGitLabRepo maps a GitLab repo into a dao.Project. Same shape as
// ProjectFromGitHubRepo — the synthesized tag schema is identical. The project
// is named after the path of the repo within the source, so that the repos of
// subgroups (backend/api) get a name and a directory of their own.
func ProjectFromGitLabRepo(r gitlab.Repo, opts gitlab.MapOptions) Project {
	name := r.PathIn(opts.Owner)
	p := Project{
		Name: name,
		Path: name,
		Desc: r.Description,
		URL:  r.URL(opts.Protocol),
	}
	if opts.NoDesc {
		p.Desc = ""
	}
	p.Tags = synthesizeGitLabTags(r, opts)
	return p
}

func synthesizeGitLabTags(r gitlab.Repo, opts gitlab.MapOptions) []string {
	var tags []string
	add := func(t string) {
		for _, existing := range tags {
			if existing == t {
				return
			}
		}
		tags = append(tags, t)
	}
	if r.Archived && !opts.NoArchivedTag {
		add("archived")
	}
	if r.Fork() && !opts.NoForkTag {
		add("fork")
	}
	if !opts.NoVisibilityTag && r.Visibility != "" {
		add(r.Visibility)
	}
	if !opts.NoTopicTags {
		// A topic of GitLab is free text: one that can't be written as a
		// tag is left out
		for _, t := range r.RepoTopics() {
			if validateTag(t) == nil {
				add(t)
			}
		}
	}
	return tags
}
