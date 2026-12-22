package cmd

import (
	"strings"
	"testing"

	"github.com/davidaparicio/kubectl-neat/v2/pkg/testutil"
)

const (
	rawPodBody  = `"metadata":{"name":"a","uid":"u"},"spec":{"nodeName":"n","dnsPolicy":"ClusterFirst","containers":[{"name":"c","image":"i:1","imagePullPolicy":"IfNotPresent"}],"tolerations":[{"key":"node.kubernetes.io/not-ready","operator":"Exists","effect":"NoExecute","tolerationSeconds":300}]},"status":{"phase":"Running"}`
	neatPodBody = `"metadata":{"name":"a"},"spec":{"containers":[{"name":"c","image":"i:1"}]}`
)

// TestNeatListItemError covers items that can't be neated: it must not look like they were
func TestNeatListItemError(t *testing.T) {
	const (
		good = `{"apiVersion":"v1","kind":"Pod",` + rawPodBody + `}`
		bad  = `{"apiVersion":"v1","kind":"Pod","metadata":{"name":"bad","labels":{"a":1}}}`
	)
	cases := []struct{ title, in, err string }{
		{"invalid labels", `{"apiVersion":"v1","kind":"List","items":[` + good + `,` + bad + `]}`, "item 2 (bad): "},
		{"null item", `{"apiVersion":"v1","kind":"List","items":[null,` + good + `]}`, "item 1: "},
		{"typed list", `{"apiVersion":"v1","kind":"PodList","items":[` + good + `,` + bad + `]}`, "item 2 (bad): "},
	}
	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			out, err := NeatYAMLOrJSON([]byte(c.in), "same")
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("want an error with %q, have: %v\noutput: %s", c.err, err, out)
			}
		})
	}
}

// TestNeatList covers lists, also of a single kind. The api server leaves the kind out of the items of those.
func TestNeatList(t *testing.T) {
	cases := []struct{ title, data, expect string }{
		{
			title:  "items without a kind",
			data:   `{"apiVersion":"v1","kind":"PodList","metadata":{"resourceVersion":"1"},"items":[{` + rawPodBody + `},{` + rawPodBody + `}]}`,
			expect: `{"apiVersion":"v1","kind":"PodList","items":[{` + neatPodBody + `},{` + neatPodBody + `}]}`,
		},
		{
			title:  "items with a kind",
			data:   `{"apiVersion":"v1","kind":"PodList","metadata":{"resourceVersion":"1"},"items":[{"apiVersion":"v1","kind":"Pod",` + rawPodBody + `}]}`,
			expect: `{"apiVersion":"v1","kind":"PodList","items":[{"apiVersion":"v1","kind":"Pod",` + neatPodBody + `}]}`,
		},
		{
			title:  "custom resources",
			data:   `{"apiVersion":"example.com/v1","kind":"FooList","metadata":{"continue":"","resourceVersion":"1"},"items":[{"apiVersion":"example.com/v1","kind":"Foo","metadata":{"name":"a","uid":"u"},"spec":{"dnsPolicy":"ClusterFirst"},"status":{}}]}`,
			expect: `{"apiVersion":"example.com/v1","kind":"FooList","items":[{"apiVersion":"example.com/v1","kind":"Foo","metadata":{"name":"a"},"spec":{"dnsPolicy":"ClusterFirst"}}]}`,
		},
		{
			title:  "list of any kind",
			data:   `{"apiVersion":"v1","kind":"List","metadata":{"resourceVersion":""},"items":[{"apiVersion":"v1","kind":"Pod",` + rawPodBody + `}]}`,
			expect: `{"apiVersion":"v1","kind":"List","items":[{"apiVersion":"v1","kind":"Pod",` + neatPodBody + `}]}`,
		},
		{
			title:  "no items",
			data:   `{"apiVersion":"v1","kind":"PodList","metadata":{"resourceVersion":"1"},"items":[]}`,
			expect: `{"apiVersion":"v1","kind":"PodList","items":[]}`,
		},
		{
			title:  "custom resource that is named like a list",
			data:   `{"apiVersion":"example.com/v1","kind":"AllowList","metadata":{"name":"a","uid":"u"},"items":["10.0.0.1",{"status":"on"}],"status":{}}`,
			expect: `{"apiVersion":"example.com/v1","kind":"AllowList","metadata":{"name":"a"},"items":["10.0.0.1",{"status":"on"}]}`,
		},
	}
	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			have, err := Neat(c.data)
			if err != nil {
				t.Fatal(err)
			}
			if equal, err := testutil.JSONEqual(have, c.expect); err != nil || !equal {
				t.Errorf("err: %v\nwant: %s\nhave: %s", err, c.expect, have)
			}
		})
	}
}
