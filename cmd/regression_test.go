package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/davidaparicio/kubectl-neat/v2/pkg/testutil"
)

// TestNeatPreservesMeaning covers manifests whose meaning used to change when neated.
func TestNeatPreservesMeaning(t *testing.T) {
	pod := func(spec string) string {
		return `{"apiVersion":"v1","kind":"Pod","metadata":{"name":"a"},"spec":` + spec + `}`
	}
	netpol := func(spec string) string {
		return `{"apiVersion":"networking.k8s.io/v1","kind":"NetworkPolicy","metadata":{"name":"a"},"spec":` + spec + `}`
	}
	cases := []struct {
		title  string
		data   string
		expect string // empty means unchanged
	}{
		{
			title: "repeated list values",
			data:  pod(`{"containers":[{"name":"c","image":"i:1","command":["chown","0","0"],"args":["a","a","b","b","","c","c"]}]}`),
		},
		{
			title: "network policy allowing only the same namespace",
			data:  netpol(`{"podSelector":{},"policyTypes":["Ingress"],"ingress":[{"from":[{"podSelector":{}}],"ports":[{"port":80}]}]}`),
		},
		{
			title: "network policy allowing everything",
			data:  netpol(`{"podSelector":{},"policyTypes":["Ingress"],"ingress":[{}]}`),
		},
		{
			title: "emptyDir volume",
			data:  pod(`{"containers":[{"name":"c","image":"i:1"}],"volumes":[{"name":"t","emptyDir":{}}]}`),
		},
		{
			title: "empty storage class",
			data:  `{"apiVersion":"v1","kind":"PersistentVolumeClaim","metadata":{"name":"a"},"spec":{"storageClassName":"","accessModes":["ReadWriteOnce"]}}`,
		},
		{
			title:  "volumes next to several token volumes",
			data:   pod(`{"containers":[{"name":"c","image":"i:1","volumeMounts":[{"name":"default-token-aaaaa","mountPath":"/var/run/secrets/kubernetes.io/serviceaccount"},{"name":"default-token-bbbbb","mountPath":"/var/run/secrets/kubernetes.io/serviceaccount"},{"name":"my","mountPath":"/my"}]}],"volumes":[{"name":"default-token-aaaaa","secret":{"secretName":"default-token-aaaaa"}},{"name":"default-token-bbbbb","secret":{"secretName":"default-token-bbbbb"}},{"name":"my","hostPath":{"path":"/my"}}]}`),
			expect: pod(`{"containers":[{"name":"c","image":"i:1","volumeMounts":[{"name":"my","mountPath":"/my"}]}],"volumes":[{"name":"my","hostPath":{"path":"/my"}}]}`),
		},
		{
			title:  "list left empty by token removal",
			data:   pod(`{"containers":[{"name":"c","image":"i:1","resources":{},"volumeMounts":[{"name":"default-token-aaaaa","mountPath":"/var/run/secrets/kubernetes.io/serviceaccount"}]}],"securityContext":{},"volumes":[{"name":"default-token-aaaaa","secret":{"secretName":"default-token-aaaaa"}}]}`),
			expect: pod(`{"containers":[{"name":"c","image":"i:1"}]}`),
		},
		{
			title:  "projected token volume in all kinds of containers",
			data:   pod(`{"initContainers":[{"name":"i","image":"i:1","volumeMounts":[{"name":"kube-api-access-x7k2p","mountPath":"/var/run/secrets/kubernetes.io/serviceaccount","readOnly":true},{"name":"my","mountPath":"/my"}]}],"containers":[{"name":"c","image":"i:1","volumeMounts":[{"name":"kube-api-access-x7k2p","mountPath":"/var/run/secrets/kubernetes.io/serviceaccount","readOnly":true},{"name":"my","mountPath":"/my"}]}],"ephemeralContainers":[{"name":"e","image":"i:1","volumeMounts":[{"name":"kube-api-access-x7k2p","mountPath":"/var/run/secrets/kubernetes.io/serviceaccount","readOnly":true},{"name":"my","mountPath":"/my"}]}],"volumes":[{"name":"kube-api-access-x7k2p","projected":{"defaultMode":420,"sources":[{"serviceAccountToken":{"expirationSeconds":3607,"path":"token"}},{"configMap":{"name":"kube-root-ca.crt","items":[{"key":"ca.crt","path":"ca.crt"}]}}]}},{"name":"my","hostPath":{"path":"/my"}}]}`),
			expect: pod(`{"initContainers":[{"name":"i","image":"i:1","volumeMounts":[{"name":"my","mountPath":"/my"}]}],"containers":[{"name":"c","image":"i:1","volumeMounts":[{"name":"my","mountPath":"/my"}]}],"ephemeralContainers":[{"name":"e","image":"i:1","volumeMounts":[{"name":"my","mountPath":"/my"}]}],"volumes":[{"name":"my","hostPath":{"path":"/my"}}]}`),
		},
		{
			title:  "nothing left but the projected token volume",
			data:   pod(`{"initContainers":[{"name":"i","image":"i:1","volumeMounts":[{"name":"kube-api-access-x7k2p","mountPath":"/var/run/secrets/kubernetes.io/serviceaccount","readOnly":true}]}],"containers":[{"name":"c","image":"i:1","volumeMounts":[{"name":"kube-api-access-x7k2p","mountPath":"/var/run/secrets/kubernetes.io/serviceaccount","readOnly":true}]}],"ephemeralContainers":[{"name":"e","image":"i:1","volumeMounts":[{"name":"kube-api-access-x7k2p","mountPath":"/var/run/secrets/kubernetes.io/serviceaccount","readOnly":true}]}],"volumes":[{"name":"kube-api-access-x7k2p","projected":{"defaultMode":420,"sources":[{"serviceAccountToken":{"expirationSeconds":3607,"path":"token"}},{"configMap":{"name":"kube-root-ca.crt","items":[{"key":"ca.crt","path":"ca.crt"}]}}]}}]}`),
			expect: pod(`{"initContainers":[{"name":"i","image":"i:1"}],"containers":[{"name":"c","image":"i:1"}],"ephemeralContainers":[{"name":"e","image":"i:1"}]}`),
		},
		{
			title: "user volume named like a token volume",
			data:  pod(`{"containers":[{"name":"c","image":"i:1","volumeMounts":[{"name":"kube-api-access-logs","mountPath":"/logs"}]}],"volumes":[{"name":"kube-api-access-logs","hostPath":{"path":"/logs"}}]}`),
		},
		{
			title:  "default tolerations",
			data:   pod(`{"containers":[{"name":"c","image":"i:1"}],"tolerations":[{"key":"node.kubernetes.io/not-ready","operator":"Exists","effect":"NoExecute","tolerationSeconds":300},{"key":"node.kubernetes.io/unreachable","operator":"Exists","effect":"NoExecute","tolerationSeconds":300}]}`),
			expect: pod(`{"containers":[{"name":"c","image":"i:1"}]}`),
		},
		{
			title:  "tolerations around the default ones",
			data:   pod(`{"containers":[{"name":"c","image":"i:1"}],"tolerations":[{"key":"my","operator":"Exists"},{"key":"node.kubernetes.io/not-ready","operator":"Exists","effect":"NoExecute","tolerationSeconds":300},{"key":"my2","operator":"Exists"},{"key":"node.kubernetes.io/unreachable","operator":"Exists","effect":"NoExecute","tolerationSeconds":300}]}`),
			expect: pod(`{"containers":[{"name":"c","image":"i:1"}],"tolerations":[{"key":"my","operator":"Exists"},{"key":"my2","operator":"Exists"}]}`),
		},
		{
			title: "tolerations similar to the default ones",
			data:  pod(`{"containers":[{"name":"c","image":"i:1"}],"tolerations":[{"key":"node.kubernetes.io/not-ready","operator":"Exists","effect":"NoExecute","tolerationSeconds":30},{"key":"node.kubernetes.io/unreachable","operator":"Exists","effect":"NoSchedule","tolerationSeconds":300},{"key":"node.kubernetes.io/not-ready","operator":"Equal","value":"a","effect":"NoExecute","tolerationSeconds":300},{"key":"node.kubernetes.io/not-ready","operator":"Exists","effect":"NoExecute","tolerationSeconds":300,"value":""},{"key":"node.kubernetes.io/unreachable","operator":"Exists","effect":"NoExecute"},{"key":"node.kubernetes.io/memory-pressure","operator":"Exists","effect":"NoExecute","tolerationSeconds":300}]}`),
		},
		{
			title: "default tolerations next to one for every taint",
			data:  pod(`{"containers":[{"name":"c","image":"i:1"}],"tolerations":[{"key":"node.kubernetes.io/not-ready","operator":"Exists","effect":"NoExecute","tolerationSeconds":300},{"key":"node.kubernetes.io/unreachable","operator":"Exists","effect":"NoExecute","tolerationSeconds":300},{"operator":"Exists"}]}`),
		},
		{
			title: "default toleration next to another for the same taint",
			data:  pod(`{"containers":[{"name":"c","image":"i:1"}],"tolerations":[{"key":"node.kubernetes.io/not-ready","operator":"Exists","effect":"NoExecute","tolerationSeconds":300},{"key":"node.kubernetes.io/not-ready","operator":"Exists"}]}`),
		},
		{
			title:  "default toleration next to one with another effect",
			data:   pod(`{"containers":[{"name":"c","image":"i:1"}],"tolerations":[{"key":"node.kubernetes.io/not-ready","operator":"Exists","effect":"NoExecute","tolerationSeconds":300},{"key":"node.kubernetes.io/not-ready","operator":"Exists","effect":"NoSchedule"}]}`),
			expect: pod(`{"containers":[{"name":"c","image":"i:1"}],"tolerations":[{"key":"node.kubernetes.io/not-ready","operator":"Exists","effect":"NoSchedule"}]}`),
		},
		{
			title: "service account of a custom resource that isn't a copy of serviceAccountName",
			data:  `{"apiVersion":"example.com/v1","kind":"Runner","metadata":{"name":"a"},"spec":{"template":{"spec":{"serviceAccount":"sa","containers":[{"name":"c"}]}}}}`,
		},
		{
			title: "service account of a custom resource whose template isn't of pods",
			data:  `{"apiVersion":"example.com/v1","kind":"Runner","metadata":{"name":"a"},"spec":{"template":{"spec":{"serviceAccount":"sa","serviceAccountName":"sa"}}}}`,
		},
		{
			title: "default tolerations in a pod template",
			data:  `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"a"},"spec":{"selector":{"matchLabels":{"app":"a"}},"template":{"metadata":{"labels":{"app":"a"}},"spec":{"containers":[{"name":"c","image":"i:1"}],"tolerations":[{"key":"node.kubernetes.io/not-ready","operator":"Exists","effect":"NoExecute","tolerationSeconds":300},{"key":"node.kubernetes.io/unreachable","operator":"Exists","effect":"NoExecute","tolerationSeconds":300}]}}}}`,
		},
	}
	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			if c.expect == "" {
				c.expect = c.data
			}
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

// TestNeatSystemAnnotations covers annotations that are written by the system, only for the kinds it writes them on.
func TestNeatSystemAnnotations(t *testing.T) {
	const revision = `"deployment.kubernetes.io/revision":"9"`
	cases := []struct {
		title       string
		kind        string
		annotations string
		expect      string // empty means that there are no annotations left
	}{
		{"deployment revision", "Deployment", revision + `,"my":"a"`, `"my":"a"`},
		{"replica set revision", "ReplicaSet", revision + `,"my":"a"`, `"my":"a"`},
		{"only the revision", "Deployment", revision, ""},
		{"restart", "Deployment", `"kubectl.kubernetes.io/restartedAt":"2026-01-01T00:00:00Z"`, `"kubectl.kubernetes.io/restartedAt":"2026-01-01T00:00:00Z"`},
		{"network status and security context constraint", "Pod", `"k8s.v1.cni.cncf.io/network-status":"[]","k8s.v1.cni.cncf.io/networks-status":"[]","openshift.io/scc":"restricted-v2"`, ""},
		{"requested networks and other openshift annotations", "Pod", `"k8s.v1.cni.cncf.io/networks":"net1","openshift.io/scc":"restricted-v2","openshift.io/required-scc":"restricted-v2"`, `"k8s.v1.cni.cncf.io/networks":"net1","openshift.io/required-scc":"restricted-v2"`},
		{"pod annotations of another kind", "ConfigMap", `"k8s.v1.cni.cncf.io/network-status":"[]","openshift.io/scc":"a"`, `"k8s.v1.cni.cncf.io/network-status":"[]","openshift.io/scc":"a"`},
		{"revision of another kind", "ConfigMap", revision, revision},
		{"daemon set generation", "DaemonSet", `"deprecated.daemonset.template.generation":"1","my":"a"`, `"my":"a"`},
		{"volume claim", "PersistentVolumeClaim", `"pv.kubernetes.io/bind-completed":"yes","pv.kubernetes.io/bound-by-controller":"yes","volume.beta.kubernetes.io/storage-provisioner":"p","volume.kubernetes.io/selected-node":"n","volume.kubernetes.io/storage-provisioner":"p","volume.beta.kubernetes.io/storage-class":"c"`, `"volume.beta.kubernetes.io/storage-class":"c"`},
	}
	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			wrap := func(annotations string) string {
				if annotations != "" {
					annotations = `,"annotations":{` + annotations + `}`
				}
				return `{"kind":"` + c.kind + `","metadata":{"name":"a"` + annotations + `}}`
			}
			have, err := Neat(wrap(c.annotations))
			if err != nil {
				t.Fatal(err)
			}
			if equal, err := testutil.JSONEqual(have, wrap(c.expect)); err != nil || !equal {
				t.Errorf("err: %v\nwant: %s\nhave: %s", err, wrap(c.expect), have)
			}
		})
	}

	template := `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"a"},"spec":{"selector":{"matchLabels":{"app":"a"}},"template":{"metadata":{"annotations":{` + revision + `},"labels":{"app":"a"}},"spec":{"containers":[{"name":"c","image":"i:1"}]}}}}`
	have, err := Neat(template)
	if err != nil {
		t.Fatal(err)
	}
	if equal, err := testutil.JSONEqual(have, template); err != nil || !equal {
		t.Errorf("the pod template has changed, err: %v\nwant: %s\nhave: %s", err, template, have)
	}
}

func TestNeatInvalidJSON(t *testing.T) {
	for _, in := range []string{"{", "{abc", `{"a": "a long value that is never closed`} {
		if _, err := NeatYAMLOrJSON([]byte(in), "same"); err == nil {
			t.Errorf("expected an error for %q", in)
		}
	}
}

func TestNeatMultipleDocuments(t *testing.T) {
	doc := func(name string) string { return "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: " + name + "\n" }
	script := "apiVersion: v1\ndata:\n  s: |\n    a\n    ---\n    b\nkind: ConfigMap\nmetadata:\n  name: s\n"
	jsonDoc := func(name string) string {
		return `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"` + name + `"}}`
	}
	cases := []struct{ title, in, format, expect string }{
		{"two documents", doc("a") + "---\n" + doc("b"), "same", doc("a") + "---\n" + doc("b")},
		{"empty documents", "---\n# note\n---\n" + doc("a") + "---\n\n---\n" + doc("b") + "---\n", "yaml", doc("a") + "---\n" + doc("b")},
		{"commented separator and CRLF", strings.ReplaceAll(doc("a")+"--- # next\n"+doc("b"), "\n", "\r\n"), "same", doc("a") + "---\n" + doc("b")},
		{"directive and end marker", "%YAML 1.1\n---\n" + doc("a") + "...\n---\n" + doc("b"), "same", doc("a") + "---\n" + doc("b")},
		{"separator inside a string", script, "same", script},
		{"end without a newline", doc("a") + "---", "same", doc("a")},
		{"text that starts like a separator", "a: 1\n---b: 2\n", "same", "'---b': 2\na: 1\n"},
		{"to json", doc("a") + "---\n" + doc("b"), "json", jsonDoc("a") + "\n" + jsonDoc("b") + "\n"},
		{"json stream", jsonDoc("a") + jsonDoc("b") + "\n\n" + jsonDoc("c"), "same", jsonDoc("a") + "\n" + jsonDoc("b") + "\n" + jsonDoc("c") + "\n"},
		{"json stream to yaml", jsonDoc("a") + "\n" + jsonDoc("b"), "yaml", doc("a") + "---\n" + doc("b")},
		{"null documents", "null\n---\n" + doc("a") + "---\n~\n---\n" + doc("b"), "same", doc("a") + "---\n" + doc("b")},
	}
	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			have, err := NeatYAMLOrJSON([]byte(c.in), c.format)
			if err != nil {
				t.Fatal(err)
			}
			if string(have) != c.expect {
				t.Errorf("want:\n%s\nhave:\n%s", c.expect, have)
			}
		})
	}
	if _, err := NeatYAMLOrJSON([]byte(doc("a")+"---\n\t: bad\n"), "same"); err == nil || !strings.HasPrefix(err.Error(), "document 2: ") {
		t.Errorf("expected an error that tells which document is invalid, have: %v", err)
	}
	if _, err := NeatYAMLOrJSON([]byte("\t: bad\n"), "same"); err == nil || strings.HasPrefix(err.Error(), "document") {
		t.Errorf("expected an error without a document number for a single document, have: %v", err)
	}
}

// TestGetCmdLine runs 'get' through the real command line parsing, with a kubectl that records its arguments.
func TestGetCmdLine(t *testing.T) {
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args")
	fake := filepath.Join(dir, "kubectl")
	script := `#!/bin/sh
printf '%s|' "$@" >"` + argsFile + `"
echo "Warning: deprecated" >&2
case "$*" in *missing*) echo "Error from server (NotFound)" >&2; exit 1;; esac
echo '{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"a"}}'
`
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	oldKubectl := kubectl
	kubectl = fake
	t.Cleanup(func() { kubectl = oldKubectl })

	cases := []struct {
		args    string
		kubectl string
		out     string // prefix of stdout
		stderr  string
		fails   bool
	}{
		{args: "get pods -n prod -l app=x --context staging", kubectl: "get|-o|json|pods|-n|prod|-l|app=x|--context|staging|", out: "apiVersion", stderr: "Warning"},
		{args: "get pods --namespace=prod -o json", kubectl: "get|-o|json|pods|--namespace=prod|", out: "{"},
		{args: "get pods -ojson", kubectl: "get|-o|json|pods|", out: "{"},
		{args: "get --output json pods", kubectl: "get|-o|json|pods|", out: "{"},
		{args: "get -o json -- pods -n prod", kubectl: "get|-o|json|pods|-n|prod|", out: "{"},
		{args: "get --output=json -- pods", kubectl: "get|-o|json|pods|", out: "{"},
		{args: "get -- pods -n prod", kubectl: "get|-o|json|pods|-n|prod|", out: "apiVersion"},
		{args: "get -- pods -ojson", kubectl: "get|-o|json|pods|-ojson|", out: "{"},
		{args: "get -- pods --output=json", kubectl: "get|-o|json|pods|--output=json|", out: "{"},
		{args: "get -- pods -oyaml", kubectl: "get|-o|json|pods|-oyaml|", out: "apiVersion"},
		{args: "get -o yaml -- pods -o json", kubectl: "get|-o|json|pods|-o|json|", out: "apiVersion"},
		{args: "get -- configmap json", kubectl: "get|-o|json|configmap|json|", out: "apiVersion"},
		{args: "get -- pods missing", kubectl: "get|-o|json|pods|missing|", stderr: "NotFound", fails: true},
		{args: "get pods -o wide", fails: true},
		{args: "get pods -o", fails: true},
		{args: "get --help", out: "Run kubectl get"},
	}
	for _, c := range cases {
		t.Run(c.args, func(t *testing.T) {
			_ = os.Remove(argsFile)
			stdout, stderr := new(bytes.Buffer), new(bytes.Buffer)
			rootCmd.SetOut(stdout)
			rootCmd.SetErr(stderr)
			rootCmd.SetArgs(strings.Fields(c.args))
			err := rootCmd.Execute()
			if (err != nil) != c.fails {
				t.Errorf("unexpected result: %v", err)
			}
			called, _ := os.ReadFile(argsFile)
			if string(called) != c.kubectl {
				t.Errorf("kubectl arguments: want %q have %q", c.kubectl, called)
			}
			if !strings.HasPrefix(stdout.String(), c.out) {
				t.Errorf("stdout: want prefix %q have %q", c.out, stdout)
			}
			if !strings.Contains(stderr.String(), c.stderr) {
				t.Errorf("stderr: want %q have %q", c.stderr, stderr)
			}
		})
	}
}
