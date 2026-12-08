#!/usr/bin/env bash
# Render k8s/*.yaml with values from scripts/env into ./rendered/
# Only the listed variables are substituted, so Vault templates ({{ }}) and
# any other $ text are left untouched.
set -euo pipefail
cd "$(dirname "$0")/.."

[[ -f scripts/env ]] || { echo "scripts/env not found - copy scripts/env.example first" >&2; exit 1; }
# shellcheck disable=SC1091
source scripts/env

for v in VKS_NAMESPACE VKS_CLUSTER VAULT_ROLE REGISTRY IMAGE_TAG STORAGE_CLASS; do
  [[ -n "${!v:-}" ]] || { echo "Missing $v in scripts/env" >&2; exit 1; }
done

VARS='${VKS_NAMESPACE} ${VKS_CLUSTER} ${VAULT_ROLE} ${REGISTRY} ${IMAGE_TAG} ${STORAGE_CLASS}'
rm -rf rendered && mkdir -p rendered
for f in k8s/*.yaml; do
  envsubst "$VARS" < "$f" > "rendered/$(basename "$f")"
done
echo "Rendered manifests -> ./rendered"
echo "Secret Store path:  secret/data/${VKS_NAMESPACE}/${VKS_CLUSTER}-todo-db-creds"
echo "Auth path:          auth/kubernetes-${VKS_NAMESPACE}-${VKS_CLUSTER}"
echo "Role:               ${VAULT_ROLE}"
