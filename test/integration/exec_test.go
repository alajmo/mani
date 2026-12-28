package integration

import (
	"fmt"
	"testing"
)

func TestExec(t *testing.T) {
	var cases = []TemplateTest{
		{
			TestName:   "Should fail to exec when no configuration file found",
			InputFiles: []string{},
			TestCmd: `
				mani exec --all -o table ls
			`,
			WantErr: true,
		},

		{
			TestName:   "Should exec in zero projects",
			InputFiles: []string{"mani-advanced/mani.yaml", "mani-advanced/.gitignore"},
			TestCmd: `
				mani sync
				mani exec -o table ls
			`,
			WantErr: true,
		},

		{
			TestName:   "Should exec in all projects",
			InputFiles: []string{"mani-advanced/mani.yaml", "mani-advanced/.gitignore"},
			TestCmd: `
				mani sync
				mani exec --all -o table ls
			`,
			WantErr: false,
		},

		{
			TestName:   "Should exec when filtered on project name",
			InputFiles: []string{"mani-advanced/mani.yaml", "mani-advanced/.gitignore"},
			TestCmd: `
				mani sync
				mani exec -o table --projects pinto ls
			`,
			WantErr: false,
		},

		{
			TestName:   "Should exec when filtered on tags",
			InputFiles: []string{"mani-advanced/mani.yaml", "mani-advanced/.gitignore"},
			TestCmd: `
				mani sync
				mani exec -o table --tags frontend ls
			`,
			WantErr: false,
		},

		{
			TestName:   "Should exec when filtered on cwd",
			InputFiles: []string{"mani-advanced/mani.yaml", "mani-advanced/.gitignore"},
			TestCmd: `
				mani sync
				cd template-generator
				mani exec -o table --cwd pwd
			`,
			WantErr: false,
		},

		{
			TestName:   "Should dry run exec",
			InputFiles: []string{"mani-advanced/mani.yaml", "mani-advanced/.gitignore"},
			TestCmd: `
				mani sync
				mani exec -o table --dry-run --projects template-generator pwd
			`,
			WantErr: false,
		},

		{
			TestName:   "Should exec with json output and report exit codes",
			InputFiles: []string{"mani-advanced/mani.yaml", "mani-advanced/.gitignore"},
			TestCmd: `
				mani sync
				mani exec -o json --tags frontend 'echo out; echo err >&2; exit 3'
			`,
			WantErr: true,
		},

		{
			TestName:   "Should exec with yaml output",
			InputFiles: []string{"mani-advanced/mani.yaml", "mani-advanced/.gitignore"},
			TestCmd: `
				mani sync
				mani exec -o yaml --tags frontend 'echo "<hello> & world"'
			`,
			WantErr: false,
		},

		{
			TestName:   "Should fail to exec with an invalid output",
			InputFiles: []string{"mani-advanced/mani.yaml", "mani-advanced/.gitignore"},
			TestCmd: `
				mani exec -o JSON --all ls
			`,
			WantErr: true,
		},

		{
			// As a command without a TTY: in the directory of the project,
			// with its env
			TestName:   "Should exec with a TTY in the directory of the project",
			InputFiles: []string{"mani-advanced/mani.yaml", "mani-advanced/.gitignore"},
			TestCmd: `
				mani sync
				mani exec --tty -p template-generator 'echo "$(basename "$PWD") branch=$branch VERSION=$VERSION"'
			`,
			WantErr: false,
		},

		{
			TestName:   "Should only show a TTY command on a dry run",
			InputFiles: []string{"mani-advanced/mani.yaml", "mani-advanced/.gitignore"},
			TestCmd: `
				mani sync
				mani exec --tty --dry-run -p template-generator 'touch ran'
			`,
			WantErr: false,
		},

		{
			TestName:   "Should show why a TTY command can't run in a project that doesn't exist",
			InputFiles: []string{"mani-advanced/mani.yaml", "mani-advanced/.gitignore"},
			TestCmd: `
				mani exec --tty --ignore-non-existing -p pinto pwd
			`,
			WantErr: false,
		},

		{
			TestName:   "Should fail when a command fails with stream output",
			InputFiles: []string{},
			TestCmd: `
				mkdir a b
				printf 'projects:\n  a:\n    path: a\n  b:\n    path: b\n' > mani.yaml
				mani exec --color=false -o stream --all 'basename "$PWD"; [ "$(basename "$PWD")" != a ]'
				status=$?
				rm -r a b
				exit $status
			`,
			WantErr: true,
		},

		{
			TestName:   "Should fail when a command fails with table output",
			InputFiles: []string{},
			TestCmd: `
				mkdir a b
				printf 'projects:\n  a:\n    path: a\n  b:\n    path: b\n' > mani.yaml
				mani exec --color=false -o table --all 'basename "$PWD"; [ "$(basename "$PWD")" != a ]'
				status=$?
				rm -r a b
				exit $status
			`,
			WantErr: true,
		},

		{
			// missing is not a failure in any output, as it is skipped
			TestName:   "Should not fail for a project that doesn't exist with ignore-non-existing",
			InputFiles: []string{},
			TestCmd: `
				mkdir a
				printf 'projects:\n  a:\n    path: a\n  missing:\n    path: missing\n' > mani.yaml
				for output in stream table json; do
					mani exec --color=false -o $output --all --ignore-non-existing 'basename "$PWD"' || exit 1
				done
				rm -r a
			`,
			WantErr: false,
		},

		{
			// The parent of the command is mani
			TestName:   "Should exit with 130 when interrupted with table output",
			InputFiles: []string{},
			TestCmd: `
				mkdir a
				printf 'projects:\n  a:\n    path: a\n' > mani.yaml
				mani exec --color=false -o table --all 'kill -INT $PPID; sleep 2'
				echo "status $?"
				rm -r a
			`,
			WantErr: false,
		},

		{
			// The command is ended before mani gets the signal, as it may be
			// with a Ctrl-C, which both get
			TestName:   "Should not run the next command when interrupted with table output",
			InputFiles: []string{},
			TestCmd: `
				mkdir a b
				printf 'projects:\n  a:\n    path: a\n  b:\n    path: b\n' > mani.yaml
				mani exec --color=false -o table --all 'basename "$PWD" >> ../ran; (sleep 0.02; kill -INT $PPID) > /dev/null 2>&1 & kill -INT $$'
				echo "status $?"
				cat ran
				rm -r a b ran
			`,
			WantErr: false,
		},
	}

	for i, tt := range cases {
		cases[i].Golden = fmt.Sprintf("exec/golden-%d", i)
		cases[i].Index = i
		t.Run(tt.TestName, func(t *testing.T) {
			Run(t, cases[i])
		})
	}
}
