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

	// handle list
	if kind == "List" {
		items := gjson.Get(draft, "items").Array()
		for i, item := range items {
			itemNeat, err := Neat(item.String())
			if err != nil {
				continue
			}
			draft, err = sjson.SetRaw(draft, fmt.Sprintf("items.%d", i), itemNeat)
			if err != nil {
				continue
			}
		}
		// general neating
		draft, err = neatMetadata(draft)
		if err != nil {
			return draft, fmt.Errorf("error in neatMetadata : %v", err)
		}
		return draft, nil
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

func neatMetadata(in string) (string, error) {
	var err error
	in, err = sjson.Delete(in, `metadata.annotations.kubectl\.kubernetes\.io/last-applied-configuration`)
	if err != nil {
		return in, fmt.Errorf("error deleting last-applied-configuration : %v", err)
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
	// keep an eye open on https://github.com/tidwall/sjson/issues/11
	// when it's implemented, we can do:
	// sjson.delete(in, "spec.volumes.#(name%default-token-*)")
	// sjson.delete(in, "spec.containers.#.volumeMounts.#(name%default-token-*)")

	in, err = deleteTokenItems(in, "spec.volumes")
	if err != nil {
		return in, err
	}
	for ci := range gjson.Get(in, "spec.containers").Array() {
		in, err = deleteTokenItems(in, fmt.Sprintf("spec.containers.%d.volumeMounts", ci))
		if err != nil {
			return in, err
		}
	}
	in, _ = sjson.Delete(in, "spec.serviceAccount") //Deprecated: Use serviceAccountName instead

	return in, nil
}

// deleteTokenItems removes the service account token volumes, or their mounts, from the list at listPath
func deleteTokenItems(in string, listPath string) (string, error) {
	var err error
	items := gjson.Get(in, listPath).Array()
	// go backwards, since deleting an item changes the index of the items after it
	for i := len(items) - 1; i >= 0; i-- {
		if !strings.HasPrefix(items[i].Get("name").String(), "default-token-") {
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
		return parentName == "" || parentName == "template"
	case "labels", "annotations":
		return parentName == "metadata"
	case "resources", "volumeMounts":
		return isContainerList(parentName)
	case "securityContext":
		return isContainerList(parentName) || parent.Get("containers").IsArray()
	case "volumes":
		return parent.Get("containers").IsArray()
	case "strategy", "updateStrategy":
		return parent.Get("template").IsObject()
	}
	return false
}

func isContainerList(name string) bool {
	return name == "containers" || name == "initContainers" || name == "ephemeralContainers"
}
