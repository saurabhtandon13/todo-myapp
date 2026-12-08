# TODO microservices on VKS with the VCF Secret Store

A two-service TODO app: **frontend** (nginx + vanilla JS) and **backend** (Go REST API, `net/http` + pgx) with a lightweight **PostgreSQL 16-alpine** database. The database username and password live only in the **VCF Secret Store Service** on the Supervisor. The **Vault Injector** add-on puts them into pods as in-memory files. They never appear in images, Git, Kubernetes Secrets or env vars.

```
 Browser ──► todo-frontend (nginx :8080, LB Service :80)
                │  /api/*  (reverse proxy)
                ▼
            todo-backend (Go :8000)        ──► todo-db (Postgres :5432, StatefulSet + PVC)
                ▲                                        ▲
      /vault/secrets/db-username|db-password   /vault/secrets/db-username|db-password
                └───────── Vault Agent (injected) ───────┘
                                  │ Kubernetes auth: auth/kubernetes-<ns>-<cluster>
                                  ▼
        VCF Secret Store (Supervisor) ── secret/data/<ns>/<cluster>-todo-db-creds
```

## Layout

| Path | What it is |
|---|---|
| `backend/` | Go service: `main.go`, `server.go` (HTTP), `store.go` (pgx), `credentials.go`, `server_test.go`; multi-stage `Dockerfile` → distroless, non-root UID 10001 |
| `frontend/` | `index.html`, `app.js`, `styles.css`, nginx template, `Dockerfile` (nginx-unprivileged, UID 101) |
| `supervisor/keyvaluesecret.yaml` | `KeyValueSecret` applied in the **Supervisor** namespace |
| `k8s/` | VKS manifests: namespace, SAs + token secrets, Postgres, backend, frontend, NetworkPolicies |
| `scripts/` | `env.example`, `build-push.sh`, `vendor-go-deps.sh`, `create-secret.sh`, `render.sh`, `deploy.sh` |
| `docker-compose.yaml` + `local-secrets/` | Local run using the same `/vault/secrets` file layout |

## How the secret flows

1. **Supervisor side.** `KeyValueSecret` named `<vks-cluster>-todo-db-creds`, with keys `username` and `password`, lives in the vSphere Namespace. The name **must start with the cluster name**, because the auto-created per-cluster policy only allows reads on `secret/data/<vks-namespace>/<vks-cluster>*`.
2. **VKS side.** Each pod runs under its own ServiceAccount. Per the VCF 9.1 procedure, the SA's long-lived token secret is mounted at the standard SA path, and the injector reuses it for the agent's Kubernetes-auth login.
3. **Pod annotations** (in `02-database.yaml` and `03-backend.yaml`):
   - `agent-inject: "true"`, `role`, `auth-path: auth/kubernetes-<ns>-<cluster>`
   - `agent-inject-secret-db-username` and `agent-inject-secret-db-password`, each with a template that renders just the value. The result is `/vault/secrets/db-username` and `/vault/secrets/db-password`.
4. **Postgres** reads them through `POSTGRES_USER_FILE` and `POSTGRES_PASSWORD_FILE` on first init. It uses `agent-pre-populate-only` (init container, no sidecar).
5. **Backend** reads the same files. It keeps the agent **sidecar** so rotated values are re-rendered. The pgx pool's `BeforeConnect` hook re-reads the files for **every new connection**, and connections are recycled every 30 minutes, so a rotated password is picked up without a restart.

## Prerequisites

- VCF 9.x with the **Secret Store Supervisor Service** enabled
- A VKS cluster (VKS 3.6+) with the **vault-injector** add-on installed through Add-on Management
- A Harbor (or other) registry reachable from the cluster, and `docker`, `kubectl`, `envsubst` (gettext)

## Deploy

```bash
cp scripts/env.example scripts/env      # fill in namespace, cluster, registry, storage class, contexts

# 1. Build & push images
./scripts/build-push.sh

# 2. Create the DB credentials in the Secret Store (Supervisor context; password prompted, never on disk)
kubectl vsphere login --server <supervisor-ip> --vsphere-namespace <ns> ...   # if not already logged in
./scripts/create-secret.sh

# 3. Deploy to the VKS cluster
kubectl vsphere login ... --tanzu-kubernetes-cluster-namespace <ns> --tanzu-kubernetes-cluster-name <cluster>
./scripts/deploy.sh

# 4. Open the app
kubectl -n todo-app get svc todo-frontend    # EXTERNAL-IP → http://<ip>/
```

You can also create the secret from the vSphere Client (*Namespace → Secrets*) instead of step 2. Keep the same name and keys.

## Verify the role name ⚠️

The VCF 9.1 docs aren't consistent here. The pod example uses `vault.hashicorp.com/role: '<ns>/<cluster>'`, but the text calls the role `<ns>-<cluster>`. `VAULT_ROLE` in `scripts/env` defaults to the example's `<ns>/<cluster>`. Check against your Secret Store before deploying:

```bash
# Supervisor context
SS_NS=$(kubectl get ns -o name | grep svc-secret-store | cut -d/ -f2)
kubectl -n "$SS_NS" exec -it secret-store-0 -- \
  bao list auth/kubernetes-<vks-namespace>-<vks-cluster>/role
```

Set `VAULT_ROLE` to whatever that returns, then re-run `./scripts/deploy.sh`.

## Verify the injection

```bash
kubectl -n todo-app get pods            # backend: 2/2 (app + vault-agent), db: 1/1 (+ init done)
kubectl -n todo-app logs deploy/todo-backend -c vault-agent-init
kubectl -n todo-app exec deploy/todo-backend -c vault-agent -- ls -l /vault/secrets   # backend image is distroless (no shell)
kubectl -n todo-app logs deploy/todo-backend -c backend | grep "credentials found"
# expect: "source":"secret-store files"
kubectl get secret -n todo-app          # no DB-password Secret exists - only SA tokens
```

## Troubleshooting

| Symptom | Likely cause / fix |
|---|---|
| Pod stuck `Init:0/1`, `vault-agent-init` logs `permission denied` | Wrong `VAULT_ROLE` or `auth-path` (see above), or the secret name doesn't start with the cluster name |
| `ErrImagePull` on the vault agent image (VCF 9.1, add-on 1.7.4) | Guest cluster can't resolve `mgmt-image-proxy.kube-system.svc.cluster.local`. See Broadcom KB 452236; override the agent image with `vault.hashicorp.com/agent-image` pointing at your Harbor |
| Agent can't reach Secret Store | Check egress from the VKS node network to the Supervisor Secret Store endpoint; the NetworkPolicies here leave egress open on purpose |
| Secret Store reports `Couldn't read secrets: permission denied` | Supervisor VIP cert mismatch in OpenBao k8s auth. See Broadcom KB 415914 |
| Backend `503` on `/readyz` | DB not ready yet, or credentials differ from what the DB was initialised with |
| Backend exits at start with `database credentials unavailable` | No files in `/vault/secrets` - injection annotations not applied (check the pod has a `vault-agent-init` container) |

## Rotating the password

Postgres only applies `POSTGRES_PASSWORD_FILE` when the data volume is empty. To rotate:

1. `ALTER ROLE todo WITH PASSWORD '<new>';` inside the DB.
2. Update the `KeyValueSecret` (`./scripts/create-secret.sh`).
3. The backend's vault-agent sidecar re-renders the file, and new DB connections use it straight away. Existing connections are recycled within 30 minutes; `kubectl rollout restart deploy/todo-backend` forces it immediately.

## Building the backend (Go modules)

First time, on any machine with Go 1.24+ and internet access, run `./scripts/vendor-go-deps.sh`. It creates `backend/go.sum` (commit this file, it pins the dependency hashes) and `backend/vendor/`. If `go.sum` is missing, the Dockerfile runs `go mod tidy` during the build. That works, but builds are less reproducible.

If the build can't reach `proxy.golang.org`, pick one:

```bash
# A. Corporate proxy (Docker forwards these build args automatically)
docker build --build-arg HTTPS_PROXY=http://proxy.corp:3128 --build-arg HTTP_PROXY=http://proxy.corp:3128 \
             --build-arg NO_PROXY=localhost,127.0.0.1,.corp -t todo-backend backend

# B. Internal Go module mirror (Artifactory / Nexus / Athens)
docker build --build-arg GOPROXY=https://artifactory.corp/api/go/go-remote \
             --build-arg GOSUMDB=off -t todo-backend backend     # GOSUMDB=off only if sum.golang.org is unreachable

# C. Fully offline: copy backend/vendor/ (from vendor-go-deps.sh) to the build host
docker build -t todo-backend backend    # detects vendor/ and builds without network
```

`scripts/build-push.sh` passes `HTTP(S)_PROXY`, `NO_PROXY`, `GOPROXY` and `GOSUMDB` through automatically when they're set. The image build also runs `go test ./...`. The tests need no database.

The runtime image is `gcr.io/distroless/static-debian12:nonroot`: no shell, about 9 MB binary. If `gcr.io` is blocked, mirror it into Harbor, or switch the final stage to `FROM scratch` (the binary is static).

Note: a proxy at `127.0.0.1`/`localhost` (in `~/.docker/config.json` or the daemon config) means the *container itself* inside a build. Use the host's real IP or `host.docker.internal`, or add `--network=host`.

## Local run

```bash
docker compose up --build    # http://localhost:8080
```

`local-secrets/` holds throwaway dev values mounted at `/vault/secrets`, so the code path matches VKS.

## API

| Method | Path | Body |
|---|---|---|
| GET | `/api/todos` | — |
| POST | `/api/todos` | `{"title": "..."}` |
| PATCH | `/api/todos/{id}` | `{"title"?: "...", "completed"?: true}` |
| DELETE | `/api/todos/{id}` | — |
| GET | `/healthz`, `/readyz` | liveness / readiness |
