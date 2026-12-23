package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/davidaparicio/kubectl-neat/v2/pkg/testutil"
	"sigs.k8s.io/yaml"
)

// TestFixturesThroughCmd neats every fixture with the real command line, for each input and output format.
// TestNeat covers the same fixtures without the command line and the conversions.
func TestFixturesThroughCmd(t *testing.T) {
	t.Cleanup(func() { resetRootFlags(t) })
	raws, err := filepath.Glob("../test/fixtures/*-raw.*")
	if err != nil || len(raws) == 0 {
		t.Fatalf("no fixtures found, err: %v", err)
	}
	for _, raw := range raws {
		ext := filepath.Ext(raw)
		want, err := os.ReadFile(strings.TrimSuffix(raw, "-raw"+ext) + "-neat.json")
		if err != nil {
			t.Fatal(err)
		}
		for _, format := range []string{"", "json", "yaml"} {
			t.Run(filepath.Base(raw)+" to "+format, func(t *testing.T) {
				resetRootFlags(t)
				args := []string{"-f", raw}
				if format != "" {
					args = append(args, "-o", format)
				}
				stdout := new(bytes.Buffer)
				rootCmd.SetOut(stdout)
				rootCmd.SetErr(new(bytes.Buffer))
				rootCmd.SetArgs(args)
				if err := rootCmd.Execute(); err != nil {
					t.Fatal(err)
				}

				// without -o, the output has the format of the input
				wantJSON := format == "json" || (format == "" && ext == ".json")
				if isJSON(stdout.Bytes()) != wantJSON {
					t.Fatalf("wrong output format, want json: %v\nhave: %s", wantJSON, stdout)
				}
				have, err := yaml.YAMLToJSON(stdout.Bytes()) // json is valid yaml
				if err != nil {
					t.Fatal(err)
				}
				if equal, err := testutil.JSONEqual(string(have), string(want)); err != nil || !equal {
					t.Errorf("err: %v\nwant: %s\nhave: %s", err, want, have)
				}

				again, err := NeatYAMLOrJSON(stdout.Bytes(), "same")
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(again, stdout.Bytes()) {
					t.Errorf("neating twice is not the same as once\nonce: %s\ntwice: %s", stdout, again)
				}
			})
		}
	}
}

// resetRootFlags sets the flags to their defaults, since they keep their state between executions
func resetRootFlags(t *testing.T) {
	t.Helper()
	*removePaths = nil // setting this flag adds to it
	for _, name := range []string{"file", "output"} {
		flag := rootCmd.Flag(name)
		if err := flag.Value.Set(flag.DefValue); err != nil {
			t.Fatal(err)
		}
		flag.Changed = false
	}
}
