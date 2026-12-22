package cmd

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runRoot executes the command line with the given stdin
func runRoot(t *testing.T, stdin string, args ...string) (string, string, error) {
	t.Helper()
	resetRootFlags(t)
	t.Cleanup(func() {
		resetRootFlags(t)
		rootCmd.SetIn(nil)
	})
	stdout, stderr := new(bytes.Buffer), new(bytes.Buffer)
	rootCmd.SetIn(strings.NewReader(stdin))
	rootCmd.SetOut(stdout)
	rootCmd.SetErr(stderr)
	// cobra takes nil as the arguments of the test binary
	rootCmd.SetArgs(append([]string{}, args...))
	err := rootCmd.Execute()
	return stdout.String(), stderr.String(), err
}

func TestInvalidOutputFormat(t *testing.T) {
	const pod = `{"apiVersion":"v1","kind":"Pod","metadata":{"name":"a"}}`
	for _, format := range []string{"foo", "", "same", "YAML"} {
		stdout, stderr, err := runRoot(t, pod, "--output="+format)
		if err == nil || stdout != "" {
			t.Errorf("format %q: expected an error and no output, have: %v, %q", format, err, stdout)
		}
		if !strings.Contains(stderr, "must be yaml or json") {
			t.Errorf("format %q: the error doesn't tell the valid formats: %s", format, stderr)
		}
	}
}

func TestEmptyInput(t *testing.T) {
	for _, in := range []string{"", " \n\t\n", "null", "null\n", "---\n", "# note\n", "---\nnull\n---\n~\n"} {
		for _, args := range [][]string{nil, {"-o", "json"}, {"-o", "yaml"}} {
			stdout, _, err := runRoot(t, in, args...)
			if !errors.Is(err, errNoDocument) || stdout != "" {
				t.Errorf("input %q, args %v: expected an error and no output, have: %v, %q", in, args, err, stdout)
			}
		}
	}
}

func TestOutputEnding(t *testing.T) {
	const (
		jsonPod = `{"apiVersion":"v1","kind":"Pod","metadata":{"name":"a"}}`
		yamlPod = "apiVersion: v1\nkind: Pod\nmetadata:\n  name: a\n"
		// the newlines at the end belong to the value
		yamlText = "apiVersion: example.com/v1\nkind: Foo\nspec:\n  text: |+\n    a\n\n\n"
	)
	fake := filepath.Join(t.TempDir(), "kubectl")
	oldKubectl := kubectl
	kubectl = fake
	t.Cleanup(func() { kubectl = oldKubectl })

	cases := []struct {
		title, in, format, expect string
	}{
		{"json", jsonPod, "json", jsonPod + "\n"},
		{"json with newlines", jsonPod + "\n\n", "json", jsonPod + "\n"},
		{"yaml", yamlPod, "yaml", yamlPod},
		{"yaml without a newline", strings.TrimSpace(yamlPod), "yaml", yamlPod},
		{"yaml to json", yamlPod, "json", jsonPod + "\n"},
		{"json to yaml", jsonPod, "yaml", yamlPod},
		{"newlines in the last value", yamlText, "yaml", yamlText},
	}
	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			stdout, _, err := runRoot(t, c.in, "-o", c.format)
			if err != nil || stdout != c.expect {
				t.Errorf("err: %v\nwant: %q\nhave: %q", err, c.expect, stdout)
			}
			script := "#!/bin/sh\ncat <<'EOF'\n" + strings.TrimSuffix(c.in, "\n") + "\nEOF\n"
			if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			stdout, _, err = runRoot(t, "", "get", "pods", "-o", c.format)
			if err != nil || stdout != c.expect {
				t.Errorf("get: err: %v\nwant: %q\nhave: %q", err, c.expect, stdout)
			}
		})
	}
}

// TestGetNothing covers 'kubectl get --ignore-not-found', which succeeds without an output
func TestGetNothing(t *testing.T) {
	fake := filepath.Join(t.TempDir(), "kubectl")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldKubectl := kubectl
	kubectl = fake
	t.Cleanup(func() { kubectl = oldKubectl })
	stdout, stderr, err := runRoot(t, "", "get", "pod", "a", "--ignore-not-found")
	if err != nil || stdout != "" || stderr != "" {
		t.Errorf("expected nothing, have: %v, %q, %q", err, stdout, stderr)
	}
}

func TestSubcommandsHaveADescription(t *testing.T) {
	for _, c := range rootCmd.Commands() {
		if c.Short == "" {
			t.Errorf("%s has no description", c.Name())
		}
	}
}

func TestInvalidJSONStream(t *testing.T) {
	const pod = `{"apiVersion":"v1","kind":"Pod","metadata":{"name":"a"}}`
	out, err := NeatYAMLOrJSON([]byte(pod+"\n{abc"), "same")
	if err == nil || !strings.HasPrefix(err.Error(), "document 2: ") || out != nil {
		t.Errorf("expected an error that tells which document is invalid, have: %v, %s", err, out)
	}
}
