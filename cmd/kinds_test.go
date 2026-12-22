package cmd

import (
	"testing"

	"github.com/davidaparicio/kubectl-neat/v2/pkg/testutil"
)

// TestNeatKinds covers the default values of kinds other than the core ones and the workloads
func TestNeatKinds(t *testing.T) {
	const (
		netpol  = `"apiVersion":"networking.k8s.io/v1","kind":"NetworkPolicy","metadata":{"name":"a"},`
		class   = `"apiVersion":"networking.k8s.io/v1","kind":"IngressClass","metadata":{"name":"a"},`
		hpa     = `"kind":"HorizontalPodAutoscaler","metadata":{"name":"a"},`
		target  = `"maxReplicas":3,"scaleTargetRef":{"apiVersion":"apps/v1","kind":"Deployment","name":"a"}`
		metrics = `"metrics":[{"type":"Resource","resource":{"name":"cpu","target":{"type":"Utilization","averageUtilization":80}}}]`
		storage = `"apiVersion":"storage.k8s.io/v1","kind":"StorageClass","metadata":{"name":"a"},"provisioner":"p"`
		prio    = `"apiVersion":"scheduling.k8s.io/v1","kind":"PriorityClass","metadata":{"name":"a"},"value":0`
		hook    = `"name":"a.example.com","admissionReviewVersions":["v1"],"sideEffects":"None","namespaceSelector":{},"objectSelector":{},`
	)
	cases := []struct{ title, data, expect string }{ // empty expect means unchanged
		{
			title: "ingress, which has no defaults",
			data:  `{"apiVersion":"networking.k8s.io/v1","kind":"Ingress","metadata":{"name":"a"},"spec":{"ingressClassName":"nginx","rules":[{"http":{"paths":[{"path":"/","pathType":"ImplementationSpecific","backend":{"service":{"name":"s","port":{"number":80}}}}]}}]}}`,
		},
		{
			title:  "ingress class",
			data:   `{` + class + `"spec":{"controller":"c","parameters":{"kind":"K","name":"n","scope":"Cluster"}}}`,
			expect: `{` + class + `"spec":{"controller":"c","parameters":{"kind":"K","name":"n"}}}`,
		},
		{
			title: "ingress class with namespaced parameters",
			data:  `{` + class + `"spec":{"controller":"c","parameters":{"kind":"K","name":"n","namespace":"ns","scope":"Namespace"}}}`,
		},
		{
			title:  "network policy",
			data:   `{` + netpol + `"spec":{"podSelector":{},"policyTypes":["Ingress"],"ingress":[{"ports":[{"port":80,"protocol":"TCP"},{"port":53,"protocol":"UDP"}]}]}}`,
			expect: `{` + netpol + `"spec":{"podSelector":{},"policyTypes":["Ingress"],"ingress":[{"ports":[{"port":80},{"port":53,"protocol":"UDP"}]}]}}`,
		},
		{
			// the item has to stay: without it, the policy would allow every protocol
			title:  "network policy allowing all TCP ports",
			data:   `{` + netpol + `"spec":{"podSelector":{},"policyTypes":["Egress"],"egress":[{"ports":[{"protocol":"TCP"}]}]}}`,
			expect: `{` + netpol + `"spec":{"podSelector":{},"policyTypes":["Egress"],"egress":[{"ports":[{}]}]}}`,
		},
		{
			title:  "autoscaler",
			data:   `{"apiVersion":"autoscaling/v2",` + hpa + `"spec":{"minReplicas":1,` + target + `,` + metrics + `,"behavior":{"scaleDown":{"selectPolicy":"Max","stabilizationWindowSeconds":60,"policies":[{"type":"Percent","value":100,"periodSeconds":15}]}}}}`,
			expect: `{"apiVersion":"autoscaling/v2",` + hpa + `"spec":{` + target + `,` + metrics + `,"behavior":{"scaleDown":{"stabilizationWindowSeconds":60,"policies":[{"type":"Percent","value":100,"periodSeconds":15}]}}}}`,
		},
		{
			title: "autoscaler with custom values",
			data:  `{"apiVersion":"autoscaling/v2",` + hpa + `"spec":{"minReplicas":2,` + target + `,` + metrics + `,"behavior":{"scaleDown":{"selectPolicy":"Disabled"}}}}`,
		},
		{
			title:  "autoscaler v1",
			data:   `{"apiVersion":"autoscaling/v1",` + hpa + `"spec":{"minReplicas":1,` + target + `,"targetCPUUtilizationPercentage":80}}`,
			expect: `{"apiVersion":"autoscaling/v1",` + hpa + `"spec":{` + target + `,"targetCPUUtilizationPercentage":80}}`,
		},
		{
			title:  "storage class",
			data:   `{` + storage + `,"parameters":{"type":"ssd"},"reclaimPolicy":"Delete","volumeBindingMode":"Immediate"}`,
			expect: `{` + storage + `,"parameters":{"type":"ssd"}}`,
		},
		{
			title: "storage class with custom values",
			data:  `{` + storage + `,"allowVolumeExpansion":false,"reclaimPolicy":"Retain","volumeBindingMode":"WaitForFirstConsumer"}`,
		},
		{
			title:  "priority class",
			data:   `{` + prio + `,"preemptionPolicy":"PreemptLowerPriority"}`,
			expect: `{` + prio + `}`,
		},
		{
			title: "priority class that never preempts",
			data:  `{` + prio + `,"preemptionPolicy":"Never"}`,
		},
		{
			title:  "webhook",
			data:   `{"apiVersion":"admissionregistration.k8s.io/v1","kind":"MutatingWebhookConfiguration","metadata":{"name":"a"},"webhooks":[{` + hook + `"clientConfig":{"service":{"name":"s","namespace":"n","port":443}},"failurePolicy":"Fail","matchPolicy":"Equivalent","reinvocationPolicy":"Never","timeoutSeconds":10,"rules":[{"apiGroups":[""],"apiVersions":["v1"],"operations":["CREATE"],"resources":["pods"],"scope":"*"}]},{` + hook + `"clientConfig":{"service":{"name":"s","namespace":"n","port":8443}},"failurePolicy":"Ignore","timeoutSeconds":5}]}`,
			expect: `{"apiVersion":"admissionregistration.k8s.io/v1","kind":"MutatingWebhookConfiguration","metadata":{"name":"a"},"webhooks":[{` + hook + `"clientConfig":{"service":{"name":"s","namespace":"n"}},"rules":[{"apiGroups":[""],"apiVersions":["v1"],"operations":["CREATE"],"resources":["pods"]}]},{` + hook + `"clientConfig":{"service":{"name":"s","namespace":"n","port":8443}},"failurePolicy":"Ignore","timeoutSeconds":5}]}`,
		},
		{
			// it has a default, but manifests without it fail the schema validation of older Kubernetes versions
			title: "role binding",
			data:  `{"apiVersion":"rbac.authorization.k8s.io/v1","kind":"RoleBinding","metadata":{"name":"a"},"roleRef":{"apiGroup":"rbac.authorization.k8s.io","kind":"Role","name":"r"},"subjects":[{"apiGroup":"rbac.authorization.k8s.io","kind":"User","name":"u"}]}`,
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
			if want, have := applyDefaults(t, c.data), applyDefaults(t, have); want != have {
				t.Errorf("the object is different after defaults\nwant: %s\nhave: %s", want, have)
			}
		})
	}
}
