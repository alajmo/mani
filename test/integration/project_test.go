package integration

import (
	"fmt"
	"testing"
)

// TestProject exercises `mani project add` and `mani project rm` end-to-end.
// These commands edit mani.yaml losslessly via the yamledit engine (no
// provider CLI or network needed). The golden mani.yaml proves comments,
// blank lines, 2-space indentation, and hand-customized fields outside the
// touched entry survive byte-for-byte.
func TestProject(t *testing.T) {
	var cases = []TemplateTest{
		{
			TestName:   "Add a remote project, preserving comments and formatting",
			InputFiles: []string{"mani-project-add/mani.yaml"},
			TestCmd:    "mani project add delta --url git@github.com:acme/delta.git --tags backend,go --sync=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "Add a project with a custom path and description",
			InputFiles: []string{"mani-project-add/mani.yaml"},
			TestCmd:    `mani project add my-lib --url git@github.com:acme/my-lib.git --path ./libs/my-lib --desc "shared lib" --sync=false --color=false`,
			WantErr:    false,
		},

		{
			TestName:   "Error when adding a project that already exists",
			InputFiles: []string{"mani-project-add/mani.yaml"},
			TestCmd:    "mani project add alpha --url git@github.com:acme/alpha.git --sync=false --color=false",
			WantErr:    true,
		},

		{
			TestName:   "Remove a project with --force, keeping the comment above it",
			InputFiles: []string{"mani-project-remove/mani.yaml"},
			TestCmd:    "mani project rm legacy --force --color=false",
			WantErr:    false,
		},

		{
			TestName:   "Error when removing a project that does not exist",
			InputFiles: []string{"mani-project-remove/mani.yaml"},
			TestCmd:    "mani project rm ghost --force --color=false",
			WantErr:    true,
		},

		{
			TestName:   "Add from a URL, deriving the project name",
			InputFiles: []string{"mani-project-add/mani.yaml"},
			TestCmd:    "mani project add https://github.com/alajmo/mani.git --no-fetch --sync=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "Add from a URL with an explicit --name",
			InputFiles: []string{"mani-project-add/mani.yaml"},
			TestCmd:    "mani project add https://github.com/alajmo/koko.git --name kaka --no-fetch --sync=false --color=false",
			WantErr:    false,
		},

		{
			TestName:   "Error when adding a name without a url",
			InputFiles: []string{"mani-project-add/mani.yaml"},
			TestCmd:    "mani project add localthing --sync=false --color=false",
			WantErr:    true,
		},

		{
			// The config starts with `---`, and has lists at the indentation
			// of their key in a project, a task and at the root
			TestName:   "Add and remove a project in a config with lists at the indentation of their key",
			InputFiles: []string{"mani-project-indentless/mani.yaml", "mani-project-indentless/shared.yaml"},
			TestCmd: `
			mani project add delta --url git@github.com:acme/delta.git --desc "first line
second line" --sync=false --color=false
			mani project rm beta --force --color=false
			`,
			WantErr: false,
		},

		{
			TestName:   "Error when removing a project that is defined in an imported config",
			InputFiles: []string{"mani-project-indentless/mani.yaml", "mani-project-indentless/shared.yaml"},
			TestCmd:    "mani project rm shared-lib --force --color=false",
			WantErr:    true,
		},

		{
			// `tags: [?wip]` is valid YAML, and not a list of tags
			TestName:   "Error when adding a project with a tag that starts with ?",
			InputFiles: []string{"mani-project-add/mani.yaml"},
			TestCmd:    "mani project add git@github.com:org/new-repo.git --tags 'backend,?wip' --no-fetch --sync=false --color=false",
			WantErr:    true,
		},

		{
			TestName:   "Error when adding a project with an empty name",
			InputFiles: []string{"mani-project-add/mani.yaml"},
			TestCmd:    "mani project add '' --url git@github.com:org/new-repo.git --sync=false --color=false",
			WantErr:    true,
		},

		{
			// Two projects in one directory would be one clone
			TestName:   "Error when adding a project with the path of another project",
			InputFiles: []string{"mani-project-add/mani.yaml"},
			TestCmd:    "mani project add git@github.com:org/new-repo.git --path ./alpha --no-fetch --sync=false --color=false",
			WantErr:    true,
		},

		{
			// A mani config is one YAML document, without document markers.
			// Nothing is written.
			TestName:   "Error when the config has a YAML document marker",
			InputFiles: []string{},
			TestCmd: `
			printf -- '---\n# workspace\n' > mani.yaml;
			mani project add git@github.com:org/new-repo.git --no-fetch --sync=false --color=false
			`,
			WantErr: true,
		},

		{
			// A project with one could not be edited, nor any project after it
			TestName:   "Error when a project name has a quote",
			InputFiles: []string{"mani-project-add/mani.yaml"},
			TestCmd:    "mani project add \"bob's\" --url git@github.com:org/new-repo.git --sync=false --color=false",
			WantErr:    true,
		},

		{
			// An scp-style URL without a user is a URL
			TestName:   "Add a project from a URL without a user",
			InputFiles: []string{"mani-project-add/mani.yaml"},
			TestCmd:    "mani project add github.com:org/new-repo.git --no-fetch --sync=false --color=false",
			WantErr:    false,
		},

		{
			// There is no one to confirm, also not with an answer from a pipe:
			// nothing is removed, and it is an error
			TestName:   "Error when removing a project without a terminal to confirm on",
			InputFiles: []string{"mani-project-remove/mani.yaml"},
			TestCmd:    "printf 'y\\n' | mani project rm legacy --color=false",
			WantErr:    true,
		},

		{
			TestName:   "Add a project to an empty flow mapping of projects",
			InputFiles: []string{},
			TestCmd: `
			printf 'projects: {} # none yet\ntasks: {}\n' > mani.yaml;
			mani project add git@github.com:org/new-repo.git --no-fetch --sync=false --color=false
			`,
			WantErr: false,
		},

		{
			// A quote in a plain scalar of a flow collection is a character
			// of it: the projects after it can be edited
			TestName:   "Add and remove projects after a tag with an apostrophe in a list",
			InputFiles: []string{},
			TestCmd: `
			printf "projects:\n  web:\n    url: git@github.com:org/web.git\n    tags: [frontend, it's-fine]\n  api:\n    url: git@github.com:org/api.git\n" > mani.yaml;
			mani project add git@github.com:org/new-repo.git --no-fetch --sync=false --color=false;
			mani project rm api --force --color=false
			`,
			WantErr: false,
		},

		{
			TestName:   "Error when a tag has an apostrophe",
			InputFiles: []string{"mani-project-add/mani.yaml"},
			TestCmd:    `mani project add git@github.com:org/new-repo.git --tags "backend,it's" --no-fetch --sync=false --color=false`,
			WantErr:    true,
		},

		{
			// The project is still defined in the config that is imported
			TestName:   "Remove a project that an imported config defines as well",
			InputFiles: []string{},
			TestCmd: `
			printf 'projects:\n  api:\n    url: git@github.com:org/api.git\n' > shared.yaml;
			printf 'import:\n  - shared.yaml\nprojects:\n  api:\n    tags: [local]\n' > mani.yaml;
			mani project rm api --force --color=false;
			mani list projects --color=false
			`,
			WantErr: false,
		},

		{
			// The byte order mark that some editors write is kept
			TestName:   "Add a project to a config that starts with a byte order mark",
			InputFiles: []string{},
			TestCmd: `
			printf '\357\273\277projects:\n  web:\n    url: git@github.com:org/web.git\n' > mani.yaml;
			mani project add git@github.com:org/new-repo.git --no-fetch --sync=false --color=false;
			head -c 3 mani.yaml | od -An -c
			`,
			WantErr: false,
		},

		{
			// A quote in a plain key is a character of it
			TestName:   "Add and remove projects of a config with an apostrophe in a project name",
			InputFiles: []string{},
			TestCmd: `
			printf "projects:\n  it's:\n    url: git@github.com:org/web.git\n  api:\n    url: git@github.com:org/api.git\n" > mani.yaml;
			mani project add git@github.com:org/new-repo.git --no-fetch --sync=false --color=false;
			mani project rm api --force --color=false;
			mani project rm "it's" --force --color=false
			`,
			WantErr: false,
		},

		{
			// The project is indented as the projects in the config are
			TestName:   "Add a project to a config that is indented by 4 spaces",
			InputFiles: []string{},
			TestCmd: `
			printf 'projects:\n    web:\n        url: git@github.com:org/web.git\n' > mani.yaml;
			mani project add git@github.com:org/new-repo.git --tags backend --no-fetch --sync=false --color=false
			`,
			WantErr: false,
		},

		{
			// The projects are added after the comments
			TestName:   "Add a project to a config of only comments",
			InputFiles: []string{},
			TestCmd: `
			printf '# my workspace\n\n# more to come' > mani.yaml;
			mani project add git@github.com:org/new-repo.git --no-fetch --sync=false --color=false
			`,
			WantErr: false,
		},

		{
			// YAML reads it as the number 1
			TestName:   "Error when adding a project with a name that YAML reads as another value",
			InputFiles: []string{"mani-project-add/mani.yaml"},
			TestCmd:    "mani project add 1.0 --url git@github.com:org/new-repo.git --sync=false --color=false",
			WantErr:    true,
		},

		{
			// 1.0 is the number 1 to YAML: the config can't be edited, also
			// not with the name in quotes, until the project is renamed
			TestName:   "Edit a config with a project name that YAML reads as another value once it is renamed",
			InputFiles: []string{},
			TestCmd: `
			printf 'projects:\n  1.0:\n    url: git@github.com:org/one.git\n  api:\n    url: git@github.com:org/api.git\n' > mani.yaml;
			mani project rm api --force --color=false;
			sed -i 's/^  1.0:/  "1.0":/' mani.yaml;
			mani project rm api --force --color=false;
			sed -i 's/^  "1.0":/  one:/' mani.yaml;
			mani project rm api --force --color=false
			`,
			WantErr: false,
		},

		{
			// As a write to it would fail
			TestName:   "Error when adding a project to a config that is read-only",
			InputFiles: []string{"mani-project-add/mani.yaml"},
			TestCmd: `
			chmod 444 mani.yaml;
			mani project add git@github.com:org/new-repo.git --no-fetch --sync=false --color=false
			`,
			WantErr: true,
		},

		{
			// The target and the task would name a project that doesn't exist
			TestName:   "Error when removing a project that a target and a task name",
			InputFiles: []string{},
			TestCmd: `
			printf 'projects:\n  alpha:\n    url: git@github.com:acme/alpha.git\n  delta:\n    url: git@github.com:acme/delta.git\ntargets:\n  backend:\n    projects: [delta, alpha]\ntasks:\n  hi:\n    cmd: echo hi\n    target:\n      projects: [delta]\n' > mani.yaml;
			mani project rm delta --force --color=false
			`,
			WantErr: true,
		},

		{
			// alpha's list of tags keeps its comments, gamma gets one, and
			// beta has the tag already
			TestName:   "Add a tag to projects, keeping comments and formatting",
			InputFiles: []string{"mani-project-tag/mani.yaml", "mani-project-tag/shared.yaml"},
			TestCmd:    "mani project tag add active alpha beta gamma --color=false",
			WantErr:    false,
		},

		{
			// beta keeps the tag that shared.yaml gives it
			TestName:   "Remove a tag from projects",
			InputFiles: []string{"mani-project-tag/mani.yaml", "mani-project-tag/shared.yaml"},
			TestCmd:    "mani project tag rm go alpha beta gamma --color=false",
			WantErr:    false,
		},

		{
			TestName:   "Clear a tag, which projects keep from an imported config",
			InputFiles: []string{"mani-project-tag/mani.yaml", "mani-project-tag/shared.yaml"},
			TestCmd:    "mani project tag clear active --color=false",
			WantErr:    false,
		},

		{
			// A run of the target fails while no project has the tag
			TestName:   "Clear a tag that a target selects",
			InputFiles: []string{},
			TestCmd: `
			printf 'projects:\n  alpha:\n    tags:\n      - active\n  beta:\n    tags: [go, active]\ntargets:\n  current:\n    tags: [active]\n' > mani.yaml;
			mani project tag clear active --color=false
			`,
			WantErr: false,
		},

		{
			TestName:   "Tag the project of the current directory",
			InputFiles: []string{"mani-project-tag/mani.yaml", "mani-project-tag/shared.yaml"},
			TestCmd: `
			mkdir alpha && touch alpha/empty && cd alpha;
			mani project tag add wip --color=false
			`,
			WantErr: false,
		},

		{
			TestName:   "Error when tagging a project of an imported config",
			InputFiles: []string{"mani-project-tag/mani.yaml", "mani-project-tag/shared.yaml"},
			TestCmd:    "mani project tag add wip shared-lib --color=false",
			WantErr:    true,
		},

		{
			TestName:   "Add and remove several tags",
			InputFiles: []string{"mani-project-tag/mani.yaml", "mani-project-tag/shared.yaml"},
			TestCmd: `
			mani project tag add active,wip alpha gamma --color=false;
			mani project tag rm go,wip alpha beta --color=false
			`,
			WantErr: false,
		},
	}

	for i, tt := range cases {
		cases[i].Golden = fmt.Sprintf("project/golden-%d", i)
		cases[i].Index = i
		t.Run(tt.TestName, func(t *testing.T) {
			Run(t, cases[i])
		})
	}
}
