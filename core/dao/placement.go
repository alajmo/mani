package dao

import "fmt"

// Conflict is a repository that is not added to a config, because its name or
// its directory is in use, or its name can't be a project name. Nothing is
// renamed or moved to make it fit: it is reported, to be added by hand under
// another name, or excluded.
type Conflict struct {
	Project Project // as it would have been added
	Source  string  // the source that lists it, empty for a repository found on disk
	Reason  string  // what is in its way

	// KeepPath is set when the directory of the repository is free: only its
	// name is in use, and it can be added under another name with its path.
	KeepPath bool
}

// placer gives the repositories that are to be added to a config their place in
// it: a name and a directory that nothing else has. The first one to ask for a
// name or a directory gets it. One that comes later is a Conflict.
type placer struct {
	dirOf func(p Project) string

	names map[string]Project // what has a name
	dirs  map[string]Project // what has a directory

	// disk holds what is cloned in the directories that are not of a project
	disk map[string]Project

	conflicts []Conflict
}

func newPlacer(dirOf func(p Project) string) *placer {
	return &placer{
		dirOf: dirOf,
		names: map[string]Project{},
		dirs:  map[string]Project{},
		disk:  map[string]Project{},
	}
}

// take records a project that is in the config already.
func (pl *placer) take(p Project) {
	pl.names[p.Name] = p
	pl.dirs[pl.dirOf(p)] = p
}

// placeRepo places a repository of a source, which is cloned into its
// directory on the next sync. It reports whether the repository can be added.
func (pl *placer) placeRepo(p Project, source string) bool {
	dir := pl.dirOf(p)

	// A clone of another repository is in its directory: the repository would
	// never be cloned, and that clone would be taken for it
	if clone, ok := pl.disk[dir]; ok && !sameRepository(clone.URL, p.URL) {
		what := "a repository without a remote"
		if clone.URL != "" {
			what = "a clone of " + clone.URL
		}
		pl.conflict(p, source, fmt.Sprintf("the directory %s holds %s", displayPath(p), what), false)
		return false
	}

	owner, dirTaken := pl.dirs[dir]
	if pl.nameInvalid(p, source, !dirTaken) {
		return false
	}
	if holder, ok := pl.names[p.Name]; ok {
		pl.conflict(p, source, fmt.Sprintf("the name %s is taken by %s", p.Name, describeProject(holder)), !dirTaken)
		return false
	}
	if dirTaken {
		pl.conflict(p, source, fmt.Sprintf("the directory %s is the directory of the project %s", displayPath(p), owner.Name), false)
		return false
	}

	pl.take(p)
	return true
}

// placeClone places a repository that is found on disk, in a directory that no
// project has. It reports whether the repository can be added.
func (pl *placer) placeClone(p Project) bool {
	if pl.nameInvalid(p, "", true) {
		return false
	}
	if holder, ok := pl.names[p.Name]; ok {
		pl.conflict(p, "", fmt.Sprintf("the name %s is taken by %s", p.Name, describeProject(holder)), true)
		return false
	}

	pl.take(p)
	return true
}

// nameInvalid records a repository whose name is not a valid project name, and
// reports whether it is one. Its name is the name of its directory: it can be
// added under another name, and keep that directory when it's free.
func (pl *placer) nameInvalid(p Project, source string, keepPath bool) bool {
	c, bad := forbiddenNameChar(p.Name)
	if bad {
		pl.conflict(p, source, invalidNameReason(p.Name, c), keepPath)
	}
	return bad
}

func (pl *placer) conflict(p Project, source, reason string, keepPath bool) {
	pl.conflicts = append(pl.conflicts, Conflict{Project: p, Source: source, Reason: reason, KeepPath: keepPath})
}

// invalidNameReason says why name can't be the name of a project.
func invalidNameReason(name string, c rune) string {
	return fmt.Sprintf("the name %s has a `%c`, and a project name can't have a quote or a bracket", name, c)
}

// describeProject says which project has a name: all projects in a conflict
// about a name have that name, so they are told apart by their URL.
func describeProject(p Project) string {
	if p.URL != "" {
		return p.URL
	}
	return "a project without a url"
}

// displayPath is the path of a project as it is written in a config.
func displayPath(p Project) string {
	if p.Path != "" {
		return p.Path
	}
	return p.Name
}
