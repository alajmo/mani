package dao

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/alajmo/mani/core"
)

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

	// ClonedIn is the directory that a repository of a source is cloned in
	// already, when that isn't its own directory: added, it would be cloned a
	// second time. It is added where it is cloned by setting its path. The
	// directory is relative to project_dir, as a path in a config is.
	ClonedIn string

	// NameFree is set when the name of a repository that is cloned in another
	// directory is free: it can be added under its own name.
	NameFree bool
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
	// sameRepository)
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
	pl.dirs[pl.dirOf(p)] = p
}

// placeRepo places a repository of a source, which is cloned into its
// directory on the next sync. It reports whether the repository can be added.
func (pl *placer) placeRepo(p Project, source string) bool {
	dir := pl.dirOf(p)
	owner, dirTaken := pl.dirs[dir]

	// Its directory holds a clone of another repository, or something that
	// is not a git repository: the repository would never be cloned, and what
	// is there would be taken for it. A clone of the repository itself is
	// the repository, cloned already.
	if !dirTaken {
		what, held := pl.onDisk(dir)
		if held && (!what.repo || !sameRepository(what.url, p.URL, pl.knownHost)) {
			held := "something that is not a git repository"
			switch {
			case what.repo && what.url != "":
				held = "a clone of " + what.url
			case what.repo:
				held = "a repository without a remote"
			}
			pl.conflict(p, source, fmt.Sprintf("the directory %s holds %s", displayPath(p), held), false)
			return false
		}

		// It is cloned, in another directory: added, it would be cloned a
		// second time, into its own
		if !held {
			if diskDir, clone, ok := pl.cloneElsewhere(p); ok {
				pl.claimed[diskDir] = true
				pl.conflicts = append(pl.conflicts, Conflict{
					Project:  p,
					Source:   source,
					Reason:   fmt.Sprintf("it is cloned in %s, and would be cloned again into %s", displayPath(clone), displayPath(p)),
					ClonedIn: displayPath(clone),
				})
				return false
			}
		}
	}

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

// cloneElsewhere returns a clone of a repository that is found on disk, in a
// directory that isn't its own, with the directory as a key of disk. Of two,
// it is the one in the directory that sorts first.
func (pl *placer) cloneElsewhere(p Project) (string, Project, bool) {
	for _, dir := range slices.Sorted(maps.Keys(pl.disk)) {
		if clone := pl.disk[dir]; !pl.claimed[dir] && sameRepository(clone.URL, p.URL, pl.knownHost) {
			return dir, clone, true
		}
	}
	return "", Project{}, false
}

// isClaimed reports whether the clone in a directory of disk is that of a
// repository of a source that is reported as cloned there.
func (pl *placer) isClaimed(diskDir string) bool {
	return pl.claimed[diskDir]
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
		_, invalid := forbiddenNameChar(c.Project.Name)
		c.NameFree = !taken && !invalid
	}
	return pl.conflicts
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

// diskEntry is what is in a directory: a git repository, with the URL of its
// remote, or something else.
type diskEntry struct {
	repo bool
	url  string
}

// onDisk returns what is in a directory, and whether there is anything: a
// clone that was found on disk, or else what is there now.
func (pl *placer) onDisk(dir string) (diskEntry, bool) {
	if clone, ok := pl.disk[dir]; ok {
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
