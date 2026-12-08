#!/usr/bin/env bash
# Build both images and push them to $REGISTRY.
set -euo pipefail
cd "$(dirname "$0")/.."
# shellcheck disable=SC1091
source scripts/env

PLATFORM="${PLATFORM:-linux/amd64}"   # VKS worker nodes are amd64

docker build --platform "$PLATFORM" -t "${REGISTRY}/todo-backend:${IMAGE_TAG}"  backend
docker build --platform "$PLATFORM" -t "${REGISTRY}/todo-frontend:${IMAGE_TAG}" frontend
docker push "${REGISTRY}/todo-backend:${IMAGE_TAG}"
docker push "${REGISTRY}/todo-frontend:${IMAGE_TAG}"
