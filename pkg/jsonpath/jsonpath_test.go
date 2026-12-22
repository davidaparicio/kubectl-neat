package jsonpath

import (
	"encoding/json"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// TestJoin checks that a path leads to its key, and only to it, in both gjson and sjson
func TestJoin(t *testing.T) {
	keys := []string{
		"plain",
		"kubectl.kubernetes.io/last-applied-configuration",
		":8080", "a:b", "0", "-1", "a*", "a?", "a|b", "#", "@this", "!a", `a\b`, `a"b`, "{a}", "[a]", "a b", "é",
	}
	for _, key := range keys {
		t.Run(key, func(t *testing.T) {
			// the siblings are what a badly escaped path could match
			data := map[string]map[string]string{"parent": {key: "want", "sibling": "s", "a": "s", "ab": "s", "8080": "s"}}
			in, err := json.Marshal(data)
			if err != nil {
				t.Fatal(err)
			}
			path := Join(Join("", "parent"), key)
			if have := gjson.GetBytes(in, path).String(); have != "want" {
				t.Errorf("gjson: path %q leads to %q", path, have)
			}

			out, err := sjson.DeleteBytes(in, path)
			if err != nil {
				t.Fatal(err)
			}
			delete(data["parent"], key)
			want, err := json.Marshal(data)
			if err != nil {
				t.Fatal(err)
			}
			if string(out) != string(want) {
				t.Errorf("sjson: after deleting %q\nwant: %s\nhave: %s", path, want, out)
			}
		})
	}

	// a key at the root has to be escaped too
	if have := gjson.Get(`{"a.b":"want","a":{"b":"nested"}}`, Join("", "a.b")).String(); have != "want" {
		t.Errorf("root key: have %q", have)
	}
}
