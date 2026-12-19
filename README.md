<h1 align="center"><code>mani</code></h1>

<div align="center">
  <a href="https://github.com/alajmo/mani/releases">
    <img src="https://img.shields.io/github/release-pre/alajmo/mani.svg" alt="version">
  </a>

  <a href="https://github.com/alajmo/mani/actions">
    <img src="https://github.com/alajmo/mani/workflows/release/badge.svg" alt="build status">
  </a>

  <a href="https://img.shields.io/badge/license-MIT-green">
    <img src="https://img.shields.io/badge/license-MIT-green" alt="license">
  </a>

  <a href="https://golangci-lint.run/">
    <img src="https://img.shields.io/badge/linter-golangci--lint-blue" alt="golangci-lint">
  </a>

  <a href="https://pkg.go.dev/github.com/alajmo/mani">
    <img src="https://pkg.go.dev/badge/github.com/alajmo/mani.svg" alt="reference">
  </a>

  <a href="https://github.com/alajmo/mani/releases">
    <img src="https://img.shields.io/github/downloads/alajmo/mani/total.svg" alt="downloads">
  </a>
</div>

<br>

`mani` lets you manage multiple repositories and run commands across them.

![demo](res/demo.gif)

Interested in managing your servers in a similar way? Checkout [sake](https://github.com/alajmo/sake)!

## Table of Contents

- [Sponsors](#sponsors)
- [Installation](#installation)
  - [Building From Source](#building-from-source)
- [Usage](#usage)
  - [Initialize Mani](#initialize-mani)
  - [Example Commands](#example-commands)
  - [Documentation](#documentation)
- [License](#license)

## Sponsors

Mani is an MIT-licensed open source project with ongoing development. If you'd like to support their efforts, check out:

<table>
  <tr>
    <td width="50%" align="center" valign="top">
      <a href="https://jayboard.com">
        <img src="res/sponsor-jayboard.jpg" alt="JayBoard screenshot">
      </a>
      <br>
      <a href="https://jayboard.com"><b>JayBoard</b></a> - a private visual library for saving the images, videos and pages you find anywhere on the web, organizing them with AI, and finding them again in seconds.
    </td>
    <td width="50%" align="center" valign="top">
      <a href="https://chromewebstore.google.com/detail/tabify/bokfkclamoepkmhjncgkdldmhfpgfdmo">
        <img src="res/sponsor-tabify.jpg" alt="Tabify screenshot">
      </a>
      <br>
      <a href="https://chromewebstore.google.com/detail/tabify/bokfkclamoepkmhjncgkdldmhfpgfdmo"><b>Tabify</b></a> - a Chrome extension that enhances your browsing experience with powerful window and tab management, focus-improving site blocking, and numerous features to optimize your browser workflow.
    </td>
  </tr>
</table>

## Installation

`mani` is available on Linux and Mac, with partial support for Windows.

<details>
<summary><b>Binaries</b></summary>

Download from the [release](https://github.com/alajmo/mani/releases) page.
</details>

<details>
<summary><b>cURL</b> (Linux & macOS)</summary>

```sh
curl -sfL https://raw.githubusercontent.com/alajmo/mani/main/install.sh | sh
```
</details>

<details>
<summary><b>Homebrew</b></summary>

```sh
brew tap alajmo/mani
brew install mani
```
</details>

<details>
<summary><b>MacPorts</b></summary>

```sh
sudo port install mani
```
</details>

<details>
<summary><b>Arch</b> (AUR)</summary>

```sh
yay -S mani
```
</details>

<details>
<summary><b>Nix</b></summary>

```sh
nix-env -iA nixos.mani
```
</details>

<details>
<summary><b>Go</b></summary>

```sh
go get -u github.com/alajmo/mani
```
</details>

<details>
<summary><b>Building From Source</b></summary>

1. Clone the repo
2. Build and run the executable
    ```sh
    make build && ./dist/mani
    ```
</details>

Auto-completion is available via `mani completion bash|zsh|fish|powershell` and man page via `mani gen`.

## Usage

### Initialize Mani

Run the following command inside a directory containing your `git` repositories:

```sh
mani init
```

This will generate:

- `mani.yaml`: Contains projects and custom tasks. Any subdirectory that has a `.git` directory will be included (add the flag `--auto-discovery=false` to turn off this feature)
- `.gitignore`: (only when inside a git repo) Includes the projects specified in `mani.yaml` file. To opt out, use `mani init --sync-gitignore=false`.

It can be helpful to initialize the `mani` repository as a git repository so that anyone can easily download the `mani` repository and run `mani sync` to clone all repositories and get the same project setup as you.

If you later `git clone` a repository into the workspace by hand, run `mani refresh` to discover it and append it to `mani.yaml` — the same auto-discovery `mani init` performs. Existing entries, comments, and formatting are preserved. Disable the local walk with `mani refresh --auto-discovery=false` or by setting `auto_discovery: false` in the config, which `mani init` writes when it didn't discover (with `--source`, or with `--auto-discovery=false`).

Alternatively, scaffold `mani.yaml` directly from a remote source:

```sh
mani init --source github/my-org        # GitHub (needs gh)
mani init --source gitlab/my-group      # GitLab, with its subgroups (needs glab)
mani init --source gitea/my-org         # Gitea / Forgejo (needs gt)
mani init --source codeberg/some-user   # codeberg.org (needs gt, logged in with --host https://codeberg.org)
```

This fetches the org's repositories via the provider's CLI ([`gh`](https://cli.github.com) for GitHub, [`glab`](https://gitlab.com/gitlab-org/cli) for GitLab, [`gt`](https://gitea.com/gitea/cli) for Gitea-compatible hosts), writes them to `mani.yaml` with synthesized tags (archived, fork, visibility, topics) and the URL that the CLI clones with (its `git_protocol`, or `--protocol ssh|https`), and records the query, with that protocol, in a `sources:` block. Run `mani refresh` later to pick up any new repositories.

To add or remove individual projects without hand-editing the file, use `mani project add` and `mani project rm`, and `mani project tag` for their tags. They edit `mani.yaml` losslessly — comments, blank lines, and formatting outside the touched entry are preserved.

```bash
# The description and tags are fetched from the provider (gh, glab, gt or az)
mani project add https://github.com/org/my-repo.git
mani project add org/my-repo

# `mani add` is a shortcut for `mani project add`
mani add org/my-repo

# The project is cloned after it is added: --sync=false only edits mani.yaml
mani add org/my-repo --sync=false

mani project add my-repo --url git@github.com:org/my-repo.git --tags backend
mani project rm my-repo

# Tag the projects you're working on, and run tasks on them
mani project tag add active my-repo other-repo
mani run build --tags active
mani project tag clear active
```

### Example Commands

```bash
# List all projects
mani list projects

# Run git status across all projects
mani exec --all git status

# Run git status across all projects in parallel with output in table format
mani exec --all --parallel --output table git status
```

### Documentation

Checkout the following to learn more about mani:

- [Examples](examples)
- [Config](docs/config.md)
- [Commands](docs/commands.md)
- Documentation
  - [Filtering Projects](docs/filtering-projects.md)
  - [Variables](docs/variables.md)
  - [Output](docs/output.md)
- [Changelog](/docs/changelog.md)
- [Roadmap](/docs/roadmap.md)
- [Project Background](docs/project-background.md)
- [Contributing](docs/contributing.md)

## [License](LICENSE)

The MIT License (MIT)

Copyright (c) 2020-2021 Samir Alajmovic
