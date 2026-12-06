package dao

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/alajmo/mani/core"
	"github.com/gookit/color"
	"gopkg.in/yaml.v3"
)

type Import struct {
	Path string

	context     string
	contextLine int
}

func (i *Import) GetContext() string {
	return i.context
}

func (i *Import) GetContextLine() int {
	return i.contextLine
}

// Populates SpecList and creates a default spec if no default spec is set.
func (c *Config) GetImportList() ([]Import, []ResourceErrors[Import]) {
	var imports []Import
	count := len(c.Import.Content)

	importErrors := []ResourceErrors[Import]{}
	foundErrors := false
	for i := range count {
		imp := &Import{
			Path:        c.Import.Content[i].Value,
			context:     c.Path,
			contextLine: c.Import.Content[i].Line,
		}

		imports = append(imports, *imp)
	}

	if foundErrors {
		return imports, importErrors
	}

	return imports, nil
}

// Used for config imports
type ConfigResources struct {
	Themes      []Theme
	Specs       []Spec
	Targets     []Target
	Tasks       []Task
	Projects    []projectDefinition
	Envs        []string
	ImportGraph ImportGraph
	userConfigs map[string]bool
	configFiles []string

	ThemeErrors   []ResourceErrors[Theme]
	SpecErrors    []ResourceErrors[Spec]
	TargetErrors  []ResourceErrors[Target]
	TaskErrors    []ResourceErrors[Task]
	ProjectErrors []ResourceErrors[projectSource]
	ImportErrors  []ResourceErrors[Import]
}

type Node struct {
	Path     string
	Imports  []Import
	Visiting bool
	Visited  bool
}

type NodeLink struct {
	A Node
	B Node
}

type FoundCyclicDependency struct {
	Cycles []NodeLink
}

func (c *FoundCyclicDependency) Error() string {
	var msg string

	var errPrefix = color.FgRed.Sprintf("error")
	var ptrPrefix = color.FgBlue.Sprintf("-->")
	msg = fmt.Sprintf("%s: %s\n", errPrefix, "Found direct or indirect circular dependency")
	for i := range c.Cycles {
		msg += fmt.Sprintf("  %s %s\n      %s\n", ptrPrefix, c.Cycles[i].A.Path, c.Cycles[i].B.Path)
	}

	return msg
}

// Given config imports, use a Depth-first-search algorithm to recursively
// check for resources (tasks, projects, dirs, themes, specs, targets).
// A struct is passed around that is populated with resources from each config.
// In case a cyclic dependency is found (a -> b and b -> a), we return early and
// with an error containing the cyclic dependency found.
//
// This is the first parsing, later on we will perform more passes where we check what commands/tasks
// are imported.
func (c Config) importConfigs() (ConfigResources, error) {
	// Main config
	ci := ConfigResources{ImportGraph: ImportGraph{}}
	rootImports := c.loadResources(&ci)

	// Import other configs
	n := Node{
		Path:    c.Path,
		Imports: rootImports,
	}
	m := make(map[string]*Node)
	m[n.Path] = &n

	dfs(&n, m, &ci)

	// The user config is an invisible import of every other config, see withUserConfigs, so it's
	// left out of the import graph. It's imported after the other configs, unless one of them
	// imports it, so the order of the other resources doesn't change.
	roots := []string{c.Path}
	if c.UserConfigFile != nil {
		userConfig, err := core.GetAbsolutePath(c.Dir, *c.UserConfigFile, "")
		if err != nil {
			return ci, err
		}
		// Cleaned like the paths of other imports, so the user config is the same config when it's
		// also imported by another config, and is found among the config files of the definitions
		userConfig = filepath.Clean(userConfig)
		importConfig(userConfig, &Import{Path: userConfig, context: c.Path, contextLine: -1}, m, &ci)
		ci.userConfigs = ci.ImportGraph.userConfigs(c.Path, userConfig)
		roots = append(roots, userConfig)
	}

	// Cycles are found once every config is imported, since the user configs' imports of other
	// configs don't count, so they don't close a cycle, also when another config imports the user
	// config
	cycles := ci.ImportGraph.withoutUserImports(ci.userConfigs).cycles(roots...)

	if err := concatErrors(ci, &cycles); err != nil {
		return ci, err
	}

	// Stage 2: merge typed project definitions using import precedence.
	ci.Projects, ci.ProjectErrors = mergeProjectDefinitions(ci.Projects,
		ci.ImportGraph.withUserConfigs(ci.userConfigs), ci.userConfigs)
	return ci, concatErrors(ci, &cycles)
}

func concatErrors(ci ConfigResources, cycles *[]NodeLink) error {
	var configErr = ""

	if len(*cycles) > 0 {
		err := &FoundCyclicDependency{Cycles: *cycles}
		configErr = fmt.Sprintf("%s%s\n", configErr, err.Error())
	}

	for _, theme := range ci.ThemeErrors {
		if len(theme.Errors) > 0 {
			configErr = fmt.Sprintf("%s%s", configErr, FormatErrors(theme.Resource, theme.Errors))
		}
	}

	for _, spec := range ci.SpecErrors {
		if len(spec.Errors) > 0 {
			configErr = fmt.Sprintf("%s%s", configErr, FormatErrors(spec.Resource, spec.Errors))
		}
	}

	for _, target := range ci.TargetErrors {
		if len(target.Errors) > 0 {
			configErr = fmt.Sprintf("%s%s", configErr, FormatErrors(target.Resource, target.Errors))
		}
	}

	for _, task := range ci.TaskErrors {
		if len(task.Errors) > 0 {
			configErr = fmt.Sprintf("%s%s", configErr, FormatErrors(task.Resource, task.Errors))
		}
	}

	for _, project := range ci.ProjectErrors {
		if len(project.Errors) > 0 {
			configErr = fmt.Sprintf("%s%s", configErr, FormatErrors(project.Resource, project.Errors))
		}
	}

	for _, imp := range ci.ImportErrors {
		if len(imp.Errors) > 0 {
			configErr = fmt.Sprintf("%s%s", configErr, FormatErrors(imp.Resource, imp.Errors))
		}
	}

	if configErr != "" {
		return &core.ConfigErr{Msg: configErr}
	}

	return nil
}

func parseConfig(path string, dat []byte, ci *ConfigResources) ([]Import, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return []Import{}, err
	}

	// Found config, now try to read it
	if err := checkDocumentMarkers(dat); err != nil {
		return []Import{}, err
	}
	var config Config
	err = yaml.Unmarshal(dat, &config)
	if err != nil {
		return []Import{}, err
	}
	if err := checkEnv(config.Env); err != nil {
		return []Import{}, err
	}

	config.Path = absPath
	config.Dir = filepath.Dir(absPath)
	imports := config.loadResources(ci)

	return imports, nil
}

func (c Config) loadResources(ci *ConfigResources) []Import {
	imports, importErrors := c.GetImportList()
	ci.ImportErrors = append(ci.ImportErrors, importErrors...)

	tasks, taskErrors := c.GetTaskList()
	ci.TaskErrors = append(ci.TaskErrors, taskErrors...)

	projects, projectErrors := c.parseProjectDefinitions()
	ci.ProjectErrors = append(ci.ProjectErrors, projectErrors...)

	themes, themeErrors := c.ParseThemes()
	ci.ThemeErrors = append(ci.ThemeErrors, themeErrors...)

	specs, specErrors := c.GetSpecList()
	ci.SpecErrors = append(ci.SpecErrors, specErrors...)

	targets, targetErrors := c.GetTargetList()
	ci.TargetErrors = append(ci.TargetErrors, targetErrors...)

	envs := c.GetEnvList()

	ci.Tasks = append(ci.Tasks, tasks...)
	ci.Projects = append(ci.Projects, projects...)
	ci.Themes = append(ci.Themes, themes...)
	ci.Specs = append(ci.Specs, specs...)
	ci.Targets = append(ci.Targets, targets...)
	ci.Envs = append(ci.Envs, envs...)

	return imports
}

func dfs(n *Node, m map[string]*Node, ci *ConfigResources) {
	n.Visiting = true

	for i := range n.Imports {
		p, err := core.GetAbsolutePath(filepath.Dir(n.Path), n.Imports[i].Path, "")
		if err != nil {
			importError := ResourceErrors[Import]{Resource: &n.Imports[i], Errors: []error{err}}
			ci.ImportErrors = append(ci.ImportErrors, importError)
			continue
		}

		p = filepath.Clean(p)
		ci.ImportGraph[n.Path] = append(ci.ImportGraph[n.Path], p)

		// The import is already being imported. Whether it closes a cycle is found once every
		// config is imported, see ImportGraph.cycles.
		if nc, found := m[p]; found && nc.Visiting {
			continue
		}

		importConfig(p, &n.Imports[i], m, ci)
	}

	n.Visiting = false
	n.Visited = true
}

// importConfig imports the config file at path, which imp imports, and the configs it imports,
// unless it's already imported
func importConfig(path string, imp *Import, m map[string]*Node, ci *ConfigResources) {
	n, found := m[path]
	if !found {
		n = &Node{Path: path}
		m[path] = n
	}

	if n.Visited {
		return
	}

	// A config that can't be read is reported at each import of it. An invalid config is reported
	// once, at the config itself, since that's where the lines in YAML errors are.
	dat, err := os.ReadFile(path)
	if err != nil {
		importError := ResourceErrors[Import]{Resource: imp, Errors: []error{err}}
		ci.ImportErrors = append(ci.ImportErrors, importError)
		return
	}
	ci.configFiles = append(ci.configFiles, path)

	imports, err := parseConfig(path, dat, ci)
	if err != nil {
		n.Visited = true
		config := &Import{Path: imp.Path, context: path, contextLine: -1}
		importError := ResourceErrors[Import]{Resource: config, Errors: []error{err}}
		ci.ImportErrors = append(ci.ImportErrors, importError)
		return
	}

	n.Imports = imports
	dfs(n, m, ci)
}

// ImportGraph maps each config file to the config files it imports
type ImportGraph map[string][]string

// importClosure maps each config file to the config files it imports, directly or indirectly
type importClosure map[string]map[string]bool

// imports returns true if config file a imports config file b, directly or indirectly
func (c importClosure) imports(a string, b string) bool {
	return c[a][b]
}

// imported returns the config files that config file path imports, directly or indirectly, except
// through config file skip
func (g ImportGraph) imported(path string, skip string) map[string]bool {
	imported := make(map[string]bool)
	var visit func(path string)
	visit = func(path string) {
		for _, next := range g[path] {
			if next != skip && !imported[next] {
				imported[next] = true
				visit(next)
			}
		}
	}
	visit(path)

	return imported
}

// closure returns the config files each config file imports, directly or indirectly. It's computed
// once, since merging checks it for every pair of definitions of every value.
func (g ImportGraph) closure() importClosure {
	closure := make(importClosure)
	for path := range g {
		closure[path] = g.imported(path, "")
	}

	return closure
}

// userConfigs returns the user config and the configs only it imports, meaning the configs that the
// root config doesn't import other than through the user config. The root config is never one.
func (g ImportGraph) userConfigs(root string, user string) map[string]bool {
	if user == root {
		return nil
	}

	workspace := g.imported(root, user)
	userConfigs := map[string]bool{user: true}
	for path := range g.imported(user, "") {
		if path != root && !workspace[path] {
			userConfigs[path] = true
		}
	}

	return userConfigs
}

// withoutUserImports returns the import graph without the user configs' imports of other configs,
// which don't count, see withUserConfigs
func (g ImportGraph) withoutUserImports(userConfigs map[string]bool) ImportGraph {
	graph := ImportGraph{}
	for path, imports := range g {
		for _, imported := range imports {
			if !userConfigs[path] || userConfigs[imported] {
				graph[path] = append(graph[path], imported)
			}
		}
	}

	return graph
}

// cycles returns the imports that close a cycle, found by a depth-first search from each of the
// config files paths in turn, following the imports in order
func (g ImportGraph) cycles(paths ...string) []NodeLink {
	cycles := []NodeLink{}
	visiting := make(map[string]bool)
	visited := make(map[string]bool)
	var visit func(path string)
	visit = func(path string) {
		visiting[path] = true
		for _, next := range g[path] {
			if visiting[next] {
				cycles = append(cycles, NodeLink{A: Node{Path: path}, B: Node{Path: next}})
			} else if !visited[next] {
				visit(next)
			}
		}
		visiting[path] = false
		visited[path] = true
	}
	for _, path := range paths {
		if !visited[path] {
			visit(path)
		}
	}

	return cycles
}

// withUserConfigs returns whether config file a imports config file b, directly or indirectly. The
// user config is an invisible import of every other config, so the user configs, meaning the user
// config and the configs only it imports, are imported by every other config, and their own imports
// of other configs don't count.
func (g ImportGraph) withUserConfigs(userConfigs map[string]bool) func(a string, b string) bool {
	closure := g.withoutUserImports(userConfigs).closure()

	return func(a string, b string) bool {
		if userConfigs[a] != userConfigs[b] {
			return userConfigs[b]
		}
		return closure.imports(a, b)
	}
}
