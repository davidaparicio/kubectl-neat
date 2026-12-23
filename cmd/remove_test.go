package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemove(t *testing.T) {
	const (
		service     = `{"apiVersion":"v1","kind":"Service","metadata":{"name":"a"},"spec":{"clusterIP":"10.0.0.1","ipFamilies":["IPv4"],"ports":[{"port":80}]}}`
		neatService = `{"apiVersion":"v1","kind":"Service","metadata":{"name":"a"},"spec":{"ports":[{"port":80}]}}`
		annotated   = `{"apiVersion":"example.com/v1","kind":"Foo","metadata":{"annotations":{"example.com/a":"1"},"name":"a"}}`
	)
	serviceArgs := []string{"--remove", "spec.clusterIP", "--remove=spec.ipFamilies"}
	cases := []struct {
		title, in string
		args      []string
		expect    string
	}{
		{"json", service, serviceArgs, neatService + "\n"},
		{"documents", service + service, serviceArgs, neatService + "\n" + neatService + "\n"},
		{
			"list", `{"apiVersion":"v1","kind":"List","items":[` + service + `,` + annotated + `]}`, serviceArgs,
			`{"apiVersion":"v1","kind":"List","items":[` + neatService + `,` + annotated + `]}` + "\n",
		},
		{
			"typed list", `{"apiVersion":"v1","kind":"ServiceList","items":[{"metadata":{"name":"a"},"spec":{"clusterIP":"10.0.0.1"}}]}`,
			[]string{"--remove", "spec.clusterIP"},
			`{"apiVersion":"v1","kind":"ServiceList","items":[{"metadata":{"name":"a"},"spec":{}}]}` + "\n",
		},
		{
			"key with dots, and a parent left empty", annotated, []string{"--remove", `metadata.annotations.example\.com/a`},
			`{"apiVersion":"example.com/v1","kind":"Foo","metadata":{"name":"a"}}` + "\n",
		},
		{"path that isn't there", annotated, []string{"--remove", "spec.a.b", "--remove", "metadata.name.a"}, annotated + "\n"},
	}
	fake := filepath.Join(t.TempDir(), "kubectl")
	oldKubectl := kubectl
	kubectl = fake
	t.Cleanup(func() { kubectl = oldKubectl })
	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			stdout, _, err := runRoot(t, c.in, c.args...)
			if err != nil || stdout != c.expect {
				t.Errorf("err: %v\nwant: %s\nhave: %s", err, c.expect, stdout)
			}
			// it fails if the paths are passed to kubectl
			script := "#!/bin/sh\n[ \"$*\" = 'get -o json svc a' ] || exit 1\ncat <<'EOF'\n" + c.in + "\nEOF\n"
			if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			args := append([]string{"get", "-o", "json"}, c.args...)
			stdout, _, err = runRoot(t, "", append(args, "svc", "a")...)
			if err != nil || stdout != c.expect {
				t.Errorf("get: err: %v\nwant: %s\nhave: %s", err, c.expect, stdout)
			}
		})
	}
}

func TestRemoveInvalidPath(t *testing.T) {
	const pod = `{"apiVersion":"v1","kind":"Pod","metadata":{"name":"a"}}`
	for _, path := range []string{"", ".spec", "spec.", "spec..a", `spec\`, `metadata.annotations["a"]`, "{spec}", "spec.*", "spec.#.a", "spec|a"} {
		stdout, _, err := runRoot(t, pod, "--remove", path)
		if err == nil || !strings.Contains(err.Error(), "invalid path") || stdout != "" {
			t.Errorf("path %q: expected an error and no output, have: %v, %q", path, err, stdout)
		}
	}
	const service = `{"apiVersion":"v1","kind":"Service","spec":{"ports":[{"port":1},{"port":2}]}}`
	for _, path := range []string{"spec.ports.0", "spec.ports.-1", "spec.ports.0.port", "spec.ports.port"} {
		stdout, _, err := runRoot(t, service, "--remove", path)
		if err == nil || !strings.Contains(err.Error(), "spec.ports is a list") || stdout != "" {
			t.Errorf("path %q: expected an error and no output, have: %v, %q", path, err, stdout)
		}
	}
	if _, _, err := runRoot(t, "", "get", "pod", "--remove"); err == nil || !strings.Contains(err.Error(), "needs an argument") {
		t.Errorf("expected an error about the missing path, have: %v", err)
	}
}

func TestRemoveWarning(t *testing.T) {
	const in = `{"apiVersion":"v1","kind":"List","items":[
		{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"a","uid":"u","annotations":{"example.com/a":"1"}},"data":{"1":"x"}},
		{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"b"}}]}`
	cases := []struct {
		title, path string
		warns       bool
	}{
		{"misspelled", "dta", true},
		{"dot that isn't escaped", "metadata.annotations.example.com/a", true},
		{"only in one item", `metadata.annotations.example\.com/a`, false},
		{"already removed by neat", "metadata.uid", false},
		{"number that is a key", "data.1", false},
	}
	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			stdout, stderr, err := runRoot(t, in, "--remove", c.path)
			if err != nil || stdout == "" {
				t.Errorf("expected an output, have: %v, %q", err, stdout)
			}
			if warned := strings.Contains(stderr, "--remove "+c.path+" matched nothing"); warned != c.warns {
				t.Errorf("want a warning: %v, have: %q", c.warns, stderr)
			}
		})
	}
}
