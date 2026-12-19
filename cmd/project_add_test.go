package cmd

import "testing"

func TestIsRepoShorthand(t *testing.T) {
	for arg, want := range map[string]bool{
		"acme/api":              true,
		"acme/backend/api":      true,
		"acme/Malmö/service@v2": true, // an @ is in the name of a repository of Azure DevOps
		"acme/api.git":          true,

		// Paths of the file system
		"./libs/x": false,
		"../x":     false,
		"/srv/x":   false,
		"~/x":      false,
		`a\b/c`:    false,

		// A URL, or an ssh host alias, which is a name
		"work:acme/api":               false,
		"git@github.com:acme/api.git": false,
		"https://github.com/a/b":      false,

		"api": false,
	} {
		if got := isRepoShorthand(arg); got != want {
			t.Errorf("%q: got %v; want %v", arg, got, want)
		}
	}
}
