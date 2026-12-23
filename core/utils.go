package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const ANSI = "[\u001B\u009B][[\\]()#;?]*(?:(?:(?:[a-zA-Z\\d]*(?:;[a-zA-Z\\d]*)*)?\u0007)|(?:(?:\\d{1,4}(?:;\\d{0,4})*)?[\\dA-PRZcf-ntqry=><~]))"

var RE = regexp.MustCompile(ANSI)

func Strip(str string) string {
	return RE.ReplaceAllString(str, "")
}

func Intersection(a []string, b []string) []string {
	var i []string
	for _, s := range a {
		if slices.Contains(b, s) {
			i = append(i, s)
		}
	}

	return i
}

func GetWdRemoteURL(path string) (string, error) {
	gitDir := filepath.Join(path, ".git")
	if _, err := os.Stat(gitDir); !os.IsNotExist(err) {
		return GetRemoteURL(path)
	}

	return "", nil
}

// GetRemoteURL returns the URL of the origin of the repo at path, without the
// credentials that an http(s) URL may have (see WithoutCredentials).
func GetRemoteURL(path string) (string, error) {
	cmd := exec.Command("git", "config", "--get", "remote.origin.url")
	cmd.Dir = path
	output, err := cmd.Output()
	if err != nil {
		return "", nil
	}

	return WithoutCredentials(strings.TrimSuffix(string(output), "\n")), nil
}

// WithoutCredentials returns an http(s) URL without its user info: a user and a
// token (https://ci-bot:ghp_…@github.com/acme/api.git), or a token alone, as
// GitHub takes in the place of the user. A URL that mani writes to a config,
// which is often committed, or prints, has none. git asks for them, or its
// credential helper gives them, when they're needed. Any other URL, as an ssh
// one, whose user is the one to log in as, is returned as it is.
func WithoutCredentials(rawURL string) string {
	scheme, _, rest, ok := splitHTTPUserInfo(rawURL)
	if !ok {
		return rawURL
	}
	return scheme + "://" + rest
}

// GitCloneURL escapes extra @ signs in HTTP credentials. Git removes only
// the text through the first @ from some errors, which can expose a password
// when the username is an email address.
func GitCloneURL(rawURL string) string {
	scheme, userInfo, rest, ok := splitHTTPUserInfo(rawURL)
	if !ok {
		return rawURL
	}
	return scheme + "://" + strings.ReplaceAll(userInfo, "@", "%40") + "@" + rest
}

// Split at the last @ in the authority even if a space or invalid escape in
// the password prevents net/url from parsing the URL.
func splitHTTPUserInfo(rawURL string) (scheme, userInfo, hostPath string, ok bool) {
	scheme, rest, found := strings.Cut(rawURL, "://")
	if !found || (!strings.EqualFold(scheme, "http") && !strings.EqualFold(scheme, "https")) {
		return "", "", "", false
	}
	authority, _, _ := strings.Cut(rest, "/")
	at := strings.LastIndex(authority, "@")
	if at < 0 {
		return "", "", "", false
	}
	return scheme, rest[:at], rest[at+1:], true
}

// GetWorktreeList returns a map of worktrees (absolute path -> branch) for a git repo
// Excludes the main worktree (the repo itself)
//
// The main worktree is the first one that git lists. Its path is not always the
// one of the repo: for a repo whose git dir is elsewhere (git init
// --separate-git-dir, a submodule), it is the git dir. The repo itself is
// excluded as well, when it is a linked worktree, which git lists among them.
func GetWorktreeList(repoPath string) (map[string]string, error) {
	cmd := exec.Command("git", "worktree", "list", "--porcelain")
	cmd.Dir = repoPath
	output, err := cmd.Output()
	if err != nil {
		return nil, err
	}

	worktrees := make(map[string]string)
	cleanRepoPath := filepath.Clean(repoPath)
	// git lists the paths with the symlinks in them resolved
	resolvedRepoPath := cleanRepoPath
	if resolved, err := filepath.EvalSymlinks(repoPath); err == nil {
		resolvedRepoPath = resolved
	}
	var currentPath string
	entry := -1

	for line := range strings.SplitSeq(string(output), "\n") {
		if path, found := strings.CutPrefix(line, "worktree "); found {
			currentPath = filepath.Clean(path)
			entry++
		} else if branch, found := strings.CutPrefix(line, "branch refs/heads/"); found {
			// Skip the main worktree, and the repo itself
			if entry > 0 && currentPath != cleanRepoPath && currentPath != resolvedRepoPath {
				worktrees[currentPath] = branch
			}
		}
		// Detached HEAD worktrees (line == "detached") are intentionally
		// ignored — they have no branch to track.
	}

	return worktrees, nil
}

func FindFileInParentDirs(path string, files []string) (string, error) {
	for _, file := range files {
		pathToFile := filepath.Join(path, file)
		if _, err := os.Stat(pathToFile); err == nil {
			return pathToFile, nil
		}
	}

	parentDir := filepath.Dir(path)
	if parentDir == path {
		return "", &ConfigNotFound{files}
	}

	return FindFileInParentDirs(parentDir, files)
}

func GetRelativePath(configDir string, path string) (string, error) {
	relPath, err := filepath.Rel(configDir, path)
	return relPath, err
}

// Get the absolute path
// Need to support following path types:
//
//	lala/land
//	./lala/land
//	../lala/land
//	/lala/land
//	$HOME/lala/land
//	~/lala/land
//	~root/lala/land
func GetAbsolutePath(configDir string, path string, name string) (string, error) {
	path = os.ExpandEnv(path)

	usr, err := user.Current()
	if err != nil {
		return "", err
	}

	homeDir := usr.HomeDir

	// TODO: Remove any .., make path absolute and then cut of configDir
	if path == "~" {
		path = homeDir
	} else if strings.HasPrefix(path, "~/") {
		path = filepath.Join(homeDir, path[2:])
	} else if len(path) > 0 && filepath.IsAbs(path) { // TODO: Rewrite this
	} else if len(path) > 0 {
		path = filepath.Join(configDir, path)
	} else {
		path = filepath.Join(configDir, name)
	}

	return path, nil
}

// Get the absolute path
// Need to support following path types:
//
//	lala/land
//	./lala/land
//	../lala/land
//	/lala/land
//	$HOME/lala/land
//	~/lala/land
//	~root/lala/land
func ResolveTildePath(path string) (string, error) {
	path = os.ExpandEnv(path)

	usr, err := user.Current()
	if err != nil {
		return "", err
	}
	homeDir := usr.HomeDir

	var p string
	if path == "~" {
		p = homeDir
	} else if strings.HasPrefix(path, "~/") {
		p = filepath.Join(homeDir, path[2:])
	} else {
		p = path
	}

	return p, nil
}

// shellFlags maps a program name to what makes it run the command that follows
// as code: a flag for most, a subcommand for deno.
var shellFlags = map[string]string{
	"bash":   "-c",
	"zsh":    "-c",
	"sh":     "-c",
	"dash":   "-c",
	"ksh":    "-c",
	"csh":    "-c",
	"tcsh":   "-c",
	"fish":   "-c",
	"pwsh":   "-c",
	"nu":     "-c",
	"python": "-c",
	"node":   "-e",
	"bun":    "-e",
	"ruby":   "-e",
	"perl":   "-e",
	"php":    "-r",
	"deno":   "eval",
}

var versionSuffix = regexp.MustCompile(`[-.0-9]+$`)

// shellProgramName returns the name of the program of a shell, without its
// directories, its .exe and its version: /usr/bin/python3.12 is python.
func shellProgramName(shell string) string {
	name := strings.ToLower(filepath.Base(shell))
	name = strings.TrimSuffix(name, ".exe")
	return versionSuffix.ReplaceAllString(name, "")
}

// shellProgramEnd returns where the program of a shell ends: at the end of the
// string when it has no flag, or at the space before its flag.
//
// A space is where the flag starts, unless the program is a path with a space
// in a directory: /opt/with space/bin/node. So the program is the longest path
// that is a program, and else what's before the first space.
func shellProgramEnd(shell string) int {
	for end := len(shell); end > 0; end = strings.LastIndex(shell[:end], " ") {
		// Only paths have directories with spaces: bash -c is not looked up
		if path := shell[:end]; strings.ContainsAny(path, `/\`) {
			if _, err := exec.LookPath(path); err == nil {
				return end
			}
		}
	}

	if i := strings.Index(shell, " "); i >= 0 {
		return i
	}

	return len(shell)
}

// FormatShell returns the shell program and associated command flag
func FormatShell(shell string) string {
	if shellProgramEnd(shell) < len(shell) { // User provides correct flag, bash -c, /bin/bash -c, /bin/sh -c
		return shell
	}

	// Look at the program name only, not at the directories it's in:
	// /home/ashish/.nvm/.../bin/node is node, not sh.
	if flag, ok := shellFlags[shellProgramName(shell)]; ok {
		return shell + " " + flag
	}

	// Programs that aren't in the table but have a name of a known kind:
	// ash, rbash, mksh, nodejs
	program := filepath.Base(shell)

	if strings.Contains(program, "bash") {
		return shell + " -c"
	} else if strings.Contains(program, "zsh") {
		return shell + " -c"
	} else if strings.Contains(program, "sh") {
		return shell + " -c"
	} else if strings.Contains(program, "node") {
		return shell + " -e"
	} else if strings.Contains(program, "python") {
		return shell + " -c"
	}

	return shell
}

// FormatShellString returns the shell program (bash,sh,.etc) along with the
// command flag and subsequent commands
// Example:
// "bash", "-c echo hello world"
func FormatShellString(shell string, command string) (string, []string) {
	shellProgram := FormatShell(shell)
	end := shellProgramEnd(shellProgram)
	if end == len(shellProgram) {
		return shellProgram, []string{command}
	}

	return shellProgram[:end], []string{shellProgram[end+1:], command}
}

// Used when creating pointers to literal. Useful when you want set/unset attributes.
func Ptr[T any](t T) *T {
	return &t
}

func StringsToErrors(str []string) []error {
	errs := []error{}
	for _, s := range str {
		errs = append(errs, errors.New(s))
	}

	return errs
}

func DebugPrint(data any) {
	s, _ := json.MarshalIndent(data, "", "\t")
	fmt.Println()
	fmt.Print(string(s))
	fmt.Println()
}
