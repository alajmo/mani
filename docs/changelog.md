# Changelog

## Unreleased

### Features

- `mani add` is a shortcut for `mani project add`
- `mani sync --remove-orphaned`, or `remove_orphaned: true` in `mani.yaml`, lists the git clones that are no longer projects of the config, in the directories that hold its projects, and removes them after asking. A clone with local work (changes, stashes, commits on no remote, linked worktrees) is kept, and nothing is removed without a terminal (#109)
- `mani project add` and `mani add` clone the project after they add it, as `mani sync` clones it. `--sync=false` only edits `mani.yaml`, as they did before
- `mani project add <url>` puts the project under the `path` of the source that lists its repository, and names a repository of a GitLab subgroup of a source as `mani refresh` does (`backend/api`), as it didn't before. It does so also with `--no-fetch`: the name and directory don't depend on the provider answering. A URL of no source gets the name and directory that it did
- `mani project add` fetches the description and the tags of the repository from its provider (GitHub, GitLab, Gitea/Forgejo/Codeberg and Azure DevOps, through `gh`, `glab`, `gt` and `az`), as `mani init --source` does for a whole organization (#156). It takes the URL of a repository, or `<owner>/<repo>` (`mani project add alajmo/mani`) of a source in `sources:`, else of GitHub. The URL of the latter is the provider's, with the `protocol` of the source. `--provider` names the provider of a self-hosted host, `--no-fetch` skips the fetch, and `--desc` and `--tags` are used instead of what is fetched. A repository that can't be fetched (no CLI, no access, a host that isn't known) is added as before, with a warning that says why
- `tags_from` and the new `fetch_desc` can be set at the top level of `mani.yaml`: they are what `mani project add` fetches for a repository of no source, and what a source gets that doesn't set them. A setting of a source wins. `fetch_desc: false`, on a source or at the top level, leaves the description out of the projects that `mani refresh` and `mani project add` add (`mani init` has no flag for it: write it in the config)

### Fixes

- `mani sync` with `sync_remotes` keeps a remote whose URL changed in `mani.yaml`, or that has another push URL: it updated the remote and then removed it, and the next sync added it back
- `mani sync` and `mani init` write a project at the root of the mani directory to `.gitignore` as `/name`, not as `name`: `name` is a pattern without a slash, which git matches at any depth, so a file or directory of that name elsewhere in the repository was ignored too (#166)
- `mani run` and `mani exec` exit with 1 when a command fails in a project, in every output format: they exited 0 (#168). The projects that failed are named on stderr after the output. **This can make a script or CI step fail that passed before**, also for a command such as `grep` that exits non-zero when nothing matches: add `|| true` to it if its exit status doesn't matter. `--ignore-errors` still only decides whether the remaining commands of a task run, and a project skipped with `--ignore-non-existing` is not a failure
- `mani run` and `mani exec` with `--output table`, `html` or `markdown` exit with 130 when they are interrupted (Ctrl-C), as with the other output formats: they exited 0. It's also less likely that the command of the next project is still started, which then ran on after `mani` had exited
- A repository of an `ado/` source gets no `desc`: Azure DevOps repositories have none, and the description that was written was the one of the project, which every repository in it has
- `mani project add` and `mani add` of a URL of a self-hosted GitLab match the `host` of a source with its port and base path (`git.example.com:8443`, `git.example.com/gitlab`), and take the repository from what follows them
- `mani project add` fetches a repository of `github.com` from `github.com` when `GH_HOST` names another server: the host of the URL is passed to `gh`
- The value of an `env` command, `$(...)`, is the stdout of the command, as in a shell: a warning on stderr was made part of the value. Add `2>&1` to the command to keep its stderr

## 0.36.0

### Features

- Added Azure DevOps sources: `mani init --source ado/<org>` lists all repositories across all projects in the organization through the `az` CLI with the `azure-devops` extension. A single project is listed with `ado/<org>/<project>`. Auth is delegated to `az devops login` or the `AZURE_DEVOPS_EXT_PAT` environment variable.
- `shell` without a command flag gets one for `bun`, `ruby`, `perl` (`-e`), `php` (`-r`), `deno` (`eval`) and `nu` (`-c`) too, and `dash`, `ksh`, `csh`, `tcsh`, `fish` and `pwsh` are known by name. A version or an `.exe` after the name is ignored: `python3.12`, `php8.3`, `bun.exe`.

### Fixes

- `mani sync` writes the projects of the `# mani #` block of `.gitignore` in the order of `mani.yaml` (#158): it listed them in reverse
- `mani sync` exits with an error when a clone fails: it exited 0, with git's `fatal:` line above the table of projects. The projects that failed are named after the table, the others are cloned as before, and a project whose clone failed is not synced further (remotes, worktrees)
- A `shell` with a space in the path of its program (`/opt/with space/bin/node`) runs that program: the path was cut at the space, and the rest of it was taken for the flag, so nothing ran, and nothing said why. The program is the longest path, up to a space, that is an executable file, else what's before the first space as before. A command that can't be started shows why, in the table and in the stream output
- `mani sync` keeps the lines of `.gitignore` that are after a `# mani #` marker that is never closed: it removed all of them, also the ones that aren't mani's (`.env`, `node_modules`). The block is now closed right after its projects, and the lines are below it. A project that an older block of that kind listed is listed twice until you remove the line
- `mani exec` and `mani run` with `--output table` no longer hang when a command prints more than 64 KB (#161). The output was read with the lock of the table held, so a command that filled a pipe nobody was reading never ended
- `mani exec` and `mani run` with `--output table` put the stdout of a command and its stderr on lines of their own, stdout first: `echo out; echo err >&2` was `outerr`, or `errout` if stderr was read first
- A `shell` given as a path gets its command flag from the program name, not from its directories: `/usr/share/nodejs/bin/node` got `-c`, so node looked for a file named after the command instead of running it. A program that mani doesn't know, in a directory with `sh` in its name, no longer gets `-c`; add it yourself (`shell: /path/to/julia -e`).

## 0.35.1

### Fixes

- A `--paths` pattern with `**` is matched a directory at a time, as one without it is: a `?` matched a `/`, a `.` matched any character, an escaped `*` before `*/` (`a\**/b`) was an error from the regular expression it was turned into, and a pattern with a class that `**` patterns took but others didn't (`**/[a-]-x`) failed with `syntax error in pattern`. A malformed pattern is an error that says so, before any project is matched
- `--user-config` with a file that doesn't exist is an error: the default user config was read in its place, without a word. A relative `--user-config` is relative to the current directory, as other paths given on the command line are: it was checked there, and read relative to the directory of the config
- `-c`/`--config` and `--user-config` expand a `~` at the start of the path also when it's quoted (`-c '~/work/mani.yaml'`)
- A project `path` that expands to empty (`path: $REPO_PATH`, with `REPO_PATH` unset) is an error: the project was put in the directory of its name, which won over the `path` that another config gives it
- Two worktrees of a project in one directory, one with a path relative to the project and one absolute, are one worktree, merged as worktrees with the same path are: the one of a config that overrides the other wins, and their branches are a conflict otherwise. Both were kept, and `sync` tried to create two worktrees in it

## 0.35.0

### Features

- Added `mani project tag add <tags> [project...]`, `mani project tag rm <tags> [project...]` and `mani project tag clear <tags>`, to add tags to projects of the config and remove them (several separated by commas, `active,wip`), the project of the current directory when none is given. Only the line of the tag is written: the comments in a list of tags are kept, and a list without tags left is removed. A project keeps the tags that other configs that define it give it, which is shown, and `rm` and `clear` warn when a target or a task selects a tag that no project has any longer [#56](https://github.com/alajmo/mani/issues/56)
- A reference to a task in `commands:` takes an `env:` of its own (`- task: checkout` with `env: {branch: main}`), which overrides the `env` of the referenced task and of the task that references it, and a `name`, `desc`, `shell` and `tty` of its own: `name`, `desc` and `shell` override those of the referenced task, and `tty: true` runs it with a TTY, as on an inline command. They were ignored.
- Shell completion of `mani run <task>` suggests the variables of the task, as `name=` with the value the task gives them, so they can be set on the command line (`mani run checkout branch=dev`). The variables of a task are those of its `env` and of the `env` of its commands [#110](https://github.com/alajmo/mani/issues/110)
- An Overview button in the TUI, next to Help, shows the config files that are read (the config, the user config and the imports), and how many projects, tasks, tags, paths, specs, targets, themes and env variables there are
- The panes of the TUI show how many items a filter leaves, out of how many there are: `Projects (3/10)`. They showed the number of all items
- Shell completion of project names shows their `desc`, for `describe projects`, `list projects`, `edit project`, `project rm`, `sync`, and `--projects` of `run` and `exec`, as the completion of task names for `run` did. So does the completion of task names for `describe tasks`, `list tasks` and `edit task`

### Breaking

- A reference to a task (`commands: - task: <name>`) without a `cmd`, or with `commands:`, is an error, which stops every command from loading the config, as a reference to a task that doesn't exist does. It ran only the `cmd` of the task without a word: an empty command, which did nothing, or the `cmd` without the `commands`. Reference a task with a `cmd` and no `commands:`, or list its commands.
- An inline command of `commands:` without a `shell` is run with the `shell` of its task, which is the `shell` of the config unless the task has one: it was run with bash. Set `shell: bash` on a command that needs bash.

### Fixes

- An `env` that is not a mapping of names to values (`env: [branch=main]`), of the config, a task, a command or a reference to a task, is a config error: mani panicked
- The `env` of a task that is referenced with `commands: - task: <name>` gives defaults, which the `env` of the task that references it overrides [#128](https://github.com/alajmo/mani/issues/128). This changes what v0.33.0 and v0.34.0 do, where the referenced task's own `env` took precedence: a variable that both tasks set now has the value of the task that references it, as before v0.33.0, which dropped the referenced task's `env`.
- `mani run a b` runs the commands of a task with `commands:` with the `env` of that task: they were run without it. A task with both `cmd` and `commands:` runs both, as on its own: its `commands` were left out
- A task referenced with `commands: - task: <name>` without a `shell` is run with the `shell` of the config, as it is on its own: it was run with bash when it was defined after the task that references it
- A `desc` of more than one line, of a task, broke the shell completion of task names: each of its lines was a completion. A completion shows the first line of the `desc`
- A config whose tasks reference other tasks (`commands: - task: <name>`) loads faster: the time grew with the square of the number of tasks, as each reference copied every task it looked at. With 4,000 tasks, every command took 0.65s to read the config, and now takes 0.09s
- A command with `tty: true` (or `--tty`) runs in the directory of the project, with the `env` of the project, as a command without a TTY does: it ran in the directory mani was run from, without the project's `env`, so `-p <project>` had no effect on it. On Windows, a command with a TTY still isn't run
- `--dry-run` shows a command with `tty: true` (or `--tty`) instead of running it, and a TTY command that can't be run, in a project whose directory doesn't exist (with `ignore_non_existing`), shows why

## 0.34.0

### Features

- Added GitLab sources: `mani init --source gitlab/<group>` lists a group with its subgroups, or a user, through the [`glab`](https://gitlab.com/gitlab-org/cli) CLI. A repository of a subgroup is named after its path in the group (`backend/api`), and a subgroup is a source of its own (`gitlab/my-group/backend`) [#103](https://github.com/alajmo/mani/issues/103)

## 0.33.0

### Features

- Added `project_dir`, a per-config base directory for relative project paths.
- Combine project definitions across imports: merge tags, env, remotes and worktrees, with importing configs overriding individual fields.
- Added `mani init --source <provider>/<name>` to create a config from a GitHub, Gitea, Forgejo or Codeberg organization or user, through the [`gh`](https://cli.github.com) and [`gt`](https://gitea.com/gitea/cli) CLIs
- Added `mani refresh` to add new repositories from the sources and from local clones to the config
- Added `mani project add` and `mani project rm` to edit the projects of a config
- Added `json`, `jsonl` and `yaml` output formats for `mani run` and `mani exec`, and `json` and `yaml` for `mani list` [#99](https://github.com/alajmo/mani/issues/99)

### Breaking

- A config with a YAML document marker (`---` or `...`) is an error: a mani config is one YAML document. Remove the marker line.
- `mani init` no longer renames repositories that have the same name to their path: the first one that is found keeps the name, and the others are listed as not added, with the command that adds them under another name.
- A project name can't be a name that YAML reads as another value as a key without quotes (`1.0` is the number 1, `True` the boolean true, `null` and `~` are null, `2024-01-01` is a timestamp). `mani init` lists a repository with such a name as not added, where it wrote the key without quotes before. `mani project add`, `mani project rm` and `mani refresh` don't edit a config with a project of such a name, quoted or not: rename the project.
- A target or a task that names a project that doesn't exist is an error when the config is loaded, and in `mani check`: it failed when it was run. The targets and tasks of the user config, which every workspace imports, are not checked.

### Fixes

- Keep the `env` of a task when it's referenced by another task with `task:`, or run together with other tasks [#98](https://github.com/alajmo/mani/issues/98)
- Return an error for an invalid `--output` value in `mani run`, `mani exec` and `mani list`, and for an invalid `output` in a spec defined in a task, instead of falling back to the default output
- List a tag once when it's provided more than once to `mani list tags`
- Show the stream output option in the TUI when the default spec has an output that the TUI doesn't support
- Evaluate project env after merging and validation, preserving the source of errors and skipping overridden commands.
- Resolve displayed project paths relative to the root config.
- Don't add git submodules, or the worktrees of a bare repository, as projects in `mani init`
- `mani sync` doesn't take a directory that is not a git repository for the clone of a project: it is not cloned into, the table shows it, and the sync is an error
- `mani init` doesn't add a repository in a path with a `$`, or one that starts with `~`, which mani would read as an environment variable or the home directory: it is listed as not added
- The TUI shows an error, and keeps the config it has, when a reload of the config doesn't have the theme in use, instead of exiting with the TUI left on the terminal
- The text modals of the TUI (the description of a project or a task, an error) show every line of their text: the last two lines were hidden
- The TUI shows why a command or a task wasn't run, as for a project that isn't cloned, and keeps running, instead of quitting
- `mani init` is an error in a directory with a `.mani.yaml`, `mani.yml` or `.mani.yml`, as with a `mani.yaml`: it wrote a `mani.yaml` next to it, which mani then used instead
- With `--reload-on-change`, the TUI says why the config can't be watched (an inotify limit), before it starts, and stops with the error of a watch, instead of exiting without a word with the TUI left on the terminal
- `mani init` doesn't write the git dir of a repo whose git dir is elsewhere (`git init --separate-git-dir`, a submodule) as a worktree of it, and `mani sync --remove-orphaned-worktrees` doesn't try to remove it
- `mani init` finds the repositories of a workspace that is reached through a symlink: it wrote a config without projects
- `mani init` and `mani refresh` don't write the user and the token of an https remote (`https://ci-bot:ghp_…@github.com/…`) to the config

## 0.32.1

### Fixes

- Fixed negative WaitGroup counter caused by `wg.Add(1)` being called inside the goroutine instead of before launch [#129](https://github.com/alajmo/mani/pull/129)
- Fixed Go's `*exec.ExitError` leaking into task output [#130](https://github.com/alajmo/mani/pull/130)

### Documentation

- Fixed macOS user config path in documentation [#122](https://github.com/alajmo/mani/pull/122)

## 0.32.0

### Features

- Added Git worktree support for projects [#119](https://github.com/alajmo/mani/issues/119)
  - Define worktrees in project config with `path` (required) and `branch` (optional, defaults to path basename)
  - `mani init` auto-discovers existing worktrees using `git worktree list`
  - `mani sync` creates worktrees defined in config
  - Worktrees can be inside or outside the parent project directory
- Added `remove_orphaned_worktrees` config option to remove worktrees not in config
- Added `--remove-orphaned-worktrees` / `-w` flag to `mani sync`
- Added `worktree` column option for `mani list projects`

### Fixes

- Fixed TUI to always show Tags/Paths panes even when empty
- Fixed TUI search/filter label showing raw color tags when using default theme
- Fixed `mani init` to only add root directory as project when inside a git repo

### Misc

- Added benchmarks for performance testing

## 0.31.2

### Fixes

- Fixed `--tags-expr` flag to allow special characters in tag names (matching config file behavior) [#116](https://github.com/alajmo/mani/issues/116)
- Fixed infinite recursion on Windows when finding mani config [#113](https://github.com/alajmo/mani/issues/113) [contributor: @aabiskar1]

## 0.31.1

### Fixes

- Fix panic when running task for a repository with a long name [#111](https://github.com/alajmo/mani/issues/111)

## 0.31.0

### Features

- Support fuzzy path selection #101 [contributor: @lucas-bremond]

## 0.30.1

### Fixes

- Reset task target when providing runtime flags [#92](https://github.com/alajmo/mani/issues/92)

## 0.30.0

### Features

- Added a sub-command to launch a TUI
- Added `--forks` flag to limit parallel task execution [#74](https://github.com/alajmo/mani/issues/74)
- Added `--target` specification from flags [#82](https://github.com/alajmo/mani/issues/82)
- Added `--spec` specification from flags
- Added `--ignore-sync-state` flag to `mani sync` to ignore `sync` status set projects [#83](https://github.com/alajmo/mani/issues/83)
- Added `--tags-expr` flag for complex tag filtering expressions (e.g., (active || git) targets projects with either active or git tag) [#85](https://github.com/alajmo/mani/issues/85)
- Added `--sync-gitignore` flag to opt out of `.gitignore` file modifications [#87](https://github.com/alajmo/mani/issues/87)
- Added `tty` attribute to tasks which will replace the command and allow attaching to docker containers

### Fixes

- Fixed `mani init` behavior when root directory contains `.git` [#78](https://github.com/alajmo/mani/issues/78)
- Fixed `mani sync` execution when running `mani init` with remotes [#84](https://github.com/alajmo/mani/issues/84)
- Fixed table column truncation when output exceeds terminal width

### Misc

- Changed filtering tags/paths behavior to use intersection instead of union
- Changed default shell from `sh` to `bash`
- Improved multiple task execution by treating them as sub-commands for cleaner output
- Renamed `--no-color` flag to `--color`
- Changed output `text` to `stream` for all outputs (`flags`, `themes`, and `spec`)
- Updated theme configuration system
- Enhanced remote management: `mani` now removes git remotes if specified via global field `sync_remotes` config or flag `--sync-remotes`

## 0.25.0

### Features

- Add more box styles to table and tree output

### Misc

- Update golang to 1.20.0

## 0.24.0

### Features

- Add ability to create/sync remotes

## 0.23.0

### Features

- Add option `--ignore-non-existings` to ignore projects that don't exist
- Add flag `--ignore-errors` to ignore errors

## 0.22.0

### Features

- Add filter options to sub-command sync [#52](https://github.com/alajmo/mani/pull/52)
- Add check sub-command to validate mani config
- Add option to disable spinner when running tasks [#54](https://github.com/alajmo/mani/pull/54)

### Fixes

- Fix wrongly formatted YAML for init command

## 0.21.0

### Features

- Add path and url env to project clone command

## 0.20.1

### Fixes

- Fix evaluate env for MANI_CONFIG and MANI_USER_CONFIG
- Fix parallel sync, limit to 20 projects at a time

### Changes

- Use `mani --version` flag instead of `mani version`

## 0.20.0

A lot of refactoring and some new features added. There's also some breaking changes, notably how themes work.

### Features

- Add option to skip sync on projects by setting `sync` property to `false`
- Add flag to disable colors and respect NO_COLOR env variable when set
- Add env variables MANI_CONFIG and MANI_USER_CONFIG that checks main config and user config
- Add desc of tasks when auto-completing
- Add man page generation
- [BREAKING CHANGE]: Major theme overhaul, allow granular theme modification

### Fix

- Don't automatically create the `$XDG_CONFIG_HOME/mani/config.yaml` file
- Fix overriding spec data (parallel and omit-empty-columns) with flags
- Fix when initializing mani with multiple repos having the same name [#30](https://github.com/alajmo/mani/issues/30), thanks to https://github.com/stessaris for finding the bug
- Omit empty now checks all command outputs, and omits iff all of them are empty
- Start spinner after 500 ms to avoid flickering when running commands which take less than 500 ms to execute

### Changes

- [BREAKING CHANGE]: Remove no-headers flag
- [BREAKING CHANGE]: Remove no-borders flag and enable it to be configurable via theme
- [BREAKING CHANGE]: Removed default env variables that was set previously (MANI_PROJECT_PATH, .etc)
- Remove some acceptable mani config filenames (notably, those that do not end in .yaml/.yml)
- Update task and project describe
- Improve error messages

### Internal

- A lot of refactoring
  - Rework exec.Cmd
  - Remove aurora color library dependency and use the one provided by go-pretty

## v0.12.2

### Fixes

- Allow placing mani config inside one of directories of a mani project when syncing

## v0.12.0

### Features

- Add option to omit empty results
- Add --vcs flag to mani init to choose vcs
- Add default import from user config directory
- [BREAKING CHANGE]: Add spec property to allow reusing common properties
- Add target property to allow reusing common properties

### Fixes

- Fix header bug in run print when task has both commands and cmd
- Fix `mani edit` to run even if config file is malformed (wrong YAML syntax)

### Misc

- [BREAKING CHANGE]: Move tree feature to list projects as a flag instead of it being a special sub-command
- [BREAKING CHANGE]: Rename flag --all-projects to all
- Remove legacy code related to Dirs entity
- Change default value of --parallel flag to false when syncing
- Allow omitting the -c when specifying shell for bash, zsh, sh, node and python

## v0.11.1

### Fixes

- Use syncmap to allow safe concurrent writes when running `mani sync` in parallel, previously there was a race condition that occurred when cloning many repos

### Features

- Add `env` property to projects to enable project specific variables

## v0.10.0

### Features

- Add ability to import projects, tasks and themes
- Possible to run tasks in parallel now per each project
- Add sub-commands project/task to edit command to open editor at line corresponding to project/task
- Add edit flag to describe/run sub-commands to open up editor
- Sync projects in parallel by default and add flag serial to opt out
- Add support for referencing commands in Commands property
- Run commands in serial, if one fails, dont run other tasks
- Add directory entity, similar to project, just without a url/clone property

### Misc

- Add new acceptable filenames Manifile, Manifile.yaml, Manifile.yml
- Don't create .gitignore if no projects with url exists on mani init/sync
- List tags now shows associated dirs/projects
- If user uses a cwd/tag/project/dir flag, then disable task targets
- [BREAKING CHANGE:] A lot of syntax changes, use object notation instead of array list for projects, themes and tasks

## v0.6.1

### Features

- Add dirs filtering property to commands struct

### Fixes

- Correct project path in gitignore file when running mani init

### Misc

- Update help text for dirs flag

## v0.6.0

### Features

- New tree command that list contents of projects in a tree-like format
- Add filtering on directory for tree/list/describe/run/exec cmd
- Add global environment variables
- Add describe flag to run cmd to suppress command information
- Add sub-commands
- Add possibility to run multiple commands from cli
- Add default tags/projects/output to tasks
- Add new table style that can be configured only from mani config
- Add progress spinner for run/exec cmd

### Misc

- [BREAKING CHANGE]: Renamed args in command block to env
- [BREAKING CHANGE]: Renamed commands in root block to tasks
- Environment variables now support shell execution
- Rename flag format to output when listing

## v0.5.1

### Fixes

- Fix auto-complete for flag format in list command

## v0.5.0

### Features

- Add MANI environment variable that is cwd of the current context mani.yaml file
- Add mani edit command which opens mani.yaml in preferred editor
- Add describe cmd, display commands and projects in detail
- Append default shell to commands
- Add output formats table, markdown and html
- Add no-borders, no-headers flags to print
- Allow users to specify headers to be printed in list command
- Sync creates gitignore file if not found
- Use CLI spinner when syncing projects
- Update info cmd to print git version

### Fixes

- Output args at top for run commands instead of for each run
- Output error message when running commands in non-mani directory that require mani config

### Misc

- Refactor and make code more DRY
- Refactor list and describe cmd to use sub-commands
- With no projects to sync, output helpful message: "No projects to sync"
- With all projects synced, output helpful message: "All projects synced"

## v0.4.0

### Features

- Allow users to set global and command level shell commands

## v0.3.0

### Features

- Add support for running from nested sub-directories
- Add info sub-command that shows which configuration file is being used
- Add flag to point to config file
- Accept different config names (.mani, .mani.yaml, .mani.yml, mani.yaml, mani.yml)
- Add new command exec to run arbitrary command
- Add config flag
- Add first argument to init should be path, if empty, current dir
- Add completion for all commands bash
- Update auto-discovery to equal true by default
- Add option to filter list command on tags and projects
- Add Nicer output on failed git sync
- Add cwd flag to target current directory
- Add comment section in .gitignore so users can modify the gitignore without mani overwriting all parts
- Improved listing for projects/tags

### Fixes

- Fix crashing on not found config file
- Check possible, non-handled nil/err values
- Don't add project to gitignore if doesn't have a url
- Remove path if path is same as name
- Fix gitignore sync, removing old entries
- Fix broken init command
- Fix so path accepts environment variables
- Fix auto-complete when not in mani directory

### Misc

- Update golang version and dependencies
- Add integration tests



