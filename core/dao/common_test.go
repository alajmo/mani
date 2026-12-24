package dao

import (
	"errors"
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/alajmo/mani/core"
)

func TestEnv_ParseNodeEnv(t *testing.T) {
	tests := []struct {
		name     string
		input    yaml.Node
		expected []string
	}{
		{
			name: "basic env variables",
			input: yaml.Node{
				Content: []*yaml.Node{
					{Value: "KEY1"},
					{Value: "value1"},
					{Value: "KEY2"},
					{Value: "value2"},
				},
			},
			expected: []string{
				"KEY1=value1",
				"KEY2=value2",
			},
		},
		{
			name: "empty env",
			input: yaml.Node{
				Content: []*yaml.Node{},
			},
			expected: []string{},
		},
		{
			name: "env with special characters",
			input: yaml.Node{
				Content: []*yaml.Node{
					{Value: "PATH"},
					{Value: "/usr/bin:/bin"},
					{Value: "URL"},
					{Value: "http://example.com"},
				},
			},
			expected: []string{
				"PATH=/usr/bin:/bin",
				"URL=http://example.com",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ParseNodeEnv(tt.input)
			if !equalStringSlices(result, tt.expected) {
				t.Errorf("expected %v, got %v", tt.expected, result)
			}
		})
	}
}

func TestEnv_EvaluateEnv(t *testing.T) {
	tests := []struct {
		name     string
		input    []string
		expected []string
	}{
		{
			name:     "plain value",
			input:    []string{"KEY=value"},
			expected: []string{"KEY=value"},
		},
		{
			name:     "command",
			input:    []string{"KEY=$(echo value)"},
			expected: []string{"KEY=value\n"},
		},
		{
			name:     "stderr of a command is not part of the value",
			input:    []string{"KEY=$(echo warning >&2; echo value)"},
			expected: []string{"KEY=value\n"},
		},
		{
			name:     "command that only writes to stderr",
			input:    []string{"KEY=$(echo warning >&2)"},
			expected: []string{"KEY="},
		},
		{
			name:     "stderr redirected to stdout",
			input:    []string{"KEY=$({ echo value >&2; } 2>&1)"},
			expected: []string{"KEY=value\n"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := EvaluateEnv(tt.input)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !equalStringSlices(result, tt.expected) {
				t.Errorf("expected %q, got %q", tt.expected, result)
			}
		})
	}
}

func TestEnv_EvaluateEnvFailure(t *testing.T) {
	_, err := EvaluateEnv([]string{"KEY=$(echo out; echo reason >&2; exit 3)"})

	var envErr *core.ConfigEnvFailed
	if !errors.As(err, &envErr) {
		t.Fatalf("expected a ConfigEnvFailed error, got %v", err)
	}
	if envErr.Name != "KEY" {
		t.Errorf("expected the error to name KEY, got %q", envErr.Name)
	}
	for _, want := range []string{"out", "reason"} {
		if !strings.Contains(envErr.Err, want) {
			t.Errorf("expected the error to have %q, got %q", want, envErr.Err)
		}
	}
}

func TestEnv_MergeEnvs(t *testing.T) {
	tests := []struct {
		name     string
		inputs   [][]string
		expected []string
	}{
		{
			name: "basic merge",
			inputs: [][]string{
				{"KEY1=value1", "KEY2=value2"},
				{"KEY3=value3"},
			},
			expected: []string{
				"KEY1=value1",
				"KEY2=value2",
				"KEY3=value3",
			},
		},
		{
			name: "override priority",
			inputs: [][]string{
				{"KEY1=override"},
				{"KEY1=original", "KEY2=value2"},
			},
			expected: []string{
				"KEY1=override",
				"KEY2=value2",
			},
		},
		{
			name: "empty inputs",
			inputs: [][]string{
				{},
				{},
			},
			expected: []string{},
		},
		{
			name: "with newline characters",
			inputs: [][]string{
				{"KEY1=value1\n", "KEY2=value2\n"},
				{"KEY3=value3\n"},
			},
			expected: []string{
				"KEY1=value1",
				"KEY2=value2",
				"KEY3=value3",
			},
		},
		{
			name: "complex values",
			inputs: [][]string{
				{"PATH=/usr/bin:/bin", "URL=http://example.com"},
				{"DEBUG=true", "PATH=/custom/path"},
			},
			expected: []string{
				"PATH=/usr/bin:/bin",
				"URL=http://example.com",
				"DEBUG=true",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := MergeEnvs(tt.inputs...)
			if !equalStringSlices(result, tt.expected) {
				t.Errorf("expected %v, got %v", tt.expected, result)
			}
		})
	}
}

func TestMain(m *testing.M) {
	// ssh connects to every host as it is named: the ssh config of the machine
	// that the tests run on is not read
	lookupSSHHostName = func(host string) (string, bool) { return host, true }
	os.Exit(m.Run())
}

// fakeSSHConfig makes ssh connect to the hosts of aliases for the aliases, and
// to every other host as it is named. With ok false, ssh can't tell what a
// host is, as when it isn't installed.
func fakeSSHConfig(t *testing.T, aliases map[string]string, ok bool) {
	t.Helper()
	prev := lookupSSHHostName
	resetSSHHostNames()
	lookupSSHHostName = func(host string) (string, bool) {
		if !ok {
			return "", false
		}
		if h, found := aliases[host]; found {
			return h, true
		}
		return host, true
	}
	t.Cleanup(func() {
		lookupSSHHostName = prev
		resetSSHHostNames()
	})
}

// resetSSHHostNames forgets what ssh connects to.
func resetSSHHostNames() {
	sshHostNames.Lock()
	defer sshHostNames.Unlock()
	sshHostNames.names = map[string]sshHostNameResult{}
}

// sameRepository reports whether two git URLs are of one repository, also on a
// guess (see repositoryMatch).
func sameRepository(a, b string, known func(host string) bool) bool {
	same, _ := repositoryMatch(a, b, known)
	return same
}
