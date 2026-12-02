#!/usr/bin/env bash
# Single source for code/manifest generation. Needs go and POSIX shell tools (awk, sed, grep); controller-gen and yq are pinned go tools (go.mod tool block).
# Usage: hack/regenerate.sh [deepcopy|manifests|all]   (default: all)
# Called by taskfile.yml and by Renovate's postUpgradeTasks (.github/renovate.json); the
# self-hosted runner allowlists exactly `./hack/regenerate.sh`, so keep the no-argument form doing everything.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

deepcopy() {
  go tool controller-gen object:headerFile="hack/boilerplate.go.txt" paths="./..."
}

# CRDs and the ClusterRole, then the chart's CRD templates (config/crd/bases is the source of truth).
manifests() {
  go tool controller-gen rbac:roleName=manager-role crd:omitToolVersion=true webhook paths="./..." output:crd:artifacts:config=config/crd/bases
  ./hack/sync-helm-crds.sh
}

case "${1:-all}" in
  deepcopy)  deepcopy ;;
  manifests) manifests ;;
  all)
    deepcopy
    manifests
    ./hack/generate-helm-rbac.sh
    ;;
  *) echo "usage: $0 [deepcopy|manifests|all]" >&2; exit 2 ;;
esac
