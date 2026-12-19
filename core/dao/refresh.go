package dao

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alajmo/mani/core"
	"github.com/alajmo/mani/core/sources"
	"github.com/alajmo/mani/core/yamledit"
	"gopkg.in/yaml.v3"
)

// RefreshResult summarizes what RefreshMani did (or would have done in
// --dry-run). Lists are per-source-aggregated; each project appears in
// exactly one bucket.
type RefreshResult struct {
	ConfigPath string
	Added      []Project
	Removed    []Project // gone upstream and pruned (only with prune, when confirmed)

	// DefinedElsewhere holds, by name, the configs other than this one that
	// define a removed project as well (configs that it imports): it is a
	// project still.
	DefinedElsewhere map[string][]string

	Stale []Project // upstream-missing but not pruned (so callers can warn)

	// Unconfirmed are projects that are missing from the listing of their
	// source, when that listing can't show every repo: they may be gone, or
	// be repos that the account logged in to the provider's CLI can't see.
	// They are never pruned.
	Unconfirmed []Project

	// Unresolved are projects that are missing from the listing of their
	// source through a host that may be an ssh host alias of the host of the
	// source: ssh can't tell (it isn't installed, or ssh -G fails). They may
	// be of another instance, and are never pruned.
	Unresolved []Project

	// NotAdded are repositories that are new, and whose name or directory is
	// in use. They are left out, and are reported on every refresh until they
	// are added by hand under another name, or excluded from their source.
	NotAdded []Conflict

	// GoneClones are clones on disk, of no project, of repositories that are
	// gone upstream as far as the listing of their source shows: the listing
	// shows every repository of the account that is logged in, and not
	// these. They are not added, as a project of one would be pruned. The
	// clone of a project that is pruned is one, and so is a clone of a
	// repository that the token of the provider's CLI can't see. ClonedIn is
	// the directory of the clone.
	GoneClones []Conflict

	Kept   []Project
	DryRun bool
}

// fetchFunc fetches repos for a single source and returns them mapped to
// Projects. The default implementation dispatches by provider; tests inject
// a fake.
type fetchFunc func(ctx context.Context, src sources.Source) (sourceRepos, error)

func defaultFetch(ctx context.Context, src sources.Source) (sourceRepos, error) {
	if err := CheckProviderCLI(src); err != nil {
		return sourceRepos{}, err
	}
	return fetchListing(ctx, src)
}

// discoverLocal walks a directory for git repositories. It's a package var
// so tests can substitute a fake; production uses FindVCSystems (the same
// walk `mani init` performs).
var discoverLocal = FindVCSystems

// RefreshMani updates the projects: mapping in configPath from two sources:
// the remote repos returned by each entry in the sources: block (appended,
// and optionally pruned when their upstream is gone), and — when
// auto-discovery is enabled — git repositories found on disk under the
// config's directory but not yet listed (the same local walk `mani init`
// performs, so a freshly `git clone`d repo is picked up). Comments, ordering,
// indentation, blank lines, and custom fields are preserved: the file is
// edited losslessly with the yamledit package and only the touched entries
// are rewritten.
//
// autoDiscovery overrides the config's `auto_discovery` field when non-nil
// (used to plumb the --auto-discovery CLI flag); nil falls back to the field,
// which itself defaults to true.
//
// loaded is the loaded config. Its projects are those of configPath and of
// every config it imports, with resolved (absolute) paths. They tell refresh
// which repositories are projects already, so that a project defined in an
// imported config isn't added to configPath as well. Only the projects in
// configPath itself are ever edited or pruned. A project that targets or tasks
// name is not pruned: the refresh stops with an error. When nil, only the
// projects in configPath are known.
//
// confirmPrune is asked before projects are pruned, with the projects that are
// gone upstream. It is asked once, and before anything is written. When it
// returns false nothing is pruned, and the refresh goes on as it does without
// prune: the projects are reported as stale. When it returns an error (there is
// no one to ask), the refresh stops with it, and nothing is written. When nil,
// prune removes without asking. A dry run writes nothing, and never asks.
//
// If configPath is empty, it's resolved via the standard ACCEPTABLE_FILE_NAMES
// chain in the current directory.
func RefreshMani(configPath string, prune, dryRun bool, autoDiscovery *bool, loaded *Config, confirmPrune func(gone []Project) (bool, error)) (*RefreshResult, error) {
	return refreshMani(configPath, prune, dryRun, defaultFetch, autoDiscovery, loaded, confirmPrune)
}

func refreshMani(configPath string, prune, dryRun bool, fetch fetchFunc, autoDiscovery *bool, loaded *Config, confirmPrune func(gone []Project) (bool, error)) (*RefreshResult, error) {
	var configured []Project
	if loaded != nil {
		configured = loaded.ProjectList
	}
	// The paths of instances are learned from the listings of this refresh
	resetInstancePaths()

	if configPath == "" {
		resolved, err := findManiConfig()
		if err != nil {
			return nil, err
		}
		configPath = resolved
	}

	raw, err := os.ReadFile(configPath)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", configPath, err)
	}

	var root yaml.Node
	if err := yaml.Unmarshal(raw, &root); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", configPath, err)
	}
	doc := documentNode(&root)
	if doc.Kind == 0 || doc.Kind == yaml.DocumentNode && len(doc.Content) == 0 {
		// A config of only comments, or empty: it has nothing yet
		doc = &yaml.Node{Kind: yaml.MappingNode}
	}
	if doc.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s: top-level is not a YAML mapping", configPath)
	}

	// Resolve auto-discovery: explicit flag (non-nil) wins, else the config
	// field, which defaults to true. A field that can't be read is an error
	// with the flag as well.
	autoDisc, err := readAutoDiscovery(doc)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", configPath, err)
	}
	if autoDiscovery != nil {
		autoDisc = *autoDiscovery
	}

	// The sources: block is optional now — a config scaffolded by plain
	// `mani init` has none, yet local discovery still gives refresh useful
	// work. Only error when there's genuinely nothing to do.
	var srcs []sources.Source
	if sourcesNode := findChild(doc, "sources"); sourcesNode != nil {
		if err := sourcesNode.Decode(&srcs); err != nil {
			return nil, fmt.Errorf("decoding sources: %w", err)
		}
		// The top-level tags_from and fetch_desc are the ones of a source that
		// doesn't set them
		defaults, err := readSourceDefaults(doc)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", configPath, err)
		}
		for i := range srcs {
			srcs[i] = defaults.Apply(srcs[i])
		}
	}
	if len(srcs) == 0 && !autoDisc {
		off := "`auto_discovery: false`"
		if autoDiscovery != nil {
			off = "--auto-discovery=false"
		}
		return nil, fmt.Errorf("%s: nothing to refresh — no `sources:` block, and auto-discovery is off (%s)", configPath, off)
	}

	var existing []Project
	if projectsNode := findChild(doc, "projects"); projectsNode != nil {
		// Before the sources are fetched: the config can't be edited
		if err := checkProjectKeys(projectsNode); err != nil {
			return nil, fmt.Errorf("%s: %w", configPath, err)
		}
		existing, err = projectsFromNode(projectsNode)
		if err != nil {
			return nil, fmt.Errorf("decoding projects: %w", err)
		}
	}

	// Paths in configPath are relative to its project_dir
	projectDir, err := projectDirOf(doc, filepath.Dir(configPath))
	if err != nil {
		return nil, err
	}

	for _, src := range srcs {
		if err := src.Validate(); err != nil {
			return nil, fmt.Errorf("%s: %w", configPath, err)
		}
	}

	result := &RefreshResult{ConfigPath: configPath, DryRun: dryRun}

	// Two sources can return the same upstream repo (e.g. a fork mirrored
	// across orgs, or the same source listed twice). diffProjects only knows
	// about `existing`, not what an earlier source already queued, so without
	// this guard the repo is queued once per source. Track by projectKey across
	// all sources so each repo lands at most once.
	//
	// What is stale is tracked by the name of the project: two projects may
	// have the URL of one repo, and both are stale when it is gone.
	addedSeen := make(map[string]bool)
	staleSeen := make(map[string]bool)

	// The projects through a host that ssh can't tell, which may be of a repo
	// of a source: those that a source lists, and those that one doesn't
	guessedListed := map[string]bool{}
	var guessedGone []Project
	var listings []*sourceListing
	var addedBySource [][]Project

	// The hosts that the sources list from, as they are when they are asked:
	// a complete listing that is fetched later may add one
	knownHost := func(host string) bool {
		for _, listing := range listings {
			if listing.hosts[host] {
				return true
			}
		}
		return false
	}

	// Projects that are removed leave their directory to a repo of a source,
	// also of another source than the one that removes them. All sources are
	// therefore diffed before anything is added.
	var gone []Project
	for _, src := range srcs {
		listed, err := fetch(context.Background(), src)
		if err != nil {
			return nil, fmt.Errorf("refreshing %s: %w", src.Label(), err)
		}
		// Before any key is made of a URL of the host of the source
		learnInstances(listed)
		listing := newSourceListing(src, listed, fetch)
		listings = append(listings, listing)

		// A project through an ssh host alias is of the repo on the host of
		// the source
		// When ssh can't tell, it may be: such a project is not the repo on
		// a guess. When the source doesn't list the repo, it is possibly
		// gone, and is never pruned. When it does, the repo is reported
		// when it is new (see ofProject).
		onHost := map[string]string{}
		guessedURL := map[string]string{}
		for _, p := range existing {
			if p.URL == "" {
				continue
			}
			url, guessed, err := listing.onHost(p.URL, knownHost)
			if err != nil {
				return nil, err
			}
			if guessed {
				guessedURL[p.URL] = url
			} else {
				onHost[p.URL] = url
			}
		}
		hostOf := func(url string) string {
			if u, ok := onHost[url]; ok {
				return u
			}
			return url
		}

		// What the source leaves out exists upstream, and is never added
		added, stale, _ := diffProjects(existing, listed.Projects, src.Name(), hostOf)
		var wanted []Project
		for _, p := range added {
			if !listing.leftOut[projectKey(p)] {
				wanted = append(wanted, p)
			}
		}
		addedBySource = append(addedBySource, wanted)

		for _, p := range stale {
			if staleSeen[p.Name] {
				continue
			}

			// The listing leaves out archived repos and forks unless the
			// source includes them, and everything beyond its limit. Those
			// repos still exist. And a listing that can't show every repo
			// can't tell that one is gone.
			state, err := listing.state(existenceKey(hostOf(p.URL)))
			if err != nil {
				return nil, err
			}
			if state == upstreamExists {
				continue
			}
			staleSeen[p.Name] = true

			if state == upstreamUnknown {
				result.Unconfirmed = append(result.Unconfirmed, p)
			} else {
				gone = append(gone, p)
			}
		}

		// Possibly gone when no source lists it: which is known when all
		// of them are read
		for _, p := range existing {
			url, ok := guessedURL[p.URL]
			if !ok || guessedListed[p.Name] {
				continue
			}
			state, err := listing.state(existenceKey(url))
			if err != nil {
				return nil, err
			}
			if state == upstreamExists {
				guessedListed[p.Name] = true
			} else if !slices.ContainsFunc(guessedGone, func(g Project) bool { return g.Name == p.Name }) {
				guessedGone = append(guessedGone, p)
			}
		}
	}
	for _, p := range guessedGone {
		if !guessedListed[p.Name] && !staleSeen[p.Name] {
			staleSeen[p.Name] = true
			result.Unresolved = append(result.Unresolved, p)
		}
	}

	// What is gone upstream is only removed with prune, and only when that is
	// confirmed. The question is asked once for all sources, and here: what
	// follows (the directory and name a removed project leaves behind, and the
	// edit itself) depends on the answer.
	// A project that targets or tasks name would then not exist: nothing is
	// pruned, also not in a dry run
	if prune && len(gone) > 0 && loaded != nil {
		if err := loaded.CheckRemovable(projectNames(gone), configPath); err != nil {
			return nil, fmt.Errorf("%s: %w", configPath, err)
		}
	}
	if prune && len(gone) > 0 && !dryRun && confirmPrune != nil {
		// Not asked about a config that can't be edited: one that can't be
		// written to, or whose projects can't be removed from it
		if err := checkWritable(configPath); err != nil {
			return nil, err
		}
		edited, err := applyProjectEdits(raw, nil, gone, true)
		if err == nil {
			err = verifyProjectEdit(raw, edited, nil, projectNames(gone), nil)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", configPath, err)
		}
		prune, err = confirmPrune(gone)
		if err != nil {
			return nil, err
		}
	}
	removed := map[string]bool{}
	if prune {
		result.Removed = gone
		for _, p := range gone {
			removed[p.Name] = true
		}
		// A removed project that another config defines as well is a
		// project still
		for _, p := range configured {
			if others := p.DefinedElsewhere(configPath); removed[p.Name] && len(others) > 0 {
				if result.DefinedElsewhere == nil {
					result.DefinedElsewhere = map[string][]string{}
				}
				result.DefinedElsewhere[p.Name] = others
			}
		}
	} else {
		result.Stale = gone
	}

	// A new repo is added under its own name, into its own directory. When
	// either is in use it is not added: nothing is renamed or moved to make it
	// fit. It is reported instead, to be added by hand or excluded.
	//
	// The names and directories that are in use are those of the projects there
	// already are, also in imported configs: projects with the same name in
	// different configs are combined into one project. A project that is
	// removed leaves both behind.
	dirOf := func(p Project) string {
		abs, err := core.GetAbsolutePath(projectDir, p.Path, p.Name)
		if err != nil {
			return ""
		}
		return filepath.Clean(abs)
	}
	pl := newPlacer(dirOf, "", knownHost)

	// The URLs of the projects, of this config and of the configs that it
	// imports. A repo is a project when the URL of one is of the repo, in
	// whichever form: through an ssh host alias as well. They are matched now
	// that the paths and ssh hosts of the instances of the sources are known.
	var withURL []Project
	for _, set := range [][]Project{existing, configured} {
		for _, p := range set {
			if p.URL != "" {
				withURL = append(withURL, p)
			}
		}
	}
	// ofProject returns the URLs of the projects that are of the repo of a
	// URL, and a project that may be of it, when ssh can't tell
	ofProject := func(url string) (of []string, maybe *Project) {
		for i, p := range withURL {
			switch same, guessed := repositoryMatch(p.URL, url, knownHost); {
			case same && !guessed:
				of = append(of, p.URL)
			case same && maybe == nil:
				maybe = &withURL[i]
			}
		}
		return of, maybe
	}
	knownDir := map[string]bool{}
	for _, p := range existing {
		knownDir[dirKey(dirOf(p))] = true
		if !removed[p.Name] {
			pl.take(p)
		}
	}
	for _, p := range configured {
		// The paths of the loaded config are absolute
		knownDir[dirKey(p.Path)] = true
		// A project that another config defines as well is a project still
		// when it is removed from this one: it keeps its name and directory
		if !removed[p.Name] || len(p.DefinedElsewhere(configPath)) > 0 {
			pl.take(p)
		}
	}

	// The repos of the sources that are new, in the order of the sources
	type candidate struct {
		project Project
		source  string
	}
	var candidates []candidate
	for i, added := range addedBySource {
		for _, p := range added {
			// Already a project, with the URL of the repo in another form
			// than the one of the source (an ssh host alias), in this config
			// or in an imported one
			of, maybe := ofProject(p.URL)
			if len(of) > 0 {
				continue
			}
			if addedSeen[projectKey(p)] {
				continue
			}
			addedSeen[projectKey(p)] = true

			// A project that may be the repo: it is not added on a guess,
			// and is reported
			if maybe != nil {
				host, _, _ := parseGitURL(maybe.URL)
				sourceHost, _, _ := parseGitURL(p.URL)
				_, dirTaken := pl.owner(dirOf(p))
				pl.conflict(p, srcs[i].Label(), fmt.Sprintf("it may be the project %s, %s: ssh can't tell whether %s is an alias of %s", maybe.Name, maybe.URL, host, sourceHost), !dirTaken)
				continue
			}

			// Already a project, without a URL, in the directory of the repo
			if owner, ok := pl.owner(dirOf(p)); ok && owner.URL == "" {
				continue
			}

			candidates = append(candidates, candidate{project: p, source: srcs[i].Label()})
		}
	}

	// A clone of a repo that is gone upstream stays on disk when its project
	// is pruned. Discovery must not add it back, or the next refresh would
	// prune it again.
	//
	// A URL through an ssh host alias is looked up with the host that the
	// source lists the repo on.
	ofSource := func(url string) (bool, error) { return ofSources(listings, url, knownHost) }
	goneFrom := func(url string) (string, error) { return goneFromSources(listings, url, knownHost) }
	isLeftOut := func(url string) (bool, error) { return leftOutBySources(listings, url, knownHost) }

	// The path of a directory as it is written to the config: relative to
	// project_dir
	writtenPath := func(dir string) string {
		if relPath, err := filepath.Rel(projectDir, dir); err == nil {
			return filepath.ToSlash(relPath)
		}
		return filepath.ToSlash(dir)
	}

	// Local discovery: the git repos on disk, under the directory of the
	// config. The directory that a repo of a source is to be cloned into may
	// hold a clone of another repo, which is known before the repos of the
	// sources are given their place.
	configDir := filepath.Dir(configPath)
	var found []Project
	foundDir := func(p Project) string {
		if filepath.IsAbs(p.Path) {
			return filepath.Clean(p.Path)
		}
		return filepath.Clean(filepath.Join(configDir, p.Path))
	}
	if autoDisc {
		// The clones under the directory of the config, and under
		// project_dir when it is elsewhere, with paths relative to the
		// directory of the config
		for _, root := range discoveryRoots(configDir, projectDir) {
			// A project_dir that is not made yet holds no clones
			if _, err := os.Stat(root); root != configDir && errors.Is(err, fs.ErrNotExist) {
				continue
			}
			clones, err := discoverLocal(root)
			if err != nil {
				return nil, fmt.Errorf("discovering local repositories in %s: %w", root, err)
			}
			for _, p := range clones {
				if root != configDir {
					p.Path = filepath.Join(root, p.Path)
					if rel, err := filepath.Rel(configDir, p.Path); err == nil {
						p.Path = rel
					}
				}
				found = append(found, p)
			}
		}
		// The directory of a project that is removed still holds its clone
		for _, p := range found {
			dir := foundDir(p)
			if _, kept := pl.owner(dir); !kept {
				clone := p
				clone.Path = writtenPath(dir)
				pl.addDisk(dir, clone)
			}
		}
	}

	for _, c := range candidates {
		if pl.placeRepo(c.project, c.source) {
			result.Added = append(result.Added, c.project)
		}
	}

	// What is on disk and not a project yet is added after the repos of the
	// sources. A repo is known by its directory. It's also known by its URL if
	// it is a repo of a source: that one is in the config already, or new, and
	// possibly in another directory (the `path:` of the source). Other repos
	// are not known by their URL: a second clone of a remote, in another
	// directory, is a project of its own, as it is for `mani init`.
	isKnown := func(url string) (bool, error) {
		for _, c := range candidates {
			if knownSameRepository(c.project.URL, url, knownHost) {
				return true, nil
			}
		}
		// Knowing a repo of a source may take a listing to be fetched, which
		// is only needed for a clone of the repo of a project
		of, _ := ofProject(url)
		for _, u := range of {
			for _, of := range []string{u, url} {
				if owned, err := ofSource(of); err != nil || owned {
					return owned, err
				}
			}
		}
		return false, nil
	}
	for _, p := range found {
		dir := foundDir(p)
		if knownDir[dirKey(dir)] {
			continue
		}
		knownDir[dirKey(dir)] = true // guard against the same directory twice

		// The clone of a repo of a source that is added
		if _, ok := pl.owner(dir); ok {
			continue
		}
		// The clone of a repo of a source that is reported, as it is cloned in
		// another directory than its own
		if pl.isClaimed(dir) {
			continue
		}
		if p.URL != "" {
			known, err := isKnown(p.URL)
			if err != nil {
				return nil, err
			}
			if known {
				continue
			}
			// A clone of an archived repo, a fork, or an excluded repo, that
			// its source leaves out
			leftOut, err := isLeftOut(p.URL)
			if err != nil {
				return nil, err
			}
			if leftOut {
				continue
			}
			// It is reported: a repo that the account can't see is missing
			// from the listing as well
			source, err := goneFrom(p.URL)
			if err != nil {
				return nil, err
			}
			if source != "" {
				clone := p
				clone.Path = writtenPath(dir)
				result.GoneClones = append(result.GoneClones, goneClone(clone, source))
				continue
			}
		}

		// The path is relative to project_dir, as it's written to the config
		p.Path = writtenPath(dir)
		// Worktrees discovered on disk aren't emitted by renderProjectLines,
		// so drop them to keep the returned project in step with what's
		// actually written to mani.yaml.
		p.WorktreeList = nil

		if pl.placeClone(p) {
			result.Added = append(result.Added, p)
		}
	}
	result.NotAdded = pl.finish()
	for i := range result.GoneClones {
		c := &result.GoneClones[i]
		_, taken := pl.names[c.Project.Name]
		c.NameFree = !taken && checkProjectName(c.Project.Name) == nil
	}

	result.Kept = keptProjects(existing, result.Added, result.Removed, result.Stale, slices.Concat(result.Unconfirmed, result.Unresolved))

	if len(result.Added) == 0 && len(result.Removed) == 0 {
		return result, nil
	}

	// Apply the additions/removals losslessly: yamledit edits only the
	// touched mapping entries and re-emits every other byte verbatim, so
	// indentation, blank lines, and comments survive untouched.
	edited, err := applyProjectEdits(raw, result.Added, result.Removed, prune)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", configPath, err)
	}

	// Validation gate: the edited config must be valid, and differ in nothing
	// but the added and removed projects, before we touch disk. A latent
	// yamledit bug degrades to "refresh refused to write", never "refresh
	// corrupted my config". A dry run goes through the same checks, so that it
	// doesn't report changes that the real run would refuse.
	if err := verifyProjectEdit(raw, edited, result.Added, projectNames(result.Removed), nil); err != nil {
		return nil, fmt.Errorf("%s: %w", configPath, err)
	}
	if dryRun {
		return result, nil
	}

	// Fetching the sources and confirming a prune take a while. An edit that
	// was made to the config in the meantime must not be overwritten.
	current, err := os.ReadFile(configPath)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", configPath, err)
	}
	if !bytes.Equal(current, raw) {
		return nil, fmt.Errorf("%s was changed while it was being refreshed, nothing is written: run the refresh again", configPath)
	}

	if err := atomicWrite(configPath, edited); err != nil {
		return nil, err
	}
	return result, nil
}

// applyProjectEdits rewrites raw's `projects:` mapping — appending added
// projects and (when prune) removing removed ones — using the lossless
// yamledit engine.
func applyProjectEdits(raw []byte, added, removed []Project, prune bool) ([]byte, error) {
	opened := openFlowProjects(raw)
	ydoc, err := yamledit.Parse(opened)
	if err != nil {
		return nil, fmt.Errorf("parsing config for editing: %w", err)
	}
	projects, err := editableProjects(ydoc, opened)
	if err != nil {
		return nil, err
	}

	// No `projects:` block at all — create one at the root, as `mani project
	// add` does. There is nothing to remove in that case.
	block, fields := indentSteps(ydoc, projects)
	if projects == nil {
		if len(added) == 0 {
			return raw, nil
		}
		var lines []string
		for i, p := range added {
			if i > 0 {
				lines = append(lines, "")
			}
			lines = append(lines, renderProjectBlock(p, block, fields)...)
		}
		ydoc.Root().InsertEntry("projects", lines)
		return ydoc.Bytes(), nil
	}

	if prune {
		for _, p := range removed {
			projects.RemoveEntry(p.Name)
		}
	}
	for _, p := range added {
		projects.InsertEntrySpaced(yamlQuote(p.Name), renderProjectLines(p, fields))
	}
	return ydoc.Bytes(), nil
}

// renderProjectLines renders project p's value as YAML lines, each indented
// `step` spaces relative to the project key. Mirrors the field set the diff
// produces: path is emitted only when it differs from the name.
func renderProjectLines(p Project, step int) []string {
	pad := strings.Repeat(" ", step)
	var lines []string
	if p.Path != "" && p.Path != p.Name {
		lines = append(lines, pad+"path: "+yamlQuote(p.Path))
	}
	if p.URL != "" {
		lines = append(lines, pad+"url: "+yamlQuote(p.URL))
	}
	if p.Desc != "" {
		lines = append(lines, pad+"desc: "+yamlQuote(p.Desc))
	}
	if p.Clone != "" {
		lines = append(lines, pad+"clone: "+yamlQuote(p.Clone))
	}
	if len(p.Tags) > 0 {
		quoted := make([]string, len(p.Tags))
		for i, t := range p.Tags {
			quoted[i] = yamlQuoteFlow(t)
		}
		lines = append(lines, pad+"tags: ["+strings.Join(quoted, ", ")+"]")
	}
	return lines
}

// sourceListing is what a source returned, and on demand what it left out.
type sourceListing struct {
	src     sources.Source
	hosts   map[string]bool // hosts of the repos of the source
	partial bool            // the source can't list every repo that exists
	fetch   fetchFunc

	listed   map[string]bool // keys of the repos in the listing
	complete map[string]bool // keys of all repos upstream, nil until needed

	// leftOut holds the keys of the repos that the source leaves out (excluded,
	// archived, forks), of the listing and of the complete one
	leftOut map[string]bool
}

func newSourceListing(src sources.Source, listed sourceRepos, fetch fetchFunc) *sourceListing {
	l := &sourceListing{
		src:     src,
		hosts:   hostsOf(listed.Projects),
		partial: listed.Partial,
		fetch:   fetch,
		listed:  make(map[string]bool, len(listed.Projects)),
		leftOut: listed.leftOut(src),
	}
	for _, p := range listed.Projects {
		l.listed[projectKey(p)] = true
	}
	return l
}

// upstreamState is what a source knows about a repo.
type upstreamState int

const (
	upstreamExists  upstreamState = iota
	upstreamGone                  // not among the repos, and the source lists all of them
	upstreamUnknown               // not among the repos that the source can list
)

// state reports whether the repo with the given project key exists upstream:
// in the listing of the source, or among the repos that the listing leaves out
// (archived repos and forks unless the source includes them, and everything
// beyond its limit). The complete listing is only fetched when a repo isn't in
// the listing, and only once.
//
// A repo that is in neither is gone, if the source lists every repo there is.
// A partial listing can't tell: the repo may be one that the account that is
// logged in to the provider's CLI can't see.
func (l *sourceListing) state(key string) (upstreamState, error) {
	if l.listed[key] {
		return upstreamExists, nil
	}

	if l.src.Filtered() {
		if err := l.fetchComplete(); err != nil {
			return upstreamUnknown, err
		}
		if l.complete[key] {
			return upstreamExists, nil
		}
	}

	if l.partial {
		return upstreamUnknown, nil
	}
	return upstreamGone, nil
}

// fetchComplete fetches the complete listing of the source, once: every repo,
// with archived repos and forks, and no limit.
func (l *sourceListing) fetchComplete() error {
	if l.complete != nil {
		return nil
	}

	listed, err := l.fetch(context.Background(), l.src.Complete())
	if err != nil {
		return fmt.Errorf("fetching repos for %s: %w", l.src.Label(), err)
	}
	// The complete listing may itself be one that can't show every repo, when
	// the first one could: what is missing from it is then not known to be gone
	l.partial = l.partial || listed.Partial
	learnInstances(listed)
	l.complete = make(map[string]bool, len(listed.Projects))
	for key := range listed.leftOut(l.src) {
		l.leftOut[key] = true
	}
	for _, p := range listed.Projects {
		l.complete[projectKey(p)] = true
	}
	for host := range hostsOf(listed.Projects) {
		l.hosts[host] = true
	}
	return nil
}

// owns reports whether a git URL is of a repo of the source: of its owner, on
// its host. The host is known from the repos that the source lists. When it
// lists none, as when all of them are archived, it is known from the complete
// listing, which is fetched for a URL of the owner.
func (l *sourceListing) owns(rawURL string) (bool, error) {
	if len(l.hosts) == 0 && l.src.Filtered() {
		host, _, ok := parseGitURL(rawURL)
		if !ok || !urlOwnedBy(rawURL, l.src.Name(), map[string]bool{host: true}) {
			return false, nil
		}
		if err := l.fetchComplete(); err != nil {
			return false, err
		}
	}
	return urlOwnedBy(rawURL, l.src.Name(), l.hosts), nil
}

// discoveryRoots returns the directories that refresh discovers clones under:
// the directory of the config, and project_dir when it is outside of it
// (project_dir: ../repos). Not a project_dir that holds the directory of the
// config (.., ~): its other repos are not of the workspace.
//
// The directories are compared as they are, with symlinks resolved: a
// project_dir that is a symlink to a directory elsewhere is walked, as a walk
// doesn't follow one.
func discoveryRoots(configDir, projectDir string) []string {
	within := func(dir, parent string) bool {
		rel, err := filepath.Rel(parent, dir)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	resolve := func(dir string) string {
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			return resolved
		}
		return dir
	}
	config, project := resolve(configDir), resolve(projectDir)
	if within(project, config) || within(config, project) {
		return []string{configDir}
	}
	return []string{configDir, projectDir}
}

// ofSources reports whether a git URL is of a repo of one of the sources of
// listings. A URL through an ssh host alias is looked up with the host that
// the source lists the repo on, as it is in leftOutBySources and
// goneFromSources.
func ofSources(listings []*sourceListing, url string, known func(host string) bool) (bool, error) {
	for _, listing := range listings {
		listed, guessed, err := listing.onHost(url, known)
		if guessed {
			listed = url
		}
		if err != nil {
			return false, err
		}
		if owned, err := listing.owns(listed); err != nil || owned {
			return owned, err
		}
	}
	return false, nil
}

// leftOutBySources reports whether a git URL is of a repo that its source
// leaves out: an archived repo, a fork, or one that it excludes. A clone of
// one is not a project.
func leftOutBySources(listings []*sourceListing, url string, known func(host string) bool) (bool, error) {
	for _, listing := range listings {
		listed, guessed, err := listing.onHost(url, known)
		if guessed {
			listed = url
		}
		if err != nil {
			return false, err
		}
		if out, err := listing.leavesOut(listed); err != nil || out {
			return out, err
		}
	}
	return false, nil
}

// goneFromSources returns the source whose listing takes the repo of a git URL
// for gone upstream, if there is one. A clone of one is not a project: it
// would be pruned. It is reported, as a repo that the account can't see is
// missing from the listing as well.
func goneFromSources(listings []*sourceListing, url string, known func(host string) bool) (string, error) {
	for _, listing := range listings {
		listed, guessed, err := listing.onHost(url, known)
		if guessed {
			listed = url
		}
		if err != nil {
			return "", err
		}
		owned, err := listing.owns(listed)
		if err != nil {
			return "", err
		}
		if !owned {
			continue
		}
		state, err := listing.state(existenceKey(listed))
		if err != nil {
			return "", err
		}
		if state == upstreamGone {
			return listing.src.Label(), nil
		}
	}
	return "", nil
}

// goneClone is the conflict that reports a clone, of no project, of a repo
// that the listing of source takes for gone upstream. Its path is the one
// that it would be added with.
func goneClone(clone Project, source string) Conflict {
	clone.WorktreeList = nil
	c := Conflict{
		Project:  clone,
		Source:   source,
		Reason:   fmt.Sprintf("%s doesn't list it, and lists every repository that the account that is logged in can see", source),
		ClonedIn: clone.Path,
		Gone:     true,
	}
	// It can only be added once its directory is renamed
	if problem, bad := expandedPath(clone.Path); bad {
		c.Reason += fmt.Sprintf(", and its path %s", problem)
		c.Rename = true
	}
	return c
}

// onHost returns a git URL of a repo of the owner of the source on a host that
// the source lists from, through another host (an ssh host alias), as a URL
// on that host: what the listing knows it by. Any other URL is returned as it
// is.
//
// guessed is set when ssh can't tell what the host of the URL is: it may be an
// alias of the host of the source, or the host of another instance. Nothing is
// taken for gone, left out or known on a guess.
func (l *sourceListing) onHost(rawURL string, known func(host string) bool) (url string, guessed bool, err error) {
	host, repo, ok := parseGitURL(rawURL)
	if !ok || l.hosts[host] {
		return rawURL, false, nil
	}
	if !inNamespace(repo, l.src.Name()) {
		return rawURL, false, nil
	}
	// The hosts of a listing that is empty are those of the complete one
	if len(l.hosts) == 0 && l.src.Filtered() {
		if err := l.fetchComplete(); err != nil {
			return "", false, err
		}
	}
	for _, h := range slices.Sorted(maps.Keys(l.hosts)) {
		listed := "https://" + h + "/" + repo
		if same, guessed := repositoryMatch(rawURL, listed, known); same {
			return listed, guessed, nil
		}
	}
	return rawURL, false, nil
}

// leavesOut reports whether a git URL is of a repo that the source leaves out:
// one that its `exclude:` block excludes, by its name or by its topics, an
// archived repo unless the source includes them, or a fork if it doesn't. A
// repo beyond the limit of the source is not left out: it is only not listed.
//
// What a repo is, is only known from a listing. A repo that the listing leaves
// out is looked up in the complete listing, which is fetched once.
//
// The wiki of a repo (owner/name.wiki.git) is left out with the repo.
func (l *sourceListing) leavesOut(rawURL string) (bool, error) {
	key := existenceKey(rawURL)
	if l.leftOut[key] {
		return true, nil
	}
	if owned, err := l.owns(rawURL); err != nil || !owned {
		return false, err
	}
	_, repo, _ := parseGitURL(rawURL)
	if l.src.ExcludesRepo(pathInNamespace(strings.TrimSuffix(repo, ".wiki"), l.src.Name())) {
		return true, nil
	}

	if l.listed[key] {
		return false, nil
	}
	if _, err := l.state(key); err != nil {
		return false, err
	}
	return l.leftOut[key], nil
}

// hostsOf returns the hosts of the URLs of projects.
func hostsOf(projects []Project) map[string]bool {
	hosts := map[string]bool{}
	for _, p := range projects {
		if host, _, ok := parseGitURL(p.URL); ok {
			hosts[host] = true
		}
	}
	return hosts
}

// diffProjects compares existing vs fetched, keyed by URL with Name fallback.
// stale is only the subset of "in existing, not in fetched" whose URL is
// owned by owner on a host of the fetched repos (so we don't prune projects
// from a different remote). Nothing is stale when nothing was fetched: the
// host is not known then, and an empty listing is more likely a problem with
// the provider than every repository being gone. The wiki of a repository
// that is fetched is not stale either.
//
// onHost returns the URL of an existing project on the host that the source
// lists from, when it is through another host (an ssh host alias); nil
// leaves the URLs as they are.
func diffProjects(existing, fetched []Project, owner string, onHost func(url string) string) (added, stale, kept []Project) {
	hosts := hostsOf(fetched)
	if onHost == nil {
		onHost = func(url string) string { return url }
	}
	existingKeyOf := func(p Project) string {
		if p.URL != "" {
			return "url:" + urlKey(onHost(p.URL))
		}
		return projectKey(p)
	}

	existingKey := map[string]Project{}
	for _, p := range existing {
		existingKey[existingKeyOf(p)] = p
	}
	fetchedKey := map[string]Project{}
	for _, p := range fetched {
		fetchedKey[projectKey(p)] = p
	}
	for _, p := range fetched {
		if _, ok := existingKey[projectKey(p)]; ok {
			kept = append(kept, p)
		} else {
			added = append(added, p)
		}
	}
	for _, p := range existing {
		if _, ok := fetchedKey[existingKeyOf(p)]; ok {
			continue
		}
		if p.URL != "" {
			if _, ok := fetchedKey[existenceKey(onHost(p.URL))]; ok {
				continue
			}
		}
		if owner != "" && !urlOwnedBy(onHost(p.URL), owner, hosts) {
			continue
		}
		stale = append(stale, p)
	}
	return added, stale, kept
}

// projectNames returns the names of projects.
func projectNames(projects []Project) []string {
	names := make([]string, len(projects))
	for i, p := range projects {
		names[i] = p.Name
	}
	return names
}

// existenceKey is the key of the repository that a git URL is of, for whether
// it exists upstream: the wiki of a repository (owner/name.wiki.git), which no
// listing shows, exists with the repository.
func existenceKey(rawURL string) string {
	if host, repo, ok := parseGitURL(rawURL); ok {
		return "url:" + host + "/" + strings.TrimSuffix(repo, ".wiki")
	}
	return "url:" + rawURL
}

func projectKey(p Project) string {
	if p.URL != "" {
		return "url:" + urlKey(p.URL)
	}
	return "name:" + p.Name
}

// urlKey returns a key that is the same for every URL of a repository: the
// ssh URL that sources report, and the https or ssh:// URL that a project may
// be configured with. Anything that isn't a remote URL (a local path) is
// returned as it is.
func urlKey(rawURL string) string {
	if host, repo, ok := parseGitURL(rawURL); ok {
		return host + "/" + repo
	}
	return rawURL
}

// parseGitURL splits a remote git URL into its host and the path of the
// repository on that host, without the scheme, user, port and `.git` suffix.
// Both are lower-cased, as hosts and the repository paths of the supported
// providers are case-insensitive. ok is false for anything else, such as a
// local path.
//
//	git@github.com:acme/api.git        -> github.com, acme/api
//	https://github.com/Acme/api        -> github.com, acme/api
//	ssh://git@host.xz:2222/acme/api    -> host.xz, acme/api
func parseGitURL(rawURL string) (host, repo string, ok bool) {
	rawURL = strings.TrimSpace(rawURL)

	web := false
	if strings.Contains(rawURL, "://") {
		u, err := url.Parse(rawURL)
		if err != nil || u.Scheme == "file" {
			return "", "", false
		}
		host, repo = u.Hostname(), u.Path
		web = u.Scheme == "http" || u.Scheme == "https"
	} else {
		// scp-like: [user@]host:path. A host has no slash, and more than one
		// character so that a Windows drive (C:\repos) isn't taken for one.
		var found bool
		host, repo, found = strings.Cut(rawURL, ":")
		if !found || strings.ContainsAny(host, `/\`) {
			return "", "", false
		}
		if i := strings.LastIndex(host, "@"); i >= 0 {
			host = host[i+1:]
		}
		if len(host) < 2 {
			return "", "", false
		}
	}

	// Lower-cased first, so that a suffix .GIT is taken off as well
	host = strings.ToLower(host)
	repo = strings.TrimSuffix(strings.Trim(strings.ToLower(repo), "/"), ".git")
	// The path that the instance is served under is no part of the repo: its
	// ssh URL doesn't have it
	if prefix := instancePath(host); web && prefix != "" {
		repo = strings.TrimPrefix(repo, prefix+"/")
	}
	host, repo = normalizeADO(host, repo)
	if host == "" || repo == "" {
		return "", "", false
	}

	return host, repo, true
}

// normalizeADO turns the URLs of an Azure DevOps repository into one host and
// path, dev.azure.com and org/project/repo, so that its ssh and https URLs are
// of one repository:
//
//	git@ssh.dev.azure.com:v3/org/project/repo              -> org/project/repo
//	https://dev.azure.com/org/project/_git/repo            -> org/project/repo
//	https://dev.azure.com/org/_git/repo                    -> org/repo/repo
//	org@vs-ssh.visualstudio.com:v3/org/project/repo        -> org/project/repo
//	https://org.visualstudio.com/project/_git/repo         -> org/project/repo
//	https://org.visualstudio.com/DefaultCollection/...     -> as above
//
// A repository of the project of its own name has no project in its https URL.
// A name with a space is percent-encoded in the path of an ssh URL, which is
// not decoded as the one of an https URL is.
func normalizeADO(host, repo string) (string, string) {
	switch {
	case host == "ssh.dev.azure.com" || host == "vs-ssh.visualstudio.com":
		repo = strings.TrimPrefix(repo, "v3/")
		if unescaped, err := url.PathUnescape(repo); err == nil {
			repo = unescaped
		}
		return "dev.azure.com", repo
	case strings.HasSuffix(host, ".visualstudio.com"):
		org := strings.TrimSuffix(host, ".visualstudio.com")
		host, repo = "dev.azure.com", org+"/"+strings.TrimPrefix(repo, "defaultcollection/")
	case host != "dev.azure.com":
		return host, repo
	}

	owner, name, found := strings.Cut(repo, "/_git/")
	if !found {
		return host, repo
	}
	if !strings.Contains(owner, "/") {
		owner += "/" + name
	}
	return host, owner + "/" + name
}

// instancePaths holds the path that an instance of Gitea or Forgejo is served
// under, by host. One at https://host/gitea has its repositories at
// https://host/gitea/<owner>/<name>, and at git@host:<owner>/<name> over ssh.
// It is learned from the listings of the sources, and taken off the http(s)
// URLs of the host, so that both URLs are of one repository, of its owner.
//
// It holds the hosts that instances are reached on over ssh as well, when that
// is another host than the one of the instance (git@ssh.gitea.example.com):
// the host of the instance, by its ssh host.
var instancePaths = struct {
	sync.Mutex
	paths    map[string]string
	sshHosts map[string]string
}{paths: map[string]string{}, sshHosts: map[string]string{}}

// resetInstancePaths forgets the paths and ssh hosts of instances, of an
// earlier refresh.
func resetInstancePaths() {
	instancePaths.Lock()
	defer instancePaths.Unlock()
	instancePaths.paths = map[string]string{}
	instancePaths.sshHosts = map[string]string{}
}

// learnInstances records what a listing tells of the instances of its repos:
// the paths that they are served under, and the hosts that they are reached on
// over ssh.
func learnInstances(listed sourceRepos) {
	addInstancePaths(listed.Paths)

	instancePaths.Lock()
	defer instancePaths.Unlock()
	for sshHost, host := range listed.SSHHosts {
		instancePaths.sshHosts[sshHost] = host
	}
}

// instanceHost returns the host of the instance that is reached on host over
// ssh: host itself, unless it is the ssh host of another one: a public host's
// ssh endpoint on port 443, or one that a listing showed.
func instanceHost(host string) string {
	if h, ok := sshEndpoints[host]; ok {
		return h
	}
	instancePaths.Lock()
	defer instancePaths.Unlock()
	if h, ok := instancePaths.sshHosts[host]; ok {
		return h
	}
	return host
}

// sshEndpoints are the hosts that public hosts are reached on over ssh on port
// 443, where port 22 is blocked: ssh://git@ssh.github.com:443/acme/api.git is
// of github.com.
var sshEndpoints = map[string]string{
	"ssh.github.com":       "github.com",
	"altssh.gitlab.com":    "gitlab.com",
	"altssh.bitbucket.org": "bitbucket.org",
}

// addInstancePaths records the paths of instances, by host.
func addInstancePaths(paths map[string]string) {
	instancePaths.Lock()
	defer instancePaths.Unlock()
	for host, path := range paths {
		instancePaths.paths[host] = path
	}
}

func instancePath(host string) string {
	instancePaths.Lock()
	defer instancePaths.Unlock()
	return instancePaths.paths[host]
}

// instancePathOf returns the host of the clone URL of a repository, and the
// path that its instance is served under: what comes before <owner>/<name> in
// the path of the URL (fullName). It is empty for an instance at the root of
// its host.
func instancePathOf(cloneURL, fullName string) (host, path string) {
	u, err := url.Parse(cloneURL)
	if err != nil || fullName == "" {
		return "", ""
	}
	repo := strings.TrimSuffix(strings.Trim(strings.ToLower(u.Path), "/"), ".git")
	prefix, found := strings.CutSuffix(repo, "/"+strings.ToLower(fullName))
	if !found || prefix == "" {
		return "", ""
	}
	return strings.ToLower(u.Hostname()), prefix
}

// publicHosts are hosts of git that no ssh host alias is named after.
var publicHosts = map[string]bool{
	"github.com":    true,
	"gitlab.com":    true,
	"bitbucket.org": true,
	"codeberg.org":  true,
	"gitea.com":     true,
	"dev.azure.com": true,
}

// knownSameRepository reports whether two git URLs are of one repository, and
// not on a guess (see repositoryMatch). Nothing is skipped or taken for a repo
// on a guess.
func knownSameRepository(a, b string, known func(host string) bool) bool {
	same, guessed := repositoryMatch(a, b, known)
	return same && !guessed
}

// repositoryMatch reports whether two git URLs are of one repository: the same
// owner and name, on one host. A repo without a remote is no clone of anything.
//
// The host is the one that is connected to. The host of an ssh URL may be a
// host alias of the ssh config: a clone that is made through one
// (git@work:acme/api.git) is a clone of the repository that a source lists as
// git@github.com:acme/api.git when ssh connects to github.com for work. An
// instance may be reached on another host over ssh than over https
// (git@ssh.gitea.example.com), which its listing shows.
//
// When ssh can't tell what a host is, as when it isn't installed, the host of
// an ssh URL that is not known (a public host, or a host that a source lists
// from) may be an alias of the other one: they are the same repository on a
// guess, and guessed is set. The host of an https URL is never an alias: it is
// the host that is connected to.
func repositoryMatch(a, b string, known func(host string) bool) (same, guessed bool) {
	if a == "" || b == "" {
		return false, false
	}

	hostA, repoA, okA := parseGitURL(a)
	hostB, repoB, okB := parseGitURL(b)
	if !okA || !okB {
		return strings.TrimSpace(a) == strings.TrimSpace(b), false
	}
	if repoA != repoB {
		return false, false
	}
	if hostA == hostB {
		return true, false
	}

	connectedA, okA := connectedHost(a, hostA)
	connectedB, okB := connectedHost(b, hostB)
	if okA && okB {
		return connectedA == connectedB, false
	}
	if instanceHost(hostA) == instanceHost(hostB) {
		return true, false
	}

	mayBeAlias := func(rawURL, host string) bool {
		return isSSHURL(rawURL) && !publicHosts[instanceHost(host)] && (known == nil || !known(host))
	}
	if mayBeAlias(a, hostA) || mayBeAlias(b, hostB) {
		return true, true
	}
	return false, false
}

// connectedHost returns the host of the instance that a git URL is of, with the
// host that it names: for an ssh URL, the host that ssh connects to. ok is
// false when ssh can't tell.
func connectedHost(rawURL, host string) (string, bool) {
	if isSSHURL(rawURL) {
		var ok bool
		if host, ok = sshHostName(host); !ok {
			return "", false
		}
	}
	return instanceHost(host), true
}

// isSSHURL reports whether a git URL is one that git reaches over ssh: an
// scp-like URL (git@host:owner/repo) or an ssh:// one.
func isSSHURL(rawURL string) bool {
	scheme, _, found := strings.Cut(strings.TrimSpace(rawURL), "://")
	if !found {
		return true
	}
	switch strings.ToLower(scheme) {
	case "ssh", "git+ssh", "ssh+git":
		return true
	}
	return false
}

// sshHostNames holds what ssh connects to, by the host that it is asked for.
var sshHostNames = struct {
	sync.Mutex
	names map[string]sshHostNameResult
}{names: map[string]sshHostNameResult{}}

type sshHostNameResult struct {
	name string
	ok   bool
}

// lookupSSHHostName asks ssh what it connects to for a host. It is a variable,
// so that tests don't depend on the ssh config of the machine they run on.
var lookupSSHHostName = sshConfigHostName

// sshHostName returns the host that ssh connects to for host: the HostName of
// an alias in the ssh config, else host itself. ok is false when ssh can't
// tell. ssh is asked once for a host.
func sshHostName(host string) (string, bool) {
	// What isn't a host name is no alias either, and isn't passed to ssh
	if !validSSHHost(host) {
		return host, true
	}

	sshHostNames.Lock()
	defer sshHostNames.Unlock()
	if r, ok := sshHostNames.names[host]; ok {
		return r.name, r.ok
	}
	name, ok := lookupSSHHostName(host)
	sshHostNames.names[host] = sshHostNameResult{name: name, ok: ok}
	return name, ok
}

// validSSHHost reports whether host can be a host name or an alias of the ssh
// config. One that starts with a - would be read by ssh as an option.
func validSSHHost(host string) bool {
	if host == "" || host[0] == '-' || host[0] == '.' {
		return false
	}
	for _, c := range host {
		letter := c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
		if !letter && c != '.' && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

// sshConfigHostName runs `ssh -G`, which prints the configuration that ssh
// would connect to host with, without connecting.
func sshConfigHostName(host string) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ssh", "-G", "--", host).Output()
	if err != nil {
		return "", false
	}
	return parseSSHConfigHostName(string(out))
}

// parseSSHConfigHostName returns the host name of the output of `ssh -G`: the
// value of its line `hostname <name>`.
func parseSSHConfigHostName(out string) (string, bool) {
	for _, line := range strings.Split(out, "\n") {
		if name, found := strings.CutPrefix(strings.TrimSpace(line), "hostname "); found {
			if name = strings.ToLower(strings.TrimSpace(name)); name != "" {
				return name, true
			}
		}
	}
	return "", false
}

// urlOwnedBy reports whether a git URL is a repository of owner on one of
// hosts: the host has to match, and the repository has to be in the namespace
// of owner. Source "bar" matches neither a URL owned by "foobar" nor a
// repository of another "bar" on a different host.
func urlOwnedBy(rawURL, owner string, hosts map[string]bool) bool {
	host, repo, ok := parseGitURL(rawURL)
	if !ok || !hosts[host] {
		return false
	}
	return inNamespace(repo, owner)
}

// inNamespace reports whether the path of a repository (as parseGitURL returns
// it, lower-cased) is in the namespace of owner: a user, an organization, or on
// GitLab a group, with its subgroups, or a subgroup (acme/backend).
func inNamespace(repo, owner string) bool {
	return strings.HasPrefix(repo, strings.ToLower(owner)+"/")
}

// pathInNamespace returns the path of a repository within the namespace of
// owner: its name (api), or on GitLab its path in the group (backend/api), as
// sources name their projects.
func pathInNamespace(repo, owner string) string {
	if rest, found := strings.CutPrefix(repo, strings.ToLower(owner)+"/"); found {
		return rest
	}
	return path.Base(repo)
}

func keptProjects(existing, added, removed, stale, unconfirmed []Project) []Project {
	excluded := map[string]bool{}
	for _, set := range [][]Project{added, removed, stale, unconfirmed} {
		for _, p := range set {
			excluded[projectKey(p)] = true
		}
	}
	var kept []Project
	for _, p := range existing {
		if excluded[projectKey(p)] {
			continue
		}
		kept = append(kept, p)
	}
	return kept
}

// projectDirOf returns the directory that the project paths in a config are
// relative to: its `project_dir`, or the directory of the config when not set.
func projectDirOf(doc *yaml.Node, configDir string) (string, error) {
	var projectDir string
	if n := findChild(doc, "project_dir"); n != nil {
		if err := n.Decode(&projectDir); err != nil {
			return "", fmt.Errorf("decoding project_dir: %w", err)
		}
	}

	return core.GetAbsolutePath(configDir, projectDir, "")
}

// readAutoDiscovery reads the top-level `auto_discovery` field from the parsed
// config document, defaulting to true when absent. Anything but true or false
// is an error: a typo there would add the clones that were to be kept out. It
// is a setting of the config that is refreshed: one in a config that it
// imports is not read.
func readAutoDiscovery(doc *yaml.Node) (bool, error) {
	n := findChild(doc, "auto_discovery")
	if n == nil {
		return true, nil
	}
	// An empty value would be false, and it reads as the default
	if n.ShortTag() == "!!null" {
		return false, fmt.Errorf("line %d: auto_discovery has no value: it takes true or false", n.Line)
	}
	var v bool
	if err := n.Decode(&v); err != nil {
		return false, fmt.Errorf("line %d: auto_discovery is not true or false", n.Line)
	}
	return v, nil
}

// --- yaml.Node helpers --------------------------------------------------

func documentNode(n *yaml.Node) *yaml.Node {
	if n == nil {
		return nil
	}
	if n.Kind == yaml.DocumentNode && len(n.Content) > 0 {
		return n.Content[0]
	}
	return n
}

// findChild looks up a key in a YAML mapping node, returning its value node
// (or nil if absent).
func findChild(mapping *yaml.Node, key string) *yaml.Node {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

// projectsFromNode decodes a `projects:` mapping into []Project, preserving
// only the fields refresh's diff cares about (Name, URL).
func projectsFromNode(projectsNode *yaml.Node) ([]Project, error) {
	// An empty `projects:` key parses as a null scalar; treat it as no
	// projects rather than an error, so refresh can populate it.
	if projectsNode.Kind == yaml.ScalarNode && (projectsNode.Tag == "!!null" || projectsNode.Value == "") {
		return nil, nil
	}
	if projectsNode.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("`projects:` is not a mapping (got kind %d)", projectsNode.Kind)
	}
	var projects []Project
	for i := 0; i+1 < len(projectsNode.Content); i += 2 {
		name := projectsNode.Content[i].Value
		val := projectsNode.Content[i+1]
		p := Project{Name: name, Path: name}
		// Value can be null (shorthand `name:` with no body) or a mapping.
		if val.Kind == yaml.MappingNode {
			var pm map[string]any
			if err := val.Decode(&pm); err != nil {
				return nil, fmt.Errorf("decoding project %q: %w", name, err)
			}
			if u, ok := pm["url"].(string); ok {
				p.URL = u
			}
			if d, ok := pm["desc"].(string); ok {
				p.Desc = d
			}
			if path, ok := pm["path"].(string); ok {
				p.Path = path
			}
		}
		projects = append(projects, p)
	}
	return projects, nil
}

func atomicWrite(path string, data []byte) error {
	// A config that is a symlink is written through the link. Renaming the
	// temp file over the link itself would replace it with a regular file,
	// and leave the file it points to unchanged. The temp file is created
	// next to the target, so that the rename stays within one file system.
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	dir := filepath.Dir(path)
	// Preserve the original file's permissions — os.CreateTemp makes the
	// temp file 0600, which would otherwise silently lock down a config
	// that was previously group/world-readable.
	mode := os.FileMode(0644)
	// The file is replaced by a new one, which must have its owner and group.
	// It can't have its other hard links: they would keep the old content.
	uid, gid, owned := 0, 0, false
	if fi, err := os.Stat(path); err == nil {
		if err := checkWritable(path); err != nil {
			return err
		}
		mode = fi.Mode().Perm()
		var links uint64
		uid, gid, links, owned = fileOwner(fi)
		if owned && links > 1 {
			return fmt.Errorf("%s has %d hard links, and an edit replaces the file: the other links would keep the old config. Nothing is written: remove the other links, or edit the file by hand", path, links)
		}
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-")
	if err != nil {
		return fmt.Errorf("creating temp file: %w", err)
	}
	cleanup := func() { _ = os.Remove(tmp.Name()) }
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("writing temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if owned {
		// Only when they differ: where ownership can't be set, as on some
		// mounts, a change that changes nothing may fail as well
		newUID, newGID := -1, -1
		if fi, err := os.Stat(tmp.Name()); err == nil {
			newUID, newGID, _, _ = fileOwner(fi)
		}
		if newUID != uid || newGID != gid {
			if err := os.Chown(tmp.Name(), uid, gid); err != nil {
				cleanup()
				return fmt.Errorf("an edit replaces %s, and the new file can't have its owner and group (%s): nothing is written. Run mani as the owner of the file, or edit it by hand", path, describeOwner(uid, gid))
			}
		}
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		cleanup()
		return fmt.Errorf("setting permissions on temp file: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		cleanup()
		return fmt.Errorf("replacing %s: %w", path, err)
	}
	return nil
}

// describeOwner names the owner and the group of a file: user:group.
func describeOwner(uid, gid int) string {
	owner, group := strconv.Itoa(uid), strconv.Itoa(gid)
	if u, err := user.LookupId(owner); err == nil {
		owner = u.Username
	}
	if g, err := user.LookupGroupId(group); err == nil {
		group = g.Name
	}
	return owner + ":" + group
}

func findManiConfig() (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for _, name := range ACCEPTABLE_FILE_NAMES {
		candidate := filepath.Join(wd, name)
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("no mani config found in %s (looked for %s)", wd, strings.Join(ACCEPTABLE_FILE_NAMES, ", "))
}
