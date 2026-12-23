package dao

import (
	"strings"

	"github.com/alajmo/mani/core/provider/ado"
)

// ProjectFromADORepo maps an ADO repo into a dao.Project, synthesizing
// tags per the same rules as the other providers. It has no description: a
// repository of Azure DevOps has none, and the description of its project is
// the one of every repository in it.
func ProjectFromADORepo(r ado.Repo, opts ado.MapOptions) Project {
	p := Project{
		Name: r.Name,
		Path: r.Name,
		URL:  r.URL(opts.Protocol),
	}

	p.Tags = synthesizeADOTags(r, opts)
	return p
}

// synthesizeADOTags converts an ADO repo's metadata into mani tags.
// ADO has no topics, so only archived (isDisabled), fork (isFork) and
// visibility tags are emitted.
func synthesizeADOTags(r ado.Repo, opts ado.MapOptions) []string {
	var tags []string
	add := func(t string) {
		for _, existing := range tags {
			if existing == t {
				return
			}
		}
		tags = append(tags, t)
	}

	if r.IsDisabled && !opts.NoArchivedTag {
		add("archived")
	}
	if r.IsFork && !opts.NoForkTag {
		add("fork")
	}
	if r.Visibility() != "" && !opts.NoVisibilityTag {
		add(strings.ToLower(r.Visibility()))
	}
	return tags
}
