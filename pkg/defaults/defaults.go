package defaults

import (
	"encoding/json"
	"fmt"

	"github.com/davidaparicio/kubectl-neat/pkg/jsonpath"

	log "github.com/sirupsen/logrus"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/scheme"
	apisv1 "k8s.io/kubernetes/pkg/apis/core/v1"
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

	specJSON := gjson.Get(in, "spec")
	if !specJSON.IsObject() {
		return in, nil
	}
	var candidates []field
	collectFields(specJSON, "spec", &candidates)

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
	for _, path := range pathsToDelete {
		draft, err := sjson.Delete(in, path)
		if err != nil {
			log.Error(fmt.Errorf("error deleting default '%s' : %v", path, err))
			continue
		}
		in = draft
	}
	return in, nil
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
		if v.IsObject() || v.IsArray() {
			collectFields(v, childPath, res)
		} else if !isArray && v.Type != gjson.Null {
			*res = append(*res, field{path: childPath, value: v.String()})
		}
		return true
	})
}

var myscheme *runtime.Scheme
var decoder runtime.Decoder

func init() {
	myscheme = runtime.NewScheme()
	_ = apisv1.AddToScheme(myscheme)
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
	candidate, _, err := decoder.Decode([]byte(candidateJSON), nil, nil)
	if err != nil {
		return gjson.Result{}, fmt.Errorf("error decoding into kubernetes object : %v", err)
	}

	// why this doesn't work?
	//scheme.Scheme.Default(candidate)
	myscheme.Default(candidate)

	resJSON, err := json.Marshal(candidate)
	if err != nil {
		return gjson.Result{}, fmt.Errorf("error marshaling kubernetes object : %v", err)
	}
	return gjson.GetBytes(resJSON, path), nil
}
