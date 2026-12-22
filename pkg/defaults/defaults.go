package defaults

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/davidaparicio/kubectl-neat/v2/pkg/jsonpath"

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

// Warnings is where to tell about resources whose default values can't be removed
var Warnings io.Writer = os.Stderr

// NeatDefaults gets a json document representing a Kubernetes resource, and removes all fields with default values.
// default values is determined by invoking the "defaulting" code from Kubernetes apimachinery
// If the document doesn't match the types of Kubernetes it is returned as it is, after writing one warning.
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

	// every candidate is tested against the whole object, so leave out what makes no difference
	tested := prune(in)
	var candidates []field
	if paths, ok := pathsOutsideSpec[pom.Kind]; ok {
		for _, path := range paths {
			collectField(gjson.Get(tested, path), path, &candidates)
		}
	} else if specJSON := gjson.Get(tested, "spec"); specJSON.IsObject() {
		collectFields(specJSON, "spec", &candidates)
	}
	if len(candidates) == 0 {
		return in, nil
	}
	if _, err := withDefaults(in); err != nil {
		warnNotNeated(pom, err)
		return in, nil
	}

	// don't delete from 'tested' while testing, because that would affect the following isDefault tests
	var pathsToDelete []string
	for _, f := range candidates {
		isDefault, err := isDefault(f.path, f.value, tested)
		if err != nil {
			warnNotNeated(pom, err)
			return in, nil
		}
		if isDefault {
			pathsToDelete = append(pathsToDelete, f.path)
		}
	}
	return deleteDefaults(in, pathsToDelete)
}

func warnNotNeated(obj metav1.PartialObjectMetadata, err error) {
	_, _ = fmt.Fprintf(Warnings, "Warning: the default values of %s %q were not removed: %v\n", obj.Kind, obj.Name, err)
}

// prune returns the json document 'in' without the parts that Kubernetes neither fills in nor looks at when it computes
// the default values of other fields. List items are always kept, so that a path is the same in 'in' and in the result.
func prune(in string) string {
	var res strings.Builder
	pruneValue(gjson.Parse(in), "", &res)
	return res.String()
}

// pruneValue writes 'cur' to 'res'. name is the closest object key that leads to cur, or empty for the root
func pruneValue(cur gjson.Result, name string, res *strings.Builder) {
	if !cur.IsObject() && !cur.IsArray() {
		res.WriteString(cur.Raw)
		return
	}
	brackets := "{}"
	if cur.IsArray() {
		brackets = "[]"
	}
	res.WriteByte(brackets[0])
	first := true
	cur.ForEach(func(k, v gjson.Result) bool {
		if cur.IsObject() && isNeverDefaulted(name, k.String(), v) {
			return true
		}
		if !first {
			res.WriteByte(',')
		}
		first = false
		if cur.IsArray() {
			pruneValue(v, name, res)
			return true
		}
		res.WriteString(k.Raw)
		res.WriteByte(':')
		pruneValue(v, k.String(), res)
		return true
	})
	res.WriteByte(brackets[1])
}

// isNeverDefaulted tells if the field 'key' has nothing to do with default values. These fields hold most of a large object.
// parentName is the name of the field that holds it, or empty for the root
func isNeverDefaulted(parentName string, key string, value gjson.Result) bool {
	switch key {
	case "metadata", "status":
		return parentName == ""
	case "annotations", "args", "command", "matchExpressions", "matchLabels", "nodeSelector":
		return value.IsObject() || value.IsArray() // a scalar is a label that happens to have this name
	case "name", "value":
		return parentName == "env"
	case "configMapKeyRef", "secretKeyRef": // unlike fieldRef, resourceFieldRef and fileKeyRef, which have defaults
		return parentName == "valueFrom"
	}
	return false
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
// Some values are left out on purpose:
//   - scalar list elements: Kubernetes never defaults them, and deleting one to see what is computed in its place
//     moves the next element there, which makes repeated values look like defaults.
//   - null values: they are not something that Kubernetes computes.
//   - labels: they have no defaults, but they can't be pruned because they are the default of some selectors.
func collectFields(cur gjson.Result, path string, res *[]field) {
	isArray := cur.IsArray()
	index := -1
	cur.ForEach(func(k, v gjson.Result) bool {
		var childPath string
		if isArray {
			index++
			childPath = fmt.Sprintf("%s.%d", path, index)
		} else {
			if k.String() == "labels" && v.IsObject() {
				return true
			}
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
