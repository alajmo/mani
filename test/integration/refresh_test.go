package integration

import (
	"fmt"
	"testing"
)

// TestRefresh exercises `mani refresh` end-to-end. The `gh`/`gt` provider
// CLIs are stubbed (see test/scripts/gh and test/scripts/gt), which serve
// a fixed upstream repo set for the org `acme`; each case varies the input
// mani.yaml to drive a different add / prune / no-op path. The golden
// mani.yaml proves the lossless edit: comments, blank lines, 2-space
// indentation, and hand-customized fields outside the touched entries
// survive byte-for-byte.
func TestRefresh(t *testing.T) {
	var cases = []TemplateTest{
		{
			TestName:   "Add new upstream repos, preserving comments and formatting",
			InputFiles: []string{"mani-refresh-add/mani.yaml"},
			TestCmd:    "mani refresh --color=false",
			WantErr:    false,
		},

		{
			TestName:   "No changes when all upstream repos are already present",
			InputFiles: []string{"mani-refresh-uptodate/mani.yaml"},
			TestCmd:    "mani refresh --color=false",
			WantErr:    false,
		},

		{
			TestName:   "Dry-run reports additions without modifying mani.yaml",
			InputFiles: []string{"mani-refresh-add/mani.yaml"},
			TestCmd:    "mani refresh --dry-run --color=false",
			WantErr:    false,
		},

		{
			TestName:   "Prune keeps projects that are missing from the listing of an organization",
			InputFiles: []string{"mani-refresh-prune/mani.yaml"},
			TestCmd:    "mani refresh --prune --color=false",
			WantErr:    false,
		},

		{
			TestName:   "Projects missing from the listing of an organization are reported as possibly gone",
			InputFiles: []string{"mani-refresh-prune/mani.yaml"},
			TestCmd:    "mani refresh --color=false",
			WantErr:    false,
		},

		{
			TestName:   "Error when no sources block and auto-discovery disabled",
			InputFiles: []string{"mani-refresh-nosources/mani.yaml"},
			TestCmd:    "mani refresh --auto-discovery=false --color=false",
			WantErr:    true,
		},

		{
			TestName:   "Add repos from a Gitea source into an empty projects block",
			InputFiles: []string{"mani-refresh-gitea/mani.yaml"},
			TestCmd:    "mani refresh --color=false",
			WantErr:    false,
		},

		{
			// A sources-less config (plain `mani init`) still picks up repos
			// cloned into the workspace by hand. The non-git directory and the
			// already-listed project must be left alone.
			// Each repo gets a file, since git doesn't keep empty directories
			// and the golden directory has to match what the test creates.
			TestName:   "Discover locally-cloned repos into a sources-less config",
			InputFiles: []string{"mani-refresh-discover/mani.yaml"},
			TestCmd: `
			(mkdir -p newrepo && cd newrepo && git init -b main && git remote add origin https://github.com/acme/newrepo && touch empty);
			(mkdir -p nested/lib && cd nested/lib && git init -b main && git remote add origin https://github.com/acme/lib && touch empty);
			(mkdir -p notarepo && touch notarepo/empty);
			mani refresh --color=false
			`,
			WantErr: false,
		},

		{
			// Project paths are relative to project_dir, and lib is a project
			// of an imported config. Only the repo that isn't a project yet is
			// added, with a path relative to project_dir (omitted here, since
			// it's the name of the project).
			TestName:   "Discover only new repos with project_dir and an imported config",
			InputFiles: []string{"mani-refresh-project-dir/mani.yaml", "mani-refresh-project-dir/shared.yaml"},
			TestCmd: `
			(mkdir -p repos/local && cd repos/local && git init -b main && touch empty);
			(mkdir -p shared/lib && cd shared/lib && git init -b main && touch empty);
			(mkdir -p repos/fresh && cd repos/fresh && git init -b main && git remote add origin https://github.com/acme/fresh && touch empty);
			(mkdir -p tools/cli && cd tools/cli && git init -b main && git remote add origin https://github.com/acme/cli && touch empty);
			mani refresh --color=false
			`,
			WantErr: false,
		},

		{
			// The listing of an organization only shows what the account can
			// see, so the prune fixture above keeps `legacy` as possibly gone.
			// The repos of the account itself are listed in full: what is
			// missing from them is gone, and is pruned.
			TestName:   "Prune removes projects that are gone from the repos of the account that is logged in",
			InputFiles: []string{"mani-refresh-prune-own/mani.yaml"},
			TestCmd:    "mani refresh --prune --force --color=false",
			WantErr:    false,
		},

		{
			// Prune asks before it removes. The tests have no terminal to ask
			// on: it is an error, and nothing is written, also not what is
			// added
			TestName:   "Error when pruning without a terminal to confirm on",
			InputFiles: []string{"mani-refresh-prune-own/mani.yaml"},
			TestCmd:    "mani refresh --prune --color=false",
			WantErr:    true,
		},

		{
			// The source has a repo beta, which belongs in the directory
			// beta. That directory holds a clone of another repo: it is a
			// project of its own, and the repo of the source is not added,
			// under no other name either. It is reported.
			TestName:   "A repo of a source whose directory holds a clone of another repo is not added",
			InputFiles: []string{"mani-refresh-add/mani.yaml"},
			TestCmd: `
			(mkdir -p beta && cd beta && git init -b main && git remote add origin https://github.com/me/beta && touch empty);
			mani refresh --color=false
			`,
			WantErr: false,
		},

		{
			TestName:   "Error when force is given without prune",
			InputFiles: []string{"mani-refresh-add/mani.yaml"},
			TestCmd:    "mani refresh --force --color=false",
			WantErr:    true,
		},

		{
			// alpha is excluded by a pattern and is a project already, beta
			// is excluded by a topic that the source doesn't write, and gamma
			// is archived, which the source includes
			TestName:   "A source leaves out the repos that it excludes by name and by topic",
			InputFiles: []string{"mani-refresh-exclude/mani.yaml"},
			TestCmd:    "mani refresh --color=false",
			WantErr:    false,
		},

		{
			TestName:   "The first source keeps a name that two sources have, the other repo is not added",
			InputFiles: []string{"mani-refresh-two-sources/mani.yaml"},
			TestCmd:    "mani refresh --color=false",
			WantErr:    false,
		},

		{
			// gamma is archived, and the source leaves archived repos out by
			// default. Its clone is not added, and the clone of a repo of
			// someone else is.
			TestName:   "A clone of an archived repo is not added when the source leaves archived repos out",
			InputFiles: []string{"mani-refresh-exclude/mani.yaml"},
			TestCmd: `
			(mkdir -p gamma && cd gamma && git init -b main && git remote add origin https://github.com/acme/gamma && touch empty);
			(mkdir -p other && cd other && git init -b main && git remote add origin https://github.com/me/other && touch empty);
			sed -i '/      archived: false/d' mani.yaml;
			mani refresh --color=false
			`,
			WantErr: false,
		},

		{
			// A project name can't have a quote or a bracket. The clone is
			// listed, with the command that adds it under another name, in
			// its directory. After that, the config can be edited. The clone
			// is removed after the run: a Go module can't have a file whose
			// path has a quote.
			TestName:   "A clone in a directory with a quote in its name is not added",
			InputFiles: []string{"mani-refresh-nosources/mani.yaml"},
			TestCmd: `
			(mkdir -p "joe's-tools" && cd "joe's-tools" && git init -b main && git remote add origin https://github.com/joe/tools && touch empty);
			(mkdir -p web && cd web && git init -b main && git remote add origin https://github.com/me/web && touch empty);
			mani refresh --color=false;
			mani project add https://github.com/joe/tools --name joes-tools --path "joe's-tools" --no-fetch --sync=false;
			mani project rm web --force;
			mani refresh --color=false;
			rm -rf "joe's-tools"
			`,
			WantErr: false,
		},

		{
			TestName:   "Error when auto_discovery is not true or false",
			InputFiles: []string{"mani-refresh-nosources/mani.yaml"},
			TestCmd: `
			sed -i 's/^projects:/auto_discovery: fasle\nprojects:/' mani.yaml;
			mani refresh --auto-discovery=false --color=false
			`,
			WantErr: true,
		},

		{
			// gh clones with https: the new repos get https URLs, and alpha,
			// with an ssh URL, is the same repo as the one that is listed
			TestName:   "New repos get the URLs of the protocol that gh is set to",
			InputFiles: []string{"mani-refresh-add/mani.yaml"},
			TestCmd:    "GH_MOCK_GIT_PROTOCOL=https mani refresh --color=false",
			WantErr:    false,
		},

		{
			// The protocol of the source wins over gt's
			TestName:   "New repos get the URLs of the protocol of their source",
			InputFiles: []string{"mani-refresh-gitea/mani.yaml"},
			TestCmd: `
			sed -i 's|^  - source: gitea-org/acme$|  - source: gitea-org/acme\n    protocol: https|' mani.yaml;
			mani refresh --color=false
			`,
			WantErr: false,
		},

		{
			// The clone of legacy stays on disk when legacy is pruned. It is
			// not added again, and is reported: a repo that the token of gh
			// can't see is missing from the listing as well.
			TestName:   "The clone of a repo that is gone upstream is reported, and not added",
			InputFiles: []string{"mani-refresh-prune-own/mani.yaml"},
			TestCmd: `
			mkdir legacy && git -C legacy init -q && git -C legacy remote add origin git@github.com:mani-bot/legacy.git;
			mani refresh --prune --force --color=false;
			mani refresh --color=false;
			rm -rf legacy
			`,
			WantErr: false,
		},

		{
			// legacy is gone, and is pruned from the config. The config that
			// it imports defines it as well: it is a project still.
			TestName:   "Prune says when a removed project is still defined in an imported config",
			InputFiles: []string{},
			TestCmd: `
			printf 'projects:\n  legacy:\n    url: git@github.com:mani-bot/legacy.git\n' > shared.yaml;
			printf 'import:\n  - shared.yaml\nsources:\n  - source: github/mani-bot\nprojects:\n  alpha:\n    url: git@github.com:mani-bot/alpha.git\n  legacy:\n    url: git@github.com:mani-bot/legacy.git\n' > mani.yaml;
			mani refresh --prune --force --auto-discovery=false --color=false
			`,
			WantErr: false,
		},
	}

	for i, tt := range cases {
		cases[i].Golden = fmt.Sprintf("refresh/golden-%d", i)
		cases[i].Index = i
		t.Run(tt.TestName, func(t *testing.T) {
			Run(t, cases[i])
		})
	}
}
