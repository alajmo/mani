package dao

import (
	"github.com/alajmo/mani/core/provider/gitea"
)

// ProjectFromGiteaRepo maps a Gitea repo into a dao.Project. Same shape
// as ProjectFromGitHubRepo — the synthesized tag schema is identical.
func ProjectFromGiteaRepo(r gitea.Repo, opts gitea.MapOptions) Project {
	p := Project{
		Name: r.Name,
		Path: r.Name,
		Desc: r.Description,
		URL:  r.URL(opts.Protocol),
	}
	if opts.NoDesc {
		p.Desc = ""
	}
	p.Tags = synthesizeGiteaTags(r, opts)
	return p
}

func synthesizeGiteaTags(r gitea.Repo, opts gitea.MapOptions) []string {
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
	if r.Fork && !opts.NoForkTag {
		add("fork")
	}
	if !opts.NoVisibilityTag {
		add(r.Visibility())
	}
	if !opts.NoTopicTags {
		for _, t := range r.Topics {
			add(t)
		}
	}
	return tags
}
