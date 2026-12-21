# Release image: backend binary plus the built frontend served through SITE_DIR.
# Build from the repository root: docker build -f deploy/Dockerfile .

FROM node:22-alpine AS frontend

WORKDIR /src/frontend

COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci

COPY frontend/ ./
RUN npm run build

FROM golang:1.27-alpine AS backend

WORKDIR /src/backend

COPY backend/go.mod backend/go.sum ./
RUN go mod download

COPY backend/ ./
RUN CGO_ENABLED=0 GOOS=linux go build -o /out/server ./cmd

FROM alpine:3.21

RUN adduser -D -u 10001 mandat && mkdir -p /srv/site

COPY --from=backend /out/server /app/server
COPY backend/config.yaml /app/config.yaml
COPY --from=frontend /src/frontend/dist /srv/site

WORKDIR /app

USER mandat

EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=3s --start-period=20s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8080/health/live || exit 1

ENTRYPOINT ["/app/server"]
