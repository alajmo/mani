package exec

import (
	"reflect"
	"strings"
	"testing"

	"github.com/alajmo/mani/core/dao"
)

func TestSyncRemotes_KeepsOrigin(t *testing.T) {
	// The url of a project has no credentials, which mani doesn't write to a
	// config, while the origin of its clone may have them: it is kept
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	git(t, dir, "remote", "add", "origin", "https://ci-bot:ghp_SECRET@github.com/other/svc.git")
	git(t, dir, "remote", "add", "stale", "https://github.com/stale/svc.git")
	git(t, dir, "remote", "add", "mirror", "https://bot:token@github.com/mirror/svc.git")

	project := dao.Project{
		Name: "svc",
		Path: dir,
		URL:  "https://github.com/other/svc.git",
		RemoteList: []dao.Remote{
			{Name: "upstream", URL: "https://github.com/up/svc.git"},
			{Name: "mirror", URL: "https://github.com/mirror/svc.git"},
		},
	}
	if err := syncRemotes(project); err != nil {
		t.Fatal(err)
	}

	names := strings.Split(strings.TrimSpace(git(t, dir, "remote")), "\n")
	if want := []string{"mirror", "origin", "upstream"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("remotes = %v, want %v", names, want)
	}
}
