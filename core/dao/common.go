package dao

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"

	"github.com/gookit/color"
	"gopkg.in/yaml.v3"

	"github.com/alajmo/mani/core"
)

// completionWithDesc is the shell completion of a name with its description,
// as cobra takes it: "<name>\t<desc>". A completion is a line, so the
// description is its first line, and a name without a description is the name
// alone.
func completionWithDesc(name string, desc string) string {
	desc, _, _ = strings.Cut(strings.TrimSpace(desc), "\n")
	desc = strings.TrimSpace(strings.ReplaceAll(desc, "\t", " "))
	if desc == "" {
		return name
	}
	return name + "\t" + desc
}

// Resource Errors

type ResourceErrors[T any] struct {
	Resource *T
	Errors   []error
}

type Resource interface {
	GetContext() string
	GetContextLine() int
}

func FormatErrors(re Resource, errs []error) error {
	var msg = ""
	partsRe := regexp.MustCompile(`^(?:yaml: )?line (\d+): (.*)`)

	context := re.GetContext()

	// A YAML type error holds an error for each value that couldn't be decoded, each with its own line
	var lineErrs []error
	for _, err := range errs {
		if typeErr, ok := err.(*yaml.TypeError); ok {
			lineErrs = append(lineErrs, core.StringsToErrors(typeErr.Errors)...)
		} else {
			lineErrs = append(lineErrs, err)
		}
	}

	var errPrefix = color.FgRed.Sprintf("error")
	var ptrPrefix = color.FgBlue.Sprintf("-->")
	for _, err := range lineErrs {
		match := partsRe.FindStringSubmatch(err.Error())
		// In-case matching fails, return unformatted error
		if len(match) != 3 {
			contextLine := re.GetContextLine()

			if contextLine == -1 {
				msg = fmt.Sprintf("%s%s: %s\n  %s %s\n\n", msg, errPrefix, err, ptrPrefix, context)
			} else {
				msg = fmt.Sprintf("%s%s: %s\n  %s %s:%d\n\n", msg, errPrefix, err, ptrPrefix, context, contextLine)
			}
		} else {
			msg = fmt.Sprintf("%s%s: %s\n  %s %s:%s\n\n", msg, errPrefix, match[2], ptrPrefix, context, match[1])
		}
	}

	if msg != "" {
		return &core.ConfigErr{Msg: msg}
	}

	return nil
}

// ENV

// checkEnv returns an error for an env that is not a mapping of names to
// values (`env: {branch: main}`), which ParseNodeEnv would read in pairs: a
// list of one entry would make it read past its end.
func checkEnv(node yaml.Node) error {
	n := &node
	if n.Kind == yaml.AliasNode && n.Alias != nil {
		n = n.Alias
	}
	if n.Kind == 0 || n.Kind == yaml.MappingNode || n.Tag == "!!null" {
		return nil
	}
	got := "a single value"
	if n.Kind == yaml.SequenceNode {
		got = "a list"
	}
	return fmt.Errorf("line %d: env is %s: it takes names and their values, as `env: {branch: main}`", node.Line, got)
}

func ParseNodeEnv(node yaml.Node) []string {
	var envs []string
	count := len(node.Content)

	for i := 0; i < count; i += 2 {
		env := fmt.Sprintf("%v=%v", node.Content[i].Value, node.Content[i+1].Value)
		envs = append(envs, env)
	}

	return envs
}

func EvaluateEnv(envList []string) ([]string, error) {
	var envs []string

	for _, arg := range envList {
		kv := strings.SplitN(arg, "=", 2)

		if val, hasPrefix := strings.CutPrefix(kv[1], "$("); hasPrefix {
			if cmdStr, hasSuffix := strings.CutSuffix(val, ")"); hasSuffix {
				cmd := exec.Command("sh", "-c", cmdStr)
				cmd.Env = os.Environ()
				// As in a shell, the value is stdout alone: a warning on stderr
				// is not part of it.
				var stderr bytes.Buffer
				cmd.Stderr = &stderr
				out, err := cmd.Output()
				if err != nil {
					return envs, &core.ConfigEnvFailed{Name: kv[0], Err: string(out) + stderr.String()}
				}

				envs = append(envs, fmt.Sprintf("%v=%v", kv[0], string(out)))
				continue
			}
		}
		envs = append(envs, fmt.Sprintf("%v=%v", kv[0], kv[1]))
	}

	return envs, nil
}

// MergeEnvs Merges environment variables.
// Priority is from highest to lowest (1st env takes precedence over the last entry).
func MergeEnvs(envs ...[]string) []string {
	var mergedEnvs []string
	args := make(map[string]bool)

	for _, part := range envs {
		for _, elem := range part {
			elem = strings.TrimSuffix(elem, "\n")

			kv := strings.SplitN(elem, "=", 2)
			_, ok := args[kv[0]]

			if !ok {
				mergedEnvs = append(mergedEnvs, elem)
				args[kv[0]] = true
			}
		}
	}

	return mergedEnvs
}
