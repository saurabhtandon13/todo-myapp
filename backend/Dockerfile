# ---------- build stage: install deps into a venv ----------
FROM python:3.12-slim AS build

ENV PIP_NO_CACHE_DIR=1 \
    PIP_DISABLE_PIP_VERSION_CHECK=1

RUN python -m venv /opt/venv
ENV PATH="/opt/venv/bin:$PATH"

COPY requirements.txt .
RUN pip install -r requirements.txt

# ---------- runtime stage ----------
FROM python:3.12-slim

LABEL org.opencontainers.image.title="todo-backend" \
      org.opencontainers.image.description="TODO API backed by PostgreSQL; credentials from VCF Secret Store"

ENV PATH="/opt/venv/bin:$PATH" \
    PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    PORT=8000

# Non-root user with a fixed UID so runAsNonRoot works in Kubernetes
RUN groupadd --system --gid 10001 app && \
    useradd --system --uid 10001 --gid app --no-create-home app

COPY --from=build /opt/venv /opt/venv
WORKDIR /app
COPY app.py .

USER 10001
EXPOSE 8000

# 2 workers x 4 threads is plenty for a demo; tune via GUNICORN_CMD_ARGS
CMD ["gunicorn", "--bind", "0.0.0.0:8000", "--workers", "2", "--threads", "4", \
     "--access-logfile", "-", "--timeout", "30", "app:app"]
