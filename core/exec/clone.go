package exec

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/alajmo/mani/core"
	"github.com/alajmo/mani/core/dao"
	"github.com/alajmo/mani/core/print"
	"github.com/gookit/color"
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

			// Skip the root project (it is the mani directory itself)
			if projectPath == config.Dir {
				continue
			}

			if !strings.HasPrefix(projectPath, config.Dir) {
				continue
			}

			if project.Path != "" {
				var relPath string
				relPath, err = filepath.Rel(config.Dir, projectPath)
				if err != nil {
					return err
				}
				// .gitignore always uses forward slashes, also on Windows
				gitignoreEntries = append(gitignoreEntries, filepath.ToSlash(relPath))
			} else {
				gitignoreEntries = append(gitignoreEntries, project.Name)
			}

			// Add worktrees to gitignore as well
			for _, wt := range project.WorktreeList {
				var wtAbsPath string
				if filepath.IsAbs(wt.Path) {
					wtAbsPath = filepath.Clean(wt.Path)
				} else {
					wtAbsPath = filepath.Join(projectPath, wt.Path)
				}

				// Worktree must be below mani config file to be added to gitignore
				if !strings.HasPrefix(wtAbsPath, config.Dir) {
					continue
				}

				wtRelPath, err := filepath.Rel(config.Dir, wtAbsPath)
				if err != nil {
					continue
				}
				gitignoreEntries = append(gitignoreEntries, filepath.ToSlash(wtRelPath))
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
