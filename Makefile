
# TL;DR:
# make build: build locally
# make test: run all tests
# make test-unit: just unit tests
# make test-e2e: just e2e tests
# make test-integration: just the kubectl and krew tests, against the current cluster
# make release: after git tag, release to github and prepare krew file (CI does this when a tag is pushed)
# make krew-manifest: just prepare krew file, from an existing dist
# make update-deps: bump the Go dependencies, and Kubernetes to K8S_VERSION
# make vuln: run govulncheck

.PHONY: test test-unit test-e2e test-integration build goreleaser release krew-manifest clean update-deps vuln

os ?= $(shell uname -s | tr '[:upper:]' '[:lower:]')
arch ?= $(shell go env GOARCH | tr '[:upper:]' '[:lower:]')
underscore = $(word $2,$(subst _, ,$1))

# K8S_VERSION pins both the module version (v0.X.Y) and the
# k8s.io/kubernetes meta-module version (v1.X.Y). Override on the CLI:
#   make update-deps K8S_VERSION=0.36.8
K8S_VERSION ?= 0.36.8
K8S_KUBERNETES_VERSION ?= 1.$(word 2,$(subst ., ,$(K8S_VERSION))).$(word 3,$(subst ., ,$(K8S_VERSION)))

test: test-unit test-e2e test-integration

test-unit:
	go test -v ./...

test-e2e: dist/kubectl-neat_$(os)_$(arch)
	bats ./test/e2e-cli.bats

test-integration: dist/kubectl-neat_$(os)_$(arch).tar.gz dist/checksums.txt
	bats ./test/e2e-kubectl.bats
	bats ./test/e2e-krew.bats

build: dist/kubectl-neat_$(os)_$(arch)

SRC = $(shell find . -type f -name '*.go' -not -path "./vendor/*")
dist/kubectl-neat_%: $(SRC)
	GOOS=$(call underscore,$*,1) GOARCH=$(call underscore,$*,2) go build -o dist/$(@F)

# release by default will not publish. run with `publish=1` to publish
goreleaserflags = --skip=publish --snapshot
ifdef publish
	goreleaserflags =
endif
# relase always re-builds (no dependencies on purpose)
goreleaser: $(SRC)
	goreleaser --clean $(goreleaserflags) 

dist/kubectl-neat_darwin_arm64.tar.gz dist/kubectl-neat_darwin_amd64.tar.gz dist/kubectl-neat_linux_arm64.tar.gz dist/kubectl-neat_linux_amd64.tar.gz dist/kubectl-neat_windows_arm64.tar.gz dist/kubectl-neat_windows_amd64.tar.gz dist/checksums.txt: goreleaser
	# no op recipe
	@:

release: publish = 1
release: dist/kubectl-neat_darwin_arm64.tar.gz dist/kubectl-neat_darwin_amd64.tar.gz dist/kubectl-neat_linux_arm64.tar.gz dist/kubectl-neat_linux_amd64.tar.gz dist/kubectl-neat_windows_arm64.tar.gz dist/kubectl-neat_windows_amd64.tar.gz dist/checksums.txt
	$(MAKE) krew-manifest

# build the krew manifest for all platforms, from the checksums of a release that was already built into dist
krew-manifest:
	test -s dist/checksums.txt
	./krew-package.sh 'darwin' 'arm64' 'neat' './dist'
	./krew-package.sh 'darwin' 'amd64' 'neat' './dist'
	./krew-package.sh 'linux' 'arm64' 'neat' './dist'
	./krew-package.sh 'linux' 'amd64' 'neat' './dist'
	./krew-package.sh 'windows' 'arm64' 'neat' './dist'
	./krew-package.sh 'windows' 'amd64' 'neat' './dist'
	# merge
	yq -o json "dist/kubectl-neat_darwin_amd64.yaml" > dist/darwin-amd64.json
	yq -o json "dist/kubectl-neat_darwin_arm64.yaml" > dist/darwin-arm64.json
	yq -o json "dist/kubectl-neat_linux_amd64.yaml" > dist/linux-amd64.json
	yq -o json "dist/kubectl-neat_linux_arm64.yaml" > dist/linux-arm64.json
	yq -o json "dist/kubectl-neat_windows_amd64.yaml" > dist/windows-amd64.json
	yq -o json "dist/kubectl-neat_windows_arm64.yaml" > dist/windows-arm64.json

	rm dist/kubectl-neat_darwin_arm64.yaml dist/kubectl-neat_darwin_amd64.yaml dist/kubectl-neat_linux_arm64.yaml dist/kubectl-neat_linux_amd64.yaml dist/kubectl-neat_windows_arm64.yaml dist/kubectl-neat_windows_amd64.yaml
	jq --slurp '.[0].spec.platforms += .[1].spec.platforms | .[0]' 'dist/darwin-amd64.json' 'dist/darwin-arm64.json' > 'dist/darwin.json'
	jq --slurp '.[0].spec.platforms += .[1].spec.platforms | .[0]' 'dist/linux-amd64.json' 'dist/linux-arm64.json' > 'dist/linux.json'
	jq --slurp '.[0].spec.platforms += .[1].spec.platforms | .[0]' 'dist/windows-amd64.json' 'dist/windows-arm64.json' > 'dist/windows.json'
	jq --slurp '.[0].spec.platforms += .[1].spec.platforms + .[2].spec.platforms | .[0]' 'dist/linux.json' 'dist/darwin.json' 'dist/windows.json' > 'dist/kubectl-neat.json'
	yq -o yaml --prettyPrint dist/kubectl-neat.json > dist/kubectl-neat.yaml
	rm dist/kubectl-neat.json dist/darwin.json dist/linux.json dist/windows.json dist/darwin-amd64.json dist/darwin-arm64.json dist/linux-amd64.json dist/linux-arm64.json dist/windows-amd64.json dist/windows-arm64.json

clean:
	rm -rf dist

# update-deps bumps the Go module dependencies.
# Strategy:
#   1. Upgrade the direct dependencies that aren't part of Kubernetes, and golang.org/x/net for its
#      security fixes. The other indirect dependencies follow: `go get -u ./...` would move them past
#      the versions that Kubernetes is tested with, and require k8s.io modules that the replace
#      directives then override.
#   2. Point every `replace k8s.io/<x> => k8s.io/<x> v0.A.B` line at K8S_VERSION
#      (go get does NOT touch the right-hand side of replace directives).
#   3. Pin the direct k8s.io deps explicitly and tidy.
# Override the target version with: make update-deps K8S_VERSION=0.35.5
update-deps:
	@echo ">> Upgrading direct dependencies"
	go get golang.org/x/net@latest $$(go list -deps -test -f '{{with .Module}}{{if not (or .Main .Indirect)}}{{.Path}}@latest{{end}}{{end}}' ./... | grep -v '^k8s\.io/' | sort -u)
	@echo ">> Bumping k8s replace directives to v$(K8S_VERSION)"
	go mod edit $$(awk '$$1 == "replace" && $$2 ~ /^k8s\.io\// {print "-replace=" $$2 "=" $$2 "@v$(K8S_VERSION)"}' go.mod)
	@echo ">> Pinning direct k8s deps"
	go get k8s.io/apimachinery@v$(K8S_VERSION) k8s.io/client-go@v$(K8S_VERSION) k8s.io/kubernetes@v$(K8S_KUBERNETES_VERSION)
	@echo ">> go mod tidy"
	go mod tidy
	@echo ">> Verifying build"
	go build ./...
	@echo ">> Running tests"
	go test ./...
	@echo ">> Done. Review go.mod / go.sum changes before committing."

# Advisories that don't apply to neat, and that have no fixed version to update to:
#   GO-2025-3547: a race condition in kube-apiserver
#   GO-2025-3521: the gitRepo volumes of the kubelet
# govulncheck reports them because k8s.io/kubernetes is a single module. neat only uses its API types and defaults.
VULN_IGNORE = GO-2025-3547 GO-2025-3521
GOVULNCHECK = go run golang.org/x/vuln/cmd/govulncheck@v1.11.0

vuln: SHELL := /bin/bash
vuln:
	set -o pipefail; $(GOVULNCHECK) -format json $(VULNFLAGS) ./... \
		| jq --arg ignore '$(VULN_IGNORE)' 'select(.finding.osv | IN($$ignore | split(" ")[]) | not)' \
		| $(GOVULNCHECK) -mode convert
