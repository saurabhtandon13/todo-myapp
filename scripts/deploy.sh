#!/usr/bin/env bash
# Render and apply the application manifests to the VKS cluster.
set -euo pipefail
cd "$(dirname "$0")/.."
# shellcheck disable=SC1091
source scripts/env

./scripts/render.sh
kubectl --context "$VKS_CONTEXT" apply -f rendered/00-namespace.yaml
kubectl --context "$VKS_CONTEXT" apply -f rendered/

echo "Waiting for rollout..."
kubectl --context "$VKS_CONTEXT" -n todo-app rollout status statefulset/todo-db --timeout=300s
kubectl --context "$VKS_CONTEXT" -n todo-app rollout status deployment/todo-backend --timeout=300s
kubectl --context "$VKS_CONTEXT" -n todo-app rollout status deployment/todo-frontend --timeout=300s

kubectl --context "$VKS_CONTEXT" -n todo-app get svc todo-frontend
