package defaults

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/davidaparicio/kubectl-neat/pkg/jsonpath"

	log "github.com/sirupsen/logrus"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/scheme"
	admissionregistrationv1 "k8s.io/kubernetes/pkg/apis/admissionregistration/v1"
	appsv1 "k8s.io/kubernetes/pkg/apis/apps/v1"
	autoscalingv1 "k8s.io/kubernetes/pkg/apis/autoscaling/v1"
	autoscalingv2 "k8s.io/kubernetes/pkg/apis/autoscaling/v2"
	batchv1 "k8s.io/kubernetes/pkg/apis/batch/v1"
	corev1 "k8s.io/kubernetes/pkg/apis/core/v1"
	networkingv1 "k8s.io/kubernetes/pkg/apis/networking/v1"
	schedulingv1 "k8s.io/kubernetes/pkg/apis/scheduling/v1"
	storagev1 "k8s.io/kubernetes/pkg/apis/storage/v1"
)

// NeatDefaults gets a json document representing a Kubernetes resource, and removes all fields with default values.
// default values is determined by invoking the "defaulting" code from Kubernetes apimachinery
func NeatDefaults(in string) (string, error) {
	var err error

	var pom metav1.PartialObjectMetadata
	err = json.Unmarshal([]byte(in), &pom)
	if err != nil {
		return "", fmt.Errorf("error unmarshaling as PartialObject : %v", err)
	}
	if !myscheme.Recognizes(pom.GroupVersionKind()) {
		return in, nil
	}

	var candidates []field
	if paths, ok := pathsOutsideSpec[pom.Kind]; ok {
		for _, path := range paths {
			collectField(gjson.Get(in, path), path, &candidates)
		}
	} else if specJSON := gjson.Get(in, "spec"); specJSON.IsObject() {
		collectFields(specJSON, "spec", &candidates)
	}

	// don't delete from 'in' while testing, because that would affect the following isDefault tests
	var pathsToDelete []string
	for _, f := range candidates {
		isDefault, err := isDefault(f.path, f.value, in)
		if err != nil {
			log.Error(fmt.Errorf("error determining default for '%s' : %v", f.path, err))
			continue
		}
		if isDefault {
			pathsToDelete = append(pathsToDelete, f.path)
		}
	}
	return deleteDefaults(in, pathsToDelete)
}

// pathsOutsideSpec has where to look for default values in the kinds that don't have a spec
var pathsOutsideSpec = map[string][]string{
	"MutatingWebhookConfiguration":   {"webhooks"},
	"PriorityClass":                  {"preemptionPolicy"},
	"Secret":                         {"type"},
	"StorageClass":                   {"reclaimPolicy", "volumeBindingMode"},
	"ValidatingWebhookConfiguration": {"webhooks"},
}

// deleteDefaults deletes the given paths, as long as Kubernetes would still see the same object.
// Each path is known to be a default on its own, but defaults can depend on each other. If deleting all of them
// changes the object, then they are deleted one by one, leaving out those that make a difference.
func deleteDefaults(in string, paths []string) (string, error) {
	if len(paths) == 0 {
		return in, nil
	}
	want, err := withDefaults(in)
	if err != nil {
		return "", err
	}
	out := in
	for _, path := range paths {
		out, err = sjson.Delete(out, path)
		if err != nil {
			return "", fmt.Errorf("error deleting default '%s' : %v", path, err)
		}
	}
	if have, err := withDefaults(out); err == nil && bytes.Equal(have, want) {
		return out, nil
	}

	out = in
	for _, path := range paths {
		draft, err := sjson.Delete(out, path)
		if err != nil {
			return "", fmt.Errorf("error deleting default '%s' : %v", path, err)
		}
		if have, err := withDefaults(draft); err == nil && bytes.Equal(have, want) {
			out = draft
		}
	}
	return out, nil
}

// field is a scalar value of an object, along with its gjson path
type field struct {
	path  string
	value string
}

// collectFields lists the object fields under 'cur' that might hold a default value, in document order.
// Two kinds of values are left out on purpose:
//   - scalar list elements: Kubernetes never defaults them, and deleting one to see what is computed in its place
//     moves the next element there, which makes repeated values look like defaults.
//   - null values: they are not something that Kubernetes computes.
func collectFields(cur gjson.Result, path string, res *[]field) {
	isArray := cur.IsArray()
	index := -1
	cur.ForEach(func(k, v gjson.Result) bool {
		var childPath string
		if isArray {
			index++
			childPath = fmt.Sprintf("%s.%d", path, index)
		} else {
			childPath = jsonpath.Join(path, k.String())
		}
		if !isArray || v.IsObject() || v.IsArray() {
			collectField(v, childPath, res)
		}
		return true
	})
}

// collectField lists the object field 'cur', or the fields under it if it's not a scalar
func collectField(cur gjson.Result, path string, res *[]field) {
	if cur.IsObject() || cur.IsArray() {
		collectFields(cur, path, res)
	} else if cur.Type != gjson.Null { // also the type of a field that doesn't exist
		*res = append(*res, field{path: path, value: cur.String()})
	}
}

var myscheme *runtime.Scheme
var decoder runtime.Decoder

func init() {
	myscheme = runtime.NewScheme()
	// rbac is left out on purpose: its only default is apiGroup, which the schema of older Kubernetes versions requires
	for _, add := range []func(*runtime.Scheme) error{
		admissionregistrationv1.AddToScheme,
		appsv1.AddToScheme,
		autoscalingv1.AddToScheme,
		autoscalingv2.AddToScheme,
		batchv1.AddToScheme,
		corev1.AddToScheme,
		networkingv1.AddToScheme,
		schedulingv1.AddToScheme,
		storagev1.AddToScheme,
	} {
		if err := add(myscheme); err != nil {
			panic(err)
		}
	}
	decoder = scheme.Codecs.UniversalDeserializer()
}

// isDefault determins if the observed 'value' of the 'path' (gjson path) to field  in 'objJSON' is a default value
func isDefault(path string, value string, objJSON string) (bool, error) {
	computed, err := computeDefault(path, objJSON)
	if err != nil {
		return false, fmt.Errorf("error computing default for '%s' : %v", path, err)
	}
	// a missing field is not the same as an empty one: for example, 'storageClassName: ""' disables
	// dynamic provisioning, while leaving it out selects the default storage class
	return computed.Exists() && computed.String() == value, nil
}

// computeDefault returns the default value for the 'path' (gjson path) to field in 'objJSON'
// the result doesn't exist if the field has no default
func computeDefault(path string, objJSON string) (gjson.Result, error) {
	candidateJSON, err := sjson.Delete(objJSON, path)
	if err != nil {
		return gjson.Result{}, fmt.Errorf("error deleting path to default '%s' : %v", path, err)
	}
	resJSON, err := withDefaults(candidateJSON)
	if err != nil {
		return gjson.Result{}, err
	}
	return gjson.GetBytes(resJSON, path), nil
}

// withDefaults returns the json of 'objJSON' after Kubernetes fills in the default values
func withDefaults(objJSON string) ([]byte, error) {
	candidate, _, err := decoder.Decode([]byte(objJSON), nil, nil)
	if err != nil {
		return nil, fmt.Errorf("error decoding into kubernetes object : %v", err)
	}

	// why this doesn't work?
	//scheme.Scheme.Default(candidate)
	myscheme.Default(candidate)

	resJSON, err := json.Marshal(candidate)
	if err != nil {
		return nil, fmt.Errorf("error marshaling kubernetes object : %v", err)
	}
	return resJSON, nil
}
