package integration

import (
	"fmt"
	"testing"
)

// TestInitSource covers `mani init --source <provider>/<name>`, which
// fetches repositories from a remote provider (via the stubbed gh/gt CLIs)
// and scaffolds mani.yaml with both a `sources:` block and the discovered
// `projects:`. --sync-gitignore=false keeps the output to a single
// mani.yaml so the golden is stable.
func TestInitSource(t *testing.T) {
	var cases = []TemplateTest{
		{
			TestName:   "Initialize from a GitHub organization",
			InputFiles: []string{},
			TestCmd:    "mani init --source github-org/acme --sync-gitignore=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "Initialize from a Gitea organization",
			InputFiles: []string{},
			TestCmd:    "mani init --source gitea-org/acme --sync-gitignore=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "Error on unsupported source provider",
			InputFiles: []string{},
			TestCmd:    "mani init --source bitbucket/acme --color=false",
			WantErr:    true,
		},

		{
			// The repos that are left out are not in the config, and the
			// source in the config excludes them for `mani refresh`
			TestName:   "Initialize from a GitHub organization, leaving out forks, and repos by name and by topic",
			InputFiles: []string{},
			TestCmd:    "mani init --source github-org/acme --exclude-archived=false --exclude-forks --exclude-repos 'gam*' --exclude-topics api,deprecated --sync-gitignore=false --color=false",
			WantErr:    false,
		},

		{
			// The directory of the repo beta of the source holds a clone of
			// another repo. The clone is the project, and the repo of the
			// source is reported: it is not added under another name.
			TestName:   "A repo of the source whose directory holds a clone of another repo is not added",
			InputFiles: []string{},
			TestCmd: `
			(mkdir -p beta && cd beta && git init -b main && git remote add origin https://github.com/me/beta && touch empty);
			mani init --source github-org/acme --auto-discovery --sync-gitignore=false --color=false
			`,
			WantErr: false,
		},

		{
			// gamma is archived, which the source leaves out by default: its
			// clone is not a project either
			TestName:   "A clone of an archived repo is not added when the source leaves archived repos out",
			InputFiles: []string{},
			TestCmd: `
			(mkdir -p gamma && cd gamma && git init -b main && git remote add origin https://github.com/acme/gamma && touch empty);
			mani init --source github-org/acme --auto-discovery --sync-gitignore=false --color=false
			`,
			WantErr: false,
		},

		{
			// The projects get the tags of their topics (go, api), and not
			// their visibility
			TestName:   "Initialize from a GitHub organization, with only the tags of topics",
			InputFiles: []string{},
			TestCmd:    "mani init --source github-org/acme --tags-from topics --sync-gitignore=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "Error on a kind of tag that there is not",
			InputFiles: []string{},
			TestCmd:    "mani init --source github-org/acme --tags-from visibility,topic --sync-gitignore=false --color=false",
			WantErr:    true,
		},

		{
			// The projects get no tags
			TestName:   "Initialize from a GitHub organization, without tags",
			InputFiles: []string{},
			TestCmd:    "mani init --source github-org/acme --tags-from= --sync-gitignore=false --color=false",
			WantErr:    false,
		},

		{
			// gt's default instance is another server: the repos of codeberg.org
			// are listed from codeberg.org
			TestName:   "Initialize from a Codeberg organization, from codeberg.org",
			InputFiles: []string{},
			TestCmd:    "mani init --source codeberg-org/acme --sync-gitignore=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "Error when gt has no account for codeberg.org",
			InputFiles: []string{},
			TestCmd:    "GT_MOCK_NO_CODEBERG=1 mani init --source codeberg-org/acme --sync-gitignore=false --color=false",
			WantErr:    true,
		},

		{
			// gh clones the repos of github.com with https: the projects get
			// those URLs, and the protocol is written to the source, so that a
			// refresh gives new projects the same URLs on every machine
			TestName:   "Initialize from a GitHub organization, with the protocol that gh is set to",
			InputFiles: []string{},
			TestCmd:    "GH_MOCK_GIT_PROTOCOL=https mani init --source github-org/acme --sync-gitignore=false --color=false",
			WantErr:    false,
		},

		{
			// --protocol is written to the source, and wins over gt's
			TestName:   "Initialize from a Codeberg organization, with https URLs",
			InputFiles: []string{},
			TestCmd:    "mani init --source codeberg-org/acme --protocol https --sync-gitignore=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "Error when the protocol is not ssh or https",
			InputFiles: []string{},
			TestCmd:    "mani init --source github-org/acme --protocol git --sync-gitignore=false --color=false",
			WantErr:    true,
		},

		{
			// alpha belongs in a directory of the workspace: it would never
			// be cloned, and the directory would be taken for it
			TestName:   "A repository whose directory is a directory of the workspace is not added",
			InputFiles: []string{},
			TestCmd: `
			(mkdir -p alpha && touch alpha/empty);
			mani init --source github-org/acme --sync-gitignore=false --color=false
			`,
			WantErr: false,
		},

		{
			// The source is listed before the directory of the config is made
			TestName:   "A source that can't be listed leaves no directory behind",
			InputFiles: []string{},
			TestCmd: `
			mani init newws --source github-org/nobody --color=false;
			ls -d newws
			`,
			WantErr: true,
		},

		{
			// alpha is excluded, and doesn't count towards the limit
			TestName:   "The repositories that a source excludes don't count towards its limit",
			InputFiles: []string{},
			TestCmd:    "mani init --source github-org/acme --limit 1 --exclude-repos alpha --sync-gitignore=false --color=false",
			WantErr:    false,
		},

		{
			// beta is cloned in other/beta: added, it would be cloned a second
			// time, into beta. It is reported, and is added where it is cloned
			// with the command that is printed. The config is up to date then.
			TestName:   "A repository that is cloned in another directory is reported, and added where it is cloned",
			InputFiles: []string{},
			TestCmd: `
			mkdir -p other/beta && git -C other/beta init -q && git -C other/beta remote add origin git@github.com:acme/beta.git;
			mani init --source github-org/acme --auto-discovery --sync-gitignore=false --color=false;
			mani project add git@github.com:acme/beta.git --name beta --path other/beta --no-fetch --sync=false --color=false;
			mani refresh --color=false;
			rm -rf other
			`,
			WantErr: false,
		},

		{
			// beta is cloned in other/beta, and its own directory holds a
			// file: it is reported with the directory that it is cloned in
			TestName:   "A repository that is cloned in another directory is reported when its own directory holds something else",
			InputFiles: []string{},
			TestCmd: `
			mkdir -p other/beta && git -C other/beta init -q && git -C other/beta remote add origin git@github.com:acme/beta.git;
			echo notes > beta;
			mani init --source github-org/acme --auto-discovery --sync-gitignore=false --color=false;
			rm -rf other
			`,
			WantErr: false,
		},

		{
			// The listing of the account that is logged in shows every repo
			// there is: old is gone, and its clone is not added. It is listed,
			// as a repo that the token can't see is missing as well.
			TestName:   "The clone of a repository that is gone upstream is reported, and not added",
			InputFiles: []string{},
			TestCmd: `
			mkdir old && git -C old init -q && git -C old remote add origin git@github.com:mani-bot/old.git;
			mani init --source github/mani-bot --auto-discovery --sync-gitignore=false --color=false;
			rm -rf old
			`,
			WantErr: false,
		},

		{
			// The repos of the subgroup backend are named after their path in
			// the group, and go in a directory of the subgroup
			TestName:   "Initialize from a GitLab group, with its subgroups",
			InputFiles: []string{},
			TestCmd:    "mani init --source gitlab/acme --sync-gitignore=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "Initialize from a GitLab subgroup, with its archived repos and https URLs",
			InputFiles: []string{},
			TestCmd:    "GLAB_MOCK_GIT_PROTOCOL=https mani init --source gitlab-group/acme/backend --exclude-archived=false --sync-gitignore=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "Initialize from a GitLab group, leaving out a subgroup and the forks",
			InputFiles: []string{},
			TestCmd:    "mani init --source gitlab/acme --exclude-repos 'backend/*' --exclude-forks --sync-gitignore=false --color=false",
			WantErr:    false,
		},

		{
			// Neither a group nor a user
			TestName:   "Error on a GitLab group that is not found",
			InputFiles: []string{},
			TestCmd:    "mani init --source gitlab/nope --sync-gitignore=false --color=false",
			WantErr:    true,
		},

		{
			TestName:   "Initialize from an ADO organization",
			InputFiles: []string{},
			TestCmd:    "mani init --source ado-org/acme --sync-gitignore=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "Initialize from an ADO organization, leaving out archived repos and forks",
			InputFiles: []string{},
			TestCmd:    "mani init --source ado/acme --exclude-archived --exclude-forks --sync-gitignore=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "Initialize from a single ADO project",
			InputFiles: []string{},
			TestCmd:    "mani init --source ado-project/acme/main --sync-gitignore=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "Error on an ADO org that is not found",
			InputFiles: []string{},
			TestCmd:    "mani init --source ado/nope --sync-gitignore=false --color=false",
			WantErr:    true,
		},

		{
			TestName:   "Initialize from a single ADO project, with ssh URLs",
			InputFiles: []string{},
			TestCmd:    "mani init --source ado/acme/other --protocol ssh --sync-gitignore=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "Error on an ADO project that is not found",
			InputFiles: []string{},
			TestCmd:    "mani init --source ado/acme/main2 --sync-gitignore=false --color=false",
			WantErr:    true,
		},

		{
			TestName:   "Error on an ado-project source without a project",
			InputFiles: []string{},
			TestCmd:    "mani init --source ado-project/acme --sync-gitignore=false --color=false",
			WantErr:    true,
		},

		{
			TestName:   "Error when az has no azure-devops extension",
			InputFiles: []string{},
			TestCmd:    "AZ_MOCK_NO_EXTENSION=1 mani init --source ado/acme --sync-gitignore=false --color=false",
			WantErr:    true,
		},
	}

	for i, tt := range cases {
		cases[i].Golden = fmt.Sprintf("init-source/golden-%d", i)
		cases[i].Index = i
		t.Run(tt.TestName, func(t *testing.T) {
			Run(t, cases[i])
		})
	}
}
