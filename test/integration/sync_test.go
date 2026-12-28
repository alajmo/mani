package integration

import (
	"fmt"
	"testing"
)

func TestSync(t *testing.T) {
	var cases = []TemplateTest{
		{
			TestName:   "Throw error when trying to sync a non-existing mani repository",
			InputFiles: []string{},
			TestCmd: `
			mani sync
			`,
			WantErr: true,
		},

		{
			TestName:   "Should sync",
			InputFiles: []string{"mani-advanced/mani.yaml", "mani-advanced/.gitignore"},
			TestCmd: `
			mani sync
			`,
			WantErr: false,
		},

		{
			// lib exists, and is not a clone: it is not cloned into, nor shown
			// as synced. The other project is cloned, and a project without a
			// url needs no clone.
			TestName:   "Error when the directory of a project is not a git repository",
			InputFiles: []string{},
			TestCmd: `
			mkdir lib local;
			printf 'projects:\n  lib:\n    url: https://github.com/alajmo/pinto\n  other:\n    url: https://github.com/alajmo/dashgrid\n  local:\n    path: local\n' > mani.yaml;
			mani sync --color=false;
			status=$?;
			rm -rf lib local other;
			exit $status
			`,
			WantErr: true,
		},

		{
			// The workspace is a repo, and lib, which is not a clone, is in
			// it: its remotes are not synced, or git would change those of
			// the workspace
			TestName:   "The remotes of a directory that is not a git repository are not synced",
			InputFiles: []string{},
			TestCmd: `
			git init -q -b main && git remote add origin https://github.com/me/workspace;
			mkdir lib;
			printf 'sync_remotes: true\nprojects:\n  lib:\n    url: https://github.com/alajmo/pinto\n    remotes:\n      upstream: https://github.com/up/pinto\n' > mani.yaml;
			mani sync --color=false;
			status=$?;
			git remote -v;
			rm -rf lib .git;
			exit $status
			`,
			WantErr: true,
		},

		{
			// remove_orphaned in the config lists the clone that is no longer
			// a project, and keeps it without a terminal to confirm on.
			// --remove-orphaned=false overrides the config.
			TestName:   "Should list orphaned projects without removing them",
			InputFiles: []string{},
			TestCmd: `
			git init -q kept && git init -q orphan;
			printf 'remove_orphaned: true\nprojects:\n  kept:\n    path: kept\n' > mani.yaml;
			mani sync --color=false;
			mani sync --remove-orphaned=false --color=false;
			status=$?;
			ls;
			rm -rf kept orphan;
			exit $status
			`,
			WantErr: false,
		},
	}

	for i, tt := range cases {
		cases[i].Golden = fmt.Sprintf("sync/golden-%d", i)
		cases[i].Index = i
		t.Run(tt.TestName, func(t *testing.T) {
			Run(t, cases[i])
		})
	}
}
