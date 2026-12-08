#!/usr/bin/env bash
# Create/update the DB credentials as a KeyValueSecret in the VCF Secret Store.
# Runs against the SUPERVISOR context. The password is read from the terminal
# and piped straight to kubectl - it is never written to disk.
set -euo pipefail
cd "$(dirname "$0")/.."
# shellcheck disable=SC1091
source scripts/env

read -rp "DB username [todo]: " DB_USERNAME
DB_USERNAME="${DB_USERNAME:-todo}"
read -rsp "DB password: " DB_PASSWORD; echo
[[ -n "$DB_PASSWORD" ]] || { echo "Password cannot be empty" >&2; exit 1; }
export DB_USERNAME DB_PASSWORD

envsubst '${VKS_NAMESPACE} ${VKS_CLUSTER} ${DB_USERNAME} ${DB_PASSWORD}' \
  < supervisor/keyvaluesecret.yaml \
  | kubectl --context "$SUPERVISOR_CONTEXT" apply -f -

unset DB_PASSWORD
kubectl --context "$SUPERVISOR_CONTEXT" -n "$VKS_NAMESPACE" \
  get keyvaluesecret "${VKS_CLUSTER}-todo-db-creds"
