package exec

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/alajmo/mani/core"
	"github.com/alajmo/mani/core/dao"
	"github.com/alajmo/mani/core/print"
	"github.com/gookit/color"
	"golang.org/x/term"
)

func getRemotes(project dao.Project) (map[string]string, error) {
	cmd := exec.Command("git", "remote", "-v")
	cmd.Dir = project.Path
	output, err := cmd.CombinedOutput()

	if err != nil {
		return nil, err
	}

	outputStr := string(output)
	lines := strings.Split(outputStr, "\n")

	remotes := make(map[string]string)
	for _, line := range lines {
		if line == "" {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) < 3 {
			return nil, fmt.Errorf("unexpected line: %s", line)
		}
		remotes[parts[0]] = parts[1]
	}

	return remotes, nil
}

func addRemote(project dao.Project, remote dao.Remote) error {
	cmd := exec.Command("git", "remote", "add", remote.Name, remote.URL)
	cmd.Dir = project.Path
	_, err := cmd.CombinedOutput()

	if err != nil {
		return err
	}

	return nil
}

func removeRemote(project dao.Project, name string) error {
	cmd := exec.Command("git", "remote", "remove", name)
	cmd.Dir = project.Path
	_, err := cmd.CombinedOutput()
	if err != nil {
		return err
	}
	return nil
}

func updateRemote(project dao.Project, remote dao.Remote) error {
	cmd := exec.Command("git", "remote", "set-url", remote.Name, remote.URL)
	cmd.Dir = project.Path
	_, err := cmd.CombinedOutput()

	if err != nil {
		return err
	}

	return nil
}

func syncRemotes(project dao.Project) error {
	foundRemotes, err := getRemotes(project)
	if err != nil {
		return err
	}

	// Add remotes found in RemoteList but not in .git/config
	for _, remote := range project.RemoteList {
		_, found := foundRemotes[remote.Name]
		if found {
			err := updateRemote(project, remote)
			if err != nil {
				return err
			}
		} else {
			err := addRemote(project, remote)
			if err != nil {
				return err
			}
		}
	}

	// Don't remove remotes if project url is empty
	if project.URL == "" {
		return nil
	}

	// Remove remotes found in .git/config but not in RemoteList. The URLs
	// are compared without the credentials of an https URL, which mani
	// doesn't write to a config (see core.WithoutCredentials).
	for name, foundURL := range foundRemotes {
		// Ignore origin remote (same as project url), which a project is
		// cloned with
		if name == "origin" || core.WithoutCredentials(foundURL) == core.WithoutCredentials(project.URL) {
			continue
		}

		// Check if this remote exists in project.RemoteList, by its name or its
		// URL. A remote that was updated above has a foundURL that is outdated,
		// so its name is what tells that it is listed.
		listed := false
		for _, remote := range project.RemoteList {
			if name == remote.Name || core.WithoutCredentials(foundURL) == core.WithoutCredentials(remote.URL) {
				listed = true
				break
			}
		}

		// If it is not in RemoteList, remove the remote
		if !listed {
			err := removeRemote(project, name)
			if err != nil {
				return err
			}
		}
	}

	return nil
}

// CreateWorktree creates a git worktree at the specified path for the given branch.
// If the branch doesn't exist, it creates a new branch.
func CreateWorktree(parentPath string, worktreePath string, branch string, createBranch bool) error {
	var cmd *exec.Cmd
	if createBranch {
		cmd = exec.Command("git", "worktree", "add", "-b", branch, worktreePath)
	} else {
		cmd = exec.Command("git", "worktree", "add", worktreePath, branch)
	}
	cmd.Dir = parentPath
	output, err := cmd.CombinedOutput()
	if err != nil {
		return &core.FailedToCreateWorktree{Path: worktreePath, Err: err, Output: string(output)}
	}
	return nil
}

// GetWorktrees returns a map of existing worktrees (path -> branch)
func GetWorktrees(parentPath string) (map[string]string, error) {
	return core.GetWorktreeList(parentPath)
}

// RemoveWorktree removes a git worktree (keeps the branch)
func RemoveWorktree(parentPath string, worktreePath string) error {
	cmd := exec.Command("git", "worktree", "remove", worktreePath)
	cmd.Dir = parentPath
	output, err := cmd.CombinedOutput()
	if err != nil {
		return &core.FailedToRemoveWorktree{Path: worktreePath, Err: err, Output: string(output)}
	}
	return nil
}

// SyncWorktrees handles worktree creation and optionally removal for a project
func SyncWorktrees(config *dao.Config, project dao.Project, removeOrphans bool) error {
	parentPath, err := core.GetAbsolutePath(config.Path, project.Path, project.Name)
	if err != nil {
		return err
	}

	// Parent must exist first (skip if not cloned yet)
	if _, err := os.Stat(parentPath); os.IsNotExist(err) {
		return nil
	}

	// Prune stale worktree references (e.g. from manually deleted directories)
	pruneCmd := exec.Command("git", "worktree", "prune")
	pruneCmd.Dir = parentPath
	_ = pruneCmd.Run()

	// Build map of expected worktree paths from config
	expectedPaths := make(map[string]bool)
	for _, wt := range project.WorktreeList {
		var wtPath string
		if filepath.IsAbs(wt.Path) {
			wtPath = filepath.Clean(wt.Path)
		} else {
			wtPath = filepath.Join(parentPath, wt.Path)
		}
		expectedPaths[wtPath] = true

		// Create worktree if it doesn't exist
		if _, err := os.Stat(wtPath); os.IsNotExist(err) {
			// Try checking out existing branch first (local or remote-tracking)
			err = CreateWorktree(parentPath, wtPath, wt.Branch, false)
			if err != nil {
				// Branch doesn't exist anywhere — create it
				err = CreateWorktree(parentPath, wtPath, wt.Branch, true)
			}
			if err != nil {
				return err
			}
		}
	}

	// Remove worktrees not in config (only if enabled)
	if removeOrphans {
		existingWorktrees, err := GetWorktrees(parentPath)
		if err != nil {
			return err
		}

		for wtPath := range existingWorktrees {
			if !expectedPaths[wtPath] {
				err := RemoveWorktree(parentPath, wtPath)
				if err != nil {
					return err
				}
			}
		}
	}

	return nil
}

func CloneRepos(config *dao.Config, projects []dao.Project, syncFlags core.SyncFlags) error {
	urls := config.GetProjectUrls()
	if len(urls) == 0 {
		fmt.Println("No projects to clone")
		return nil
	}

	var syncProjects []dao.Project
	notCloned := map[string]string{}
	for i := range projects {
		if !syncFlags.IgnoreSyncState && !projects[i].IsSync() {
			continue
		}

		if projects[i].URL == "" {
			continue
		}

		projectPath, err := core.GetAbsolutePath(config.Path, projects[i].Path, projects[i].Name)
		if err != nil {
			return err
		}

		// Project already synced. A directory that is not a git repository is
		// no clone of it, and is not cloned into. One that a clone command of
		// its own makes may be of another kind.
		if _, err := os.Stat(projectPath); !os.IsNotExist(err) {
			if projects[i].Clone == "" && !isClone(projectPath) {
				notCloned[projects[i].Name] = projectPath
			}
			continue
		}

		syncProjects = append(syncProjects, projects[i])
	}

	var tasks []dao.Task
	for i := range syncProjects {
		var cmd string
		var cmdArr []string
		var shell string
		var shellProgram string

		if syncProjects[i].Clone != "" {
			shell = dao.DEFAULT_SHELL
			shellProgram = dao.DEFAULT_SHELL_PROGRAM
			cmdArr = []string{"-c", syncProjects[i].Clone}
			cmd = syncProjects[i].Clone
		} else {
			projectPath, err := core.GetAbsolutePath(config.Path, syncProjects[i].Path, syncProjects[i].Name)
			if err != nil {
				return err
			}

			shell = "git"
			shellProgram = "git"
			cloneURL := core.GitCloneURL(syncProjects[i].URL)
			if syncFlags.Parallel {
				cmdArr = []string{"clone", cloneURL, projectPath}
			} else {
				cmdArr = []string{"clone", "--progress", cloneURL, projectPath}
			}

			if syncProjects[i].Branch != "" {
				cmdArr = append(cmdArr, "--branch", syncProjects[i].Branch)
			}

			if syncProjects[i].IsSingleBranch() {
				cmdArr = append(cmdArr, "--single-branch")
			}

			cmd = strings.Join(cmdArr, " ")
		}

		if len(syncProjects) > 0 {
			var task = dao.Task{
				Name: syncProjects[i].Name,

				Shell:        shell,
				Cmd:          cmd,
				ShellProgram: shellProgram,
				CmdArg:       cmdArr,
				SpecData: dao.Spec{
					Parallel:     syncFlags.Parallel,
					Forks:        syncFlags.Forks,
					IgnoreErrors: false,
				},

				ThemeData: dao.Theme{
					Color: core.Ptr(true),
					Stream: dao.Stream{
						Prefix:       syncFlags.Parallel, // we only use prefix when parallel is enabled since we need to see which project returns an error
						Header:       true,
						HeaderChar:   dao.DefaultStream.HeaderChar,
						HeaderPrefix: "Project",
						PrefixColors: dao.DefaultStream.PrefixColors,
					},
				},
			}

			tasks = append(tasks, task)
		}
	}

	// The projects whose clone failed: git has said why, and they are not
	// synced further, nor stop the sync of the others
	var failed []string
	if len(syncProjects) > 0 {
		target := Exec{Projects: syncProjects, Tasks: tasks, Config: *config}
		clientCh := make(chan Client, len(syncProjects))
		err := target.SetCloneClients(clientCh)
		if err != nil {
			return err
		}
		for i, err := range target.TextErrors(false, os.Stdout, os.Stderr) {
			if err != nil {
				failed = append(failed, syncProjects[i].Name)
			}
		}
	}

	// User has opt-in to Sync remotes
	if *config.SyncRemotes {
		for i := range projects {
			// Project must have a Remote List defined, and be a clone: in a
			// directory that is not one, git would change the remotes of the
			// repo that it is in, as the workspace
			if len(projects[i].RemoteList) > 0 && !slices.Contains(failed, projects[i].Name) && isClone(projects[i].Path) {
				err := syncRemotes(projects[i])
				if err != nil {
					return err
				}
			}
		}
	}

	// Sync worktrees: create if defined, remove orphans if enabled
	for i := range projects {
		if _, ok := notCloned[projects[i].Name]; ok {
			continue
		}
		if slices.Contains(failed, projects[i].Name) {
			continue
		}
		if len(projects[i].WorktreeList) > 0 || *config.RemoveOrphanedWorktrees {
			err := SyncWorktrees(config, projects[i], *config.RemoveOrphanedWorktrees)
			if err != nil {
				return err
			}
		}
	}

	// Both are shown after the status of the projects, with what is said of each
	var errs []error
	if len(failed) > 0 {
		errs = append(errs, &core.ProjectsCloneFailed{Names: failed})
	}
	if len(notCloned) > 0 {
		errs = append(errs, &core.ProjectsNotCloned{Paths: notCloned})
	}
	return errors.Join(errs...)
}

// isClone reports whether the directory at path is a git repository of its
// own: it has a .git (a directory, or the file of a worktree or a submodule)
// that git can use, and is the top of the repo that git finds there, and not
// a directory in another repo, as the workspace.
func isClone(path string) bool {
	if _, err := os.Stat(filepath.Join(path, ".git")); err != nil {
		return false
	}
	cmd := exec.Command("git", "rev-parse", "--show-toplevel")
	cmd.Dir = path
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	// Only the end of the line: a directory name may end in a blank
	return sameDir(strings.TrimRight(string(out), "\r\n"), path)
}

// sameDir reports whether two paths are of one directory, also through a
// symlink.
func sameDir(a, b string) bool {
	resolve := func(path string) string {
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			return resolved
		}
		return filepath.Clean(path)
	}
	return resolve(a) == resolve(b)
}

func UpdateGitignoreIfExists(config *dao.Config) error {
	// Only add projects to gitignore if a .gitignore file exists in the mani.yaml directory
	gitignoreFilename := filepath.Join(filepath.Dir(config.Path), ".gitignore")
	if _, err := os.Stat(gitignoreFilename); err == nil {
		// Get relative project names for gitignore file
		var gitignoreEntries []string
		for _, project := range config.ProjectList {
			if project.URL == "" {
				continue
			}

			// Project must be below mani config file to be added to gitignore
			var projectPath string
			projectPath, err = core.GetAbsolutePath(config.Path, project.Path, project.Name)
			if err != nil {
				return err
			}

			// Only a directory in the repo, below the config: not the mani
			// directory itself, and not one outside of it
			var relPath string
			relPath, err = filepath.Rel(config.Dir, projectPath)
			if err != nil || relPath == "." || relPath == ".." || strings.HasPrefix(relPath, ".."+string(filepath.Separator)) {
				continue
			}
			// .gitignore always uses forward slashes, also on Windows
			gitignoreEntries = append(gitignoreEntries, dao.GitignoreEntry(relPath))

			// Add worktrees to gitignore as well
			for _, wt := range project.WorktreeList {
				var wtAbsPath string
				if filepath.IsAbs(wt.Path) {
					wtAbsPath = filepath.Clean(wt.Path)
				} else {
					wtAbsPath = filepath.Join(projectPath, wt.Path)
				}

				// Worktree must be below mani config file to be added to gitignore
				wtRelPath, err := filepath.Rel(config.Dir, wtAbsPath)
				if err != nil || wtRelPath == "." || wtRelPath == ".." || strings.HasPrefix(wtRelPath, ".."+string(filepath.Separator)) {
					continue
				}
				gitignoreEntries = append(gitignoreEntries, dao.GitignoreEntry(wtRelPath))
			}
		}

		err := dao.UpdateProjectsToGitignore(gitignoreEntries, gitignoreFilename)
		if err != nil {
			return err
		}
	}

	return nil
}

func (exec *Exec) SetCloneClients(clientCh chan Client) error {
	config := exec.Config
	projects := exec.Projects

	var clients []Client
	for i, project := range projects {
		func(i int, project dao.Project) {
			client := Client{
				Path: config.Dir,
				Name: project.Name,
				Env:  projects[i].EnvList,
			}
			clientCh <- client
			clients = append(clients, client)
		}(i, project)
	}

	close(clientCh)

	exec.Clients = clients

	return nil
}

func PrintProjectStatus(config *dao.Config, projects []dao.Project) error {
	theme := dao.Theme{
		Color: core.Ptr(true),
		Table: dao.DefaultTable,
	}
	theme.Table.Border.Rows = core.Ptr(false)
	theme.Table.Header.Format = core.Ptr("t")

	options := print.PrintTableOptions{
		Theme:            theme,
		Output:           "table",
		Color:            *theme.Color,
		AutoWrap:         true,
		OmitEmptyRows:    false,
		OmitEmptyColumns: false,
	}

	data := dao.TableOutput{
		Headers: []string{"project", "synced"},
		Rows:    []dao.Row{},
	}

	for _, project := range projects {
		projectPath, err := core.GetAbsolutePath(config.Path, project.Path, project.Name)
		if err != nil {
			return err
		}

		if _, err := os.Stat(projectPath); !os.IsNotExist(err) {
			if project.URL != "" && project.Clone == "" && !isClone(projectPath) {
				// Something that is not a clone of it is there
				data.Rows = append(data.Rows, dao.Row{Columns: []string{project.Name, color.FgRed.Sprintf("\u2715 not a git repository")}})
				continue
			}
			// Project synced
			data.Rows = append(data.Rows, dao.Row{Columns: []string{project.Name, color.FgGreen.Sprintf("\u2713")}})
		} else {
			// Project not synced
			data.Rows = append(data.Rows, dao.Row{Columns: []string{project.Name, color.FgRed.Sprintf("\u2715")}})
		}
	}

	fmt.Println()
	print.PrintTable(data.Rows, options, data.Headers, []string{}, os.Stdout)
	fmt.Println()

	return nil
}

func PrintProjectInit(projects []dao.Project) {
	if len(projects) == 0 {
		return
	}

	theme := dao.Theme{
		Table: dao.DefaultTable,
		Color: core.Ptr(true),
	}
	theme.Table.Border.Rows = core.Ptr(false)
	theme.Table.Header.Format = core.Ptr("t")

	options := print.PrintTableOptions{
		Theme:            theme,
		Output:           "table",
		Color:            true,
		AutoWrap:         true,
		OmitEmptyRows:    true,
		OmitEmptyColumns: false,
	}

	data := dao.TableOutput{
		Headers: []string{"project", "path"},
		Rows:    []dao.Row{},
	}

	for _, project := range projects {
		data.Rows = append(data.Rows, dao.Row{Columns: []string{project.Name, project.Path}})
	}

	fmt.Println("\nFollowing projects were added to mani.yaml")
	fmt.Println()
	print.PrintTable(data.Rows, options, data.Headers, []string{}, os.Stdout)
}

// orphanedProject is a git clone that is no longer a project or worktree of the
// configuration. A clone with local work is never removed: kept says why.
type orphanedProject struct {
	relPath string
	path    string
	kept    string
}

// RemoveOrphanedProjects lists the git clones that are left in the directories
// that hold the projects of the configuration, but are no longer projects or
// worktrees of it, and removes them after asking for confirmation. A clone with
// local work (changes, stashes, commits on no remote, linked worktrees) is
// listed but never removed, and nothing is removed without a terminal to ask on.
func RemoveOrphanedProjects(config *dao.Config) error {
	orphanedPaths, searched, err := findOrphanedProjects(config.Dir, config.ProjectList)
	if err != nil {
		return err
	}

	if !searched {
		fmt.Println("No project lives below the config directory: there are no orphaned project directories to look for.")
		return nil
	}

	if len(orphanedPaths) == 0 {
		fmt.Println("No orphaned project directories found.")
		return nil
	}

	orphans := make([]orphanedProject, len(orphanedPaths))
	var removable []orphanedProject
	for i, relPath := range orphanedPaths {
		path := filepath.Join(config.Dir, relPath)
		orphans[i] = orphanedProject{relPath: relPath, path: path, kept: localWork(path)}
		if orphans[i].kept == "" {
			removable = append(removable, orphans[i])
		}
	}

	fmt.Printf("\n%s Found %d orphaned project %s:\n\n",
		color.FgYellow.Sprint("⚠"), len(orphans), pluralizeDirectory(len(orphans)))
	for _, orphan := range orphans {
		if orphan.kept != "" {
			fmt.Printf("  %s %s (kept: %s)\n", color.FgYellow.Sprint("-"), orphan.relPath, orphan.kept)
		} else {
			fmt.Printf("  %s %s\n", color.FgRed.Sprint("✗"), orphan.relPath)
		}
	}

	fmt.Printf("\n%s These directories contain git repositories that are no longer defined in your mani.yaml configuration.\n",
		color.FgYellow.Sprint("⚠"))

	if len(removable) == 0 {
		fmt.Println("None of them is removed: they hold local work. Remove them by hand once it is saved.")
		return nil
	}

	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		fmt.Println("Skipping removal: confirming it needs an interactive terminal.")
		return nil
	}

	fmt.Printf("%s This action will permanently delete the %d %s marked with %s and all their contents.\n",
		color.FgRed.Sprint("!"), len(removable), pluralizeDirectory(len(removable)), color.FgRed.Sprint("✗"))
	fmt.Print("\nAre you sure you want to delete these directories? [y/N]: ")
	response, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("failed to read user input: %w", err)
	}

	response = strings.TrimSpace(strings.ToLower(response))
	if response != "y" && response != "yes" {
		fmt.Println("Operation cancelled.")
		return nil
	}

	fmt.Println("\nRemoving orphaned project directories...")
	for _, orphan := range removable {
		fmt.Printf("Removing %s... ", orphan.relPath)
		err = os.RemoveAll(orphan.path)
		if err != nil {
			fmt.Printf("%s (error: %s)\n", color.FgRed.Sprint("failed"), err)
			return fmt.Errorf("failed to remove directory %s: %w", orphan.path, err)
		}
		fmt.Printf("%s\n", color.FgGreen.Sprint("done"))
	}

	fmt.Printf("\n%s Successfully removed %d orphaned project %s.\n",
		color.FgGreen.Sprint("✓"), len(removable), pluralizeDirectory(len(removable)))

	return nil
}

// localWork says what in the clone at path would be lost by removing it, or ""
// when nothing would: linked worktrees, uncommitted or untracked changes,
// stashes, and commits that are on no remote. A clone that can't be checked is
// kept as well.
func localWork(path string) string {
	if entries, err := os.ReadDir(filepath.Join(path, ".git", "worktrees")); err == nil && len(entries) > 0 {
		return "it has linked worktrees"
	}

	checks := []struct {
		args   []string
		reason string
	}{
		{[]string{"status", "--porcelain"}, "it has uncommitted changes"},
		{[]string{"stash", "list"}, "it has stashes"},
		{[]string{"log", "--branches", "--not", "--remotes", "--oneline", "-1"}, "it has commits on no remote"},
	}
	for _, check := range checks {
		cmd := exec.Command("git", append([]string{"-C", path}, check.args...)...)
		output, err := cmd.Output()
		if err != nil {
			return "it can't be checked for local work"
		}
		if len(strings.TrimSpace(string(output))) > 0 {
			return check.reason
		}
	}

	return ""
}

// findOrphanedProjects returns the git clones, relative to configDir, that are
// in a directory below configDir holding a project or worktree of the
// configuration, and that neither are nor contain a project or worktree.
// searched is false when no project or worktree lives below configDir.
//
// Only the directories that hold a project are searched, so a repository cloned
// elsewhere (in a directory of notes, in another workspace) is never reported.
// Hidden directories, symlinks and directories with a .git file (worktrees and
// submodules, whose removal is left to git and to remove_orphaned_worktrees) are
// never reported.
//
// Paths are compared by their physical directory, and directories by file
// identity, so a project configured through a symlink, or with different letter
// case on case-insensitive file systems, is never mistaken for an orphan.
func findOrphanedProjects(configDir string, projects []dao.Project) ([]string, bool, error) {
	root, err := filepath.EvalSymlinks(configDir)
	if err != nil {
		return nil, false, fmt.Errorf("failed to read config directory: %w", err)
	}

	// The project and worktree directories below the config directory, the
	// directories between them and it, and the directories that hold them
	var kept []os.FileInfo
	var searchDirs []string
	var searchInfos []os.FileInfo
	keep := func(path string) {
		path = physicalPath(path)
		rel, err := filepath.Rel(root, path)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return // Not below the config directory
		}

		for dir := path; dir != root; dir = filepath.Dir(dir) {
			if info, err := os.Stat(dir); err == nil {
				kept = append(kept, info)
			}
		}

		parent := filepath.Dir(path)
		info, err := os.Stat(parent)
		if err != nil {
			return
		}
		for _, searched := range searchInfos {
			if os.SameFile(info, searched) {
				return
			}
		}
		searchDirs = append(searchDirs, parent)
		searchInfos = append(searchInfos, info)
	}

	for _, project := range projects {
		// The path of a project of the config is already absolute: resolving it
		// again would expand a $ in it
		projectPath := project.Path
		if !filepath.IsAbs(projectPath) {
			projectPath, err = core.GetAbsolutePath(configDir, project.Path, project.Name)
			if err != nil {
				return nil, false, err
			}
		}
		keep(projectPath)

		for _, wt := range project.WorktreeList {
			if filepath.IsAbs(wt.Path) {
				keep(wt.Path)
			} else {
				keep(filepath.Join(projectPath, wt.Path))
			}
		}
	}

	if len(searchDirs) == 0 {
		return nil, false, nil
	}

	isKept := func(info os.FileInfo) bool {
		for _, k := range kept {
			if os.SameFile(info, k) {
				return true
			}
		}
		return false
	}

	var orphanedPaths []string
	for _, dir := range searchDirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue // Skip directories we can't read rather than aborting the sync
		}

		for _, entry := range entries {
			if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
				continue
			}

			path := filepath.Join(dir, entry.Name())
			gitInfo, err := os.Lstat(filepath.Join(path, ".git"))
			if err != nil || !gitInfo.IsDir() {
				continue
			}

			info, err := entry.Info()
			if err != nil || isKept(info) {
				continue
			}

			relPath, err := filepath.Rel(root, path)
			if err != nil {
				return nil, false, err
			}
			orphanedPaths = append(orphanedPaths, relPath)
		}
	}
	slices.Sort(orphanedPaths)

	return orphanedPaths, true, nil
}

// physicalPath resolves the symlinks of path, which may not exist yet: those of
// its deepest existing directory, with the rest of path joined to it.
func physicalPath(path string) string {
	path = filepath.Clean(path)
	var tail []string
	for {
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			return filepath.Join(append([]string{resolved}, tail...)...)
		}
		parent := filepath.Dir(path)
		if parent == path {
			return filepath.Join(append([]string{path}, tail...)...)
		}
		tail = append([]string{filepath.Base(path)}, tail...)
		path = parent
	}
}

func pluralizeDirectory(count int) string {
	if count == 1 {
		return "directory"
	}
	return "directories"
}
