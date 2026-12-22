package defaults

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

// manyFieldsPod has every kind of field that is pruned, next to similar ones that have defaults
const manyFieldsPod = `{
	"metadata": {"labels": {"app": "a", "command": "b"}, "annotations": {"note": "c"}},
	"spec": {
		"restartPolicy": "Always",
		"nodeSelector": {"disk": "ssd"},
		"affinity": {"podAntiAffinity": {"requiredDuringSchedulingIgnoredDuringExecution": [
			{"topologyKey": "zone", "labelSelector": {"matchLabels": {"app": "a"}, "matchExpressions": [{"key": "a", "operator": "In", "values": ["b"]}]}}
		]}},
		"containers": [{
			"name": "c", "image": "i:1", "imagePullPolicy": "IfNotPresent",
			"command": ["sh"], "args": ["-c", "true"],
			"env": [
				{"name": "A", "value": "1"},
				{"name": "B", "valueFrom": {"configMapKeyRef": {"name": "m", "key": "k", "optional": false}}},
				{"name": "C", "valueFrom": {"secretKeyRef": {"name": "s", "key": "k", "optional": false}}},
				{"name": "D", "valueFrom": {"fieldRef": {"apiVersion": "v1", "fieldPath": "metadata.name"}}},
				{"name": "E", "valueFrom": {"resourceFieldRef": {"resource": "limits.cpu", "divisor": "0"}}},
				{"name": "F", "valueFrom": {"fileKeyRef": {"volumeName": "v", "path": "p", "key": "k", "optional": false}}}
			],
			"ports": [{"containerPort": 80, "protocol": "TCP"}]
		}]
	}
}`

func pruneCases(t *testing.T) map[string]string {
	t.Helper()
	template := strings.TrimSpace(manyFieldsPod)
	cases := map[string]string{
		"pod":        `{"apiVersion":"v1","kind":"Pod",` + template[1:],
		"deployment": `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"a"},"spec":{"replicas":1,"selector":{"matchLabels":{"app":"a"}},"template":` + template + `}}`,
		// its selector is a default that comes from the labels
		"replication controller": `{"apiVersion":"v1","kind":"ReplicationController","metadata":{"name":"a"},"spec":{"replicas":1,"selector":{"app":"a"},"template":{"metadata":{"labels":{"app":"a"}},"spec":{"containers":[]}}}}`,
	}
	fixtures, err := filepath.Glob("../../test/fixtures/*-raw.json")
	if err != nil || len(fixtures) == 0 {
		t.Fatalf("no fixtures found, err: %v", err)
	}
	for _, path := range fixtures {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if items := gjson.GetBytes(data, "items"); items.IsArray() {
			for i, item := range items.Array() {
				cases[fmt.Sprintf("%s item %d", filepath.Base(path), i)] = item.Raw
			}
			continue
		}
		cases[filepath.Base(path)] = string(data)
	}
	return cases
}

// TestPruneKeepsDefaults checks every field of the spec: pruning must not change if it is seen as a default
func TestPruneKeepsDefaults(t *testing.T) {
	for title, in := range pruneCases(t) {
		t.Run(title, func(t *testing.T) {
			pruned := prune(in)
			if !gjson.Valid(pruned) {
				t.Fatalf("not a valid json: %s", pruned)
			}
			var before, after []field
			collectFields(gjson.Get(in, "spec"), "spec", &before)
			collectFields(gjson.Get(pruned, "spec"), "spec", &after)
			kept := map[string]bool{}
			for _, f := range after {
				kept[f.path] = true
			}
			for _, f := range before {
				want, err := isDefault(f.path, f.value, in)
				if err != nil {
					t.Fatal(err)
				}
				if !kept[f.path] {
					if want {
						t.Errorf("%s is a default but was pruned", f.path)
					}
					continue
				}
				have, err := isDefault(f.path, f.value, pruned)
				if err != nil {
					t.Fatal(err)
				}
				if have != want {
					t.Errorf("%s: is default: want %v have %v", f.path, want, have)
				}
			}
		})
	}
}

func TestPruneSize(t *testing.T) {
	var env []string
	for i := range 300 {
		env = append(env, fmt.Sprintf(`{"name":"N%d","value":"v"}`, i))
	}
	in := `{"apiVersion":"v1","kind":"Pod","spec":{"containers":[{"name":"c","image":"i:1","env":[` + strings.Join(env, ",") + `]}]}}`
	var candidates []field
	collectFields(gjson.Get(prune(in), "spec"), "spec", &candidates)
	if len(candidates) != 2 { // name and image
		t.Errorf("expected environment variables not to be tested, have %d candidates", len(candidates))
	}
}

func TestNeatDefaultsWarnsOnce(t *testing.T) {
	warnings := new(bytes.Buffer)
	oldWarnings := Warnings
	Warnings = warnings
	t.Cleanup(func() { Warnings = oldWarnings })

	const in = `{"apiVersion":"v1","kind":"Pod","metadata":{"name":"web"},"spec":{"restartPolicy":"Always","dnsPolicy":"ClusterFirst","containers":[{"name":"c","image":"i:1","ports":[{"containerPort":"80"}]}]}}`
	out, err := NeatDefaults(in)
	if err != nil || out != in {
		t.Errorf("expected the document as it is, have: %v, %s", err, out)
	}
	if have := warnings.String(); strings.Count(have, "\n") != 1 || !strings.HasPrefix(have, `Warning: the default values of Pod "web" were not removed: `) {
		t.Errorf("expected one warning, have: %s", have)
	}
}
