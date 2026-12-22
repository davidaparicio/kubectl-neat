package cmd

import (
	"fmt"
	"strings"

	"github.com/davidaparicio/kubectl-neat/pkg/defaults"
	"github.com/davidaparicio/kubectl-neat/pkg/jsonpath"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// Neat gets a Kubernetes resource json as string and de-clutters it to make it more readable.
func Neat(in string) (string, error) {
	var err error
	draft := in

	if in == "" {
		return draft, fmt.Errorf("error in neatPod, input json is empty")
	}
	if !gjson.Valid(in) {
		return draft, fmt.Errorf("error in neatPod, input is not a valid json: %.20s", in)
	}

	kind := gjson.Get(in, "kind").String()

	if isList(in) {
		return neatList(in)
	}

	// defaults neating
	draft, err = defaults.NeatDefaults(draft)
	if err != nil {
		return draft, fmt.Errorf("error in neatDefaults : %v", err)
	}

	// controllers neating
	draft, err = neatScheduler(draft)
	if err != nil {
		return draft, fmt.Errorf("error in neatScheduler : %v", err)
	}
	if kind == "Pod" {
		draft, err = neatServiceAccount(draft)
		if err != nil {
			return draft, fmt.Errorf("error in neatServiceAccount : %v", err)
		}
		draft, err = neatTolerations(draft)
		if err != nil {
			return draft, fmt.Errorf("error in neatTolerations : %v", err)
		}
	}

	draft, err = neatPodTemplate(draft)
	if err != nil {
		return draft, fmt.Errorf("error in neatPodTemplate : %v", err)
	}

	// general neating
	draft, err = neatMetadata(draft)
	if err != nil {
		return draft, fmt.Errorf("error in neatMetadata : %v", err)
	}
	draft, err = neatStatus(draft)
	if err != nil {
		return draft, fmt.Errorf("error in neatStatus : %v", err)
	}
	draft, err = neatEmpty(draft)
	if err != nil {
		return draft, fmt.Errorf("error in neatEmpty : %v", err)
	}

	return draft, nil
}

// isList tells if the input is a List, or a list of a single kind such as PodList
func isList(in string) bool {
	kind := gjson.Get(in, "kind").String()
	if kind == "List" {
		return true
	}
	// lists don't have a name, but a custom resource whose kind happens to end with List does
	return strings.HasSuffix(kind, "List") && gjson.Get(in, "items").IsArray() && !gjson.Get(in, "metadata.name").Exists()
}

// neatList neats every item of a list, and the list itself
func neatList(in string) (string, error) {
	var err error
	draft := in
	kind := gjson.Get(in, "kind").String()
	apiVersion := gjson.Get(in, "apiVersion").String()
	items := gjson.Get(in, "items")
	// setting the items one by one would copy the whole list for each of them
	var neatItems strings.Builder
	rest := items.Raw
	for i, item := range items.Array() {
		var itemNeat string
		if kind == "List" {
			itemNeat, err = Neat(item.String())
		} else {
			itemNeat, err = neatTypedItem(item, apiVersion, strings.TrimSuffix(kind, "List"))
		}
		if err != nil {
			title := fmt.Sprintf("item %d", i+1)
			if name := item.Get("metadata.name").String(); name != "" {
				title += fmt.Sprintf(" (%s)", name)
			}
			return draft, fmt.Errorf("%s: %w", title, err)
		}
		// keep what is between the items, such as the indentation
		separator, after, _ := strings.Cut(rest, item.Raw)
		neatItems.WriteString(separator)
		neatItems.WriteString(itemNeat)
		rest = after
	}
	if neatItems.Len() > 0 {
		neatItems.WriteString(rest)
		draft, err = sjson.SetRaw(draft, "items", neatItems.String())
		if err != nil {
			return draft, fmt.Errorf("error setting items : %v", err)
		}
	}
	if kind != "List" {
		// it only has details of the request, such as resourceVersion and continue
		return sjson.Delete(draft, "metadata")
	}
	if !gjson.Get(draft, "metadata").Exists() {
		return draft, nil // neatMetadata would add it
	}
	draft, err = neatMetadata(draft)
	if err != nil {
		return draft, fmt.Errorf("error in neatMetadata : %v", err)
	}
	if len(gjson.Get(draft, "metadata").Map()) == 0 {
		return sjson.Delete(draft, "metadata")
	}
	return draft, nil
}

// neatTypedItem neats an item of a list of a single kind.
// The api server leaves apiVersion and kind out of these items, so they are added only while neating.
func neatTypedItem(item gjson.Result, apiVersion string, kind string) (string, error) {
	var err error
	draft := item.String()
	if !item.IsObject() || item.Get("apiVersion").Exists() || item.Get("kind").Exists() {
		return Neat(draft)
	}
	for _, f := range [][2]string{{"apiVersion", apiVersion}, {"kind", kind}} {
		draft, err = sjson.Set(draft, f[0], f[1])
		if err != nil {
			return draft, fmt.Errorf("error setting %s : %v", f[0], err)
		}
	}
	draft, err = Neat(draft)
	if err != nil {
		return draft, err
	}
	for _, key := range []string{"apiVersion", "kind"} {
		draft, err = sjson.Delete(draft, key)
		if err != nil {
			return draft, fmt.Errorf("error deleting %s : %v", key, err)
		}
	}
	return draft, nil
}

// systemAnnotations are the annotations that the system writes on each kind, and will write again if they are missing
var systemAnnotations = map[string][]string{
	"Pod":        {"k8s.v1.cni.cncf.io/network-status", "k8s.v1.cni.cncf.io/networks-status", "openshift.io/scc"},
	"Deployment": {"deployment.kubernetes.io/revision"},
	"ReplicaSet": {"deployment.kubernetes.io/revision"},
}

func neatMetadata(in string) (string, error) {
	var err error
	in, err = sjson.Delete(in, `metadata.annotations.kubectl\.kubernetes\.io/last-applied-configuration`)
	if err != nil {
		return in, fmt.Errorf("error deleting last-applied-configuration : %v", err)
	}
	for _, annotation := range systemAnnotations[gjson.Get(in, "kind").String()] {
		in, err = sjson.Delete(in, jsonpath.Join("metadata.annotations", annotation))
		if err != nil {
			return in, fmt.Errorf("error deleting annotation %s : %v", annotation, err)
		}
	}
	// TODO: prettify this. gjson's @pretty is ok but setRaw the pretty code gives unwanted result
	newMeta := gjson.Get(in, "{metadata.name,metadata.generateName,metadata.namespace,metadata.labels,metadata.annotations,metadata.finalizers,metadata.ownerReferences}")
	in, err = sjson.Set(in, "metadata", newMeta.Value())
	if err != nil {
		return in, fmt.Errorf("error setting new metadata : %v", err)
	}
	return in, nil
}

func neatStatus(in string) (string, error) {
	return sjson.Delete(in, "status")
}

func neatScheduler(in string) (string, error) {
	return sjson.Delete(in, "spec.nodeName")
}

func neatServiceAccount(in string) (string, error) {
	var err error
	tokenVolumes := map[string]bool{}
	for _, v := range gjson.Get(in, "spec.volumes").Array() {
		if isTokenVolume(v) {
			tokenVolumes[v.Get("name").String()] = true
		}
	}
	in, err = deleteNamedItems(in, "spec.volumes", tokenVolumes)
	if err != nil {
		return in, err
	}
	// every mount has to go with its volume, otherwise the pod is not valid
	for _, containers := range []string{"initContainers", "containers", "ephemeralContainers"} {
		for ci := range gjson.Get(in, "spec."+containers).Array() {
			in, err = deleteNamedItems(in, fmt.Sprintf("spec.%s.%d.volumeMounts", containers, ci), tokenVolumes)
			if err != nil {
				return in, err
			}
		}
	}
	in, _ = sjson.Delete(in, "spec.serviceAccount") //Deprecated: Use serviceAccountName instead

	return in, nil
}

// neatTolerations removes the tolerations that the DefaultTolerationSeconds admission controller adds to pods.
// It adds them only when no other toleration covers the same taint, so if there is one they were set by the user.
func neatTolerations(in string) (string, error) {
	var err error
	tolerations := gjson.Get(in, "spec.tolerations").Array()
	// go backwards, since deleting an item changes the index of the items after it
	for i := len(tolerations) - 1; i >= 0; i-- {
		if !isDefaultToleration(tolerations[i]) || isTaintCovered(tolerations[i].Get("key").String(), tolerations) {
			continue
		}
		in, err = sjson.Delete(in, fmt.Sprintf("spec.tolerations.%d", i))
		if err != nil {
			return in, fmt.Errorf("error deleting default toleration : %v", err)
		}
	}
	return in, nil
}

// isDefaultToleration tells if a toleration is exactly like those added by the DefaultTolerationSeconds admission controller
func isDefaultToleration(toleration gjson.Result) bool {
	key := toleration.Get("key").String()
	return (key == "node.kubernetes.io/not-ready" || key == "node.kubernetes.io/unreachable") &&
		toleration.Get("operator").String() == "Exists" &&
		toleration.Get("effect").String() == "NoExecute" &&
		toleration.Get("tolerationSeconds").Raw == "300" &&
		len(toleration.Map()) == 4
}

// isTaintCovered tells if any toleration, other than the default ones, is for the NoExecute taint with the given key
func isTaintCovered(taintKey string, tolerations []gjson.Result) bool {
	for _, t := range tolerations {
		key, effect := t.Get("key").String(), t.Get("effect").String()
		if !isDefaultToleration(t) && (key == taintKey || key == "") && (effect == "NoExecute" || effect == "") {
			return true
		}
	}
	return false
}

// neatPodTemplate removes what the api server adds to the templates of workloads, other than default values
func neatPodTemplate(in string) (string, error) {
	var err error
	for _, path := range []string{"spec.template", "spec.jobTemplate", "spec.jobTemplate.spec.template"} {
		template := gjson.Get(in, path)
		if created := template.Get("metadata.creationTimestamp"); created.Exists() && created.Type == gjson.Null {
			in, err = sjson.Delete(in, path+".metadata.creationTimestamp")
			if err != nil {
				return in, err
			}
		}
		// Deprecated: a copy of serviceAccountName
		account := template.Get("spec.serviceAccount")
		if template.Get("spec.containers").IsArray() && account.Exists() && account.String() == template.Get("spec.serviceAccountName").String() {
			in, err = sjson.Delete(in, path+".spec.serviceAccount")
			if err != nil {
				return in, err
			}
		}
	}
	return in, nil
}

// isTokenVolume tells if a volume was added by the ServiceAccount admission controller
func isTokenVolume(volume gjson.Result) bool {
	name := volume.Get("name").String()
	if strings.HasPrefix(name, "default-token-") { // up to Kubernetes 1.20
		return true
	}
	return strings.HasPrefix(name, "kube-api-access-") && volume.Get("projected.sources.#.serviceAccountToken|0").Exists()
}

// deleteNamedItems removes the items with the given names from the list at listPath
func deleteNamedItems(in string, listPath string, names map[string]bool) (string, error) {
	var err error
	items := gjson.Get(in, listPath).Array()
	// go backwards, since deleting an item changes the index of the items after it
	for i := len(items) - 1; i >= 0; i-- {
		if !names[items[i].Get("name").String()] {
			continue
		}
		in, err = sjson.Delete(in, fmt.Sprintf("%s.%d", listPath, i))
		if err != nil {
			return in, fmt.Errorf("error deleting token from %s : %v", listPath, err)
		}
	}
	return in, nil
}

// neatEmpty removes zero length elements that are known to mean the same as not being there.
// Any other empty element is kept, because it is often meaningful in Kubernetes. For example, in a NetworkPolicy
// 'podSelector: {}' selects every pod and 'ingress: [{}]' allows all traffic.
func neatEmpty(in string) (string, error) {
	var err error
	var paths []string
	findRemovableEmpties(gjson.Parse(in), "", "", &paths)
	for _, path := range paths {
		in, err = sjson.Delete(in, path)
		if err != nil {
			return in, fmt.Errorf("error deleting empty '%s' : %v", path, err)
		}
	}
	return in, nil
}

// findRemovableEmpties builds a list of paths of removable empty elements, children before parents
// cur is the current element to look at
// path is the path to cur
// name is the closest object key that leads to cur, i.e. the name of the list if cur is a list item
// res is a pointer to a list of paths to populate
// it returns whether cur is an empty object or list once the paths in res are removed
func findRemovableEmpties(cur gjson.Result, path string, name string, res *[]string) bool {
	if !cur.IsArray() && !cur.IsObject() {
		return false
	}
	empty := true
	// gjson's ForEach doesn't track index when iterating arrays, hence the index variable
	index := -1
	cur.ForEach(func(k gjson.Result, v gjson.Result) bool {
		if cur.IsArray() {
			index++
			findRemovableEmpties(v, fmt.Sprintf("%s.%d", path, index), name, res)
			empty = false // list items are never removed
			return true
		}
		key := k.String()
		childPath := jsonpath.Join(path, key)
		if findRemovableEmpties(v, childPath, key, res) && isRemovableWhenEmpty(cur, name, key) {
			*res = append(*res, childPath)
		} else {
			empty = false
		}
		return true
	})
	return empty
}

// isRemovableWhenEmpty tells if the field 'key' of 'parent' can be removed when it's empty, without changing the meaning
// parentName is the name of the field that holds parent, or empty for the root
func isRemovableWhenEmpty(parent gjson.Result, parentName string, key string) bool {
	switch key {
	case "metadata":
		return parentName == "" || parentName == "template" || parentName == "jobTemplate"
	case "labels", "annotations":
		return parentName == "metadata"
	case "resources", "volumeMounts":
		return isContainerList(parentName)
	case "securityContext":
		return isContainerList(parentName) || parent.Get("containers").IsArray()
	case "volumes", "tolerations":
		return parent.Get("containers").IsArray()
	case "rollingUpdate":
		return parentName == "strategy" || parentName == "updateStrategy"
	case "strategy", "updateStrategy", "persistentVolumeClaimRetentionPolicy":
		return parent.Get("template").IsObject()
	}
	return false
}

func isContainerList(name string) bool {
	return name == "containers" || name == "initContainers" || name == "ephemeralContainers"
}
