# kubectl-neat

Remove clutter from Kubernetes manifests to make them more readable. This project is maintained, after the fork from [itaysk](https://github.com/itaysk/kubectl-neat).

## Demo

![A terminal session: a 12-line Pod manifest comes back from Kubernetes as 140 lines, and kubectl neat reduces it to 16](./demo/demo.gif)

To play it in your own terminal, run `asciinema play demo/demo.cast` from a clone of this repository, with [asciinema](https://asciinema.org/) installed.

Here is a result of a `kubectl get pod -o yaml` for a simple Pod. The lines marked in red are considered redundant and will be removed from the output by kubectl-neat.

![demo](./demo.png)

## Why

When you create a Kubernetes resource, let's say a Pod, Kubernetes adds a whole bunch of internal system information to the yaml or json that you originally authored. This includes:

- Metadata such as creation timestamp, or some internal IDs
- Fill in for missing attributes with default values
- Additional system attributes created by admission controllers, such as service account token
- Status information

If you try to `kubectl get` resources you have created, they will no longer look like what you originally authored, and will be unreadably verbose.   
`kubectl-neat` cleans up that redundant information for you.

## Installation

### Download the binary

This works on macOS and Linux, on both amd64 and arm64. Download the latest release for your system:

```bash
curl -sSfL "https://github.com/davidaparicio/kubectl-neat/releases/latest/download/kubectl-neat_$(uname -s | tr A-Z a-z)_$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/').tar.gz" | tar -xz -C /tmp kubectl-neat
```

Then move it to a directory in your `PATH`, where kubectl finds it as a plugin:

```bash
sudo mkdir -p /usr/local/bin && sudo mv /tmp/kubectl-neat /usr/local/bin/
```

Check that it works with `kubectl neat version`. You can also get the archives and their checksums from the [releases page](https://github.com/davidaparicio/kubectl-neat/releases).

On Windows, download the archive from the releases page and put `kubectl-neat.exe` in a directory in your `PATH`.

### With krew

If you use [krew](https://krew.sigs.k8s.io/docs/user-guide/setup/install/), the kubectl plugin manager:

```bash
kubectl krew install --manifest-url=https://github.com/davidaparicio/kubectl-neat/releases/latest/download/kubectl-neat.yaml
```

Note that `kubectl krew install neat` installs the original project instead of this fork. If you already have it, run `kubectl krew uninstall neat` first.

When used as a kubectl plugin the command is `kubectl neat`, and when used as a standalone executable it's `kubectl-neat`.

## Usage

There are two modes of operation that specify where to get the input document from: a local file or from  Kubernetes.

### Local - file or Stdin

This is the default mode if you run just `kubectl neat`. This command accepts an optional flag `-f/--file` which specifies the file to neat. It can be a path to a local file, or `-` to read the file from stdin. If omitted, it will default to `-`, or print the help if there is no input because stdin is a terminal. The file must be a yaml or json file and a valid Kubernetes resource.

There's another optional optional flag, `-o/--output` which specifies the format for the output. If omitted it will default to the same format of the input (auto-detected). Any other format is an error, and so is an empty input. A file can have multiple documents, either yaml or json.

Every item of a list is neated, both in a `List` and in a list of a single kind such as `PodList`. If one of them can't be neated, the command fails and names the item, without printing the others.

Examples:
```bash
kubectl get pod mypod -o yaml | kubectl neat

kubectl get pod mypod -oyaml | kubectl neat -o json

kubectl neat -f - <./my-pod.json

kubectl neat -f ./my-pod.json

kubectl neat -f ./my-pod.json --output yaml
```

### Remove more fields

kubectl-neat keeps a field when it [can't tell if you set it](#fields-that-can-be-yours-or-the-systems). To remove it anyway, pass its path with `--remove`, once for each field:

```bash
kubectl neat -f ./my-service.yaml --remove spec.clusterIP --remove spec.ipFamilies

kubectl neat get --remove spec.clusterIP svc myservice

kubectl get deployment web -o yaml | kubectl neat --remove 'spec.template.metadata.annotations.kubectl\.kubernetes\.io/restartedAt'
```

Escape the dots inside a key with a backslash, like in the `jsonpath` output of kubectl, and quote the path so that the shell keeps the backslash. Wildcards and fields inside a list, such as `spec.ports.0`, aren't supported.

The path is removed from every document, and from every item of a list. Those that don't have it are left as they are, and if none has it there is a warning.

Before you apply the result, note that:

- Removing `spec.clusterIP` also removes `clusterIP: None`, which turns a headless Service into a normal one.
- A dual-stack Service has its addresses in `spec.clusterIPs` too, so remove both.
- Removing `restartedAt` changes the pod template, so applying the result can restart the pods.

### Kubernetes - kubectl get wrapper

This mode is invoked by calling the `get` subcommand, i.e `kubectl neat get ...`. It is a convenience to run `kubectl get` and then `kubectl neat` the output in a single command. It accepts any argument that `kubectl get` accepts and passes those arguments as is to `kubectl get`. Since it executes `kubectl`, it need to be able to find it in the path.

The `--` is optional. Before it, `-o/--output` sets the output format of kubectl-neat (`yaml` or `json`), `--remove` [removes more fields](#remove-more-fields), and any other flag is passed to `kubectl get`. After it, everything is passed to `kubectl get`.

Examples:
```bash
kubectl neat get pod mypod -n default
kubectl neat get -- pod mypod -oyaml
kubectl neat get -- svc -n default myservice --output json
```

# How it works

Besides general tidying for status, metadata, and empty fields, kubectl-neat primarily looks for two types of things: default values inserted by Kubernetes' object model, and common mutating controllers.

## Kubernetes object model defaults

For de-defaulting Kubernetes' object model, we invoke the same code that Kubernetes would have, and see what default values were assigned. If these observed values look like the ones we have in the incoming spec, we conclude they are default. If they weren't, and the user manually set a field to it's default value, it's not a bad thing to remove it anyway.

This applies to the core kinds (such as Pod, Service and PersistentVolumeClaim), to the workloads in `apps/v1` (Deployment, StatefulSet, DaemonSet and ReplicaSet), to Job and CronJob, and to the kinds in `networking.k8s.io/v1` (such as NetworkPolicy), `autoscaling/v1` and `v2`, `storage.k8s.io/v1`, `scheduling.k8s.io/v1` and `admissionregistration.k8s.io/v1`. Other kinds keep their default values.

## Common mutating controllers

Here are the [recommended](https://kubernetes.io/docs/reference/access-authn-authz/admission-controllers/#what-does-each-admission-controller-do) admission controllers, and their relation to kubectl-neat:

controller | description | neat
---|---|---
NamespaceLifecycle | rejects operations on resources in namespaces being deleted | ignore
LimitRanger | set default values for resource requests and limits | ignore
ServiceAccount | set default service account and assign token | From Pods, remove the token volumes (`kube-api-access-*`, or `<service account>-token-*` up to Kubernetes 1.20) and their mounts, `spec.serviceAccountName` if it's `default`, and the deprecated `spec.serviceAccount` if it's a copy of `spec.serviceAccountName`
TaintNodesByCondition | automatically taint a node based on node conditions | TODO
Priority | validate priority class and add it's value | Remove `priority: 0` and `preemptionPolicy: PreemptLowerPriority` from Pods
DefaultTolerationSeconds | configure pods to temporarily tolarate notready and unreachable taints | Remove the default `node.kubernetes.io/not-ready` and `node.kubernetes.io/unreachable` tolerations (300 seconds) from Pods
DefaultStorageClass | validate and set default storage class for new pvc | ignore
StorageObjectInUseProtection | prevent deletion of pvc/pv in use by adding a finalizer | ignore
PersistentVolumeClaimResize | enforce pvc resizing only for enabled storage classes | ignore
MutatingAdmissionWebhook | implement the mutating webhook feature | ignore
ValidatingAdmissionWebhook | implement the validating webhook feature | ignore
RuntimeClass | add pod overhead according to runtime class | TODO
ResourceQuota | implement the resource qouta feature | ignore
Kubernetes Scheduler | assign pods to nodes | Remove `spec.nodeName` from Pods, [even if you set it](#fields-that-can-be-yours-or-the-systems)
Deployment controller | roll out the pods of deployments | Remove the `deployment.kubernetes.io/revision` annotation from Deployments and ReplicaSets
DaemonSet controller | roll out the pods of daemon sets | Remove the `deprecated.daemonset.template.generation` annotation from DaemonSets
Job API | generate a selector for the pods of each job | Remove `spec.selector` and the `controller-uid` and `job-name` labels (with or without the `batch.kubernetes.io/` prefix) from Jobs, unless `spec.manualSelector` is set
Service API | allocate IP addresses | Remove `spec.clusterIPs` if it only repeats `spec.clusterIP`, and `ipFamilyPolicy: SingleStack` where it's the default. [Keep the address](#fields-that-can-be-yours-or-the-systems)
PersistentVolume controller and scheduler | bind claims to volumes | Remove the `bind-completed`, `bound-by-controller`, `storage-provisioner` and `selected-node` annotations from PersistentVolumeClaims
Multus (network plugin) | attach pods to additional networks | Remove the `k8s.v1.cni.cncf.io/network-status` and `k8s.v1.cni.cncf.io/networks-status` annotations from Pods
SecurityContextConstraint (OpenShift) | validate pods and set their security context | Remove the `openshift.io/scc` annotation from Pods

## Fields that can be yours or the system's

Some fields look the same whether you or Kubernetes set them, so check them before you apply the output of kubectl-neat:

- `spec.nodeName` of a Pod is always removed, because the scheduler sets it on every Pod. If you pinned a Pod to a node with this field, add it back.
- `spec.clusterIP` and `spec.ipFamilies` of a Service are kept, because you can choose them, and `clusterIP: None` makes the Service headless. If the address was allocated by Kubernetes, [remove it](#remove-more-fields) to create the Service again elsewhere.
- `spec.volumeName` of a PersistentVolumeClaim is kept, because you can use it to choose a volume. If Kubernetes chose the volume, [remove it](#remove-more-fields) to get a new one.
