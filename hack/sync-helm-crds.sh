#!/usr/bin/env bash
# Wraps each CRD in config/crd/bases (the source of truth) into a chart template gated by
# crds.install and crds.keep, so `helm upgrade` upgrades the CRDs (Helm never upgrades crds/).
# The chart/templates/crd-*.yaml files are generated: do not edit them. Called by hack/regenerate.sh.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

shopt -s nullglob
srcs=(config/crd/bases/*.yaml)
[[ ${#srcs[@]} -gt 0 ]] || { echo "ERROR: no CRDs in config/crd/bases; run ./hack/regenerate.sh manifests" >&2; exit 1; }

# Start clean, so a template whose config/crd/bases file is gone does not linger.
rm -f chart/templates/crd-*.yaml

for src in "${srcs[@]}"; do
  base=$(basename "${src}" .yaml)   # nextdns.io_nextdnsprofiles
  dst="chart/templates/crd-${base#*_}.yaml"

  # The keep annotation goes in a new metadata.annotations block. controller-gen emits none
  # (crd:omitToolVersion=true); if it ever does, a second block would be a duplicate key.
  if grep -q '^  annotations:' "${src}"; then
    echo "ERROR: ${src} already has metadata.annotations; merge the keep annotation into it" >&2
    exit 1
  fi
  # Helm would run {{ ... }} in a description or default as template code.
  if grep -q '{{' "${src}"; then
    echo "ERROR: ${src} contains {{, which Helm would render as a template; escape it" >&2
    exit 1
  fi

  {
    printf '{{- /* Generated from %s by hack/sync-helm-crds.sh: do not edit. */}}\n' "${src}"
    printf '{{- if .Values.crds.install }}\n'
    awk '!done && /^metadata:$/ {
      print
      print "{{- if .Values.crds.keep }}"
      print "  annotations:"
      print "    helm.sh/resource-policy: keep"
      print "{{- end }}"
      done = 1
      next
    } {print}' "${src}"
    printf '{{- end }}\n'
  } > "${dst}"

  grep -q '^    helm.sh/resource-policy: keep$' "${dst}" \
    || { echo "ERROR: keep annotation missing in ${dst} (no top-level metadata: line in ${src}?)" >&2; exit 1; }
done
