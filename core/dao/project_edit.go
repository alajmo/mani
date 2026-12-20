package dao

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/alajmo/mani/core"
	"github.com/alajmo/mani/core/yamledit"
	"gopkg.in/yaml.v3"
)

// AddProject inserts project p into the `projects:` mapping of the mani config
// at configPath, preserving every byte outside the inserted entry: comments,
// blank lines, indentation, and any hand-customized fields all survive. If
// configPath is empty it is resolved via the standard config-file search in
// the current directory. It errors if a project with the same key already
// exists, and never writes a file that yaml.v3 cannot parse.
//
// configured holds the projects of the loaded config, with absolute paths: a
// project can't have the directory of one of them, also not of one that is in
// an imported config. When nil, only the projects in configPath are known.
func AddProject(configPath string, p Project, configured []Project) error {
	if strings.TrimSpace(p.Name) == "" {
		return errors.New("a project name is required")
	}
	if invalid := checkProjectName(p.Name); invalid != nil {
		return invalid
	}

	for _, tag := range p.Tags {
		if err := validateTag(tag); err != nil {
			return err
		}
	}

	configPath, raw, err := readConfigForEdit(configPath)
	if err != nil {
		return err
	}

	opened := openFlowProjects(raw)
	ydoc, err := yamledit.Parse(opened)
	if err != nil {
		return fmt.Errorf("parsing %s for editing: %w", configPath, err)
	}

	projects, err := editableProjects(ydoc, opened)
	if err != nil {
		return fmt.Errorf("%s: %w", configPath, err)
	}

	if projects != nil && projects.Entry(p.Name) != nil {
		return &core.ProjectAlreadyExists{Name: p.Name}
	}
	if err := projectPathInUse(configPath, raw, p, configured); err != nil {
		return err
	}

	block, fields := indentSteps(ydoc, projects)
	if projects != nil {
		projects.InsertEntrySpaced(yamlQuote(p.Name), renderProjectLines(p, fields))
	} else {
		// No `projects:` block at all — create one at the root.
		ydoc.Root().InsertEntry("projects", renderProjectBlock(p, block, fields))
	}

	return writeValidatedConfig(configPath, raw, ydoc.Bytes(), []Project{p}, nil)
}

// CheckProjectPath returns an error if the name of p is not one that a project
// can have, or its directory is the one of a project of the config, or of one
// that it imports. It is what AddProject checks, so that a project that it
// would refuse is known before anything is fetched for it. configured is as for AddProject.
func CheckProjectPath(configPath string, p Project, configured []Project) error {
	if strings.TrimSpace(p.Name) == "" {
		return errors.New("a project name is required")
	}
	if invalid := checkProjectName(p.Name); invalid != nil {
		return invalid
	}
	configPath, raw, err := readConfigFile(configPath)
	if err != nil {
		return err
	}
	return projectPathInUse(configPath, raw, p, configured)
}

// projectPathInUse returns the error of a directory that another project has.
func projectPathInUse(configPath string, raw []byte, p Project, configured []Project) error {
	owner, ok := projectAtPath(configPath, raw, p, configured)
	if !ok {
		return nil
	}
	inUse := &core.ProjectPathInUse{Path: displayPath(p), Project: owner.Name}
	if owner.context != "" && filepath.Clean(owner.context) != filepath.Clean(configPath) {
		inUse.Config = owner.context
	}
	return inUse
}

// projectAtPath returns the project whose directory is the one that p would
// get: a project of the config, or of a config that it imports. Two projects
// can't share a directory: they would be one clone.
//
// configured holds the projects of the loaded config, with absolute paths,
// those of the configs that it imports among them.
func projectAtPath(configPath string, raw []byte, p Project, configured []Project) (Project, bool) {
	// What can't be read here is reported when the edit is verified
	var root yaml.Node
	if err := yaml.Unmarshal(raw, &root); err != nil {
		return Project{}, false
	}
	doc := documentNode(&root)
	if doc == nil || doc.Kind != yaml.MappingNode {
		return Project{}, false
	}
	projectDir, err := projectDirOf(doc, filepath.Dir(configPath))
	if err != nil {
		return Project{}, false
	}

	dirOf := func(p Project) string {
		abs, err := core.GetAbsolutePath(projectDir, p.Path, p.Name)
		if err != nil {
			return ""
		}
		return filepath.Clean(abs)
	}
	dir := dirOf(p)
	if dir == "" {
		return Project{}, false
	}

	// The projects in the file, which may be newer than the loaded config
	if projectsNode := findChild(doc, "projects"); projectsNode != nil {
		if existing, err := projectsFromNode(projectsNode); err == nil {
			for _, e := range existing {
				if dirKey(dirOf(e)) == dirKey(dir) {
					return e, true
				}
			}
		}
	}
	for _, c := range configured {
		if c.Path != "" && dirKey(c.Path) == dirKey(dir) {
			return c, true
		}
	}
	return Project{}, false
}

// forbiddenNameChars are the characters that a project name can't have. A
// quote or a bracket in a key is taken for the start of a quoted or a flow key
// when the `projects:` block is edited, and a config with such a project can't
// be edited: no project can be added to it or removed from it.
const forbiddenNameChars = `'"[]{}`

// forbiddenNameChar returns the first character of name that a project name
// can't have.
func forbiddenNameChar(name string) (rune, bool) {
	i := strings.IndexAny(name, forbiddenNameChars)
	if i < 0 {
		return 0, false
	}
	return rune(name[i]), true
}

// checkProjectName returns why name can't be the name of a project, or nil
// when it can be.
func checkProjectName(name string) *core.ProjectNameInvalid {
	if c, bad := forbiddenNameChar(name); bad {
		return &core.ProjectNameInvalid{Name: name, Char: c}
	}
	if as, bad := yamlReadsAs(name); bad {
		return &core.ProjectNameInvalid{Name: name, ReadAs: as}
	}
	return nil
}

// yamlReadsAs returns what YAML reads name as, when it is a key that is written
// without quotes, and reports whether that is another value than name: 1.0 is
// the number 1, True the boolean true and ~ null. A project name can't be
// such a name, also not in quotes. Without quotes in a config, the projects are
// another set of keys to yaml.v3 than to mani (two of them may even be one
// key), and an edit can't be checked.
//
// A name that is read back as it is written is a project name, although it is
// a number or a boolean to YAML: 2048, true.
func yamlReadsAs(name string) (string, bool) {
	if name == "<<" {
		// A key that merges a mapping into the one it is in
		return "a merge key", true
	}

	var v any
	if err := (&yaml.Node{Kind: yaml.ScalarNode, Value: name}).Decode(&v); err != nil {
		return "", false
	}
	switch v := v.(type) {
	case string:
		return "", false
	case nil:
		return "null", true
	case bool:
		return fmt.Sprintf("the boolean %v", v), fmt.Sprint(v) != name
	case time.Time:
		return "a timestamp", true
	default:
		return fmt.Sprintf("the number %v", v), fmt.Sprint(v) != name
	}
}

// checkProjectKeys checks that no project of a config has a name that YAML
// reads as another value (1.0 is the number 1), quoted or not: such a name is
// not a project name, and the config can't be edited until the project is
// renamed. Without quotes, the projects are another set of keys to yaml.v3,
// which an edit is checked with, than to mani.
//
// A name with a quote or a bracket is not checked: mani doesn't add one, but a
// config with one can be edited.
func checkProjectKeys(projectsNode *yaml.Node) error {
	if projectsNode == nil || projectsNode.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(projectsNode.Content); i += 2 {
		key := projectsNode.Content[i]
		if key.Kind != yaml.ScalarNode {
			continue
		}
		if as, bad := yamlReadsAs(key.Value); bad {
			return fmt.Errorf("invalid project name `%s`: YAML reads it as %s, and a project name must be read as itself. Rename the project, and run again", key.Value, as)
		}
	}
	return nil
}

// validateTag checks that a tag can be written to the list of tags of a
// project (`tags: [a, b]`), and is read back as that tag.
func validateTag(tag string) error {
	// `?` starts a mapping key there: [?wip] is a list with a mapping in it,
	// which is valid YAML, and not a list of tags
	if strings.HasPrefix(tag, "?") {
		return &core.TagInvalid{Name: tag, Reason: "a tag can't start with `?`"}
	}
	// As a project name can't have one
	if strings.ContainsRune(tag, '\'') {
		return &core.TagInvalid{Name: tag, Reason: "it has a `'`, which a tag can't have"}
	}

	var tags []any
	written := "[" + yamlQuoteFlow(tag) + "]"
	if err := yaml.Unmarshal([]byte(written), &tags); err != nil || len(tags) != 1 || tags[0] != tag {
		return &core.TagInvalid{Name: tag, Reason: "it can't be written as `tags: " + written + "`, which is not that tag in YAML. Add the tag to the config by hand, in quotes"}
	}

	return nil
}

// RemoveProject deletes the project named name from configPath's `projects:`
// mapping. Comments above the project are kept, as is all other formatting:
// only the project itself is removed. It errors with ProjectNotFound when no
// such entry exists.
func RemoveProject(configPath string, name string) error {
	configPath, raw, err := readConfigForEdit(configPath)
	if err != nil {
		return err
	}

	opened := openFlowProjects(raw)
	ydoc, err := yamledit.Parse(opened)
	if err != nil {
		return fmt.Errorf("parsing %s for editing: %w", configPath, err)
	}

	projects, err := editableProjects(ydoc, opened)
	if err != nil {
		return fmt.Errorf("%s: %w", configPath, err)
	}
	if projects == nil || !projects.RemoveEntry(name) {
		return &core.ProjectNotFound{Name: []string{name}}
	}

	return writeValidatedConfig(configPath, raw, ydoc.Bytes(), nil, []string{name})
}

// CheckRemovable returns an error when targets or tasks of the config name a
// project of names, which would then not exist: a project that is removed
// from the config at configPath, and that no other config defines. A task
// that names a target is that target's.
func (c *Config) CheckRemovable(names []string, configPath string) error {
	by := map[string][]string{}
	for _, name := range names {
		if p, err := c.GetProject(name); err == nil && len(p.DefinedElsewhere(configPath)) > 0 {
			continue
		}
		for _, t := range c.TargetList {
			if slices.Contains(t.Projects, name) {
				by[name] = append(by[name], "target `"+t.Name+"`")
			}
		}
		for _, t := range c.TaskList {
			if len(t.Target.Content) > 0 && slices.Contains(t.TargetData.Projects, name) {
				by[name] = append(by[name], "task `"+t.Name+"`")
			}
		}
	}
	if len(by) > 0 {
		return &core.ProjectsReferenced{By: by}
	}
	return nil
}

// ProjectInConfig reports whether the config at configPath defines the project
// itself. A project of the loaded config may also come from a config that
// configPath imports, and those can't be edited through configPath.
//
// It is asked before a project is removed: when the config defines it, the
// config must be one that can be edited. One that defines it only in a config
// that it imports is not edited.
func ProjectInConfig(configPath string, name string) (bool, error) {
	configPath, raw, err := readConfigFile(configPath)
	if err != nil {
		return false, err
	}

	var root yaml.Node
	if err := yaml.Unmarshal(raw, &root); err != nil {
		return false, fmt.Errorf("parsing %s: %w", configPath, err)
	}
	projectsNode := findChild(documentNode(&root), "projects")
	if projectsNode == nil {
		return false, nil
	}
	if err := checkProjectKeys(projectsNode); err != nil {
		return false, fmt.Errorf("%s: %w", configPath, err)
	}
	projects, err := projectsFromNode(projectsNode)
	if err != nil {
		return false, fmt.Errorf("%s: %w", configPath, err)
	}

	if !slices.ContainsFunc(projects, func(p Project) bool { return p.Name == name }) {
		return false, nil
	}
	if err := checkWritable(configPath); err != nil {
		return false, err
	}
	return true, nil
}

// editableProjects returns the `projects:` mapping of a config for editing, or
// nil when the config has no `projects:` key.
//
// The editor works on the layout of the file and yaml.v3 on its content. An
// edit is only safe when both see the same projects, so anything else (a flow
// mapping, for instance) is an error.
func editableProjects(ydoc *yamledit.Document, raw []byte) (*yamledit.Mapping, error) {
	unsupported := errors.New("the layout of the `projects:` block is not supported for editing")

	var root yaml.Node
	if err := yaml.Unmarshal(raw, &root); err != nil {
		return nil, err
	}
	projectsNode := findChild(documentNode(&root), "projects")
	entry := ydoc.Root().Entry("projects")
	if projectsNode == nil {
		if entry != nil {
			return nil, unsupported
		}
		return nil, nil
	}
	if entry == nil {
		return nil, unsupported
	}
	if err := checkProjectKeys(projectsNode); err != nil {
		return nil, err
	}

	var names []string
	switch {
	case projectsNode.Kind == yaml.MappingNode && projectsNode.Style&yaml.FlowStyle == 0:
		for i := 0; i+1 < len(projectsNode.Content); i += 2 {
			names = append(names, projectsNode.Content[i].Value)
		}
	case projectsNode.Kind == yaml.ScalarNode && projectsNode.Tag == "!!null" && projectsNode.Value == "":
		// `projects:` without a value. An explicit null (`projects: ~`) is
		// not supported: the projects would be written after it.
	default:
		return nil, unsupported
	}

	projects := entry.EnsureMapping(ydoc.Root().Indent() + rootIndentStep(ydoc))
	if !slices.Equal(projects.Keys(), names) {
		return nil, unsupported
	}

	return projects, nil
}

// openFlowProjects returns raw with the empty flow mapping that is the value of
// `projects:` (`projects: {}`) taken off its line. That leaves a `projects:`
// without a value, which projects are added to as a block mapping. What else
// is on the line, a comment, is kept. Any other config is returned as it is.
//
// It is what is edited: the config as it was read is what the edit is checked
// against.
func openFlowProjects(raw []byte) []byte {
	// The lines and columns of yaml.v3 are of the config without the byte
	// order mark that it may start with
	if body, ok := bytes.CutPrefix(raw, utf8BOM); ok {
		return append(append([]byte{}, utf8BOM...), openFlowProjects(body)...)
	}

	var root yaml.Node
	if err := yaml.Unmarshal(raw, &root); err != nil {
		return raw
	}
	n := findChild(documentNode(&root), "projects")
	if n == nil || n.Kind != yaml.MappingNode || n.Style&yaml.FlowStyle == 0 || len(n.Content) > 0 {
		return raw
	}

	// The `{` of the mapping, on its line
	start := 0
	for line := 1; line < n.Line; line++ {
		i := bytes.IndexByte(raw[start:], '\n')
		if i < 0 {
			return raw
		}
		start += i + 1
	}
	open := start + n.Column - 1
	if open >= len(raw) || raw[open] != '{' {
		return raw
	}
	end := bytes.IndexByte(raw[open:], '}')
	if end < 0 || len(bytes.TrimSpace(raw[open+1:open+end])) > 0 {
		return raw
	}

	// With the blanks in front of it
	from := open
	for from > start && (raw[from-1] == ' ' || raw[from-1] == '\t') {
		from--
	}
	out := append([]byte{}, raw[:from]...)
	return append(out, raw[open+end+1:]...)
}

// utf8BOM is the byte order mark of UTF-8, which some editors write at the start
// of a file.
var utf8BOM = []byte("\xef\xbb\xbf")

// IsRemoteURL reports whether s looks like a git remote URL rather than a bare
// project name. It recognizes scheme URLs (https://, http://, ssh://, git://)
// and scp-style SSH (git@host:org/repo.git).
func IsRemoteURL(s string) bool {
	if strings.Contains(s, "://") {
		return true
	}
	// scp-style: user@host:path — an "@" with a ":" after the host.
	if at := strings.IndexByte(s, '@'); at > 0 {
		return strings.Contains(s[at+1:], ":")
	}
	// scp-style without a user: host:owner/repo, with a dot in the host so
	// that it isn't taken for a name. An ssh host alias without one
	// (work:owner/repo) is a name.
	host, repo, found := strings.Cut(s, ":")
	return found && strings.Contains(host, ".") && !strings.ContainsAny(host, `/\ `) && strings.Contains(repo, "/")
}

// ProjectNameFromURL derives a project name from a git URL: the final path
// segment, with any trailing "/" and ".git" suffix removed
// (e.g. "https://github.com/alajmo/mani.git" -> "mani"). Returns "" if no
// usable segment can be extracted.
func ProjectNameFromURL(url string) string {
	if _, rest, ok := strings.Cut(url, "://"); ok {
		// Never use the host or credentials as a name when the path is empty.
		_, url, _ = strings.Cut(rest, "/")
	}
	s := strings.TrimRight(url, "/")
	if i := strings.LastIndexAny(s, "/:"); i >= 0 {
		s = s[i+1:]
	}
	return strings.TrimSuffix(s, ".git")
}

// readConfigForEdit reads the config at configPath, or the one that the
// standard search finds, which must be one that can be edited.
func readConfigForEdit(configPath string) (string, []byte, error) {
	configPath, raw, err := readConfigFile(configPath)
	if err != nil {
		return "", nil, err
	}
	if err := checkWritable(configPath); err != nil {
		return "", nil, err
	}
	return configPath, raw, nil
}

// readConfigFile resolves an empty configPath via the standard search and
// reads the file.
func readConfigFile(configPath string) (string, []byte, error) {
	if configPath == "" {
		resolved, err := findManiConfig()
		if err != nil {
			return "", nil, err
		}
		configPath = resolved
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return "", nil, fmt.Errorf("reading %s: %w", configPath, err)
	}
	return configPath, raw, nil
}

// checkWritable returns an error when the config at path can't be edited: when
// it can't be written to, as a write to it would fail, or when the new file
// that replaces it can't be made in its directory. Replacing it only takes the
// directory to be writable: a config that is read-only would be edited all
// the same.
func checkWritable(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return fmt.Errorf("the config can't be written (%w): nothing is written", err)
	}
	if err := f.Close(); err != nil {
		return err
	}

	// The new file is made next to the file that a symlink points to
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-")
	if err != nil {
		return fmt.Errorf("the directory of the config can't be written to (%w): nothing is written", err)
	}
	_ = tmp.Close()
	return os.Remove(tmp.Name())
}

// writeValidatedConfig writes edited atomically, but only if it is valid YAML
// and differs from before in nothing but the added and removed projects, and
// the added projects are read back as they are. A
// latent yamledit bug therefore degrades to "refused to write", never to a
// config that is corrupt or has silently lost content.
func writeValidatedConfig(configPath string, before, edited []byte, added []Project, removed []string) error {
	if err := verifyProjectEdit(before, edited, added, removed, nil); err != nil {
		return fmt.Errorf("%s: %w", configPath, err)
	}
	return atomicWrite(configPath, edited)
}

// verifyProjectEdit checks, on the content of the two documents as yaml.v3
// reads them, that after is before with the added projects added and the
// removed projects removed, and that nothing else has changed. An added
// project must be read back with the fields that it is written with.
//
// changed holds the projects whose fields are edited, each with its value as it
// is read back after the edit.
func verifyProjectEdit(before, after []byte, added []Project, removed []string, changed map[string]any) error {
	err := verifyEdit(before, after, added, removed, changed)
	if err == nil {
		return nil
	}

	// What is appended to a config without a final newline starts on a new
	// line. When the config ends in a block scalar that newline becomes part
	// of its value, which is the one change the edit can't avoid: the edit is
	// what it should be for the same config with a final newline.
	if len(before) > 0 && before[len(before)-1] != '\n' {
		terminated := append(bytes.Clone(before), '\n')
		if verifyEdit(terminated, after, added, removed, changed) == nil {
			return errors.New("the config ends in a multi-line value without a newline at the end of the file, and the edit would change that value. Add a newline at the end of the file, and run again")
		}
	}

	return err
}

func verifyEdit(before, after []byte, addedProjects []Project, removed []string, changedProjects map[string]any) error {
	added := make([]string, len(addedProjects))
	for i, p := range addedProjects {
		added[i] = p.Name
	}

	old, err := decodeConfig(before)
	if err != nil {
		// mani loads a config with a key that is defined twice outside of
		// its projects, but an edit can't be checked on one
		var typeErr *yaml.TypeError
		if errors.As(err, &typeErr) {
			var duplicates []string
			for _, msg := range typeErr.Errors {
				if strings.Contains(msg, "already defined") {
					duplicates = append(duplicates, msg)
				}
			}
			if len(duplicates) > 0 {
				return fmt.Errorf("the config has a key that is defined twice, and can't be edited. Remove one of the two, and run again:\n  %s", strings.Join(duplicates, "\n  "))
			}
		}
		return fmt.Errorf("config is not valid YAML, aborting: %w", err)
	}
	edited, err := decodeConfig(after)
	if err != nil {
		return fmt.Errorf("edit would produce invalid YAML, aborting: %w", err)
	}

	changed := func(what string) error {
		return fmt.Errorf("can't make this edit without changing %s. The config has not been modified", what)
	}

	for key, value := range old {
		if key == "projects" {
			continue
		}
		if editedValue, ok := edited[key]; !ok || !reflect.DeepEqual(value, editedValue) {
			return changed("`" + key + "`")
		}
	}
	for key := range edited {
		if _, ok := old[key]; !ok && key != "projects" {
			return changed("`" + key + "`")
		}
	}

	oldProjects, ok := projectsOf(old)
	if !ok {
		return changed("`projects`")
	}
	editedProjects, ok := projectsOf(edited)
	if !ok {
		return changed("`projects`")
	}
	for name, project := range oldProjects {
		editedProject, ok := editedProjects[name]
		expected, isChanged := changedProjects[name]
		switch {
		case isChanged:
			if !ok || !reflect.DeepEqual(expected, editedProject) {
				return changed("other fields of project `" + name + "`")
			}
		case slices.Contains(removed, name):
			// The name of a removed project may be taken by an added one
			if ok && !slices.Contains(added, name) {
				return changed("project `" + name + "`, which should have been removed")
			}
		case !ok || !reflect.DeepEqual(project, editedProject):
			return changed("project `" + name + "`")
		}
	}
	for name := range editedProjects {
		if _, ok := oldProjects[name]; !ok && !slices.Contains(added, name) {
			return changed("project `" + name + "`")
		}
	}
	for _, p := range addedProjects {
		written, ok := editedProjects[p.Name]
		if !ok {
			return changed("project `" + p.Name + "`, which should have been added")
		}
		if !reflect.DeepEqual(written, writtenFields(p)) {
			return fmt.Errorf("can't add project `%s` as it is: it would be read back with other fields. The config has not been modified", p.Name)
		}
	}

	return nil
}

// writtenFields returns the value of an added project as yaml.v3 reads it, with
// the fields that renderProjectLines writes: the path only when it is not the
// name. A project without any is null (`name:`).
func writtenFields(p Project) any {
	fields := map[string]any{}
	if p.Path != "" && p.Path != p.Name {
		fields["path"] = p.Path
	}
	if p.URL != "" {
		fields["url"] = p.URL
	}
	if p.Desc != "" {
		fields["desc"] = p.Desc
	}
	if p.Clone != "" {
		fields["clone"] = p.Clone
	}
	if len(p.Tags) > 0 {
		tags := make([]any, len(p.Tags))
		for i, tag := range p.Tags {
			tags[i] = tag
		}
		fields["tags"] = tags
	}
	if len(fields) == 0 {
		return nil
	}
	return fields
}

// decodeConfig decodes a config for comparison. Mappings with a key that isn't
// a string (a project named 2048, or true) are decoded by yaml.v3 with keys of
// their own type. They are turned into strings, as they are for mani, so that
// every mapping is compared the same way. A NaN (.nan) is not equal to itself,
// and is turned into a value that is.
func decodeConfig(raw []byte) (map[string]any, error) {
	var decoded any
	if err := yaml.Unmarshal(raw, &decoded); err != nil {
		return nil, err
	}

	switch config := stringKeys(decoded).(type) {
	case nil:
		return map[string]any{}, nil
	case map[string]any:
		return config, nil
	}
	return nil, errors.New("the config is not a mapping")
}

func stringKeys(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for key, value := range v {
			v[key] = stringKeys(value)
		}
	case map[any]any:
		out := make(map[string]any, len(v))
		for key, value := range v {
			out[fmt.Sprint(key)] = stringKeys(value)
		}
		return out
	case []any:
		for i, value := range v {
			v[i] = stringKeys(value)
		}
	case float64:
		if math.IsNaN(v) {
			return notANumber{}
		}
	}
	return v
}

// notANumber is a NaN in a decoded config, which is equal to another one.
type notANumber struct{}

// projectsOf returns the projects of a decoded config. A config without
// projects has none; ok is false when `projects` isn't a mapping.
func projectsOf(config map[string]any) (projects map[string]any, ok bool) {
	switch v := config["projects"].(type) {
	case nil:
		return nil, true
	case map[string]any:
		return v, true
	}
	return nil, false
}

// renderProjectBlock renders a full `name:`-rooted project block: the project
// key at `indent` spaces and its fields `step` further. Used only when the
// config has no `projects:` block yet and one must be created from scratch.
func renderProjectBlock(p Project, indent, step int) []string {
	pad := strings.Repeat(" ", indent)
	lines := []string{pad + yamlQuote(p.Name) + ":"}
	for _, l := range renderProjectLines(p, step) {
		lines = append(lines, pad+l)
	}
	return lines
}

// indentSteps returns how much deeper than its key a value is indented, as in
// the config: the projects under `projects:` (as the mappings at the root
// are), and the fields of a project (as in the projects there are). A config
// without mappings to go by is indented by two spaces.
func indentSteps(ydoc *yamledit.Document, projects *yamledit.Mapping) (block, fields int) {
	block = rootIndentStep(ydoc)
	fields = block
	if projects != nil {
		if n, ok := projects.NestedIndent(); ok {
			fields = n
		}
	}
	return block, fields
}

// rootIndentStep returns how much deeper than the keys at the root the keys of
// their mappings are indented, two spaces if there are none.
func rootIndentStep(ydoc *yamledit.Document) int {
	if n, ok := ydoc.Root().NestedIndent(); ok {
		return n
	}
	return 2
}
