package dao

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/alajmo/mani/core"
)

// Conflict is a repository that is not added to a config, because its name or
// its directory is in use, its name can't be a project name, or it is a clone
// of a repository that is gone upstream (Gone). Nothing is
// renamed or moved to make it fit: it is reported, to be added by hand under
// another name, or excluded.
type Conflict struct {
	Project Project // as it would have been added
	Source  string  // the source that lists it, empty for a repository found on disk
	Reason  string  // what is in its way

	// KeepPath is set when the directory of the repository is free: only its
	// name is in use, and it can be added under another name with its path.
	KeepPath bool

	// ClonedIn is the directory that a repository of a source is cloned in
	// already, when that isn't its own directory: added, it would be cloned a
	// second time. It is added where it is cloned by setting its path. The
	// directory is relative to project_dir, as a path in a config is.
	ClonedIn string

	// NameFree is set when the name of a repository that is cloned in another
	// directory is free: it can be added under its own name.
	NameFree bool

	// Rename is set for a clone in a directory that a config can't name: mani
	// would take its path for another directory. It is added once its
	// directory is renamed.
	Rename bool

	// Gone is set for a clone of a repository that the listing of its source
	// takes for gone upstream: it is not added, as it would be pruned. Its
	// directory is ClonedIn.
	Gone bool
}

// placer gives the repositories that are to be added to a config their place in
// it: a name and a directory that nothing else has. The first one to ask for a
// name or a directory gets it. One that comes later is a Conflict.
type placer struct {
	dirOf func(p Project) string

	// root is the directory that the directories of dirOf are relative to,
	// when they are not absolute
	root string

	// knownHost reports whether a host is one that the sources list from: two
	// repos of one owner and name on two of them are two repos (see
	// repositoryMatch)
	knownHost func(host string) bool

	names map[string]Project // what has a name
	dirs  map[string]Project // what has a directory

	// disk holds what is cloned in the directories that are not of a project.
	// The path of a clone is the one that it would be written with.
	disk map[string]Project

	// claimed holds the directories of disk with a clone of a repository of a
	// source that is not added, because it is cloned there: the clone is that
	// repository, and no project of its own
	claimed map[string]bool

	conflicts []Conflict
}

func newPlacer(dirOf func(p Project) string, root string, knownHost func(host string) bool) *placer {
	return &placer{
		dirOf:     dirOf,
		root:      root,
		knownHost: knownHost,
		names:     map[string]Project{},
		dirs:      map[string]Project{},
		disk:      map[string]Project{},
		claimed:   map[string]bool{},
	}
}

// take records a project that is in the config already.
func (pl *placer) take(p Project) {
	pl.names[p.Name] = p
	pl.dirs[dirKey(pl.dirOf(p))] = p
}

// owner returns the project whose directory is dir.
func (pl *placer) owner(dir string) (Project, bool) {
	p, ok := pl.dirs[dirKey(dir)]
	return p, ok
}

// addDisk records a clone that is found on disk, in dir.
func (pl *placer) addDisk(dir string, clone Project) {
	pl.disk[dirKey(dir)] = clone
}

// placeRepo places a repository of a source, which is cloned into its
// directory on the next sync. It reports whether the repository can be added.
func (pl *placer) placeRepo(p Project, source string) bool {
	dir := pl.dirOf(p)
	owner, dirTaken := pl.owner(dir)

	// A clone of the repository itself in its directory is the repository,
	// cloned already
	var what diskEntry
	held := false
	if !dirTaken {
		what, held = pl.onDisk(dir)
	}
	clonedThere := held && what.repo && knownSameRepository(what.url, p.URL, pl.knownHost)

	// What is in the way of the repository, in its directory or of its name
	invalid := checkProjectName(p.Name)
	holder, nameTaken := pl.names[p.Name]
	var blocked string
	keepPath := false
	switch {
	case held && !clonedThere:
		// Its directory holds a clone of another repository, or something
		// that is not a git repository: the repository would never be
		// cloned, and what is there would be taken for it
		thing := "something that is not a git repository"
		switch {
		case what.repo && what.url != "":
			thing = "a clone of " + what.url
		case what.repo:
			thing = "a repository without a remote"
		}
		blocked = fmt.Sprintf("the directory %s holds %s", displayPath(p), thing)
	case invalid != nil:
		blocked, keepPath = invalidNameReason(invalid), !dirTaken
	case nameTaken:
		blocked, keepPath = fmt.Sprintf("the name %s is taken by %s", p.Name, describeProject(holder)), !dirTaken
	case dirTaken:
		blocked = fmt.Sprintf("the directory %s is the directory of the project %s", displayPath(p), owner.Name)
	}

	// It is cloned, in another directory: added, it would be cloned a second
	// time, into its own. That is what it is reported for, whatever else is
	// in its way: it is added where it is cloned.
	if !clonedThere {
		if diskDir, clone, ok := pl.cloneElsewhere(p); ok {
			reason := fmt.Sprintf("it is cloned in %s, and would be cloned again into %s", displayPath(clone), displayPath(p))
			if blocked != "" {
				reason = fmt.Sprintf("it is cloned in %s, and %s", displayPath(clone), blocked)
			}
			conflict := Conflict{
				Project:  p,
				Source:   source,
				Reason:   reason,
				ClonedIn: displayPath(clone),
			}
			// It can't be added where it is cloned, as mani would read the
			// path of the clone as another directory: once its directory is
			// renamed
			if problem, bad := expandedPath(conflict.ClonedIn); bad {
				conflict.Reason = fmt.Sprintf("it is cloned in %s, whose path %s", conflict.ClonedIn, problem)
				conflict.Rename = true
			}
			pl.claimed[diskDir] = true
			pl.conflicts = append(pl.conflicts, conflict)
			return false
		}
	}

	if blocked != "" {
		pl.conflict(p, source, blocked, keepPath)
		return false
	}

	pl.take(p)
	return true
}

// placeClone places a repository that is found on disk, in a directory that no
// project has. It reports whether the repository can be added.
func (pl *placer) placeClone(p Project) bool {
	if problem, bad := expandedPath(displayPath(p)); bad {
		pl.conflicts = append(pl.conflicts, Conflict{Project: p, Reason: fmt.Sprintf("its path %s %s", displayPath(p), problem), Rename: true})
		return false
	}
	if invalid := checkProjectName(p.Name); invalid != nil {
		pl.conflict(p, "", invalidNameReason(invalid), true)
		return false
	}
	if holder, ok := pl.names[p.Name]; ok {
		pl.conflict(p, "", fmt.Sprintf("the name %s is taken by %s", p.Name, describeProject(holder)), true)
		return false
	}

	pl.take(p)
	return true
}

// cloneElsewhere returns a clone of a repository that is found on disk, in a
// directory that isn't its own, with the directory as a key of disk. Of two,
// it is the one in the directory that sorts first.
func (pl *placer) cloneElsewhere(p Project) (string, Project, bool) {
	for _, dir := range slices.Sorted(maps.Keys(pl.disk)) {
		if clone := pl.disk[dir]; !pl.claimed[dir] && knownSameRepository(clone.URL, p.URL, pl.knownHost) {
			return dir, clone, true
		}
	}
	return "", Project{}, false
}

// isClaimed reports whether the clone in a directory of disk is that of a
// repository of a source that is reported as cloned there.
func (pl *placer) isClaimed(diskDir string) bool {
	return pl.claimed[dirKey(diskDir)]
}

// finish returns the conflicts, once every repository has its place: a
// repository that is cloned in another directory can be added under its name
// if nothing has it.
func (pl *placer) finish() []Conflict {
	for i := range pl.conflicts {
		c := &pl.conflicts[i]
		if c.ClonedIn == "" {
			continue
		}
		_, taken := pl.names[c.Project.Name]
		c.NameFree = !taken && checkProjectName(c.Project.Name) == nil
	}
	return pl.conflicts
}

// diskEntry is what is in a directory: a git repository, with the URL of its
// remote, or something else.
type diskEntry struct {
	repo bool
	url  string
}

// onDisk returns what is in a directory, and whether there is anything: a
// clone that was found on disk, or else what is there now.
func (pl *placer) onDisk(dir string) (diskEntry, bool) {
	if clone, ok := pl.disk[dirKey(dir)]; ok {
		return diskEntry{repo: true, url: clone.URL}, true
	}

	path := dir
	if !filepath.IsAbs(path) {
		path = filepath.Join(pl.root, dir)
	}
	if _, err := os.Stat(path); err != nil {
		return diskEntry{}, false
	}
	// Asked of git only in a repository: in a directory of another one (the
	// workspace), git answers for that one
	if _, err := os.Stat(filepath.Join(path, ".git")); err != nil {
		return diskEntry{}, true
	}
	url, _ := core.GetRemoteURL(path)
	return diskEntry{repo: true, url: url}, true
}

func (pl *placer) conflict(p Project, source, reason string, keepPath bool) {
	pl.conflicts = append(pl.conflicts, Conflict{Project: p, Source: source, Reason: reason, KeepPath: keepPath})
}

// expandedPath returns why the path of a clone that is found on disk can't be
// written to a config, if it can't: mani expands the path of a project, and
// would take it for another directory. A `$` starts an environment variable
// (we$ird is we, when ird isn't set), and a path that starts with `~` is in the
// home directory.
//
// What it returns says what is wrong with the path, without the path: "has a
// `$`, which mani reads as an environment variable".
func expandedPath(path string) (string, bool) {
	slashed := filepath.ToSlash(path)
	switch {
	case strings.Contains(path, "$"):
		return "has a `$`, which mani reads as an environment variable", true
	case slashed == "~" || strings.HasPrefix(slashed, "~/"):
		return "starts with `~`, which mani reads as the home directory", true
	}
	return "", false
}

// invalidNameReason says why a name can't be the name of a project.
func invalidNameReason(invalid *core.ProjectNameInvalid) string {
	if invalid.ReadAs != "" {
		return fmt.Sprintf("the name %s is read by YAML as %s, and a project name must be read as itself", invalid.Name, invalid.ReadAs)
	}
	return fmt.Sprintf("the name %s has a `%c`, and a project name can't have a quote or a bracket", invalid.Name, invalid.Char)
}

// describeProject says which project has a name: all projects in a conflict
// about a name have that name, so they are told apart by their URL.
func describeProject(p Project) string {
	if p.URL != "" {
		return p.URL
	}
	return "a project without a url"
}

// caseInsensitiveFS is set where the file systems ignore the case of names by
// default: Foo and foo are one directory on macOS and Windows.
var caseInsensitiveFS = runtime.GOOS == "darwin" || runtime.GOOS == "windows"

// dirKey returns what tells a directory apart from another one: its path, in
// lower case where the file systems ignore case. Two projects can't have one
// directory.
func dirKey(path string) string {
	path = filepath.Clean(path)
	if caseInsensitiveFS {
		return strings.ToLower(path)
	}
	return path
}

// displayPath is the path of a project as it is written in a config.
func displayPath(p Project) string {
	if p.Path != "" {
		return p.Path
	}
	return p.Name
}
