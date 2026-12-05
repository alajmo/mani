package integration

import (
	"fmt"
	"testing"
)

func TestInit(t *testing.T) {
	var cases = []TemplateTest{
		{
			TestName:   "Initialize mani in empty directory",
			InputFiles: []string{},
			TestCmd:    "mani init --color=false",
			WantErr:    false,
		},

		{
			TestName:   "Initialize mani with auto-discovery",
			InputFiles: []string{},
			TestCmd: `
			(mkdir -p dashgrid && touch dashgrid/empty);
			(mkdir -p tap-report && touch tap-report/empty && cd tap-report && git init -b main && git remote add origin https://github.com/alajmo/tap-report);
			(mkdir -p nested/template-generator && touch nested/template-generator/empty && cd nested/template-generator && git init -b main && git remote add origin https://github.com/alajmo/template-generator);
			(mkdir nameless && touch nameless/empty);
			(git init -b main && git remote add origin https://github.com/alajmo/pinto)
			mani init --color=false
			`,
			WantErr: false,
		},

		{
			TestName:   "Throw error when initialize in existing mani directory",
			InputFiles: []string{"mani-advanced/mani.yaml"},
			TestCmd:    "mani init --color=false",
			WantErr:    true,
		},

		{
			// The flags that say what is fetched from a source do nothing
			// without one
			TestName:   "Throw error when a source flag is given without a source",
			InputFiles: []string{},
			TestCmd:    "mani init --limit 50 --color=false",
			WantErr:    true,
		},

		{
			// A project name can't have a quote or a bracket: the repo is
			// listed, with the command that adds it under another name. The
			// clone is removed after the run: a Go module can't have a file
			// whose path has a quote.
			TestName:   "Initialize mani with a repository in a directory with a quote in its name",
			InputFiles: []string{},
			TestCmd: `
			(mkdir -p "joe's-tools" && touch "joe's-tools/empty" && cd "joe's-tools" && git init -b main && git remote add origin https://github.com/joe/tools);
			(mkdir -p tap-report && touch tap-report/empty && cd tap-report && git init -b main && git remote add origin https://github.com/alajmo/tap-report);
			mani init --color=false;
			rm -rf "joe's-tools"
			`,
			WantErr: false,
		},

		{
			// Without discovery, auto_discovery: false is written, so that a
			// refresh doesn't add the clone either: with no sources, it has
			// nothing to do
			TestName:   "Initialize mani without auto-discovery",
			InputFiles: []string{},
			TestCmd: `
			(mkdir -p tap-report && touch tap-report/empty && cd tap-report && git init -b main && git remote add origin https://github.com/alajmo/tap-report);
			mani init --auto-discovery=false --color=false;
			mani refresh --color=false
			`,
			WantErr: true,
		},

		{
			// Nothing is renamed: the first clone that is found keeps the
			// name, the other is listed
			TestName:   "Initialize mani with two repositories of one name",
			InputFiles: []string{},
			TestCmd: `
			(mkdir -p a/lib && touch a/lib/empty && cd a/lib && git init -b main && git remote add origin https://github.com/a/lib);
			(mkdir -p b/lib && touch b/lib/empty && cd b/lib && git init -b main && git remote add origin https://github.com/b/lib);
			mani init --color=false
			`,
			WantErr: false,
		},

		{
			// mani would read the paths as $ird and the home directory: the
			// clones are listed, and not added
			TestName:   "Initialize mani with repositories in paths that mani expands",
			InputFiles: []string{},
			TestCmd: `
			(mkdir -p 'we$ird/y' && cd 'we$ird/y' && git init -q -b main && git remote add origin https://github.com/a/y);
			(mkdir -p '~/z/q' && cd '~/z/q' && git init -q -b main && git remote add origin https://github.com/a/q);
			(mkdir -p fine && cd fine && git init -q -b main && git remote add origin https://github.com/a/fine);
			mani init --color=false;
			rm -rf 'we$ird' '~' fine
			`,
			WantErr: false,
		},

		{
			// A mani.yaml would be found before it, and it would no longer
			// be used
			TestName:   "Error when initializing mani next to a config of another name",
			InputFiles: []string{},
			TestCmd: `
			printf 'projects:\n  keep:\n    path: keep\n' > .mani.yaml;
			mani init --color=false
			`,
			WantErr: true,
		},

		{
			// The config is often committed: the user and the token of the
			// remote are not written to it
			TestName:   "Initialize mani with a repository whose remote has credentials",
			InputFiles: []string{},
			TestCmd: `
			(mkdir -p svc && cd svc && git init -q -b main && git remote add origin https://ci-bot:ghp_SECRET@github.com/other/svc.git);
			mani init --color=false;
			rm -rf svc
			`,
			WantErr: false,
		},
	}

	for i, tt := range cases {
		cases[i].Golden = fmt.Sprintf("init/golden-%d", i)
		cases[i].Index = i
		t.Run(tt.TestName, func(t *testing.T) {
			Run(t, cases[i])
		})
	}
}
