"""
TODO backend microservice.

REST API over PostgreSQL. Database credentials are NOT baked into the image or
passed as plain Kubernetes env vars: on VKS they are rendered as files into
/vault/secrets/ by the Vault Injector add-on, which pulls them from the
VCF Secret Store Service on the Supervisor.

Credential lookup order:
  1. Files in $SECRETS_DIR (default /vault/secrets): db-username, db-password
  2. Env vars DB_USER / DB_PASSWORD (local development fallback only)

If the database rejects the credentials (e.g. the secret was rotated in the
Secret Store and the Vault Agent sidecar re-rendered the files), the service
re-reads the files and rebuilds its connection pool automatically.
"""

import logging
import os
import threading

import psycopg
from flask import Flask, jsonify, request
from psycopg.rows import dict_row
from psycopg_pool import ConnectionPool

logging.basicConfig(
    level=os.getenv("LOG_LEVEL", "INFO"),
    format="%(asctime)s %(levelname)s %(name)s: %(message)s",
)
log = logging.getLogger("todo-backend")

SECRETS_DIR = os.getenv("SECRETS_DIR", "/vault/secrets")
DB_HOST = os.getenv("DB_HOST", "todo-db")
DB_PORT = int(os.getenv("DB_PORT", "5432"))
DB_NAME = os.getenv("DB_NAME", "todos")
POOL_MIN = int(os.getenv("DB_POOL_MIN", "1"))
POOL_MAX = int(os.getenv("DB_POOL_MAX", "5"))
MAX_TITLE_LEN = 500

app = Flask(__name__)


# --------------------------------------------------------------------------- #
# Credentials (from Secret Store via Vault Agent files)
# --------------------------------------------------------------------------- #
def _read_secret_file(name: str) -> str | None:
    path = os.path.join(SECRETS_DIR, name)
    try:
        with open(path, encoding="utf-8") as fh:
            value = fh.read().strip()
            return value or None
    except FileNotFoundError:
        return None


def load_credentials() -> tuple[str, str]:
    user = _read_secret_file("db-username")
    password = _read_secret_file("db-password")
    source = "secret-store files"
    if not user or not password:
        user = os.getenv("DB_USER")
        password = os.getenv("DB_PASSWORD")
        source = "environment (local dev fallback)"
    if not user or not password:
        raise RuntimeError(
            f"Database credentials not found in {SECRETS_DIR}/db-username, "
            f"{SECRETS_DIR}/db-password or DB_USER/DB_PASSWORD"
        )
    log.info("Loaded database credentials from %s (user=%s)", source, user)
    return user, password


# --------------------------------------------------------------------------- #
# Connection pool with credential reload
# --------------------------------------------------------------------------- #
_pool: ConnectionPool | None = None
_pool_lock = threading.Lock()


def _build_pool() -> ConnectionPool:
    user, password = load_credentials()
    conninfo = psycopg.conninfo.make_conninfo(
        host=DB_HOST,
        port=DB_PORT,
        dbname=DB_NAME,
        user=user,
        password=password,
        connect_timeout=5,
        application_name="todo-backend",
    )
    pool = ConnectionPool(
        conninfo,
        min_size=POOL_MIN,
        max_size=POOL_MAX,
        kwargs={"row_factory": dict_row},
        open=False,
    )
    pool.open(wait=False)
    return pool


def get_pool() -> ConnectionPool:
    global _pool
    if _pool is None:
        with _pool_lock:
            if _pool is None:
                _pool = _build_pool()
    return _pool


def reset_pool() -> None:
    """Drop the pool so the next request re-reads rotated credentials."""
    global _pool
    with _pool_lock:
        old, _pool = _pool, None
    if old is not None:
        log.warning("Resetting DB pool and reloading credentials")
        old.close(timeout=2)


def _is_auth_error(exc: Exception) -> bool:
    msg = str(exc).lower()
    return "password authentication failed" in msg or "no password supplied" in msg


def run_query(sql: str, params=(), fetch: str = "all"):
    """Execute SQL; on an auth failure reload credentials once and retry."""
    for attempt in (1, 2):
        try:
            with get_pool().connection(timeout=10) as conn:
                with conn.cursor() as cur:
                    cur.execute(sql, params)
                    if fetch == "all":
                        return cur.fetchall()
                    if fetch == "one":
                        return cur.fetchone()
                    return cur.rowcount
        except psycopg.OperationalError as exc:
            if attempt == 1 and _is_auth_error(exc):
                reset_pool()
                continue
            raise
        except Exception as exc:  # pool timeout wraps auth errors too
            if attempt == 1 and _is_auth_error(exc):
                reset_pool()
                continue
            raise


SCHEMA_SQL = """
CREATE TABLE IF NOT EXISTS todos (
    id          SERIAL PRIMARY KEY,
    title       VARCHAR(500) NOT NULL,
    completed   BOOLEAN      NOT NULL DEFAULT FALSE,
    created_at  TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);
"""

_schema_ready = False


def ensure_schema() -> None:
    global _schema_ready
    if not _schema_ready:
        run_query(SCHEMA_SQL, fetch="none")
        _schema_ready = True
        log.info("Database schema ready")


def _serialize(row: dict) -> dict:
    return {
        "id": row["id"],
        "title": row["title"],
        "completed": row["completed"],
        "created_at": row["created_at"].isoformat(),
        "updated_at": row["updated_at"].isoformat(),
    }


def _bad_request(message: str):
    return jsonify({"error": message}), 400


# --------------------------------------------------------------------------- #
# Health endpoints
# --------------------------------------------------------------------------- #
@app.get("/healthz")
def healthz():
    """Liveness: process is up. Does not touch the DB."""
    return jsonify({"status": "ok"})


@app.get("/readyz")
def readyz():
    """Readiness: DB reachable with current credentials and schema present."""
    try:
        ensure_schema()
        run_query("SELECT 1", fetch="one")
        return jsonify({"status": "ready"})
    except Exception as exc:  # noqa: BLE001
        log.warning("Readiness check failed: %s", exc)
        return jsonify({"status": "not-ready", "error": str(exc)}), 503


# --------------------------------------------------------------------------- #
# TODO API
# --------------------------------------------------------------------------- #
@app.get("/api/todos")
def list_todos():
    ensure_schema()
    rows = run_query("SELECT * FROM todos ORDER BY completed, created_at DESC")
    return jsonify([_serialize(r) for r in rows])


@app.post("/api/todos")
def create_todo():
    ensure_schema()
    body = request.get_json(silent=True) or {}
    title = str(body.get("title", "")).strip()
    if not title:
        return _bad_request("title is required")
    if len(title) > MAX_TITLE_LEN:
        return _bad_request(f"title must be at most {MAX_TITLE_LEN} characters")
    row = run_query(
        "INSERT INTO todos (title) VALUES (%s) RETURNING *", (title,), fetch="one"
    )
    return jsonify(_serialize(row)), 201


@app.patch("/api/todos/<int:todo_id>")
def update_todo(todo_id: int):
    ensure_schema()
    body = request.get_json(silent=True) or {}
    sets, params = [], []
    if "title" in body:
        title = str(body["title"]).strip()
        if not title:
            return _bad_request("title cannot be empty")
        if len(title) > MAX_TITLE_LEN:
            return _bad_request(f"title must be at most {MAX_TITLE_LEN} characters")
        sets.append("title = %s")
        params.append(title)
    if "completed" in body:
        if not isinstance(body["completed"], bool):
            return _bad_request("completed must be a boolean")
        sets.append("completed = %s")
        params.append(body["completed"])
    if not sets:
        return _bad_request("nothing to update (title and/or completed)")
    sets.append("updated_at = NOW()")
    params.append(todo_id)
    row = run_query(
        f"UPDATE todos SET {', '.join(sets)} WHERE id = %s RETURNING *",
        tuple(params),
        fetch="one",
    )
    if row is None:
        return jsonify({"error": "not found"}), 404
    return jsonify(_serialize(row))


@app.delete("/api/todos/<int:todo_id>")
def delete_todo(todo_id: int):
    ensure_schema()
    count = run_query("DELETE FROM todos WHERE id = %s", (todo_id,), fetch="none")
    if count == 0:
        return jsonify({"error": "not found"}), 404
    return "", 204


@app.errorhandler(Exception)
def handle_error(exc):
    from werkzeug.exceptions import HTTPException

    if isinstance(exc, HTTPException):
        return jsonify({"error": exc.description}), exc.code
    log.exception("Unhandled error")
    return jsonify({"error": "internal server error"}), 500


if __name__ == "__main__":
    app.run(host="0.0.0.0", port=int(os.getenv("PORT", "8000")))
