package dao

import (
	"bufio"
	"container/list"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/alajmo/mani/core"
)

type Project struct {
	Name         string   `yaml:"name"`
	Path         string   `yaml:"path"`
	Desc         string   `yaml:"desc"`
	URL          string   `yaml:"url"`
	Clone        string   `yaml:"clone"`
	Branch       string   `yaml:"branch"`
	SingleBranch *bool    `yaml:"single_branch"`
	Sync         *bool    `yaml:"sync"`
	Tags         []string `yaml:"tags"`
	EnvList      []string `yaml:"-"`
	RemoteList   []Remote `yaml:"-"`

	WorktreeList []Worktree `yaml:"-"`
	context      string
	contextLine  int
	RelPath      string

	// definedIn holds the config files that define the project: one, or
	// several whose definitions are combined
	definedIn []string
}

type Remote struct {
	Name string
	URL  string
}

type Worktree struct {
	Path   string `yaml:"path"`
	Branch string `yaml:"branch"`
}

func (p *Project) GetContext() string {
	return p.context
}

// DefinedIn returns the config files that define the project.
func (p *Project) DefinedIn() []string {
	return p.definedIn
}

// DefinedElsewhere returns the config files other than configPath that define
// the project: removing it from configPath leaves it a project.
func (p *Project) DefinedElsewhere(configPath string) []string {
	var others []string
	for _, file := range p.definedIn {
		if !samePath(file, configPath) {
			others = append(others, file)
		}
	}
	return others
}

// samePath reports whether two paths are of one file.
func samePath(a, b string) bool {
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	return errA == nil && errB == nil && absA == absB
}

func (p *Project) GetContextLine() int {
	return p.contextLine
}

func (p Project) IsSingleBranch() bool {
	return p.SingleBranch != nil && *p.SingleBranch
}

func (p Project) IsSync() bool {
	return p.Sync == nil || *p.Sync
}

func (p Project) GetValue(key string, _ int) string {
	switch strings.ToLower(key) {
	case "project":
		return p.Name
	case "path":
		return p.Path
	case "relpath":
		return p.RelPath
	case "desc", "description":
		return p.Desc
	case "url":
		return p.URL
	case "tag", "tags":
		return strings.Join(p.Tags, ", ")
	case "worktree", "worktrees":
		if len(p.WorktreeList) == 0 {
			return ""
		}
		entries := make([]string, len(p.WorktreeList))
		for i, wt := range p.WorktreeList {
			entries[i] = wt.Path + ":" + wt.Branch
		}
		return strings.Join(entries, ", ")
	default:
		return ""
	}
}

// GetFilteredProjects retrieves a filtered list of projects based on the provided ProjectFlags.
// It processes various filtering criteria and returns the matching projects.
//
// The function follows these steps:
// 1. If a target is specified, loads the target configuration, otherwise sets all to false
// 2. Merges any provided flag values with the target configuration
// 3. Applies all filtering criteria using FilterProjects
func (c Config) GetFilteredProjects(flags *core.ProjectFlags) ([]Project, error) {
	var err error
	var projects []Project

	target := &Target{}
	if flags.Target != "" {
		target, err = c.GetTarget(flags.Target)
		if err != nil {
			return []Project{}, err
		}
	}

	if len(flags.Projects) > 0 {
		target.Projects = flags.Projects
	}

	if len(flags.Paths) > 0 {
		target.Paths = flags.Paths
	}

	if len(flags.Tags) > 0 {
		target.Tags = flags.Tags
	}

	if flags.TagsExpr != "" {
		target.TagsExpr = flags.TagsExpr
	}

	if flags.Cwd {
		target.Cwd = flags.Cwd
	}

	if flags.All {
		target.All = flags.All
	}

	projects, err = c.FilterProjects(
		target.Cwd,
		target.All,
		target.Projects,
		target.Paths,
		target.Tags,
		target.TagsExpr,
	)
	if err != nil {
		return []Project{}, err
	}

	return projects, nil
}

// FilterProjects filters the project list based on various criteria. It supports filtering by:
// - All projects (allProjectsFlag)
// - Current working directory (cwdFlag)
// - Project names (projectsFlag)
// - Project paths (projectPathsFlag)
// - Project tags (tagsFlag)
// - Tag expressions (tagsExprFlag)
//
// Priority handling:
//   - If cwdFlag is true, the function immediately returns only the current working directory
//     project, ignoring all other filters.
//   - For all other combinations of filters, the function collects projects from each filter
//     into separate slices, then finds their intersection. If multiple
//     filters are specified, only projects that match ALL filters will be returned.
func (c Config) FilterProjects(
	cwdFlag bool,
	allProjectsFlag bool,
	projectsFlag []string,
	projectPathsFlag []string,
	tagsFlag []string,
	tagsExprFlag string,
) ([]Project, error) {
	var finalProjects []Project

	var err error
	var inputProjects [][]Project

	if cwdFlag {
		var cwdProjects []Project
		cwdProject, err := c.GetCwdProject()
		cwdProjects = append(cwdProjects, cwdProject)
		if err != nil {
			return []Project{}, err
		}

		return cwdProjects, nil
	}

	if allProjectsFlag {
		inputProjects = append(inputProjects, c.ProjectList)
	}

	if len(projectsFlag) > 0 {
		var projects []Project
		projects, err = c.GetProjectsByName(projectsFlag)
		if err != nil {
			return []Project{}, err
		}
		inputProjects = append(inputProjects, projects)
	}

	if len(projectPathsFlag) > 0 {
		var projectPaths []Project
		projectPaths, err = c.GetProjectsByPath(projectPathsFlag)
		if err != nil {
			return []Project{}, err
		}
		inputProjects = append(inputProjects, projectPaths)
	}

	if len(tagsFlag) > 0 {
		var tagProjects []Project
		tagProjects, err = c.GetProjectsByTags(tagsFlag)
		if err != nil {
			return []Project{}, err
		}
		inputProjects = append(inputProjects, tagProjects)
	}

	if tagsExprFlag != "" {
		var tagExprProjects []Project
		tagExprProjects, err = c.GetProjectsByTagsExpr(tagsExprFlag)
		if err != nil {
			return []Project{}, err
		}
		inputProjects = append(inputProjects, tagExprProjects)
	}

	finalProjects = c.GetIntersectProjects(inputProjects...)

	return finalProjects, nil
}

func (c Config) GetProject(name string) (*Project, error) {
	for _, project := range c.ProjectList {
		if name == project.Name {
			return &project, nil
		}
	}

	return nil, &core.ProjectNotFound{Name: []string{name}}
}

func (c Config) GetProjectsByName(projectNames []string) ([]Project, error) {
	var matchedProjects []Project

	foundProjectNames := make(map[string]bool)
	for _, p := range projectNames {
		foundProjectNames[p] = false
	}

	for _, v := range projectNames {
		for _, p := range c.ProjectList {
			if v == p.Name {
				foundProjectNames[p.Name] = true
				matchedProjects = append(matchedProjects, p)
			}
		}
	}

	nonExistingProjects := []string{}
	for k, v := range foundProjectNames {
		if !v {
			nonExistingProjects = append(nonExistingProjects, k)
		}
	}

	if len(nonExistingProjects) > 0 {
		return []Project{}, &core.ProjectNotFound{Name: nonExistingProjects}
	}

	return matchedProjects, nil
}

// GetProjectsByPath Projects must have all dirs to match.
// If user provides a path which does not exist, then return error containing
// all the paths it didn't find.
// A path with a '*' is a glob pattern, matched against the path of a project
// relative to the config, a directory at a time:
// - '*' matches any sequence of non-separator characters, '?' one of them
// - '[...]' matches a character of a class, and '\' escapes a character
// - '**', as a whole directory, matches any number of directories
//
// A path without one matches a project whose path holds it.
func (c Config) GetProjectsByPath(dirs []string) ([]Project, error) {
	if len(dirs) == 0 {
		return c.ProjectList, nil
	}

	for _, dir := range dirs {
		if err := checkPathPattern(dir); err != nil {
			return []Project{}, err
		}
	}

	foundDirs := make(map[string]bool)
	for _, dir := range dirs {
		foundDirs[dir] = false
	}

	projects := []Project{}
	for _, project := range c.ProjectList {
		// Variable use to check that all dirs are matched
		var numMatched = 0
		for _, dir := range dirs {
			if matchProjectPath(dir, project.RelPath) {
				foundDirs[dir] = true
				numMatched++
			}
		}

		if numMatched == len(dirs) {
			projects = append(projects, project)
		}
	}

	// In the order they're given
	nonExistingDirs := []string{}
	for _, dir := range dirs {
		if !foundDirs[dir] && !slices.Contains(nonExistingDirs, dir) {
			nonExistingDirs = append(nonExistingDirs, dir)
		}
	}

	if len(nonExistingDirs) > 0 {
		return []Project{}, &core.DirNotFound{Dirs: nonExistingDirs}
	}

	return projects, nil
}

// checkPathPattern returns an error for a glob pattern that is malformed, such
// as one with a class that isn't closed ([a-).
func checkPathPattern(pattern string) error {
	if !strings.Contains(pattern, "*") {
		return nil
	}
	for _, segment := range strings.Split(filepath.ToSlash(pattern), "/") {
		if _, err := path.Match(segment, ""); err != nil {
			return &core.PathPatternInvalid{Pattern: pattern}
		}
	}
	return nil
}

// matchProjectPath reports whether the path of a project relative to the
// config matches pattern, see GetProjectsByPath.
func matchProjectPath(pattern string, relPath string) bool {
	// On Windows, `\` is a separator, as in the path of a project
	pattern, relPath = filepath.ToSlash(pattern), filepath.ToSlash(relPath)
	if strings.Contains(pattern, "*") && matchSegments(strings.Split(pattern, "/"), strings.Split(relPath, "/")) {
		return true
	}
	return strings.Contains(relPath, pattern)
}

// matchSegments reports whether the directories of a path match those of a
// glob pattern: `**` matches any number of them, and another pattern one.
func matchSegments(pattern []string, segments []string) bool {
	for len(pattern) > 0 {
		if pattern[0] == "**" {
			for i := 0; i <= len(segments); i++ {
				if matchSegments(pattern[1:], segments[i:]) {
					return true
				}
			}
			return false
		}
		if len(segments) == 0 {
			return false
		}
		if ok, err := path.Match(pattern[0], segments[0]); err != nil || !ok {
			return false
		}
		pattern, segments = pattern[1:], segments[1:]
	}
	return len(segments) == 0
}

// GetProjectsByTags Projects must have all tags to match. For instance, if --tags frontend,backend
// is passed, then a project must have both tags.
// We only return error if the flags provided do not exist in the mani config.
func (c Config) GetProjectsByTags(tags []string) ([]Project, error) {
	if len(tags) == 0 {
		return c.ProjectList, nil
	}

	foundTags := make(map[string]bool)
	for _, tag := range tags {
		foundTags[tag] = false
	}

	// Find projects matching the flag
	var projects []Project
	for _, project := range c.ProjectList {
		// Variable use to check that all tags are matched
		var numMatched = 0
		for _, tag := range tags {
			for _, projectTag := range project.Tags {
				if projectTag == tag {
					foundTags[tag] = true
					numMatched = numMatched + 1
				}
			}
		}

		if numMatched == len(tags) {
			projects = append(projects, project)
		}
	}

	nonExistingTags := []string{}
	for k, v := range foundTags {
		if !v {
			nonExistingTags = append(nonExistingTags, k)
		}
	}

	if len(nonExistingTags) > 0 {
		return []Project{}, &core.TagNotFound{Tags: nonExistingTags}
	}

	return projects, nil
}

// GetProjectsByTagsExpr Projects must have all tags to match. For instance, if --tags frontend,backend
// is passed, then a project must have both tags.
// We only return error if the tags provided do not exist.
func (c Config) GetProjectsByTagsExpr(tagsExpr string) ([]Project, error) {
	if tagsExpr == "" {
		return c.ProjectList, nil
	}

	var projects []Project
	for _, project := range c.ProjectList {
		matches, err := evaluateExpression(&project, tagsExpr)
		if err != nil {
			return c.ProjectList, &core.TagExprInvalid{Expression: err.Error()}
		}
		if matches {
			projects = append(projects, project)
		}
	}

	return projects, nil
}

func (c Config) GetCwdProject() (Project, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return Project{}, err
	}

	var project Project
	parts := strings.Split(cwd, string(os.PathSeparator))

out:
	for i := len(parts) - 1; i >= 0; i-- {
		p := strings.Join(parts[0:i+1], string(os.PathSeparator))

		for _, pro := range c.ProjectList {
			if p == pro.Path {
				project = pro
				break out
			}
		}
	}

	return project, nil
}

/**
 * GetProjectPaths For each project path, get all the enumerations of dirnames.
 * Example:
 * Input:
 *   - /frontend/tools/project-a
 *   - /frontend/tools/project-b
 *   - /frontend/tools/node/project-c
 *   - /backend/project-d
 * Output:
 *   - /frontend
 *   - /frontend/tools
 *   - /frontend/tools/node
 *   - /backend
 */
func (c Config) GetProjectPaths() []string {
	dirs := []string{}
	for _, project := range c.ProjectList {
		// Ignore projects outside of mani.yaml directory
		if strings.Contains(project.Path, c.Dir) {
			ps := strings.Split(filepath.Dir(project.RelPath), string(os.PathSeparator))
			for i := 1; i <= len(ps); i++ {
				p := filepath.Join(ps[0:i]...)

				if p != "." && !slices.Contains(dirs, p) {
					dirs = append(dirs, p)
				}
			}
		}
	}

	return dirs
}

// GetProjectNameAndDesc returns the shell completions of the project names,
// with their descriptions
func (c Config) GetProjectNameAndDesc() []string {
	return c.GetProjectNameAndDescWhere(nil)
}

// GetProjectNameAndDescWhere is GetProjectNameAndDesc for the projects that keep
// returns true for, or all of them when keep is nil.
func (c Config) GetProjectNameAndDescWhere(keep func(Project) bool) []string {
	names := []string{}
	for _, project := range c.ProjectList {
		if keep == nil || keep(project) {
			names = append(names, completionWithDesc(project.Name, project.Desc))
		}
	}

	return names
}

func (c Config) GetProjectUrls() []string {
	urls := []string{}
	for _, project := range c.ProjectList {
		if project.URL != "" {
			urls = append(urls, project.URL)
		}
	}

	return urls
}

func (c Config) GetProjectsTree(dirs []string, tags []string) ([]TreeNode, error) {
	dirProjects, err := c.GetProjectsByPath(dirs)
	if err != nil {
		return []TreeNode{}, err
	}

	tagProjects, err := c.GetProjectsByTags(tags)
	if err != nil {
		return []TreeNode{}, err
	}

	projects := c.GetIntersectProjects(dirProjects, tagProjects)

	var projectPaths = []TNode{}
	for _, p := range projects {
		node := TNode{Name: p.Name, Path: p.RelPath}
		projectPaths = append(projectPaths, node)
	}

	var tree []TreeNode
	for i := range projectPaths {
		tree = AddToTree(tree, projectPaths[i])
	}

	return tree, nil
}

// IsGitWorktree checks if the given path is a linked git worktree (not the
// main one).
//
// A worktree's .git is a FILE (not directory) containing:
// "gitdir: /path/to/main-repo/.git/worktrees/worktree-name"
func IsGitWorktree(path string) (bool, error) {
	gitPath := filepath.Join(path, ".git")
	info, err := os.Stat(gitPath)
	if err != nil {
		return false, err
	}

	// If .git is a directory, it's a regular git repo (or the main worktree)
	if info.IsDir() {
		return false, nil
	}

	// .git is a file - read its content
	content, err := os.ReadFile(gitPath)
	if err != nil {
		return false, err
	}

	// Parse "gitdir: <path>"
	contentStr := strings.TrimSpace(string(content))
	gitDir, found := strings.CutPrefix(contentStr, "gitdir: ")
	if !found {
		return false, nil
	}

	// Make gitDir absolute if it's relative
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(path, gitDir)
		gitDir = filepath.Clean(gitDir)
	}

	// The git dir of a linked worktree is <git dir>/worktrees/<name>, of a repo
	// (.git) or of a bare repo (repo.git), and has a commondir file that
	// points to the git dir of that repo. The name of the directory doesn't
	// tell: the git dir of a repo may be anywhere (git init
	// --separate-git-dir), in a directory named worktrees as well. A
	// submodule's is <git dir>/modules/<name>, without a commondir.
	if _, err := os.Stat(filepath.Join(gitDir, "commondir")); err == nil {
		return true, nil
	}
	// A worktree of a repo that is moved or removed: its git dir is gone, and
	// git can't use it
	if _, err := os.Stat(gitDir); errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}

	return false, nil
}

// IsGitSubmodule reports whether the repository at path is a submodule of
// another repository, which manages it. The .git of a submodule is a file.
func IsGitSubmodule(path string) bool {
	if info, err := os.Stat(filepath.Join(path, ".git")); err != nil || info.IsDir() {
		return false
	}
	out, err := exec.Command("git", "-C", path, "rev-parse", "--show-superproject-working-tree").Output()
	return err == nil && strings.TrimSpace(string(out)) != ""
}

func FindVCSystems(rootPath string) ([]Project, error) {
	projects := []Project{}

	// A walk doesn't follow a symlink, the root included: a workspace that
	// is reached through one (~/work, a link to /data/work) is walked where
	// it is. The paths are relative to it, as they are to the link.
	if resolved, err := filepath.EvalSymlinks(rootPath); err == nil {
		rootPath = resolved
	}

	err := filepath.Walk(rootPath, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			// A directory that can't be read (a volume of a container, for
			// instance) is skipped. It can't be looked into, and it shouldn't
			// keep the repositories next to it from being found.
			if path != rootPath && errors.Is(err, fs.ErrPermission) {
				if info != nil && info.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			return err
		}

		// Is file
		if !info.IsDir() {
			return nil
		}

		if path == rootPath {
			return nil
		}

		// Is Directory and Has a Git Dir inside, add to projects and SkipDir
		gitDir := filepath.Join(path, ".git")
		if _, err := os.Stat(gitDir); err == nil {
			name := filepath.Base(path)
			relPath, _ := filepath.Rel(rootPath, path)

			// Check if this is a worktree (skip worktrees, they belong to parent).
			// A worktree of a bare repo is skipped as well: a bare repo is not
			// a project.
			isWorktree, _ := IsGitWorktree(path)
			if isWorktree {
				return filepath.SkipDir
			}
			// A submodule belongs to the repo that it is a submodule of
			if IsGitSubmodule(path) {
				return filepath.SkipDir
			}

			// This is a regular repository
			var project Project
			url, rErr := core.GetRemoteURL(path)
			if rErr != nil {
				project = Project{Name: name, Path: relPath}
			} else {
				project = Project{Name: name, Path: relPath, URL: url}
			}

			// Get worktrees using git worktree list (skip detached HEAD worktrees)
			worktrees, _ := core.GetWorktreeList(path)
			for wtPath, branch := range worktrees {
				if branch == "" {
					continue
				}
				// Convert absolute path to relative path from project
				wtRelPath, _ := filepath.Rel(path, wtPath)
				project.WorktreeList = append(project.WorktreeList, Worktree{
					Path:   wtRelPath,
					Branch: branch,
				})
			}

			projects = append(projects, project)
			return filepath.SkipDir
		}

		return nil
	})

	if err != nil {
		return projects, err
	}

	return projects, nil
}

// GitignoreEntry returns the .gitignore pattern for a path relative to the
// directory of the config. A pattern without a slash matches at any depth, so
// one that is a single name is anchored to that directory with a leading slash
func GitignoreEntry(relPath string) string {
	entry := filepath.ToSlash(relPath)
	if !strings.Contains(entry, "/") {
		entry = "/" + entry
	}
	return entry
}

func UpdateProjectsToGitignore(projectNames []string, gitignoreFilename string) (err error) {
	l := list.New()
	gitignoreFile, err := os.OpenFile(gitignoreFilename, os.O_RDWR, 0644)
	if err != nil {
		return &core.FailedToOpenFile{Name: gitignoreFilename}
	}
	defer func() {
		closeErr := gitignoreFile.Close()
		if err == nil {
			err = closeErr
		}
	}()

	scanner := bufio.NewScanner(gitignoreFile)
	for scanner.Scan() {
		line := scanner.Text()
		l.PushBack(line)
	}

	const maniComment = "# mani #"

	// The block is between two markers: the first opens it, the next closes it
	var beginElement *list.Element
	var endElement *list.Element
	for e := l.Front(); e != nil; e = e.Next() {
		if e.Value != maniComment {
			continue
		}

		if beginElement == nil {
			beginElement = e
			continue
		}

		endElement = e
		break
	}

	switch {
	case beginElement == nil:
		// No block: add one at the end
		l.PushBack(maniComment)
		beginElement = l.Back()
		l.PushBack(maniComment)
	case endElement == nil:
		// A marker that is never closed: the lines after it are not known to be
		// mani's, so they are kept, below the block that is closed right after it
		l.InsertAfter(maniComment, beginElement)
	default:
		// Remove all projects inside # mani #
		for e := beginElement.Next(); e != endElement; {
			next := e.Next()
			l.Remove(e)
			e = next
		}
	}

	// Insert projects within # mani # section, in the order of mani.yaml: each
	// entry goes after the one before it, not after the opening marker (#158)
	for _, projectName := range projectNames {
		beginElement = l.InsertAfter(projectName, beginElement)
	}

	err = gitignoreFile.Truncate(0)
	if err != nil {
		return err
	}

	_, err = gitignoreFile.Seek(0, 0)
	if err != nil {
		return err
	}

	// Write to gitignore file
	for e := l.Front(); e != nil; e = e.Next() {
		str := fmt.Sprint(e.Value)
		_, err = gitignoreFile.WriteString(str)
		if err != nil {
			return err
		}

		_, err = gitignoreFile.WriteString("\n")
		if err != nil {
			return err
		}
	}

	return nil
}

func (c Config) GetIntersectProjects(ps ...[]Project) []Project {
	counts := make(map[string]int, len(c.ProjectList))
	for _, projects := range ps {
		for _, project := range projects {
			counts[project.Name] += 1
		}
	}

	var projects []Project
	for _, p := range c.ProjectList {
		if counts[p.Name] == len(ps) && len(ps) > 0 {
			projects = append(projects, p)
		}
	}

	return projects
}

// TREE

type TNode struct {
	Name string
	Path string
}

type TreeNode struct {
	Path        string
	ProjectName string
	Children    []TreeNode
}

// AddToTree recursively builds a tree structure from path components
// root: The current level of tree nodes
// node: Node containing path and name information to be added
func AddToTree(root []TreeNode, node TNode) []TreeNode {
	// Return if path is empty or starts with separator
	items := strings.Split(node.Path, string(os.PathSeparator))
	if len(items) == 0 || items[0] == "" {
		return root
	}

	if len(items) > 0 {
		var i int
		// Search for existing node with same path at current level
		for i = 0; i < len(root); i++ {
			if root[i].Path == items[0] { // already in tree
				break
			}
		}

		// If node doesn't exist at current level, create new node
		if i == len(root) {
			root = append(root, TreeNode{
				Path:        items[0],
				ProjectName: "",
				Children:    []TreeNode{},
			})
		}

		// If this is the last component in the path (leaf node/file)
		if len(items) == 1 {
			root[i].ProjectName = node.Name // Set name for projects only
		} else {
			root[i].ProjectName = ""
			str := strings.Join(items[1:], string(os.PathSeparator))
			n := TNode{Name: node.Name, Path: str}
			root[i].Children = AddToTree(root[i].Children, n)
		}
	}

	return root
}
