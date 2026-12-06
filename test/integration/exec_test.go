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
			WantErr: false,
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
	}

	for i, tt := range cases {
		cases[i].Golden = fmt.Sprintf("exec/golden-%d", i)
		cases[i].Index = i
		t.Run(tt.TestName, func(t *testing.T) {
			Run(t, cases[i])
		})
	}
}
