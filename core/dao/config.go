package dao

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"unicode"

	"github.com/alajmo/mani/core"
	"github.com/alajmo/mani/core/sources"
	"github.com/gookit/color"
	"gopkg.in/yaml.v3"
)

var (
	DEFAULT_SHELL         = "bash -c"
	DEFAULT_SHELL_PROGRAM = "bash"
	ACCEPTABLE_FILE_NAMES = []string{"mani.yaml", "mani.yml", ".mani.yaml", ".mani.yml"}

	DEFAULT_THEME = Theme{
		Name:   "default",
		Stream: DefaultStream,
		Table:  DefaultTable,
		Tree:   DefaultTree,
		TUI:    DefaultTUI,
		Block:  DefaultBlock,
		Color:  core.Ptr(true),
	}

	DEFAULT_TARGET = Target{
		Name: "default",

		All: false,
		Cwd: false,

		Projects: []string{},
		Paths:    []string{},
		Tags:     []string{},

		TagsExpr: "",
	}

	DEFAULT_SPEC = Spec{
		Name:   "default",
		Output: "stream",

		Parallel: false,
		Forks:    4,

		IgnoreErrors:      false,
		IgnoreNonExisting: false,

		OmitEmptyRows:    false,
		OmitEmptyColumns: false,

		ClearOutput: true,
	}
)

type Config struct {
	// Internal
	EnvList        []string  `yaml:"-"`
	ImportData     []Import  `yaml:"-"`
	ThemeList      []Theme   `yaml:"-"`
	SpecList       []Spec    `yaml:"-"`
	TargetList     []Target  `yaml:"-"`
	ProjectList    []Project `yaml:"-"`
	TaskList       []Task    `yaml:"-"`
	Path           string    `yaml:"-"`
	Dir            string    `yaml:"-"`
	UserConfigFile *string   `yaml:"-"`
	ConfigPaths    []string  `yaml:"-"`
	Color          bool      `yaml:"-"`

	Shell                   string `yaml:"shell"`
	ProjectDir              string `yaml:"project_dir"`
	SyncRemotes             *bool  `yaml:"sync_remotes"`
	SyncGitignore           *bool  `yaml:"sync_gitignore"`
	RemoveOrphaned          *bool  `yaml:"remove_orphaned"`
	RemoveOrphanedWorktrees *bool  `yaml:"remove_orphaned_worktrees"`
	ReloadTUI               *bool  `yaml:"reload_tui_on_change"`

	// Intermediate
	Env      yaml.Node `yaml:"env"`
	Import   yaml.Node `yaml:"import"`
	Themes   yaml.Node `yaml:"themes"`
	Specs    yaml.Node `yaml:"specs"`
	Targets  yaml.Node `yaml:"targets"`
	Projects yaml.Node `yaml:"projects"`
	Tasks    yaml.Node `yaml:"tasks"`
}

func (c *Config) GetContext() string {
	return c.Path
}

func (c *Config) GetContextLine() int {
	return -1
}

// Returns the config env list as a string splice in the form [key=value, key1=$(echo 123)]
func (c Config) GetEnvList() []string {
	var envs []string
	count := len(c.Env.Content)
	for i := 0; i < count; i += 2 {
		env := fmt.Sprintf("%v=%v", c.Env.Content[i].Value, c.Env.Content[i+1].Value)
		envs = append(envs, env)
	}

	return envs
}

// getUserConfigFile returns the user config: the one of the flag, which must
// exist, of MANI_USER_CONFIG, or the default one when it exists.
//
// The path of the flag is relative to the current directory, as a path given
// on the command line is, and a `~` at its start is the home directory, also
// when it's quoted. It's returned absolute, as it is read from wherever the
// config is.
func getUserConfigFile(userConfigPath string) (*string, error) {
	// Flag
	if userConfigPath != "" {
		resolved, err := filepath.Abs(expandHome(userConfigPath))
		if err != nil {
			return nil, err
		}
		if _, err := os.Stat(resolved); err != nil {
			return nil, &core.UserConfigNotFound{Path: userConfigPath}
		}
		return &resolved, nil
	}

	// Env
	val, present := os.LookupEnv("MANI_USER_CONFIG")
	if present {
		return &val, nil
	}

	// Default
	defaultUserConfigDir, _ := os.UserConfigDir()
	defaultUserConfigPath := filepath.Join(defaultUserConfigDir, "mani", "config.yaml")
	if _, err := os.Stat(defaultUserConfigPath); err == nil {
		return &defaultUserConfigPath, nil
	}

	return nil, nil
}

// expandHome returns path with a `~` at its start replaced by the home
// directory, as a shell does with one that isn't quoted. Variables are not
// expanded: a path given on the command line has been expanded by the shell
// already, and a `$` in it is a character of the path.
func expandHome(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") && !strings.HasPrefix(path, "~"+string(filepath.Separator)) {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return filepath.Join(home, path[1:])
}

// checkDocumentMarkers returns an error for a YAML document marker (`---` or
// `...`) in a config. A mani config is one YAML document, written without them:
// what follows a second marker is ignored when the config is read, and is not
// where an edit of the config expects it.
//
// A marker is a line that starts with one, followed by nothing, a space or a
// tab. It can't be part of a value: YAML takes such a line for a marker wherever
// it is.
func checkDocumentMarkers(dat []byte) error {
	// Before the byte order mark that some editors write at the start of a
	// file
	dat = bytes.TrimPrefix(dat, utf8BOM)
	for i, line := range strings.Split(string(dat), "\n") {
		line = strings.TrimSuffix(line, "\r")
		for _, marker := range []string{"---", "..."} {
			if rest, ok := strings.CutPrefix(line, marker); ok && (rest == "" || rest[0] == ' ' || rest[0] == '\t') {
				return fmt.Errorf("line %d: a mani config can't have the YAML document marker `%s`: remove the line", i+1, marker)
			}
		}
	}
	return nil
}

// Function to read Mani configs.
func ReadConfig(configFilepath string, userConfigPath string, colorFlag bool) (Config, error) {
	color := CheckUserColor(colorFlag)
	var configPath string

	userConfigFile, err := getUserConfigFile(userConfigPath)
	if err != nil {
		return Config{}, err
	}

	// Try to find config file in current directory and all parents
	if configFilepath != "" {
		filename, err := filepath.Abs(expandHome(configFilepath))
		if err != nil {
			return Config{}, err
		}

		configPath = filename
	} else {
		wd, err := os.Getwd()
		if err != nil {
			return Config{}, err
		}

		// Check first cwd and all parent directories, then if not found,
		// check if env variable MANI_CONFIG is set, and if not found
		// return no config found
		filename, err := core.FindFileInParentDirs(wd, ACCEPTABLE_FILE_NAMES)
		if err != nil {
			val, present := os.LookupEnv("MANI_CONFIG")
			if present {
				filename = val
			} else {
				return Config{}, err
			}
		}

		filename, err = core.ResolveTildePath(filename)
		if err != nil {
			return Config{}, err
		}

		filename, err = filepath.Abs(filename)
		if err != nil {
			return Config{}, err
		}

		configPath = filename
	}

	dat, err := os.ReadFile(configPath)
	if err != nil {
		return Config{}, err
	}

	// Found config, now try to read it
	var config Config

	config.Path = configPath
	config.Dir = filepath.Dir(configPath)
	config.UserConfigFile = userConfigFile
	config.Color = color

	err = checkDocumentMarkers(dat)
	if err == nil {
		err = yaml.Unmarshal(dat, &config)
	}
	if err == nil {
		err = checkEnv(config.Env)
	}
	if err != nil {
		re := ResourceErrors[Config]{Resource: &config, Errors: []error{err}}
		return config, FormatErrors(re.Resource, re.Errors)
	}

	// Set default shell command
	if config.Shell == "" {
		config.Shell = DEFAULT_SHELL
	} else {
		config.Shell = core.FormatShell(config.Shell)
	}

	// Set Sync Gitignore
	if config.SyncGitignore == nil {
		config.SyncGitignore = core.Ptr(true)
	}

	// Set Reload TUI
	if config.ReloadTUI == nil {
		config.ReloadTUI = core.Ptr(false)
	}

	// Set Sync Remote
	if config.SyncRemotes == nil {
		config.SyncRemotes = core.Ptr(false)
	}

	// Set Remove Orphan Worktrees
	if config.RemoveOrphanedWorktrees == nil {
		config.RemoveOrphanedWorktrees = core.Ptr(false)
	}

	// Set Remove Orphaned
	if config.RemoveOrphaned == nil {
		config.RemoveOrphaned = core.Ptr(false)
	}

	configResources, err := config.importConfigs()
	if err != nil {
		return config, err
	}

	config.TaskList = configResources.Tasks
	// Stage 3: resolve paths and defaults after project definitions are merged.
	config.ProjectList, configResources.ProjectErrors = resolveProjects(configResources.Projects, config.Dir)
	if err := concatErrors(configResources, &[]NodeLink{}); err != nil {
		return config, err
	}
	config.ThemeList = configResources.Themes
	config.SpecList = configResources.Specs
	config.TargetList = configResources.Targets
	config.EnvList = configResources.Envs

	config.CheckConfigNoColor()

	config.ConfigPaths = configResources.configFiles

	// Set default theme if it's not set already
	_, err = config.GetTheme(DEFAULT_THEME.Name)
	if err != nil {
		config.ThemeList = append(config.ThemeList, DEFAULT_THEME)
	}

	// Set default spec if it's not set already
	_, err = config.GetSpec(DEFAULT_SPEC.Name)
	if err != nil {
		config.SpecList = append(config.SpecList, DEFAULT_SPEC)
	}

	// Set default target if it's not set already
	_, err = config.GetTarget(DEFAULT_TARGET.Name)
	if err != nil {
		config.TargetList = append(config.TargetList, DEFAULT_TARGET)
	}

	// Parse all tasks
	taskErrors := make([]ResourceErrors[Task], len(configResources.Tasks))
	for i := range configResources.Tasks {
		taskErrors[i].Resource = &configResources.Tasks[i]
		configResources.Tasks[i].ParseTask(config, &taskErrors[i])
	}

	var configErr = ""
	for _, taskError := range taskErrors {
		if len(taskError.Errors) > 0 {
			configErr = fmt.Sprintf("%s%s", configErr, FormatErrors(taskError.Resource, taskError.Errors))
		}
	}

	// The projects that the targets and the tasks name exist: they would
	// fail when they run. Not those of the user config, which every
	// workspace imports, and which may name the projects of another one.
	for i := range config.TargetList {
		target := &config.TargetList[i]
		if configResources.userConfigs[target.context] {
			continue
		}
		if missing := config.missingProjects(target.Projects); len(missing) > 0 {
			configErr = fmt.Sprintf("%s%s", configErr, FormatErrors(target, []error{&core.ProjectNotFound{Name: missing}}))
		}
	}
	for i := range configResources.Tasks {
		task := &configResources.Tasks[i]
		// A task that names a target is that target's
		if len(task.Target.Content) == 0 || configResources.userConfigs[task.context] {
			continue
		}
		if missing := config.missingProjects(task.TargetData.Projects); len(missing) > 0 {
			configErr = fmt.Sprintf("%s%s", configErr, FormatErrors(task, []error{&core.ProjectNotFound{Name: missing}}))
		}
	}

	if configErr != "" {
		return config, &core.ConfigErr{Msg: configErr}
	}

	configResources.ProjectErrors = evaluateProjectEnv(config.ProjectList, configResources.Projects)
	if err := concatErrors(configResources, &[]NodeLink{}); err != nil {
		return config, err
	}

	return config, nil
}

// Open mani config in editor
func (c Config) EditConfig() error {
	return openEditor(c.Path, -1)
}

func openEditor(path string, lineNr int) error {
	editor := os.Getenv("EDITOR")
	var args []string

	if lineNr > 0 {
		switch editor {
		case "nvim":
			args = []string{fmt.Sprintf("+%v", lineNr), path}
		case "vim":
			args = []string{fmt.Sprintf("+%v", lineNr), path}
		case "vi":
			args = []string{fmt.Sprintf("+%v", lineNr), path}
		case "emacs":
			args = []string{fmt.Sprintf("+%v", lineNr), path}
		case "nano":
			args = []string{fmt.Sprintf("+%v", lineNr), path}
		case "code": // visual studio code
			args = []string{"--goto", fmt.Sprintf("%s:%v", path, lineNr)}
		case "idea": // Intellij
			args = []string{"--line", fmt.Sprintf("%v", lineNr), path}
		case "subl": // Sublime
			args = []string{fmt.Sprintf("%s:%v", path, lineNr)}
		case "atom":
			args = []string{fmt.Sprintf("%s:%v", path, lineNr)}
		case "notepad-plus-plus":
			args = []string{"-n", fmt.Sprintf("%v", lineNr), path}
		default:
			args = []string{path}
		}
	} else {
		args = []string{path}
	}

	cmd := exec.Command(editor, args...)
	cmd.Env = os.Environ()
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	err := cmd.Run()
	if err != nil {
		return err
	}

	return nil
}

// Open mani config in editor and optionally go to line matching the task name
func (c Config) EditTask(name string) error {
	configPath := c.Path
	if name != "" {
		task, err := c.GetTask(name)
		if err != nil {
			return err
		}
		configPath = task.context
	}

	dat, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}

	type ConfigTmp struct {
		Tasks yaml.Node
	}

	var configTmp ConfigTmp
	err = yaml.Unmarshal([]byte(dat), &configTmp)
	if err != nil {
		return err
	}

	lineNr := 0
	if name == "" {
		lineNr = configTmp.Tasks.Line - 1
	} else {
		for _, task := range configTmp.Tasks.Content {
			if task.Value == name {
				lineNr = task.Line
				break
			}
		}
	}

	return openEditor(configPath, lineNr)
}

// Open mani config in editor and optionally go to line matching the project name
func (c Config) EditProject(name string) error {
	configPath := c.Path
	if name != "" {
		project, err := c.GetProject(name)
		if err != nil {
			return err
		}
		configPath = project.context
	}

	dat, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}

	type ConfigTmp struct {
		Projects yaml.Node
	}

	var configTmp ConfigTmp
	err = yaml.Unmarshal([]byte(dat), &configTmp)
	if err != nil {
		return err
	}

	lineNr := 0
	if name == "" {
		lineNr = configTmp.Projects.Line - 1
	} else {
		for _, project := range configTmp.Projects.Content {
			if project.Value == name {
				lineNr = project.Line
				break
			}
		}
	}

	return openEditor(configPath, lineNr)
}

// yamlQuote returns a YAML-safe representation of a scalar string, on a single
// line since it's written after a key that is on a line of its own.
// We use yaml.Marshal so anything with special characters (colons, leading
// hyphens, quotes) is properly escaped.
//
// yaml.Marshal escapes the characters that it takes for not printable, an
// emoji among them (\U0001F680), which YAML writes as they are. Whether s is
// quoted is decided with those characters taken for a letter, and they are
// written as they are.
func yamlQuote(s string) string {
	probe := strings.Map(func(r rune) rune {
		if r > unicode.MaxASCII && unicode.IsPrint(r) {
			return 'x'
		}
		return r
	}, s)
	out, err := yaml.Marshal(probe)
	if quoted := strings.TrimRight(string(out), "\n"); err == nil && !strings.Contains(quoted, "\n") {
		switch {
		case quoted == probe:
			// Plain, with the characters that it has
			return s
		case probe == s && !strings.Contains(quoted, `\`):
			return quoted
		}
	}

	// A string with newlines is marshaled as a block scalar, which spans
	// several lines and has to be indented relative to its key. A double
	// quoted scalar holds the same string on one line. Go's quoting only uses
	// escapes that YAML has as well, and keeps what can be printed.
	return strconv.Quote(s)
}

// yamlQuoteFlow is yamlQuote for a scalar inside a flow collection ([a, b]),
// where a plain scalar can't hold the characters that delimit the collection,
// nor a `?`, which starts a mapping key there ([?x] is a list with a mapping).
func yamlQuoteFlow(s string) string {
	quoted := yamlQuote(s)
	if quoted == s && strings.ContainsAny(s, ",[]{}?") {
		return strconv.Quote(s)
	}
	return quoted
}

// initProjectItem is a project as `mani init` writes it, under `projects:`.
func initProjectItem(p Project) string {
	txt := yamlQuote(p.Name) + ":"

	if p.Name != p.Path && p.Path != "" {
		txt += "\n    path: " + yamlQuote(p.Path)
	}
	if p.URL != "" {
		txt += "\n    url: " + yamlQuote(p.URL)
	}
	if p.Desc != "" {
		txt += "\n    desc: " + yamlQuote(p.Desc)
	}
	if p.Clone != "" {
		txt += "\n    clone: " + yamlQuote(p.Clone)
	}
	if len(p.Tags) > 0 {
		txt += "\n    tags:"
		for _, tag := range p.Tags {
			txt += "\n      - " + yamlQuote(tag)
		}
	}
	if len(p.WorktreeList) > 0 {
		txt += "\n    worktrees:"
		for _, wt := range p.WorktreeList {
			txt += "\n      - path: " + yamlQuote(wt.Path)
			txt += "\n        branch: " + yamlQuote(wt.Branch)
		}
	}
	return txt
}

// initSourceItem is a source as `mani init` writes it, under `sources:`.
func initSourceItem(s sources.Source) string {
	txt := "- source: " + yamlQuote(s.Source)
	if s.HostName != "" {
		txt += "\n    host: " + yamlQuote(s.HostName)
	}
	if s.Limit > 0 {
		txt += fmt.Sprintf("\n    limit: %d", s.Limit)
	}
	if s.Path != "" {
		txt += "\n    path: " + yamlQuote(s.Path)
	}
	// The protocol that the projects got. It is only unknown when the source
	// listed nothing: then a refresh uses the one of the provider's CLI.
	if s.Protocol != "" {
		txt += "\n    protocol: " + yamlQuote(s.Protocol)
	}
	// The defaults are written too, so that the config says which
	// tags the projects get, and which repos are left out
	flow := func(values []string) string {
		quoted := make([]string, len(values))
		for i, v := range values {
			quoted[i] = yamlQuoteFlow(v)
		}
		return "[" + strings.Join(quoted, ", ") + "]"
	}
	txt += "\n    tags_from: " + flow(s.TagKinds())
	txt += "\n    exclude:"
	txt += fmt.Sprintf("\n      archived: %t", !s.IncludesArchived())
	txt += fmt.Sprintf("\n      forks: %t", !s.IncludesForks())
	if len(s.Exclude.Repos) > 0 {
		txt += "\n      repos: " + flow(s.Exclude.Repos)
	}
	if len(s.Exclude.Topics) > 0 {
		txt += "\n      topics: " + flow(s.Exclude.Topics)
	}
	return txt
}

// InitMani creates a mani.yaml. It returns the projects that are in it, and the
// repositories that are left out because their name or directory is in use.
func InitMani(args []string, initFlags core.InitFlags) ([]Project, []Conflict, error) {
	// Choose to initialize mani in a different directory
	// 1. absolute or
	// 2. relative or
	// 3. working directory
	var configDir string
	if len(args) > 0 && filepath.IsAbs(args[0]) {
		// absolute path
		configDir = args[0]
	} else if len(args) > 0 {
		// relative path
		wd, err := os.Getwd()
		if err != nil {
			return []Project{}, nil, err
		}
		configDir = filepath.Join(wd, args[0])
	} else {
		// working directory
		wd, err := os.Getwd()
		if err != nil {
			return []Project{}, nil, err
		}
		configDir = wd
	}

	// A config of any of the names that mani looks for: mani.yaml would be
	// found before it, and it would no longer be used
	configPath := filepath.Join(configDir, "mani.yaml")
	if file := existingConfig(configDir); file != "" {
		return []Project{}, nil, &core.AlreadyManiDirectory{Dir: configDir, File: file}
	}

	// In --source mode, local auto-discovery defaults off (you asked for a
	// remote source; we don't also scan cwd). The user can opt back in
	// with an explicit --auto-discovery=true.
	useSource := initFlags.Source != ""
	autoDiscover := initFlags.AutoDiscovery
	if useSource && !initFlags.AutoDiscoverySet {
		autoDiscover = false
	}

	var (
		projects    []Project
		conflicts   []Conflict
		sourceBlock []sources.Source
		listing     *sourceListing // what the source lists, and what it leaves out
	)

	// The paths of instances are learned from the listing of the source
	resetInstancePaths()

	// Remote-source mode: fetch repos and map to projects. That is done before
	// the directory of the config is made: a source that can't be listed
	// leaves nothing behind.
	if useSource {
		src, err := sources.Parse(initFlags.Source)
		if err != nil {
			return []Project{}, nil, err
		}
		// Written to the config with slashes, also when it is given with
		// backslashes on Windows
		src.Path = filepath.ToSlash(initFlags.SourcePath)
		src.Limit = initFlags.Limit
		src.Protocol = initFlags.Protocol
		if initFlags.TagsFrom != nil {
			tagsFrom := trimAll(initFlags.TagsFrom)
			src.TagsFrom = &tagsFrom
		}
		src.Exclude = sources.Exclude{
			Archived: &initFlags.ExcludeArchived,
			Forks:    initFlags.ExcludeForks,
			Repos:    trimAll(initFlags.ExcludeRepos),
			Topics:   trimAll(initFlags.ExcludeTopics),
		}
		if err := src.Validate(); err != nil {
			return []Project{}, nil, err
		}

		if err := CheckProviderCLI(src); err != nil {
			return []Project{}, nil, err
		}

		// The host that a GitLab source is listed from is written to it, so
		// that a refresh lists the same instance on every machine. It comes
		// from the environment (GITLAB_HOST) or the config of glab, and is
		// checked before anything is listed: a host that a refresh would
		// refuse is not written.
		if err := setHost(context.Background(), &src); err != nil {
			return []Project{}, nil, err
		}

		listed, err := fetchListing(context.Background(), src)
		if err != nil {
			return []Project{}, nil, fmt.Errorf("fetching repos for %s: %w", src.Label(), err)
		}
		learnInstances(listed)
		// The protocol that the projects got is written to the source, so
		// that a refresh gives new projects the same URLs on every machine
		if src.Protocol == "" {
			src.Protocol = listed.Protocol
		}
		// What the source leaves out is not a project, also not when a clone
		// of it is found on disk
		listing = newSourceListing(src, listed, fetchListing)
		for _, p := range listed.Projects {
			if !listing.leftOut[projectKey(p)] {
				projects = append(projects, p)
			}
		}
		sourceBlock = []sources.Source{src}
	}

	if err := os.MkdirAll(configDir, os.ModePerm); err != nil {
		return []Project{}, nil, err
	}

	// Check if current directory is a git repository
	isGitRepo := false
	if _, err := os.Stat(filepath.Join(configDir, ".git")); err == nil {
		isGitRepo = true
	}

	// Only add root directory as project if it IS a git repository.
	// In --source mode we skip this — the user is scaffolding a workspace,
	// not turning their cwd into a project.
	if isGitRepo && !useSource {
		url, err := core.GetWdRemoteURL(configDir)
		if err != nil {
			return []Project{}, nil, err
		}
		rootName := filepath.Base(configDir)
		rootPath := "."
		rootURL := url
		rootProject := Project{Name: rootName, Path: rootPath, URL: rootURL}

		// Discover worktrees for root project
		if autoDiscover {
			worktrees, _ := core.GetWorktreeList(configDir)
			for wtPath, branch := range worktrees {
				if branch == "" {
					continue
				}
				wtRelPath, _ := filepath.Rel(configDir, wtPath)
				rootProject.WorktreeList = append(rootProject.WorktreeList, Worktree{
					Path:   wtRelPath,
					Branch: branch,
				})
			}
		}

		// The root project is named after the directory of the config
		root, invalid := keepValidNames([]Project{rootProject}, "")
		projects = append(root, projects...)
		conflicts = append(conflicts, invalid...)
	}

	var knownHost func(host string) bool
	if listing != nil {
		knownHost = func(host string) bool { return listing.hosts[host] }
	}

	var prs []Project
	var gone []Conflict
	if autoDiscover {
		var err error
		prs, err = FindVCSystems(configDir)
		if err != nil {
			return []Project{}, nil, err
		}
		// A clone of a repo that the source leaves out (an archived repo, a
		// fork, or one that it excludes) is not a project either, nor is one
		// of a repo that is gone upstream, which is reported. As for `mani
		// refresh`, also through an ssh host alias.
		if listing != nil {
			listings := []*sourceListing{listing}
			var kept []Project
			for _, p := range prs {
				if p.URL != "" {
					out, err := leftOutBySources(listings, p.URL, knownHost)
					if err != nil {
						return []Project{}, nil, err
					}
					if out {
						continue
					}
					source, err := goneFromSources(listings, p.URL, knownHost)
					if err != nil {
						return []Project{}, nil, err
					}
					if source != "" {
						gone = append(gone, goneClone(p, source))
						continue
					}
				}
				kept = append(kept, p)
			}
			prs = kept
		}
	}

	// Drop on-disk repos already represented by a fetched source repo or the
	// root project, and leave out what clashes with another project, or with
	// what is on disk, so the generated mani.yaml never carries a duplicate
	// project key. Nothing is renamed: of two clones of one name, the first
	// one found keeps it.
	projects, placed := reconcileDiscovered(projects, prs, useSource, initFlags.Source, configDir, knownHost)
	conflicts = append(conflicts, placed...)

	// A clone of a repo that is gone upstream can be added under its own
	// name, if no project has it
	taken := map[string]bool{}
	for _, p := range projects {
		taken[p.Name] = true
	}
	for _, c := range gone {
		c.NameFree = !taken[c.Project.Name] && checkProjectName(c.Project.Name) == nil
		conflicts = append(conflicts, c)
	}

	funcMap := template.FuncMap{
		"projectItem": initProjectItem,
		"sourceItem":  initSourceItem,
	}

	// Without discovery here, `mani refresh` doesn't discover either: it would
	// add the clones that are left out now
	tmpl, err := template.New("init").Funcs(funcMap).Parse(`{{- if not .AutoDiscovery }}# Set to true for 'mani refresh' to add the git repositories that are cloned
# here, as 'mani init --auto-discovery' does.
auto_discovery: false

{{ end -}}
{{- if .Sources }}sources:
  {{- range .Sources }}
  {{ (sourceItem .) }}
  {{- end }}

{{ end -}}
projects:
  {{- range .Projects }}
  {{ (projectItem .) }}
  {{ end }}
tasks:
  hello:
    desc: Print Hello World
    cmd: echo "Hello World"
`)
	if err != nil {
		return []Project{}, nil, err
	}

	var generated bytes.Buffer
	err = tmpl.Execute(&generated, struct {
		AutoDiscovery bool
		Sources       []sources.Source
		Projects      []Project
	}{autoDiscover, sourceBlock, projects})
	if err != nil {
		return []Project{}, nil, err
	}

	// The projects come from a provider or from disk. Never write a config
	// that can't be read back.
	var probe yaml.Node
	if err := yaml.Unmarshal(generated.Bytes(), &probe); err != nil {
		return []Project{}, nil, fmt.Errorf("the generated config is not valid YAML, nothing was written: %w", err)
	}

	// Fetching a listing takes a while: a config that is made in the meantime
	// is not overwritten
	if file := existingConfig(configDir); file != "" {
		return []Project{}, nil, &core.AlreadyManiDirectory{Dir: configDir, File: file}
	}
	if err := writeNewFile(configPath, generated.Bytes()); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return []Project{}, nil, &core.AlreadyManiDirectory{Dir: configDir, File: "mani.yaml"}
		}
		return []Project{}, nil, err
	}

	// Update gitignore file only if inside a git repository
	hasURL := false
	for _, project := range projects {
		if project.URL != "" {
			hasURL = true
			break
		}
	}

	if isGitRepo && hasURL && initFlags.SyncGitignore {
		// Add gitignore file
		gitignoreFilepath := filepath.Join(configDir, ".gitignore")
		if _, err := os.Stat(gitignoreFilepath); os.IsNotExist(err) {
			err := os.WriteFile(gitignoreFilepath, []byte(""), 0644)
			if err != nil {
				return []Project{}, nil, err
			}
		}

		var projectNames []string
		for _, project := range projects {
			if project.URL == "" {
				continue
			}

			// Only a directory in the repo, relative to it: one outside of it
			// (--source-path ~/code) is not of the repo
			abs, err := core.GetAbsolutePath(configDir, project.Path, project.Name)
			if err != nil {
				continue
			}
			rel, err := filepath.Rel(configDir, abs)
			if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				continue
			}

			projectNames = append(projectNames, filepath.ToSlash(rel))
		}

		// Add projects to gitignore file
		err = UpdateProjectsToGitignore(projectNames, gitignoreFilepath)
		if err != nil {
			return []Project{}, nil, err
		}
	}

	fmt.Println("\nInitialized mani repository in", configDir)
	fmt.Println("- Created mani.yaml")

	if isGitRepo && hasURL && initFlags.SyncGitignore {
		fmt.Println("- Created .gitignore")
	}

	return projects, conflicts, nil
}

// missingProjects returns the names of names that are not projects of the
// config.
func (c *Config) missingProjects(names []string) []string {
	var missing []string
	for _, name := range names {
		if _, err := c.GetProject(name); err != nil && !slices.Contains(missing, name) {
			missing = append(missing, name)
		}
	}
	return missing
}

// existingConfig returns the name of a config in dir, of the names that mani
// looks for, or "" when there is none.
func existingConfig(dir string) string {
	for _, name := range ACCEPTABLE_FILE_NAMES {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return name
		}
	}
	return ""
}

// trimAll trims the blanks around each of values, which are given
// comma-separated: --exclude-repos 'a, b' is a and b. An empty one is left
// empty, for the source to refuse. A list that is given empty (--tags-from ”)
// stays empty, and nil when it is not given.
func trimAll(values []string) []string {
	if values == nil {
		return nil
	}
	out := []string{}
	for _, v := range values {
		out = append(out, strings.TrimSpace(v))
	}
	return out
}

// writeNewFile writes data to a file that doesn't exist yet. It fails with
// fs.ErrExist when there is one, which is left as it is.
func writeNewFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0666)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// keepValidNames returns the projects whose name is a valid project name, and
// the others as conflicts: a project is not added under a name that it doesn't
// have, nothing is renamed.
func keepValidNames(projects []Project, source string) ([]Project, []Conflict) {
	var kept []Project
	var conflicts []Conflict
	for _, p := range projects {
		if invalid := checkProjectName(p.Name); invalid != nil {
			conflicts = append(conflicts, Conflict{Project: p, Source: source, Reason: invalidNameReason(invalid), KeepPath: true})
			continue
		}
		kept = append(kept, p)
	}
	return kept, conflicts
}

// reconcileDiscovered makes the projects of a new config out of the projects
// that are collected (the repos of a remote --source, or the root repo) and the
// repos that are discovered on disk. Every project gets a name and a directory
// of its own. A repo whose name or directory is in use is not a project: it is
// returned as a conflict, to be reported. Nothing is renamed or moved.
//
// An on-disk repo that lives at the path of a collected project is that project
// and is dropped.
//
// With fromSource, the collected projects are the repos of a source, and source
// is its label. An on-disk repo with the URL of one of them is that repo,
// already cloned, and is dropped as well: `mani init --source … --auto-discovery`
// doesn't emit two entries for it. The path of a repo of the source may hold a
// clone of another repo. That path is taken, and the repo of the source is a
// conflict: it would never be cloned, and the clone would be taken for it.
//
// Without it, a repo with the URL of a collected project is kept: two local
// clones of one remote are two distinct projects, as for plain `mani init`.
// So are duplicate URLs *within* the discovered set, in both cases.
//
// The directories are relative to root, the directory of the config. knownHost
// reports whether a host is one that the source lists from.
func reconcileDiscovered(collected, discovered []Project, fromSource bool, source, root string, knownHost func(host string) bool) ([]Project, []Conflict) {
	// The directory of a project is its path as mani resolves it, with ~ and
	// environment variables (a --source-path of ~/code). A clone that is
	// found on disk is in its directory under root.
	dirOf := func(p Project) string {
		abs, err := core.GetAbsolutePath(root, p.Path, p.Name)
		if err != nil {
			abs = filepath.Join(root, displayPath(p))
		}
		return filepath.Clean(abs)
	}
	diskDir := func(p Project) string {
		return filepath.Clean(filepath.Join(root, displayPath(p)))
	}
	pl := newPlacer(dirOf, "", knownHost)
	for _, p := range discovered {
		pl.addDisk(diskDir(p), p)
	}

	var projects []Project
	var urls []string
	for _, p := range collected {
		// A project without a URL is not a repo of a source
		if !fromSource || p.URL == "" {
			pl.take(p)
			projects = append(projects, p)
			continue
		}

		urls = append(urls, p.URL)
		if pl.placeRepo(p, source) {
			projects = append(projects, p)
		}
	}

	for _, p := range discovered {
		// The collected project itself, on disk
		if _, ok := pl.owner(diskDir(p)); ok {
			continue
		}
		// The clone of a repo of the source that is reported, as it is cloned
		// in another directory than its own
		if pl.isClaimed(diskDir(p)) {
			continue
		}
		// Another clone of a repo of the source, also through an ssh host
		// alias
		if p.URL != "" && slices.ContainsFunc(urls, func(u string) bool { return knownSameRepository(u, p.URL, knownHost) }) {
			continue
		}
		if pl.placeClone(p) {
			projects = append(projects, p)
		}
	}

	return projects, pl.finish()
}

func CheckUserColor(colorFlag bool) bool {
	_, present := os.LookupEnv("NO_COLOR")
	if present || !colorFlag {
		color.Disable()
		return false
	}

	return true
}

func (c *Config) CheckConfigNoColor() {
	for _, env := range c.EnvList {
		name := strings.Split(env, "=")[0]
		if name == "NO_COLOR" {
			color.Disable()
		}
	}
}
