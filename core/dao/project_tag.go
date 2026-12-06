package dao

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/alajmo/mani/core"
	"github.com/alajmo/mani/core/yamledit"
)

// TagChange is a tag that an edit added to projects, or removed from them.
type TagChange struct {
	Tag      string
	Projects []string
}

// EditProjectTags adds the tags to the projects names of the config at
// configPath, or removes them from them (add false), in one write of the file.
// With names nil, the tags are removed from every project of the config. A
// project that has a tag already, or doesn't have it, is left as it is. It
// returns, for each tag, the projects that were changed, and writes nothing
// when there are none.
//
// Only the tags that the config gives a project are edited: a project that
// other configs define as well has their tags too.
//
// The rest of the config is kept as it is, comments and all: of a list of
// tags, only the line of a tag that is added or removed is written. A list
// without tags left is removed, with its key.
func EditProjectTags(configPath string, tags []string, names []string, add bool) ([]TagChange, error) {
	if len(tags) == 0 {
		return nil, &core.TagInvalid{Name: "", Reason: "a tag can't be empty"}
	}
	for _, tag := range tags {
		if strings.TrimSpace(tag) == "" {
			return nil, &core.TagInvalid{Name: tag, Reason: "a tag can't be empty"}
		}
		if add {
			if err := validateTag(tag); err != nil {
				return nil, err
			}
		}
	}

	configPath, raw, err := readConfigForEdit(configPath)
	if err != nil {
		return nil, err
	}

	// A tag at a time, each edit of the one before it checked on its own
	var changes []TagChange
	edited := raw
	for _, tag := range tags {
		next, changed, err := editProjectTag(configPath, edited, tag, names, add)
		if err != nil {
			return nil, err
		}
		if len(changed) > 0 {
			changes = append(changes, TagChange{Tag: tag, Projects: changed})
			edited = next
		}
	}
	if len(changes) == 0 {
		return nil, nil
	}
	return changes, atomicWrite(configPath, edited)
}

// editProjectTag returns raw with tag added to the projects names, or removed
// from them, and the projects that were changed.
func editProjectTag(configPath string, raw []byte, tag string, names []string, add bool) ([]byte, []string, error) {
	opened := openFlowProjects(raw)
	ydoc, err := yamledit.Parse(opened)
	if err != nil {
		return nil, nil, fmt.Errorf("parsing %s for editing: %w", configPath, err)
	}
	projects, err := editableProjects(ydoc, opened)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", configPath, err)
	}

	var root yaml.Node
	if err := yaml.Unmarshal(opened, &root); err != nil {
		return nil, nil, fmt.Errorf("parsing %s: %w", configPath, err)
	}
	projectsNode := findChild(documentNode(&root), "projects")

	if names == nil && projectsNode != nil {
		for i := 0; i+1 < len(projectsNode.Content); i += 2 {
			names = append(names, projectsNode.Content[i].Value)
		}
	}

	old, err := decodeConfig(raw)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: config is not valid YAML: %w", configPath, err)
	}
	oldProjects, _ := projectsOf(old)

	_, fieldStep := indentSteps(ydoc, projects)
	e := tagEdit{tag: tag, add: add, eol: lineEnding(raw), fieldStep: fieldStep}

	expected := map[string]any{}
	var changed []string
	for _, name := range names {
		if slices.Contains(changed, name) {
			continue
		}
		var entry *yamledit.Entry
		if projects != nil {
			entry = projects.Entry(name)
		}
		node := findChild(projectsNode, name)
		if entry == nil || node == nil {
			return nil, nil, &core.ProjectNotFound{Name: []string{name}}
		}

		// A project that has the tag already, or doesn't have it, is left as
		// it is, whatever the layout of its fields
		if slices.Contains(projectTags(node), tag) == add {
			continue
		}

		did, err := e.project(projects, entry, node)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: project `%s`: %w", configPath, name, err)
		}
		if did {
			expected[name] = withTag(oldProjects[name], findChild(node, "tags"), tag, add)
			changed = append(changed, name)
		}
	}
	if len(changed) == 0 {
		return raw, nil, nil
	}

	edited := ydoc.Bytes()
	if err := verifyProjectEdit(raw, edited, nil, nil, expected); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", configPath, err)
	}
	return edited, changed, nil
}

// tagEdit is the edit of the tags of the projects of a config: tag is added
// to them, or removed from them.
type tagEdit struct {
	tag string
	add bool

	eol       string // the line ending of the config
	fieldStep int    // how much deeper than a project its fields are indented
}

// errTagLayout is returned for a project whose tags are written in a way that
// they can't be edited in.
func errTagLayout(how string) error {
	return fmt.Errorf("%s, which can't be edited: edit its tags by hand", how)
}

// project edits the tags of a project, entry in the editor and node as yaml.v3
// reads it, and reports whether it changed them.
func (e tagEdit) project(projects *yamledit.Mapping, entry *yamledit.Entry, node *yaml.Node) (bool, error) {
	tagList := "[" + yamlQuoteFlow(e.tag) + "]"

	switch {
	// `name:`, a project without fields
	case node.Kind == yaml.ScalarNode && node.Tag == "!!null" && node.Value == "":
		if !e.add {
			return false, nil
		}
		entry.EnsureMapping(projects.Indent()+e.fieldStep).InsertEntryValue("tags", tagList)
		return true, nil
	case isNull(node):
		return false, errTagLayout("it is written as `" + node.Value + "`, which is null")
	case node.Kind != yaml.MappingNode:
		return false, errTagLayout("it isn't a mapping of fields")
	case node.Style&yaml.FlowStyle != 0:
		return false, errTagLayout("its fields are in a flow mapping ({...})")
	}

	var keys []string
	for i := 0; i+1 < len(node.Content); i += 2 {
		keys = append(keys, node.Content[i].Value)
	}
	if slices.Contains(keys, "<<") {
		return false, errTagLayout("it has fields that are merged in (<<)")
	}
	fields := entry.EnsureMapping(projects.Indent() + e.fieldStep)
	if !slices.Equal(fields.Keys(), keys) {
		return false, errTagLayout("the layout of its fields is not supported")
	}

	tagsNode := findChild(node, "tags")
	tagsEntry := fields.Entry("tags")
	if tagsNode == nil {
		if !e.add {
			return false, nil
		}
		fields.InsertEntryValue("tags", tagList)
		return true, nil
	}

	// `tags:` without a value
	if tagsNode.Kind == yaml.ScalarNode && tagsNode.Tag == "!!null" && tagsNode.Value == "" {
		if !e.add {
			return false, nil
		}
		text := tagsEntry.Text()
		line, end := strings.TrimRight(text, "\r\n"), text[len(strings.TrimRight(text, "\r\n")):]
		if strings.Contains(line, "\n") || strings.Contains(line, "#") {
			return false, errTagLayout("its `tags:` has no value, and comments")
		}
		tagsEntry.SetText(line + " " + tagList + end)
		return true, nil
	}

	if isNull(tagsNode) {
		return false, errTagLayout("its `tags` is written as `" + tagsNode.Value + "`, which is null")
	}
	if tagsNode.Kind != yaml.SequenceNode {
		return false, errTagLayout("its `tags` is not a list")
	}
	has := false
	for _, item := range tagsNode.Content {
		if item.Kind != yaml.ScalarNode {
			return false, errTagLayout("its `tags` has an item that is not a tag")
		}
		if item.Value == e.tag {
			has = true
		}
	}
	if has == e.add {
		return false, nil
	}

	lines := splitLines(tagsEntry.Text())
	keyLine := tagsEntry.KeyLine()
	var err error
	if tagsNode.Style&yaml.FlowStyle != 0 {
		lines, err = e.flowList(lines, keyLine, tagsNode)
	} else {
		lines, err = e.blockList(lines, keyLine, tagsNode)
	}
	if err != nil {
		return false, err
	}

	if lines == nil {
		fields.RemoveEntry("tags")
	} else {
		tagsEntry.SetText(strings.Join(lines, ""))
	}
	return true, nil
}

// flowList edits a list of tags written as a flow sequence ([a, b]), which must
// be on one line. The lines are those of the `tags` entry, which starts at line
// keyLine. It returns nil when no tags are left.
func (e tagEdit) flowList(lines []string, keyLine int, tagsNode *yaml.Node) ([]string, error) {
	notOnOneLine := errTagLayout("its `tags` is a list on more than one line")
	i := tagsNode.Line - keyLine
	if i < 0 || i >= len(lines) {
		return nil, notOnOneLine
	}
	line := lines[i]
	open := byteColumn(line, tagsNode.Column)
	// yaml.v3 gives the column of an anchor or a tag in front of the list
	// (&t [a], !!seq [a])
	for open >= 0 && open < len(line) && (line[open] == '&' || line[open] == '!') {
		end := strings.IndexByte(line[open:], ' ')
		if end < 0 {
			return nil, notOnOneLine
		}
		open += end
		for open < len(line) && line[open] == ' ' {
			open++
		}
	}
	if open < 0 || open >= len(line) || line[open] != '[' {
		return nil, notOnOneLine
	}
	close, items, ok := flowItems(line, open)
	if !ok || len(items) != len(tagsNode.Content) {
		return nil, notOnOneLine
	}

	var kept []string
	for j, item := range tagsNode.Content {
		if e.add || item.Value != e.tag {
			kept = append(kept, items[j])
		}
	}
	if e.add {
		kept = append(kept, yamlQuoteFlow(e.tag))
	}
	if len(kept) == 0 {
		return nil, nil
	}

	lines[i] = line[:open+1] + strings.Join(kept, ", ") + line[close:]
	return lines, nil
}

// blockList edits a list of tags written as a block sequence, a tag on each
// line (`- a`). The lines are those of the `tags` entry, which starts at line
// keyLine. The comments in the list are kept. It returns nil when no tags are
// left.
func (e tagEdit) blockList(lines []string, keyLine int, tagsNode *yaml.Node) ([]string, error) {
	itemLine := map[int]bool{}
	last := -1
	for _, item := range tagsNode.Content {
		i := item.Line - keyLine
		if i <= 0 || i >= len(lines) || i <= last || !strings.HasPrefix(strings.TrimLeft(lines[i], " "), "-") {
			return nil, errTagLayout("its `tags` has a tag that is not on a line of its own")
		}
		itemLine[i] = item.Value == e.tag
		last = i
	}

	if e.add {
		lastItem := tagsNode.Content[len(tagsNode.Content)-1]
		at := byteColumn(lines[last], lastItem.Column)
		if at < 0 {
			return nil, errTagLayout("its `tags` has a tag that is not on a line of its own")
		}
		if !strings.HasSuffix(lines[last], "\n") {
			lines[last] += e.eol
		}
		added := lines[last][:at] + yamlQuote(e.tag) + e.eol
		return slices.Insert(lines, last+1, added), nil
	}

	var out []string
	left := 0
	for i, line := range lines {
		remove, isItem := itemLine[i]
		if remove {
			continue
		}
		if isItem {
			left++
		}
		out = append(out, line)
	}
	if left == 0 {
		return nil, nil
	}
	return out, nil
}

// projectTags returns the tags of a project, as mani reads them: as they are
// written (an unquoted 1.0 is the tag 1.0, not the number 1), with the fields
// that are merged in (<<).
func projectTags(node *yaml.Node) []string {
	var p struct {
		Tags []string `yaml:"tags"`
	}
	if err := node.Decode(&p); err != nil {
		return nil
	}
	return p.Tags
}

// withTag returns the decoded project with tag added to its tags, or removed
// from them, as it is read back after the edit. tagsNode is its list of tags,
// as it is written: the tag is removed where an item is written as it. A
// project left without fields is null.
func withTag(project any, tagsNode *yaml.Node, tag string, add bool) any {
	fields := map[string]any{}
	if m, ok := project.(map[string]any); ok {
		for k, v := range m {
			fields[k] = v
		}
	}

	old, _ := fields["tags"].([]any)
	var tags []any
	for i, t := range old {
		removed := !add && tagsNode != nil && i < len(tagsNode.Content) && tagsNode.Content[i].Value == tag
		if !removed {
			tags = append(tags, t)
		}
	}
	if add {
		tags = append(tags, tag)
	}

	if len(tags) == 0 {
		delete(fields, "tags")
	} else {
		fields["tags"] = tags
	}
	if len(fields) == 0 {
		return nil
	}
	return fields
}

// flowItems returns where the flow sequence that starts at line[open] ends
// (its `]`), and the text of its items, trimmed. ok is false when it doesn't
// end on the line, or has a nested collection.
func flowItems(line string, open int) (close int, items []string, ok bool) {
	start := open + 1
	inQuote := byte(0)
	add := func(end int) {
		if item := strings.TrimSpace(line[start:end]); item != "" {
			items = append(items, item)
		}
	}

	for i := open + 1; i < len(line); i++ {
		c := line[i]
		switch {
		case inQuote == '\'':
			if c == '\'' {
				// '' is a quote in a single-quoted scalar
				if i+1 < len(line) && line[i+1] == '\'' {
					i++
				} else {
					inQuote = 0
				}
			}
		case inQuote == '"':
			switch c {
			case '\\':
				i++
			case '"':
				inQuote = 0
			}
		// A quote starts a quoted scalar at the start of an item, and is a
		// character of a plain one elsewhere (don't)
		case (c == '\'' || c == '"') && strings.TrimSpace(line[start:i]) == "":
			inQuote = c
		case c == '[' || c == '{':
			return 0, nil, false
		case c == ',':
			add(i)
			start = i + 1
		case c == ']':
			add(i)
			return i, items, true
		}
	}
	return 0, nil, false
}

// byteColumn returns the offset in line of a column as yaml.v3 counts them:
// from 1, in characters.
func byteColumn(line string, column int) int {
	n := 0
	for i := range line {
		n++
		if n == column {
			return i
		}
	}
	return -1
}

// splitLines splits text into its lines, each with its line ending.
func splitLines(text string) []string {
	lines := strings.SplitAfter(text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// lineEnding returns the line ending of a config.
func lineEnding(raw []byte) string {
	if i := strings.IndexByte(string(raw), '\n'); i > 0 && raw[i-1] == '\r' {
		return "\r\n"
	}
	return "\n"
}

// TagSetIn returns the configs of files that give the project the tag: of the
// configs that define it, those that have the tag in its tags, as mani reads
// them (with what is merged in, or an alias). A config that can't be read is
// left out.
func TagSetIn(files []string, name string, tag string) []string {
	var in []string
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		var root yaml.Node
		if err := yaml.Unmarshal(raw, &root); err != nil {
			continue
		}
		node := findChild(findChild(documentNode(&root), "projects"), name)
		if node != nil && slices.Contains(projectTags(node), tag) {
			in = append(in, file)
		}
	}
	return in
}

// ConfigProjectTags returns the projects that the config at configPath defines
// itself, each with the tags that it gives it.
func ConfigProjectTags(configPath string) (map[string][]string, error) {
	configPath, raw, err := readConfigFile(configPath)
	if err != nil {
		return nil, err
	}
	var root yaml.Node
	if err := yaml.Unmarshal(raw, &root); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", configPath, err)
	}

	projects := map[string][]string{}
	if n := findChild(documentNode(&root), "projects"); n != nil && n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			projects[n.Content[i].Value] = projectTags(n.Content[i+1])
		}
	}
	return projects, nil
}
