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
				mani add acme/missing --color=false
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
	}

	for i, tt := range cases {
		cases[i].Golden = fmt.Sprintf("project-fetch/golden-%d", i)
		cases[i].Index = i
		t.Run(tt.TestName, func(t *testing.T) {
			Run(t, cases[i])
		})
	}
}
