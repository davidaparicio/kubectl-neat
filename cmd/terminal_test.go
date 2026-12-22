package cmd

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
)

// TestInteractive covers running with and without an input when stdin is a terminal
func TestInteractive(t *testing.T) {
	const pod = `{"apiVersion":"v1","kind":"Pod","metadata":{"name":"a"}}`
	oldIsTerminal := isTerminal
	t.Cleanup(func() {
		isTerminal = oldIsTerminal
		rootCmd.SetIn(nil)
	})

	cases := []struct {
		title    string
		args     []string
		terminal bool
		out      string // prefix of stdout
	}{
		{title: "terminal", terminal: true, out: "Usage:"},
		{title: "terminal with output format", args: []string{"-o", "json"}, terminal: true, out: "Usage:"},
		{title: "terminal with explicit stdin", args: []string{"-f", "-"}, terminal: true, out: `{"apiVersion"`},
		{title: "terminal with file", args: []string{"-f", "../test/fixtures/pod1-raw.yaml"}, terminal: true, out: "apiVersion"},
		{title: "not a terminal", out: `{"apiVersion"`},
	}
	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			// flags keep their state between executions
			for _, name := range []string{"file", "output"} {
				flag := rootCmd.Flag(name)
				_ = flag.Value.Set(flag.DefValue)
				flag.Changed = false
			}
			isTerminal = func(io.Reader) bool { return c.terminal }
			stdout := new(bytes.Buffer)
			rootCmd.SetIn(strings.NewReader(pod))
			rootCmd.SetOut(stdout)
			rootCmd.SetErr(new(bytes.Buffer))
			rootCmd.SetArgs(c.args)
			if err := rootCmd.Execute(); err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(stdout.String(), c.out) {
				t.Errorf("stdout: want prefix %q have %q", c.out, stdout)
			}
		})
	}
}

func TestIsTerminal(t *testing.T) {
	devNull, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = devNull.Close() }()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	defer func() { _ = w.Close() }()
	for title, in := range map[string]io.Reader{"buffer": new(bytes.Buffer), "null device": devNull, "pipe": r} {
		if isTerminal(in) {
			t.Errorf("%s is not a terminal", title)
		}
	}

	pty, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no pseudo terminals here: %v", err)
	}
	defer func() { _ = pty.Close() }()
	if !isTerminal(pty) {
		t.Error("a pseudo terminal is a terminal")
	}
}
