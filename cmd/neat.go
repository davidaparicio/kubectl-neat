package cmd

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/davidaparicio/kubectl-neat/v2/pkg/defaults"
	"github.com/davidaparicio/kubectl-neat/v2/pkg/jsonpath"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// Removal is a field to remove even if it isn't clutter
type Removal struct {
	Path  string // in the syntax of sjson
	Found bool   // set by Neat when the field is in the resource
}

// Neat gets a Kubernetes resource json as string and de-clutters it to make it more readable.
// remove has more fields to remove. Those that don't exist are ignored. In a list, they are removed from each item.
func Neat(in string, remove ...*Removal) (string, error) {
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
		return neatList(in, remove)
	}

	// defaults neating
	draft, err = defaults.NeatDefaults(draft)
	if err != nil {
		return draft, fmt.Errorf("error in neatDefaults : %v", err)
	}

	// controllers neating
	if kind == "Pod" {
		draft, err = neatScheduler(draft)
		if err != nil {
			return draft, fmt.Errorf("error in neatScheduler : %v", err)
		}
		draft, err = neatServiceAccount(draft)
		if err != nil {
			return draft, fmt.Errorf("error in neatServiceAccount : %v", err)
		}
		draft, err = neatTolerations(draft)
		if err != nil {
			return draft, fmt.Errorf("error in neatTolerations : %v", err)
		}
		draft, err = neatPriority(draft)
		if err != nil {
			return draft, fmt.Errorf("error in neatPriority : %v", err)
		}
	}
	// other groups have kinds with these names too, such as the Service of Knative
	apiVersion := gjson.Get(in, "apiVersion").String()
	if kind == "Job" && strings.HasPrefix(apiVersion, "batch/") {
		draft, err = neatJob(draft)
		if err != nil {
			return draft, fmt.Errorf("error in neatJob : %v", err)
		}
	}
	if kind == "Service" && apiVersion == "v1" {
		draft, err = neatService(draft)
		if err != nil {
			return draft, fmt.Errorf("error in neatService : %v", err)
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
	for _, r := range remove {
		if list := listInPath(in, r.Path); list != "" {
			return draft, fmt.Errorf("can't remove %s, because %s is a list", r.Path, list)
		}
		// look at the input, since the field could be clutter that is already gone
		r.Found = r.Found || gjson.Get(in, r.Path).Exists()
		draft, err = sjson.Delete(draft, r.Path)
		if err != nil {
			return draft, fmt.Errorf("error removing %s : %v", r.Path, err)
		}
	}
	// this goes last, to remove what the others left empty
	draft, err = neatEmpty(draft)
	if err != nil {
		return draft, fmt.Errorf("error in neatEmpty : %v", err)
	}

	return draft, nil
}

// listInPath returns the path of the list that holds the field at path, or empty if it's not inside a list
func listInPath(in string, path string) string {
	for i, c := range path {
		if c == '.' && i > 0 && path[i-1] != '\\' && gjson.Get(in, path[:i]).IsArray() {
			return path[:i]
		}
	}
	return ""
}

// isList tells if the input is a List, or a list of a single kind such as PodList
func isList(in string) bool {
	kind := gjson.Get(in, "kind").String()
	if kind == "List" {
		return true
	}
	if !strings.HasSuffix(kind, "List") || !gjson.Get(in, "items").IsArray() {
		return false
	}
	// a custom resource can have a kind that ends with List, but the metadata of a list never has any of these
	for _, key := range []string{"name", "generateName", "namespace", "labels", "annotations"} {
		if gjson.Get(in, "metadata."+key).Exists() {
			return false
		}
	}
	return true
}

// neatList neats every item of a list, and the list itself
func neatList(in string, remove []*Removal) (string, error) {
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
			itemNeat, err = Neat(item.String(), remove...)
		} else {
			itemNeat, err = neatTypedItem(item, apiVersion, strings.TrimSuffix(kind, "List"), remove)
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
func neatTypedItem(item gjson.Result, apiVersion string, kind string, remove []*Removal) (string, error) {
	var err error
	draft := item.String()
	if !item.IsObject() || item.Get("apiVersion").Exists() || item.Get("kind").Exists() {
		return Neat(draft, remove...)
	}
	for _, f := range [][2]string{{"apiVersion", apiVersion}, {"kind", kind}} {
		draft, err = sjson.Set(draft, f[0], f[1])
		if err != nil {
			return draft, fmt.Errorf("error setting %s : %v", f[0], err)
		}
	}
	draft, err = Neat(draft, remove...)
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
	"DaemonSet":  {"deprecated.daemonset.template.generation"},
	"PersistentVolumeClaim": {
		"pv.kubernetes.io/bind-completed",
		"pv.kubernetes.io/bound-by-controller",
		"volume.beta.kubernetes.io/storage-provisioner",
		"volume.kubernetes.io/selected-node",
		"volume.kubernetes.io/storage-provisioner",
	},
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
	// set the raw json, since encoding the values again would escape characters such as < and &
	newMeta := gjson.Get(in, "{metadata.annotations,metadata.finalizers,metadata.generateName,metadata.labels,metadata.name,metadata.namespace,metadata.ownerReferences}|@ugly")
	in, err = sjson.SetRaw(in, "metadata", newMeta.Raw)
	if err != nil {
		return in, fmt.Errorf("error setting new metadata : %v", err)
	}
	return in, nil
}

func neatStatus(in string) (string, error) {
	return sjson.Delete(in, "status")
}

// neatScheduler removes the node of a pod. If it was set by the user it's removed too, because there is no way to tell
func neatScheduler(in string) (string, error) {
	return sjson.Delete(in, "spec.nodeName")
}

func neatServiceAccount(in string) (string, error) {
	var err error
	spec := gjson.Get(in, "spec")
	// Deprecated: serviceAccount is a copy of serviceAccountName, but a manifest can have only one of them
	deprecatedName := spec.Get("serviceAccount").String()
	accountName := spec.Get("serviceAccountName").String()
	if accountName == "" {
		accountName = deprecatedName
	}
	if accountName == "" {
		accountName = "default"
	}

	tokenVolumes := map[string]bool{}
	for _, v := range spec.Get("volumes").Array() {
		if isTokenVolume(v, accountName, spec) {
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

	for key, removable := range map[string]bool{
		"spec.serviceAccount": deprecatedName == spec.Get("serviceAccountName").String() || deprecatedName == "default",
		// the ServiceAccount admission controller sets it on every pod that has no service account
		"spec.serviceAccountName": accountName == "default",
	} {
		if !removable {
			continue
		}
		in, err = sjson.Delete(in, key)
		if err != nil {
			return in, fmt.Errorf("error deleting %s : %v", key, err)
		}
	}
	return in, nil
}

// neatPriority removes what the Priority admission controller sets on pods that don't have a priority class.
// It computes these fields for every new pod, and rejects those that have another value.
func neatPriority(in string) (string, error) {
	var err error
	for key, value := range map[string]string{"spec.priority": "0", "spec.preemptionPolicy": "PreemptLowerPriority"} {
		if gjson.Get(in, key).String() != value {
			continue
		}
		in, err = sjson.Delete(in, key)
		if err != nil {
			return in, fmt.Errorf("error deleting %s : %v", key, err)
		}
	}
	return in, nil
}

// jobUIDLabels and jobNameLabels are the labels that the api server adds to jobs, with and without a prefix
var (
	jobUIDLabels  = []string{"batch.kubernetes.io/controller-uid", "controller-uid"}
	jobNameLabels = []string{"batch.kubernetes.io/job-name", "job-name"}
)

// neatJob removes the selector that the api server generates for a job, and the labels that go with it.
// They have the uid of the job, so the api server rejects them in a new one.
func neatJob(in string) (string, error) {
	var err error
	if gjson.Get(in, "spec.manualSelector").Bool() {
		return in, nil
	}
	uid := generatedJobUID(gjson.Get(in, "spec.selector"))
	if uid == "" {
		return in, nil
	}
	in, err = sjson.Delete(in, "spec.selector")
	if err != nil {
		return in, fmt.Errorf("error deleting selector : %v", err)
	}
	name := gjson.Get(in, "metadata.name").String()
	for _, path := range []string{"metadata.labels", "spec.template.metadata.labels"} {
		// the job gets a copy of the labels of its template, but only if it has none.
		// without the uid the labels are not that copy, so a job-name was set by the user
		if gjson.Get(in, jsonpath.Join(path, jobUIDLabels[0])).String() != uid && gjson.Get(in, jsonpath.Join(path, jobUIDLabels[1])).String() != uid {
			continue
		}
		for value, labels := range map[string][]string{uid: jobUIDLabels, name: jobNameLabels} {
			for _, label := range labels {
				labelPath := jsonpath.Join(path, label)
				if gjson.Get(in, labelPath).String() != value {
					continue
				}
				in, err = sjson.Delete(in, labelPath)
				if err != nil {
					return in, fmt.Errorf("error deleting label %s : %v", label, err)
				}
			}
		}
	}
	return in, nil
}

// generatedJobUID returns the uid in the selector of a job, or empty if the selector has anything else
func generatedJobUID(selector gjson.Result) string {
	matchLabels := selector.Get("matchLabels").Map()
	if len(selector.Map()) != 1 || len(matchLabels) != 1 {
		return ""
	}
	for _, label := range jobUIDLabels {
		if uid, ok := matchLabels[label]; ok {
			return uid.String()
		}
	}
	return ""
}

// neatService removes the fields of a service that repeat what others say.
// clusterIP and ipFamilies are kept: they can be allocated by the api server or chosen by the user, and look the same.
func neatService(in string) (string, error) {
	var err error
	spec := gjson.Get(in, "spec")
	clusterIP, clusterIPs, ipFamilies := spec.Get("clusterIP").String(), spec.Get("clusterIPs").Array(), spec.Get("ipFamilies").Array()
	if len(clusterIPs) == 1 && clusterIPs[0].String() == clusterIP {
		in, err = sjson.Delete(in, "spec.clusterIPs")
		if err != nil {
			return in, fmt.Errorf("error deleting clusterIPs : %v", err)
		}
	}
	// a headless service without a selector is dual stack unless told otherwise
	defaultsToDualStack := clusterIP == "None" && len(spec.Get("selector").Map()) == 0
	if spec.Get("ipFamilyPolicy").String() == "SingleStack" && !defaultsToDualStack && len(clusterIPs) < 2 && len(ipFamilies) < 2 {
		in, err = sjson.Delete(in, "spec.ipFamilyPolicy")
		if err != nil {
			return in, fmt.Errorf("error deleting ipFamilyPolicy : %v", err)
		}
	}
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

// tokenSuffix is what the token controller adds to the name of a service account to name its secrets
var tokenSuffix = regexp.MustCompile(`^-token-[a-z0-9]{5}$`)

// isTokenVolume tells if a volume of a pod was added by the ServiceAccount admission controller
func isTokenVolume(volume gjson.Result, accountName string, podSpec gjson.Result) bool {
	name := volume.Get("name").String()
	if strings.HasPrefix(name, "kube-api-access-") {
		return volume.Get("projected.sources.#.serviceAccountToken|0").Exists()
	}

	// up to Kubernetes 1.20, it's a secret named after the service account. Volume names can't have dots
	secretName := volume.Get("secret.secretName").String()
	suffix, ok := strings.CutPrefix(secretName, accountName)
	if !ok || !tokenSuffix.MatchString(suffix) || name != strings.ReplaceAll(secretName, ".", "-") {
		return false
	}
	// a user can mount the same secret, but the admission controller always does it at this path
	mounted := false
	for _, containers := range []string{"initContainers", "containers", "ephemeralContainers"} {
		for _, container := range podSpec.Get(containers).Array() {
			for _, mount := range container.Get("volumeMounts").Array() {
				if mount.Get("name").String() != name {
					continue
				}
				if mount.Get("mountPath").String() != "/var/run/secrets/kubernetes.io/serviceaccount" {
					return false
				}
				mounted = true
			}
		}
	}
	return mounted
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
