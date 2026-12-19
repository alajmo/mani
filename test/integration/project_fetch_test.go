package integration

import (
	"fmt"
	"testing"
)

// TestProjectFetch exercises the metadata that `mani project add` and `mani
// add` fetch from the provider of a repository. The CLI of the provider is the
// mock of test/scripts, which knows acme/alpha and acme/beta of GitHub.
func TestProjectFetch(t *testing.T) {
	var cases = []TemplateTest{
		{
			TestName:   "Add a repository by owner and name, with its description and tags",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani add acme/alpha --color=false",
			WantErr:    false,
		},

		{
			TestName:   "Add from a URL, which is kept, with the description and tags of the repository",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani project add https://github.com/acme/beta.git --color=false",
			WantErr:    false,
		},

		{
			TestName:   "The description and tags that are given are used instead of the fetched ones",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    `mani add acme/alpha --desc "mine" --tags custom --color=false`,
			WantErr:    false,
		},

		{
			TestName:   "A repository that is not found is added from its URL, and is an error by owner and name",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd: `
				mani add https://github.com/acme/missing.git --color=false;
				mani add acme/gone --color=false
			`,
			WantErr: true,
		},

		{
			TestName:   "The top-level tags_from and fetch_desc are what a repository of no source gets",
			InputFiles: []string{"mani-project-fetch-defaults/mani.yaml"},
			TestCmd:    "mani add acme/alpha --color=false",
			WantErr:    false,
		},

		{
			TestName:   "The tags_from and fetch_desc of a source win over the top-level ones",
			InputFiles: []string{"mani-project-fetch-source/mani.yaml"},
			TestCmd:    "mani add acme/alpha --color=false",
			WantErr:    false,
		},

		{
			TestName:   "The directory under the path of a source does not depend on the fetch",
			InputFiles: []string{"mani-project-fetch-source/mani.yaml"},
			TestCmd:    "mani add https://github.com/acme/beta.git --no-fetch --color=false",
			WantErr:    false,
		},

		{
			TestName:   "A repository that exists is not fetched",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani add acme/alpha --name existing --color=false",
			WantErr:    true,
		},

		{
			TestName:   "A tag that can not be written to the config is left out, with a warning",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani add acme/odd --color=false",
			WantErr:    false,
		},

		{
			TestName:   "A path of the file system is not a repository of a provider",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani project add ./libs/x --color=false",
			WantErr:    true,
		},

		{
			TestName:   "A repository by owner and name with .git",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani add acme/alpha.git --color=false",
			WantErr:    false,
		},

		{
			TestName:   "A setting that is not valid does not stop a URL from being added",
			InputFiles: []string{"mani-project-fetch-invalid/mani.yaml"},
			TestCmd: `
				mani add https://github.com/acme/beta.git --desc "given" --tags given --color=false;
				mani add https://github.com/acme/alpha.git --color=false
			`,
			WantErr: false,
		},

		{
			TestName:   "A URL of a host that is of no provider is added without a warning",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani add git@bitbucket.org:team/repo.git --color=false",
			WantErr:    false,
		},

		{
			TestName:   "Nothing is asked of the provider when the settings leave nothing to fetch",
			InputFiles: []string{"mani-project-fetch-defaults/mani.yaml"},
			TestCmd:    "mani add https://github.com/acme/missing.git --tags given --color=false",
			WantErr:    false,
		},

		{
			TestName:   "A URL of a self-hosted GitLab with a port is of its source, and named as a refresh names it",
			InputFiles: []string{"mani-project-fetch-gitlab/mani.yaml"},
			TestCmd:    "mani add https://git.example.com:8443/acme/backend/api.git --color=false",
			WantErr:    false,
		},

		{
			TestName:   "The credentials of a URL are not printed in a warning",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani add https://user:secret@github.com/acme/missing.git --color=false",
			WantErr:    false,
		},

		{
			TestName:   "A directory that another project has is known before the provider is asked",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani add acme/alpha --path existing --color=false",
			WantErr:    true,
		},

		{
			TestName:   "A name with --url is not fetched, so --provider is an error",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani project add api --url https://git.example.com/team/api.git --provider gitlab --color=false",
			WantErr:    true,
		},

		{
			TestName:   "An ssh host alias with a path is a name, which needs a url",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani add work:acme/api --color=false",
			WantErr:    true,
		},
	}

	for i, tt := range cases {
		cases[i].Golden = fmt.Sprintf("project-fetch/golden-%d", i)
		cases[i].Index = i
		t.Run(tt.TestName, func(t *testing.T) {
			Run(t, cases[i])
		})
	}
}
