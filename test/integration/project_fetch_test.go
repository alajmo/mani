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
			TestCmd:    "mani add acme/alpha --sync=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "Add from a URL, which is kept, with the description and tags of the repository",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani project add https://github.com/acme/beta.git --sync=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "The description and tags that are given are used instead of the fetched ones",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    `mani add acme/alpha --desc "mine" --tags custom --sync=false --color=false`,
			WantErr:    false,
		},

		{
			TestName:   "A repository that is not found is added from its URL, and is an error by owner and name",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd: `
				mani add https://github.com/acme/missing.git --sync=false --color=false;
				mani add acme/gone --sync=false --color=false
			`,
			WantErr: true,
		},

		{
			TestName:   "The top-level tags_from and fetch_desc are what a repository of no source gets",
			InputFiles: []string{"mani-project-fetch-defaults/mani.yaml"},
			TestCmd:    "mani add acme/alpha --sync=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "The tags_from and fetch_desc of a source win over the top-level ones",
			InputFiles: []string{"mani-project-fetch-source/mani.yaml"},
			TestCmd:    "mani add acme/alpha --sync=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "The directory under the path of a source does not depend on the fetch",
			InputFiles: []string{"mani-project-fetch-source/mani.yaml"},
			TestCmd:    "mani add https://github.com/acme/beta.git --no-fetch --sync=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "A repository that exists is not fetched",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani add acme/alpha --name existing --sync=false --color=false",
			WantErr:    true,
		},

		{
			TestName:   "A tag that can not be written to the config is left out, with a warning",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani add acme/odd --sync=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "A path of the file system is not a repository of a provider",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani project add ./libs/x --sync=false --color=false",
			WantErr:    true,
		},

		{
			TestName:   "A repository by owner and name with .git",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani add acme/alpha.git --sync=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "A setting that is not valid does not stop a URL from being added",
			InputFiles: []string{"mani-project-fetch-invalid/mani.yaml"},
			TestCmd: `
				mani add https://github.com/acme/beta.git --desc "given" --tags given --sync=false --color=false;
				mani add https://github.com/acme/alpha.git --sync=false --color=false
			`,
			WantErr: false,
		},

		{
			TestName:   "A URL of a host that is of no provider is added without a warning",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani add git@bitbucket.org:team/repo.git --sync=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "Nothing is asked of the provider when the settings leave nothing to fetch",
			InputFiles: []string{"mani-project-fetch-defaults/mani.yaml"},
			TestCmd:    "mani add https://github.com/acme/missing.git --tags given --sync=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "A URL of a self-hosted GitLab with a port is of its source, and named as a refresh names it",
			InputFiles: []string{"mani-project-fetch-gitlab/mani.yaml"},
			TestCmd:    "mani add https://git.example.com:8443/acme/backend/api.git --sync=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "The credentials of a URL are not printed in a warning",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani add https://user:secret@github.com/acme/missing.git --sync=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "A directory that another project has is known before the provider is asked",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani add acme/alpha --path existing --sync=false --color=false",
			WantErr:    true,
		},

		{
			TestName:   "A name with --url is not fetched, so --provider is an error",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani project add api --url https://git.example.com/team/api.git --provider gitlab --sync=false --color=false",
			WantErr:    true,
		},

		{
			TestName:   "An ssh host alias with a path is a name, which needs a url",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani add work:acme/api --sync=false --color=false",
			WantErr:    true,
		},

		{
			TestName:   "A tag that is not used is not warned about",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani add acme/odd --tags custom --sync=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "A provider that is not one is an error, also without a fetch",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani add https://git.example.com/team/api.git --provider gitlabb --no-fetch --sync=false --color=false",
			WantErr:    true,
		},

		{
			TestName:   "A name that is typed in another case is the name of the repository",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani add acme/Alpha --sync=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "A malformed URL with a password is omitted from the warning",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani add 'https://me@example.com:dummy password@github.com/acme/missing.git' --sync=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "A URL of a host that may be a self-hosted provider says how to fetch from it",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani add git@ghe.corp.example:platform/api.git --sync=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "A URL keeps the spelling of its name, when the provider is asked",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani add https://github.com/acme/Alpha.git --sync=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "A URL keeps the spelling of its name, when the provider is not asked",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani add https://github.com/acme/Alpha.git --no-fetch --sync=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "A URL keeps the spelling of its name, when the provider can't be asked",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani add https://github.com/acme/Missing.git --sync=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "A GitLab source of no host is of the host that glab is set to",
			InputFiles: []string{"mani-project-fetch-gitlab-nohost/mani.yaml"},
			TestCmd:    "GITLAB_HOST=git.example.com:8443 mani add git@git.example.com:acme/backend/api.git --provider gitlab --sync=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "A GitLab source of no host is not of another host, nor of a group of another name",
			InputFiles: []string{"mani-project-fetch-gitlab-nohost/mani.yaml"},
			TestCmd: `
				GITLAB_HOST=git.example.com:8443 mani add https://other.example.com/acme/backend/api.git --provider gitlab --no-fetch --sync=false --color=false;
				GITLAB_HOST=git.example.com:8443 mani add https://git.example.com:8443/other/backend/lib.git --provider gitlab --no-fetch --sync=false --color=false
			`,
			WantErr: false,
		},

		{
			TestName:   "A source of a host with the default port is of a URL with it, and of one without",
			InputFiles: []string{"mani-project-fetch-gitlab-port443/mani.yaml"},
			TestCmd:    "mani add https://git.example.com:443/acme/backend/api.git --sync=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "The default port of a URL is the instance with no port",
			InputFiles: []string{"mani-project-fetch-source/mani.yaml"},
			TestCmd:    "mani add https://github.com:443/acme/beta.git --sync=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "A name with a slash is taken for a repository, and says that --url adds a name",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani project add services/api --sync=false --color=false",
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

// TestProjectAddSync exercises the clone that `mani add` does after it adds the
// project. The git of the tests is a mock, which clones a repository that is
// empty, and fails for a URL with fail-clone in it.
func TestProjectAddSync(t *testing.T) {
	var cases = []TemplateTest{
		{
			TestName:   "The project is cloned after it is added",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd: `
			mani add https://git.example.com/team/origin.git --no-fetch --color=false;
			status=$?;
			ls -d origin/.git;
			rm -rf origin;
			exit $status
			`,
			WantErr: false,
		},

		{
			TestName:   "Only the project that is added is cloned",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd: `
			mani add https://git.example.com/team/origin.git --no-fetch --color=false;
			test ! -e existing && echo "existing is not cloned";
			rm -rf origin
			`,
			WantErr: false,
		},

		{
			TestName:   "With --sync=false the project is only added",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd: `
			mani add https://git.example.com/team/origin.git --no-fetch --sync=false --color=false;
			test ! -e origin && echo "not cloned"
			`,
			WantErr: false,
		},

		{
			TestName:   "A repository of a provider is cloned to the directory that its name gives",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd: `
			mani add acme/Alpha --color=false;
			ls -d alpha/.git;
			rm -rf alpha
			`,
			WantErr: false,
		},

		{
			TestName:   "A repository of a source is cloned to the path of its source",
			InputFiles: []string{"mani-project-fetch-source/mani.yaml"},
			TestCmd: `
			mani add https://github.com/acme/beta.git --color=false;
			ls -d acme/beta/.git;
			rm -rf acme
			`,
			WantErr: false,
		},

		{
			TestName:   "A repository of a GitLab subgroup is cloned to the path of its source",
			InputFiles: []string{"mani-project-fetch-gitlab/mani.yaml"},
			TestCmd: `
			mani add https://git.example.com:8443/acme/backend/api.git --color=false;
			ls -d work/backend/api/.git;
			rm -rf work
			`,
			WantErr: false,
		},

		{
			TestName:   "A project in a directory of --path is cloned there",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd: `
			mani add https://git.example.com/team/origin.git --no-fetch --path libs/origin --color=false;
			ls -d libs/origin/.git;
			rm -rf libs
			`,
			WantErr: false,
		},

		{
			TestName:   "A project that can't be cloned is added, and the command fails",
			InputFiles: []string{"mani-project-fetch/mani.yaml"},
			TestCmd:    "mani add https://git.example.com/team/fail-clone.git --no-fetch --color=false",
			WantErr:    true,
		},
	}

	for i, tt := range cases {
		cases[i].Golden = fmt.Sprintf("project-add-sync/golden-%d", i)
		cases[i].Index = i
		t.Run(tt.TestName, func(t *testing.T) {
			Run(t, cases[i])
		})
	}
}
