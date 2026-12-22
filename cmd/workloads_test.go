package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/davidaparicio/kubectl-neat/v2/pkg/testutil"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/scheme"
	admissionregistrationv1 "k8s.io/kubernetes/pkg/apis/admissionregistration/v1"
	appsv1 "k8s.io/kubernetes/pkg/apis/apps/v1"
	autoscalingv1 "k8s.io/kubernetes/pkg/apis/autoscaling/v1"
	autoscalingv2 "k8s.io/kubernetes/pkg/apis/autoscaling/v2"
	batchv1 "k8s.io/kubernetes/pkg/apis/batch/v1"
	networkingv1 "k8s.io/kubernetes/pkg/apis/networking/v1"
	rbacv1 "k8s.io/kubernetes/pkg/apis/rbac/v1"
	schedulingv1 "k8s.io/kubernetes/pkg/apis/scheduling/v1"
	storagev1 "k8s.io/kubernetes/pkg/apis/storage/v1"
)

// applyDefaults returns the json of an object as the api server would complete it
func applyDefaults(t *testing.T, in string) string {
	t.Helper()
	s := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{
		admissionregistrationv1.AddToScheme, appsv1.AddToScheme, autoscalingv1.AddToScheme, autoscalingv2.AddToScheme,
		batchv1.AddToScheme, networkingv1.AddToScheme, rbacv1.AddToScheme, schedulingv1.AddToScheme, storagev1.AddToScheme,
	} {
		if err := add(s); err != nil {
			t.Fatal(err)
		}
	}
	obj, _, err := scheme.Codecs.UniversalDeserializer().Decode([]byte(in), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Default(obj)
	out, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// TestNeatWorkloads covers the kinds that create pods from a template
func TestNeatWorkloads(t *testing.T) {
	const (
		// what the api server adds to a pod template
		rawMeta  = `"metadata":{"creationTimestamp":null,"labels":{"app":"a"}}`
		rawPod   = `"dnsPolicy":"ClusterFirst","schedulerName":"default-scheduler","securityContext":{},"terminationGracePeriodSeconds":30,"serviceAccount":"sa","serviceAccountName":"sa","containers":[{"name":"c","image":"i:1","imagePullPolicy":"IfNotPresent","resources":{},"terminationMessagePath":"/dev/termination-log","terminationMessagePolicy":"File","livenessProbe":{"httpGet":{"path":"/healthz","port":80,"scheme":"HTTP"},"failureThreshold":3,"periodSeconds":10,"successThreshold":1,"timeoutSeconds":1}}]`
		neatMeta = `"metadata":{"labels":{"app":"a"}}`
		neatPod  = `"serviceAccountName":"sa","containers":[{"name":"c","image":"i:1","livenessProbe":{"httpGet":{"path":"/healthz","port":80}}}]`

		rawTemplate  = `"template":{` + rawMeta + `,"spec":{"restartPolicy":"Always",` + rawPod + `}}`
		neatTemplate = `"template":{` + neatMeta + `,"spec":{` + neatPod + `}}`
		// restartPolicy is mandatory in jobs
		rawJobTemplate  = `"template":{` + rawMeta + `,"spec":{"restartPolicy":"Never",` + rawPod + `}}`
		neatJobTemplate = `"template":{` + neatMeta + `,"spec":{"restartPolicy":"Never",` + neatPod + `}}`
		selector        = `"selector":{"matchLabels":{"app":"a"}},`
	)
	cases := []struct {
		title, apiVersion, kind string
		data, expect            string // spec, empty expect means unchanged
	}{
		{
			title: "deployment", apiVersion: "apps/v1", kind: "Deployment",
			data:   `{"progressDeadlineSeconds":600,"replicas":1,"revisionHistoryLimit":10,"strategy":{"rollingUpdate":{"maxSurge":"25%","maxUnavailable":"25%"},"type":"RollingUpdate"},` + selector + rawTemplate + `}`,
			expect: `{` + selector + neatTemplate + `}`,
		},
		{
			title: "deployment with custom values", apiVersion: "apps/v1", kind: "Deployment",
			data:   `{"progressDeadlineSeconds":60,"replicas":0,"revisionHistoryLimit":2,"strategy":{"rollingUpdate":{"maxSurge":1,"maxUnavailable":"25%"},"type":"RollingUpdate"},` + selector + neatTemplate + `}`,
			expect: `{"progressDeadlineSeconds":60,"replicas":0,"revisionHistoryLimit":2,"strategy":{"rollingUpdate":{"maxSurge":1}},` + selector + neatTemplate + `}`,
		},
		{
			title: "deployment recreate", apiVersion: "apps/v1", kind: "Deployment",
			data: `{"strategy":{"type":"Recreate"},` + selector + neatTemplate + `}`,
		},
		{
			title: "stateful set", apiVersion: "apps/v1", kind: "StatefulSet",
			data:   `{"persistentVolumeClaimRetentionPolicy":{"whenDeleted":"Retain","whenScaled":"Retain"},"podManagementPolicy":"OrderedReady","replicas":1,"revisionHistoryLimit":10,"serviceName":"s","updateStrategy":{"rollingUpdate":{"partition":0},"type":"RollingUpdate"},` + selector + rawTemplate + `}`,
			expect: `{"serviceName":"s",` + selector + neatTemplate + `}`,
		},
		{
			title: "daemon set", apiVersion: "apps/v1", kind: "DaemonSet",
			data:   `{"revisionHistoryLimit":10,"updateStrategy":{"rollingUpdate":{"maxSurge":0,"maxUnavailable":1},"type":"RollingUpdate"},` + selector + rawTemplate + `}`,
			expect: `{` + selector + neatTemplate + `}`,
		},
		{
			title: "replica set", apiVersion: "apps/v1", kind: "ReplicaSet",
			data:   `{"replicas":1,` + selector + rawTemplate + `}`,
			expect: `{` + selector + neatTemplate + `}`,
		},
		{
			// without completions, a job with parallelism is a work queue
			title: "job", apiVersion: "batch/v1", kind: "Job",
			data:   `{"backoffLimit":6,"completionMode":"NonIndexed","completions":1,"parallelism":1,"suspend":false,` + rawJobTemplate + `}`,
			expect: `{"completions":1,` + neatJobTemplate + `}`,
		},
		{
			title: "work queue job", apiVersion: "batch/v1", kind: "Job",
			data: `{"parallelism":3,` + neatJobTemplate + `}`,
		},
		{
			title: "cron job", apiVersion: "batch/v1", kind: "CronJob",
			data:   `{"concurrencyPolicy":"Allow","failedJobsHistoryLimit":1,"schedule":"* * * * *","successfulJobsHistoryLimit":3,"suspend":false,"jobTemplate":{"metadata":{"creationTimestamp":null},"spec":{` + rawJobTemplate + `}}}`,
			expect: `{"schedule":"* * * * *","jobTemplate":{"spec":{` + neatJobTemplate + `}}}`,
		},
	}
	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			if c.expect == "" {
				c.expect = c.data
			}
			wrap := func(spec string) string {
				return `{"apiVersion":"` + c.apiVersion + `","kind":"` + c.kind + `","metadata":{"name":"a"},"spec":` + spec + `}`
			}
			have, err := Neat(wrap(c.data))
			if err != nil {
				t.Fatal(err)
			}
			if equal, err := testutil.JSONEqual(have, wrap(c.expect)); err != nil || !equal {
				t.Errorf("err: %v\nwant: %s\nhave: %s", err, wrap(c.expect), have)
			}

			// serviceAccount is the only thing removed that Kubernetes doesn't fill in through its defaults
			original := strings.ReplaceAll(wrap(c.data), `"serviceAccount":"sa",`, "")
			if want, have := applyDefaults(t, original), applyDefaults(t, have); want != have {
				t.Errorf("the object is different after defaults\nwant: %s\nhave: %s", want, have)
			}
		})
	}
}
