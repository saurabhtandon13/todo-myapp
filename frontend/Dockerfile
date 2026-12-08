# Unprivileged nginx: runs as UID 101 and listens on 8080 (no root, no port < 1024)
FROM nginxinc/nginx-unprivileged:1.27-alpine

LABEL org.opencontainers.image.title="todo-frontend" \
      org.opencontainers.image.description="Static TODO UI served by nginx; proxies /api to todo-backend"

# Default upstream = backend Service in the same namespace. Override per environment.
ENV BACKEND_URL=http://todo-backend:8000

# Replace the stock server block with our templated one
USER root
RUN rm -f /etc/nginx/conf.d/default.conf
COPY default.conf.template /etc/nginx/templates/default.conf.template
COPY index.html app.js styles.css /usr/share/nginx/html/
RUN chown -R 101:101 /etc/nginx/conf.d /usr/share/nginx/html
USER 101

EXPOSE 8080
