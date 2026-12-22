package cmd

import (
	"strings"
	"testing"

	"github.com/davidaparicio/kubectl-neat/v2/pkg/testutil"
)

// TestNeatSystemFields covers the fields that the system writes on some kinds,
// and similar ones that have to be kept because they were, or might have been, set by the user.
func TestNeatSystemFields(t *testing.T) {
	const (
		podStart   = `{"apiVersion":"v1","kind":"Pod","metadata":{"name":"a"},"spec":{`
		containers = `"containers":[{"name":"c","image":"i:1"}]`
		tokenPath  = "/var/run/secrets/kubernetes.io/serviceaccount"

		uid       = "ef886697-e758-4838-927c-da508f939cc7"
		uidLabels = `"batch.kubernetes.io/controller-uid":"` + uid + `","controller-uid":"` + uid + `"`
		jobLabels = uidLabels + `,"batch.kubernetes.io/job-name":"j","job-name":"j"`
		selector  = `"selector":{"matchLabels":{"batch.kubernetes.io/controller-uid":"` + uid + `"}},`
		jobPod    = `"spec":{"restartPolicy":"Never",` + containers + `}`
	)
	pod := func(spec string) string { return podStart + spec + `}}` }
	podWithSecret := func(spec, volume, secret, path string) string {
		return pod(spec + `"containers":[{"name":"c","image":"i:1","volumeMounts":[{"name":"` + volume + `","mountPath":"` + path + `","readOnly":true}]}],"volumes":[{"name":"` + volume + `","secret":{"secretName":"` + secret + `"}}]`)
	}
	job := func(labels, spec, templateLabels string) string {
		if labels != "" {
			labels = `,"labels":{` + labels + `}`
		}
		if templateLabels != "" {
			templateLabels = `"metadata":{"labels":{` + templateLabels + `}},`
		}
		return `{"apiVersion":"batch/v1","kind":"Job","metadata":{"name":"j"` + labels + `},"spec":{` + spec + `"template":{` + templateLabels + jobPod + `}}}`
	}
	service := func(spec string) string {
		return `{"apiVersion":"v1","kind":"Service","metadata":{"name":"a"},"spec":{` + spec + `"ports":[{"port":80}]}}`
	}

	cases := []struct{ title, data, expect string }{ // empty expect means unchanged
		// nodeName
		{"node of a pod", pod(`"nodeName":"n",` + containers), pod(containers)},
		{"node of a volume attachment", `{"apiVersion":"storage.k8s.io/v1","kind":"VolumeAttachment","metadata":{"name":"a"},"spec":{"attacher":"x","nodeName":"n","source":{"persistentVolumeName":"pv"}}}`, ""},
		{"node of a custom resource", `{"apiVersion":"example.com/v1","kind":"Backup","metadata":{"name":"a"},"spec":{"nodeName":"n"}}`, ""},

		// service account
		{"only the deprecated service account", pod(`"serviceAccount":"build-bot",` + containers), ""},
		{"both service accounts", pod(`"serviceAccount":"build-bot","serviceAccountName":"build-bot",` + containers), pod(`"serviceAccountName":"build-bot",` + containers)},
		{"default service account", pod(`"serviceAccount":"default","serviceAccountName":"default",` + containers), pod(containers)},

		// token volumes
		{"token of another account", podWithSecret(`"serviceAccountName":"build-bot",`, "build-bot-token-abcde", "build-bot-token-abcde", tokenPath), pod(`"serviceAccountName":"build-bot",` + containers)},
		{"token of an account with dots", podWithSecret(`"serviceAccountName":"build.bot",`, "build-bot-token-abcde", "build.bot-token-abcde", tokenPath), pod(`"serviceAccountName":"build.bot",` + containers)},
		{"token of an account that isn't the pod's", podWithSecret(`"serviceAccountName":"build-bot",`, "deployer-token-abcde", "deployer-token-abcde", tokenPath), ""},
		{"token mounted by the user", podWithSecret(`"serviceAccountName":"build-bot",`, "build-bot-token-abcde", "build-bot-token-abcde", "/token"), ""},
		{"token secret named by the user", podWithSecret("", "default-token-manual", "default-token-manual", tokenPath), ""},
		{"volume of another type named like a token", pod(`"containers":[{"name":"c","image":"i:1","volumeMounts":[{"name":"default-token-cache","mountPath":"/c"}]}],"volumes":[{"name":"default-token-cache","emptyDir":{}}]`), ""},

		// priority
		{"default priority", pod(`"priority":0,"preemptionPolicy":"PreemptLowerPriority",` + containers), pod(containers)},
		{"priority of a class", pod(`"priority":1000,"priorityClassName":"high","preemptionPolicy":"Never",` + containers), ""},

		// jobs
		{"job", job(`"app":"a",`+jobLabels, selector, `"app":"a",`+jobLabels), job(`"app":"a"`, "", `"app":"a"`)},
		{"job without labels", job("", selector, jobLabels), job("", "", "")},
		{"job before Kubernetes 1.27", job("", `"selector":{"matchLabels":{"controller-uid":"`+uid+`"}},`, `"controller-uid":"`+uid+`","job-name":"j"`), job("", "", "")},
		{"job with a job-name label set by the user", job(`"job-name":"j"`, selector, jobLabels), job(`"job-name":"j"`, "", "")},
		{"job with a manual selector", job(jobLabels, `"manualSelector":true,`+selector, jobLabels), ""},
		{"job with a selector that isn't generated", job("", `"selector":{"matchLabels":{"app":"a"}},`, `"app":"a","job-name":"j"`), ""},
		{"job of another group", strings.Replace(job("", selector, jobLabels), "batch/v1", "batch.example.com/v1", 1), ""},

		// services
		{"service", service(`"clusterIP":"10.0.0.1","clusterIPs":["10.0.0.1"],"ipFamilies":["IPv4"],"ipFamilyPolicy":"SingleStack","selector":{"app":"a"},`), service(`"clusterIP":"10.0.0.1","ipFamilies":["IPv4"],"selector":{"app":"a"},`)},
		{"headless service", service(`"clusterIP":"None","clusterIPs":["None"],"ipFamilies":["IPv4"],"ipFamilyPolicy":"SingleStack","selector":{"app":"a"},`), service(`"clusterIP":"None","ipFamilies":["IPv4"],"selector":{"app":"a"},`)},
		{"headless single stack service without a selector", service(`"clusterIP":"None","ipFamilies":["IPv4"],"ipFamilyPolicy":"SingleStack",`), ""},
		{"dual stack service", service(`"clusterIP":"10.0.0.1","clusterIPs":["10.0.0.1","fd00::1"],"ipFamilies":["IPv4","IPv6"],"ipFamilyPolicy":"PreferDualStack","selector":{"app":"a"},`), ""},
		{"service of another group", `{"apiVersion":"example.com/v1","kind":"Service","metadata":{"name":"a"},"spec":{"clusterIP":"a","clusterIPs":["a"],"ipFamilyPolicy":"SingleStack"}}`, ""},

		// secrets
		{"opaque secret", `{"apiVersion":"v1","kind":"Secret","metadata":{"name":"a"},"type":"Opaque","data":{"k":"dg=="}}`, `{"apiVersion":"v1","kind":"Secret","metadata":{"name":"a"},"data":{"k":"dg=="}}`},
		{"tls secret", `{"apiVersion":"v1","kind":"Secret","metadata":{"name":"a"},"type":"kubernetes.io/tls","data":{"tls.crt":"","tls.key":""}}`, ""},

		// custom resources whose kind ends with List
		{"custom resource with a generated name", `{"apiVersion":"example.com/v1","kind":"AllowList","metadata":{"generateName":"a-"},"items":[{"metadata":{"uid":"1"},"status":"on"}]}`, ""},
		{"custom resource with only labels", `{"apiVersion":"example.com/v1","kind":"AllowList","metadata":{"labels":{"a":"b"}},"items":["1.2.3.4"]}`, ""},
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
			if again, err := Neat(have); err != nil || again != have {
				t.Errorf("neating twice is not the same as once, err: %v\nonce: %s\ntwice: %s", err, have, again)
			}
		})
	}
}

// TestNeatKeepsJSONText checks that the values of the metadata are written like in the input.
func TestNeatKeepsJSONText(t *testing.T) {
	in := `{"kind":"ConfigMap","metadata":{"annotations":{"z":"a<b && c>d","a":"é \"q\" \\ \n"},"name":"a"}}`
	spaced := strings.NewReplacer(`{"annotations"`, "{\n  \"annotations\"", `"name":"a"`, "\n  \"name\" : \"a\"").Replace(in)
	for _, data := range []string{in, spaced} {
		have, err := Neat(data)
		if err != nil {
			t.Fatal(err)
		}
		if have != in {
			t.Errorf("want: %s\nhave: %s", in, have)
		}
	}
}
