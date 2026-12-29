# Config

The mani.yaml config is based on the following concepts:

- **projects** are directories, which may be git repositories, in which case they have an URL attribute
- **tasks** are shell commands that you write and then run for selected **projects**
- **specs** are configs that alter **task** execution and output
- **targets** are configs that provide shorthand filtering of **projects** when executing **tasks**
- **themes** are used to modify the output of `mani` commands
- **env** are environment variables that can be defined globally, per project and per task

**Specs**, **targets** and **themes** use a default object by default that the user can override to modify execution of mani commands.

Check the [files](#files) and [environment](#environment) section to see how the config file is loaded.

Below is a config file detailing all of the available options and their defaults.

```yaml
# Import projects/tasks/env/specs/themes/targets from other configs
import:
  - ./some-dir/mani.yaml

# Base directory for this file's relative project paths
# Relative to this config file; does not affect imported configs
project_dir: .

# Shell used for commands
# The command flag is added for bash, zsh, sh, dash, ksh, csh, tcsh, fish, pwsh, nu,
# python (-c), node, bun, ruby, perl (-e), php (-r) and deno (eval)
# If you use any other program then you have to provide the command flag
# if you want the command-line string evaluted
# For instance: bash -c
shell: bash

# If set to true, mani will override the URL of any existing remote
# and remove remotes not found in the config
sync_remotes: false

# If set to true, mani will remove worktrees that exist on disk
# but are not defined in the config
remove_orphaned_worktrees: false

# Determines whether the .gitignore should be updated when syncing projects
sync_gitignore: true

# When true, 'mani refresh' also discovers git repositories cloned into the
# config directory by hand, and into project_dir when it is next to it, and
# adds them to projects (the same local discovery 'mani init' performs). A
# project_dir that holds the config directory (.., ~) is not searched. Set to
# false to make refresh only re-query the remote sources block. It is read from
# the config that is refreshed, not from the configs that it imports. It takes true or false: anything else is
# an error. 'mani init' writes false when it didn't discover (with --source, or
# with --auto-discovery=false). Submodules, and worktrees of another repository,
# are not discovered.
auto_discovery: true

# Determines whether 'mani sync' removes orphaned project directories
# When true, sync lists the git clones that are no longer defined in the mani
# configuration, in the directories below the config directory that hold a
# project, and removes them after asking for confirmation. A clone with local
# work (changes, stashes, commits on no remote, linked worktrees) is listed but
# kept, and without an interactive terminal nothing is removed. Hidden
# directories, worktrees, and repositories that hold a project are left alone
remove_orphaned: false

# The tags that a project gets from its repository, and whether it gets its
# description. They are what 'mani project add' fetches, and the ones of a source
# in 'sources:' that doesn't set them itself: a source's own 'tags_from' and
# 'fetch_desc' win. 'tags_from' lists kinds of tags (archived, fork, visibility,
# topics), [] is none; without it a project gets all of them. 'fetch_desc' is
# true unless it is set to false.
# tags_from: [archived, fork, visibility, topics]
# fetch_desc: true

# When running the TUI, specifies whether it should reload when the mani config is changed
reload_tui_on_change: false

# List of Projects
projects:
  # Project name [required]. 'mani project add', 'mani init' and 'mani refresh'
  # don't add a project whose name has a quote or a bracket (' " [ ] { }), or
  # that YAML reads as another value (1.0, True, null, ~)
  pinto:
    # Determines if the project should be synchronized during 'mani sync'
    sync: true

    # Project path relative to project_dir
    # Defaults to project name if not specified
    path: frontend/pinto

    # Repository URL
    url: git@github.com:alajmo/pinto

    # Project description
    desc: A vim theme editor

    # Custom clone command
    # Defaults to "git clone URL PATH"
    clone: git clone git@github.com:alajmo/pinto --branch main

    # Branch to use as primary HEAD when cloning
    # Defaults to repository's primary HEAD
    branch:

    # When true, clones only the specified branch or primary HEAD
    single_branch: false

    # Project tags
    tags: [dev]

    # Remote repositories
    # Key is the remote name, value is the URL
    remotes:
      foo: https://github.com/bar

    # Git worktrees
    # path: Required, relative to project directory (or absolute)
    # branch: Optional, defaults to path basename
    # Auto-discovered by 'mani init', created by 'mani sync'
    worktrees:
      - path: hotfix                    # branch defaults to "hotfix"
      - path: feature-branch
        branch: feature/awesome
      - path: ../project-staging        # worktree outside project dir
        branch: staging

    # Project-specific environment variables
    env:
      # Simple string value
      branch: main

      # Shell command substitution
      date: $(date -u +"%Y-%m-%dT%H:%M:%S%Z")

# List of Specs
specs:
  default:
    # Output format for task results
    # Options: stream, table, html, markdown, json, jsonl, yaml
    output: stream

    # Enable parallel task execution
    parallel: false

    # Maximum number of concurrent tasks when running in parallel
    forks: 4

    # When true, continues execution if a command fails in a multi-command task
    ignore_errors: false

    # When true, skips project entries in the config that don't exist
    # on the filesystem without throwing an error
    ignore_non_existing: false

    # Hide projects with no command output
    omit_empty_rows: false

    # Hide columns with no data
    omit_empty_columns: false

    # Clear screen before task execution (TUI only)
    clear_output: true

# List of targets
targets:
  default:
    # Select all projects
    all: false

    # Select project in current working directory
    cwd: false

    # Select projects by name
    projects: []

    # Select projects by path
    paths: []

    # Select projects by tag
    tags: []

    # Select projects by tag expression
    tags_expr: ''

# Environment variables available to all tasks
env:
  # Simple string value
  AUTHOR: 'alajmo'

  # Shell command substitution
  DATE: $(date -u +"%Y-%m-%dT%H:%M:%S%Z")

# List of tasks
tasks:
  # Command name [required]
  simple-2: echo "hello world"

  # Command name [required]
  simple-1:
    cmd: |
      echo "hello world"
    desc: simple command 1

  # Command name [required]
  advanced-command:
    # Task description
    desc: complex task

    # Task theme
    theme: default

    # Shell interpreter
    shell: bash

    # Task-specific environment variables
    env:
      # Static value
      branch: main

      # Dynamic shell command output
      num_lines: $(ls -1 | wc -l)

    # Can reference a predefined spec:
    # spec: custom_spec
    # or define one inline:
    spec:
      output: table
      parallel: true
      forks: 4
      ignore_errors: false
      ignore_non_existing: true
      omit_empty_rows: true
      omit_empty_columns: true

    # Can reference a predefined target:
    # target: custom_target
    # or define one inline:
    target:
      all: true
      cwd: false
      projects: [pinto]
      paths: [frontend]
      tags: [dev]
      tags_expr: (prod || dev) && !test

    # Single multi-line command
    cmd: |
      echo complex
      echo command

    # Multiple commands. Use either `cmd` or `commands`, not both.
    # Each entry is either an inline command or a reference to another
    # task via `task:`. When referencing a task, its `cmd`/`shell` are
    # reused, and its `env` gives defaults: the `env` written on the
    # reference, then the `env` of the wrapping task, override it. Env
    # given on the command line overrides all of them, and the `env` of
    # the project overrides that. `target` and `spec` come from the
    # wrapping task (or its CLI flags), so referenced tasks compose
    # cleanly without recursing through `mani run`. A referenced task
    # must have a `cmd` and no `commands:`: a reference to any other
    # task is an error. `name`, `desc`, `shell` and `env` written on a
    # reference override those of the referenced task. The `tty` of the
    # referenced task is not taken, as a command with `tty` replaces
    # mani and ends the run: write `tty: true` on the reference, as on an
    # inline command. An inline command without a `shell` is run with the
    # `shell` of its task.
    commands:
      # Inline command with a custom shell
      - name: node-example
        shell: node
        cmd: console.log("hello world from node.js");

      # Reference to another task defined above
      - task: simple-1

      # Reference with env of its own, for this reference only
      - task: simple-1
        name: simple-main
        env:
          branch: main

# List of themes
# Styling Options:
#   Fg (foreground color): Empty string (""), hex color, or named color from W3C standard
#   Bg (background color): Empty string (""), hex color, or named color from W3C standard
#   Format: Empty string (""), "lower", "title", "upper"
#   Attribute: Empty string (""), "bold", "italic", "underline"
#   Alignment: Empty string (""), "left", "center", "right"
themes:
  # Theme name [required]
  default:
    # Stream Output Configuration
    stream:
      # Include project name prefix for each line
      prefix: true

      # Colors to alternate between for each project prefix
      prefix_colors:
        ['#d787ff', '#00af5f', '#d75f5f', '#5f87d7', '#00af87', '#5f00ff']

      # Add a header before each project
      header: true

      # String value that appears before the project name in the header
      header_prefix: 'TASK'

      # Fill remaining spaces with a character after the prefix
      header_char: '*'

    # Table Output Configuration
    table:
      # Table style
      # Available options: ascii, light, bold, double, rounded
      style: ascii

      # Border options for table output
      border:
        around: false # Border around the table
        columns: true # Vertical border between columns
        header: true # Horizontal border between headers and rows
        rows: false # Horizontal border between rows

      header:
        fg: '#d787ff'
        attr: bold
        format: ''

      title_column:
        fg: '#5f87d7'
        attr: bold
        format: ''

    # Tree View Configuration
    tree:
      # Tree style
      # Available options: ascii, light, bold, double, rounded, bullet-square, bullet-circle, bullet-star
      style: light

    # Block Display Configuration
    block:
      key:
        fg: '#5f87d7'
      separator:
        fg: '#5f87d7'
      value:
        fg:
      value_true:
        fg: '#00af5f'
      value_false:
        fg: '#d75f5f'

      # TUI Configuration
      tui:
        default:
          fg:
          bg:
          attr:

        border:
          fg:
        border_focus:
          fg: '#d787ff'

        title:
          fg:
          bg:
          attr:
          align: center
        title_active:
          fg: '#000000'
          bg: '#d787ff'
          attr:
          align: center

        button:
          fg:
          bg:
          attr:
          format:
        button_active:
          fg: '#080808'
          bg: '#d787ff'
          attr:
          format:

        table_header:
          fg: '#d787ff'
          bg:
          attr: bold
          align: left
          format:

        item:
          fg:
          bg:
          attr:
        item_focused:
          fg: '#ffffff'
          bg: '#262626'
          attr:
        item_selected:
          fg: '#5f87d7'
          bg:
          attr:
        item_dir:
          fg: '#d787ff'
          bg:
          attr:
        item_ref:
          fg: '#d787ff'
          bg:
          attr:

        search_label:
          fg: '#d7d75f'
          bg:
          attr: bold
        search_text:
          fg:
          bg:
          attr:

        filter_label:
          fg: '#d7d75f'
          bg:
          attr: bold
        filter_text:
          fg:
          bg:
          attr:

        shortcut_label:
          fg: '#00af5f'
          bg:
          attr:
        shortcut_text:
          fg:
          bg:
          attr:

```

## Combining Projects

Projects with the same name in different config files are combined. This lets a
shared config define repositories while a local config adds tags, environment
variables or overrides. Each project name may appear only once per file.

- A config overrides values set by files it imports, directly or indirectly.
- Independent configs may supply the same value. Different values are an error;
  set the value in a config that imports both to resolve it.
- The user config and files imported only by it provide fallback values. Workspace
  configs take precedence over them.
- `tags` are combined without duplicates. `env`, `remotes` and `worktrees` are
  merged by environment name, remote name and cleaned worktree path respectively.
- Other fields are merged individually. Explicit `false` and empty strings
  override inherited values. An omitted field inherits its value. Empty
  collections add nothing; they do not remove inherited entries.

An explicit `path` is relative to `project_dir` in the file setting it. Absolute
paths remain absolute. Both settings support environment variables and `~/`.
If no definition sets `path`, it defaults to the project name beside the config
providing its `url`, using that file's `project_dir`. If no URL is set, import
precedence chooses the defining config. A user config supplies this default only
when the project has no workspace definition. If independent definitions imply
different default paths, set `path` explicitly to remove the ambiguity.

This keeps a tag-only overlay from moving a shared repository. Displayed relative
paths and `--paths` filters are relative to the root config. Project env commands
run only after merging and config validation; overridden commands do not run.
Worktree branch defaults are applied after the winning worktree entry is selected.

```yaml
# shared/mani.yaml
project_dir: ..
projects:
  app:
    url: git@github.com:team/app.git
    tags: [shared]
    env:
      MODE: production
```

```yaml
# mani.yaml
import: [shared/mani.yaml]
projects:
  app:
    tags: [local]
    sync: false
    env:
      MODE: development
```

The result is one `app` project beside the root config, with the shared URL,
tags `[shared, local]`, `sync: false`, and `MODE=development`.
These merging rules apply only to projects. Tasks, global env, specs, targets and
themes retain their existing import behavior.

## Sources

When `mani.yaml` is scaffolded with `mani init --source <provider>/<name>`, a
top-level `sources:` block is written alongside `projects:`. It records the
remote query so `mani refresh` can re-run it later and append any new
repositories.

```yaml
sources:
  - source: github/my-org       # where the repos come from: the --source flag value
    limit: 1000                 # how many repos to add (those it excludes don't count)
    path: my-org                # where their projects go
    protocol: ssh               # which URL they get: ssh or https
    tags_from: [archived, fork, visibility, topics]   # which tags their projects get
    fetch_desc: true            # whether their projects get the description of the repo
    exclude:                    # which repos are not added
      archived: true            # archived repos (default true: left out)
      forks: false              # forks (default false: added)
      repos: [sandbox, legacy-*]
      topics: [deprecated]

  - source: gitlab/my-group      # GitLab via glab, with the repos of its subgroups
    host: gitlab.com            # the GitLab instance that it is listed from

  - source: codeberg/joe        # Codeberg / Forgejo / Gitea via gt
```

`mani init` writes `tags_from` and `exclude:` with their defaults, so that a
new config says which tags the projects get and which repositories are left
out.

The optional `protocol` says which URL the projects of the source get: `ssh` or
`https`. `mani init` writes the one that its projects got: `--protocol`, or the
one that the provider's CLI clones with, its `git_protocol` (`gh config get
git_protocol -h github.com`, `glab config get git_protocol --host gitlab.com`,
`gt config get git_protocol`). `az` has no `git_protocol`: an `ado/` source
gets `https` unless `--protocol ssh` is given. So every machine
that refreshes the config gives new projects the same URLs. Without it, a
refresh uses the `git_protocol` of the CLI on the machine that it runs on. Projects are matched on their repository whichever
URL they have, so a project with an ssh URL is the same as a repository that is
listed with https.

The optional `tags_from` lists the tags that the projects of the source get
from their repository:

- `archived` — the tag `archived`, when the repository is archived
- `fork` — the tag `fork`, when it is a fork
- `visibility` — `public`, `private` or `internal`
- `topics` — each of its topics, as it is

Without `tags_from` they get all of them, and with `tags_from: []` none. For a
repository that is public, with the topics `go` and `api`, `tags_from:
[visibility]` gives the tag `public`, and `tags_from: [topics]` the tags `go`
and `api`. Set it on init with `--tags-from visibility,topics`, or
`--tags-from=` for none.

The optional `fetch_desc` says whether the projects of the source get the
description of their repository as their `desc`. They do, unless it is
`fetch_desc: false`. An Azure DevOps repository has no
description of its own, so an `ado/` source writes none: the description of its
project is the same for every repository in it.

A GitLab source's `host` is the one that `mani project add` matches the URL of
a repository with, port and base path included (`git.example.com:8443`,
`git.example.com/gitlab`): the repository is the path after them. An ssh URL
(`git@git.example.com:acme/api.git`) has neither, and is matched by the name of
the host.

A GitLab source with no `host` is of the host that `glab` is set to
(`GITLAB_HOST`, else its config, else `gitlab.com`), as `mani refresh` lists it,
and `mani project add` matches that host in the same way. A GitHub or Gitea
source with no `host` is of the host that `gh` or `gt` is set to, which mani
can't read: `mani project add` takes it for a repository of its owner on any
host.

The metadata of a repository is asked over https. Only a Gitea or Forgejo
instance that is served over http (`http://gitea.lan:3000/acme/api.git`) is
asked over http: `glab` and `gh` talk https to a host, unless their own config
says otherwise.

Both `tags_from` and `fetch_desc` can be set at the top level of the config as
well. That is what a source gets that doesn't set them itself, and what `mani
project add` fetches for a repository of no source. A setting of a source wins
over the top-level one, so `tags_from: [topics]` at the top level and
`tags_from: [visibility]` on one source gives that source's projects the
visibility, and the others their topics. A top-level `tags_from` that lists
something else than kinds of tags, or a `fetch_desc` that is not true or false,
is an error.

The optional `exclude:` block says which repositories of the source are left
out:

- `archived` — the archived repositories. They are left out unless it is set
  to `false`, also when a source has no `exclude:` block. `mani init` always
  writes it.
- `forks` — the forks. They are added unless it is set to `true`. GitLab says
  that a repository is a fork only when the account that is logged in can see
  the repository that it is forked from: a fork of a private repository of
  another group, or of one that is deleted, is taken for a repository of its
  own, and is added, without the tag `fork`.
- `repos` — names of repositories, or glob patterns that match a whole name
  (`legacy-*`, `v[0-9]`). Names are compared without regard to case. A
  repository of a GitLab subgroup is matched by its name (`api`) and by its
  path in the group of the source (`backend/api`), so `backend/*` (or
  `backend/`) leaves out the repositories of the subgroup `backend`, and of
  its subgroups. A name
  without a `/` leaves out the repositories of that name in every subgroup:
  `api` leaves out `api`, `backend/api` and `frontend/api`. Give the path to
  leave out one of them (`backend/api`).
- `topics` — a repository with one of these topics is left out. Topics are
  compared without regard to case, and are matched also when the projects
  don't get them as tags (`tags_from`).

Set them on init with `--exclude-archived`, `--exclude-forks`,
`--exclude-repos` and `--exclude-topics`. A key that a source or its `exclude:`
block doesn't have is an error, so that a typo doesn't add what was to be left
out.

What a source leaves out is never added by `mani refresh` or `mani init`, also
not when a clone of it is found on disk: a repository that is not in the
listing of the source is looked up in a listing of all its repositories. A
repository beyond the `limit` of a source is not left out, only not listed: its
clone is added. A project that is in the config already is kept.

Every project has a name and a directory of its own. On macOS and Windows,
whose file systems ignore case, `Foo` and `foo` are one directory. A new
repository whose name or directory is in use is not added, and is not renamed
to make it fit: `mani refresh` lists it as not added, with what is in its way,
on every run.
Add it by hand under another name with `mani project add <name> --url <url>`,
or leave it out with `exclude:`. When two sources have a repository of the same
name, the first source in the list keeps the name. A repository whose directory
holds something other than a clone of it (a clone of another repository, or a
directory of the workspace such as `docs`) is not added either: it would never
be cloned. Nor is a new repository that is cloned in another directory than its
own, as when the source has a `path:` and the clone is not under it: it would be
cloned a second time. It is listed with the command that adds it in the
directory that it is cloned in,
`mani project add <name> --url <url> --path <directory>`, also when its own
directory or its name is in use.

A clone is of a repository when it has its owner and name, on its host. The
host of an ssh URL is the one that ssh connects to (`ssh -G <host>`), so a clone
through a host alias of the ssh config (`git@work:acme/api.git`, with `work` an
alias of github.com) is a clone of `git@github.com:acme/api.git`. When ssh
isn't installed, the host of an ssh URL that is not github.com, gitlab.com,
bitbucket.org, codeberg.org, gitea.com, or a host that a source lists from, is
taken for a possible alias. The host of an https URL is never an alias. A
project on a possible alias is never taken for gone upstream: when its source
doesn't list it, it is listed as possibly gone, and is not pruned. Nor is it
taken for a repository of the source, which is listed as not added, and a
clone on a possible alias is a repository of its own. A project and a
repository of a source are matched in the same way, so a project through an
alias is the repository, whatever its name and directory. A clone
through an alias is looked up in the listing of its source as well: what the
source leaves out is not added, and a repository that is gone is reported.

A project name can't have a quote or a bracket (`'`, `"`, `[`, `]`, `{`, `}`):
mani can't edit the projects of a config with such a project in it. A clone in
a directory with one in its name is listed as not added as well, to be added
under another name, in its directory. `mani project add` doesn't write a tag
with a `'` either.

Nor can a project name be a name that YAML reads as another value, as a key
without quotes: `1.0` is the number 1, `0x10` the number 16, `True` the boolean
true, `null` and `~` are null, and `2024-01-01` is a timestamp. A name that is
read back as it is written, such as `2048` or `true`, is a project name. A
repository with such a name is listed as not added as well. mani doesn't edit a
config with a project of such a name, quoted or not (`1.0:`, `"1.0":`): rename
the project.

A project that a config and a config that it imports both define is combined
into one. `mani project rm` removes it from the config only, and says when
another config still defines it. `mani refresh --prune` keeps its name and
directory taken for as long as another config defines it, and says so.

`mani project add`, `mani project rm` and `mani refresh` write the edited
config to a new file, which replaces the config, with its permissions, owner
and group. When the config is read-only, the new file can't have its owner and
group (the config is another user's), or the config has other hard links,
which would keep the old config, nothing is written: it is an error.

Each entry has a single `source:` field whose value mirrors what was
passed to `--source`. The optional `path:` field places every project from
that source under a common directory: with `path: my-org`, a repo `alpha`
gets `path: my-org/alpha` (so it clones to `./my-org/alpha`) while the
project key stays `alpha`. Omit it for a flat layout (path = repo name).
Set it on init with `--source-path`. Accepted source prefixes:

- `github/<org-or-user>`
- `gitlab/<group-or-user>` — listed through `glab`, the GitLab CLI, from the
  `host` of the source. `mani init` writes the host that glab is set to:
  `GITLAB_HOST`, else the `host` of its config, else gitlab.com. So every
  machine that refreshes the config lists the same instance. A source without
  `host` is listed from the host that glab is set to on the machine that
  refreshes. glab is given the host without its scheme, and talks https to it,
  unless its config has `api_protocol: http` for the host: log in to an
  instance that is served over http with `glab auth login --hostname <host>
  --api-protocol http`. The repositories of a group are those of its subgroups as well,
  and not those that other groups share with it. A repository is named after
  its path in the group (`backend/api`), and is cloned in that directory. A
  subgroup is a source of its own: `gitlab/my-group/backend`.
  `gitlab-group/<group>` and `gitlab-user/<user>` skip the probe.
- `gitea/<owner>`, `forgejo/<owner>` — listed through `gt`, the Gitea CLI,
  from its default instance.
- `codeberg/<owner>` — listed through `gt` as well, from codeberg.org, with
  gt's account there (`gt auth login --host https://codeberg.org`).
- `ado/<org>` — listed through `az`, the Azure CLI with the `azure-devops`
  extension. All repositories across all projects in the organization are
  listed. `ado/<org>/<project>` lists a single project. `ado-org/<org>` takes
  an organization alone, and `ado-project/<org>/<project>` a project. Auth via
  `az devops login --org https://dev.azure.com/<org>`, or the
  `AZURE_DEVOPS_EXT_PAT` environment variable. The projects get https URLs
  unless the source has `protocol: ssh`. Repositories from different projects
  that share the same name are not added (use `exclude.repos` or a
  project-scoped source to resolve the collision).

The name of a user or organization is checked against what the provider
allows: letters, digits, `-` and `_` on GitHub and ADO, and `.` as well on
GitLab and Gitea. On GitLab a name may start with a `_`, and a subgroup
follows its group after a `/`. On ADO the organization may be followed by a
`/` and a project, which may have spaces, and has none of
`/ \ ? # % : * " < > | ; $ { } , + = [ ]` nor control characters, doesn't
start with `-`, `.` or `_`, doesn't end with `.`, and has at most 64
characters.

Multiple entries are allowed; `mani refresh` iterates all of them.
`mani project add` and `mani add` read the block as well, to give a repository
the `path`, `protocol`, `tags_from` and `fetch_desc` of its source, and to tell
the provider of a self-hosted URL by its `host`, from the config that they edit:
the `sources:` of an imported config are not read by them. Every other command
ignores it.
See [`mani refresh`](commands.md#refresh) for refresh semantics.

Provider CLIs are required:

- GitHub: [`gh`](https://cli.github.com) (run `gh auth login`)
- GitLab: [`glab`](https://gitlab.com/gitlab-org/cli) (run `glab auth login`)
- Gitea/Forgejo/Codeberg: [`gt`](https://gitea.com/gitea/cli) (run `gt auth login --host <instance URL>`)
- Azure DevOps: [`az`](https://docs.microsoft.com/en-us/cli/azure/install-azure-cli) with the `azure-devops` extension (`az extension add --name azure-devops`; run `az devops login --org https://dev.azure.com/<org>`)

Mani does not store or read provider tokens directly — auth is delegated to
each provider's CLI.

## Files

When running a command, `mani` will check the current directory and all parent directories for the following files: `mani.yaml`, `mani.yml`, `.mani.yaml`, `.mani.yml` .

A config is one YAML document, written without document markers: a line with `---` or `...` is an error, in the config and in the configs that it imports.

Additionally, it will import (if found) a config file from:

- Linux: `$XDG_CONFIG_HOME/mani/config.yaml` or `$HOME/.config/mani/config.yaml` if `$XDG_CONFIG_HOME` is not set.
- Darwin: `$HOME/Library/Application Support/mani/config.yaml`
- Windows: `%AppData%\mani`

Both the config and user config can be specified via flags or environments variables.

## Environment

```txt
MANI_CONFIG
    Override config file path

MANI_USER_CONFIG
    Override user config file path

NO_COLOR
    If this env variable is set (regardless of value) then all colors will be disabled
```
