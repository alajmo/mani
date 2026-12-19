package dao

import (
	"reflect"
	"testing"

	"github.com/alajmo/mani/core/provider/ado"
)

func TestProjectFromADORepo_AllTagsOn(t *testing.T) {
	r := ado.Repo{
		Name:      "alpha",
		SSHURL:    "git@ssh.dev.azure.com:v3/acme/main/alpha",
		RemoteURL: "https://acme@dev.azure.com/acme/main/_git/alpha",
	}
	r.Project.Visibility = "private"
	r.Project.Description = "the alpha repo"

	p := ProjectFromADORepo(r, ado.MapOptions{Protocol: "ssh"})
	if p.Name != "alpha" || p.Path != "alpha" {
		t.Fatalf("name/path mismatch: %+v", p)
	}
	if p.URL != "git@ssh.dev.azure.com:v3/acme/main/alpha" {
		t.Fatalf("url mismatch: %s", p.URL)
	}
	// The description is the one of the project of the repository, which every
	// repository in it has: it is not the repository's
	if p.Desc != "" {
		t.Fatalf("desc mismatch: %q", p.Desc)
	}
	want := []string{"private"}
	if !reflect.DeepEqual(p.Tags, want) {
		t.Fatalf("tags mismatch:\n got: %v\nwant: %v", p.Tags, want)
	}
}

func TestProjectFromADORepo_BooleanFlagsArePresenceOnly(t *testing.T) {
	r := ado.Repo{
		Name:       "alpha",
		IsDisabled: true,
		IsFork:     true,
	}
	r.Project.Visibility = "private"

	p := ProjectFromADORepo(r, ado.MapOptions{})
	want := []string{"archived", "fork", "private"}
	if !reflect.DeepEqual(p.Tags, want) {
		t.Fatalf("tags mismatch:\n got: %v\nwant: %v", p.Tags, want)
	}
}

func TestProjectFromADORepo_NoTags(t *testing.T) {
	r := ado.Repo{Name: "a"}
	r.Project.Visibility = "public"
	p := ProjectFromADORepo(r, ado.MapOptions{NoArchivedTag: true, NoForkTag: true, NoVisibilityTag: true})
	if p.Tags != nil {
		t.Fatalf("expected no tags, got %v", p.Tags)
	}
}

func TestProjectFromADORepo_EachKindOfTag(t *testing.T) {
	r := ado.Repo{Name: "a", IsDisabled: true, IsFork: true}
	r.Project.Visibility = "public"
	for _, tt := range []struct {
		opts ado.MapOptions
		want []string
	}{
		{ado.MapOptions{}, []string{"archived", "fork", "public"}},
		{ado.MapOptions{NoArchivedTag: true}, []string{"fork", "public"}},
		{ado.MapOptions{NoForkTag: true}, []string{"archived", "public"}},
		{ado.MapOptions{NoVisibilityTag: true}, []string{"archived", "fork"}},
		{ado.MapOptions{NoArchivedTag: true, NoForkTag: true, NoVisibilityTag: true}, nil},
	} {
		if got := ProjectFromADORepo(r, tt.opts).Tags; !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%+v: tags = %v, want %v", tt.opts, got, tt.want)
		}
	}
}

func TestProjectFromADORepo_VisibilityLowercased(t *testing.T) {
	// ADO visibility is project-level, lowercase "private" or "public"
	r := ado.Repo{Name: "a"}
	r.Project.Visibility = "Private"
	p := ProjectFromADORepo(r, ado.MapOptions{})
	found := false
	for _, tag := range p.Tags {
		if tag == "private" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected `private` in tags, got %v", p.Tags)
	}
}

func TestProjectFromADORepo_Protocol(t *testing.T) {
	r := ado.Repo{
		Name:      "a",
		SSHURL:    "git@ssh.dev.azure.com:v3/acme/main/a",
		RemoteURL: "https://acme@dev.azure.com/acme/main/_git/a",
	}
	for protocol, want := range map[string]string{
		"":      "https://dev.azure.com/acme/main/_git/a",
		"ssh":   r.SSHURL,
		"https": "https://dev.azure.com/acme/main/_git/a",
	} {
		if got := ProjectFromADORepo(r, ado.MapOptions{Protocol: protocol}).URL; got != want {
			t.Errorf("ado %q: url = %q, want %q", protocol, got, want)
		}
	}
}
