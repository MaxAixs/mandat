# Production deployment

The production host runs `/opt/mandat/docker-compose.yml` with PostgreSQL, Redis,
Caddy (HTTPS termination) and the release image (`backend` binary + built
`frontend/dist` served through `SITE_DIR`).

## Files on the server

- `/opt/mandat/docker-compose.yml` — copy of `deploy/docker-compose.prod.yml`.
- `/opt/mandat/Caddyfile` — copy of `deploy/Caddyfile`; Caddy obtains a Let's Encrypt
  certificate for `DOMAIN` and redirects `www` to the apex domain.
- `/opt/mandat/.env` — secrets and environment overrides (owned by `deploy`, mode `600`),
  including `DB_PASSWORD`, `R2_*`, `OPENAI_API_KEY`, `DOMAIN`, `SITE_BASE_URL`,
  `HTTP_SECURE_COOKIES=true`, `HTTP_ALLOWED_ORIGINS=https://<DOMAIN>`.
- PostgreSQL data lives in the named Docker volume `mandat_pgdata`; migrations are
  embedded in the binary and applied automatically on startup.

## CI/CD

`.github/workflows/ci.yml` runs tests for both parts. On a push to `main` that passes
them, the `Release image and deploy` job builds the release image, pushes it to GHCR and
rolls it out over SSH as the `deploy` user:

1. `docker save <sha-tag> | gzip | ssh ... 'gunzip | docker load'`
2. `docker tag <sha-tag> ghcr.io/maxaixs/mandat-backend:latest`
3. `docker compose -f docker-compose.yml up -d --remove-orphans`

Required repository secrets (Settings → Secrets and variables → Actions → Secrets):

- `DEPLOY_HOST` — production IP/hostname.
- `DEPLOY_USER` — SSH user (`deploy`, member of the `docker` group).
- `DEPLOY_SSH_KEY` — private deploy key as base64 (single line), or raw OpenSSH/PEM text.

## Admin accounts

Staff accounts are provisioned through SQL only (bcrypt hash, cost 12+):

```sql
INSERT INTO admin_users (login, password_hash, role)
VALUES ('editor', '<BCRYPT_HASH>', 'admin');
```

## R2 uploads

For direct browser uploads set the bucket CORS to allow `PUT` with the `Content-Type`
header from the site origin, for example `https://mandat.com.ua`.

Without that rule photos still upload, more slowly, through the server. While R2 itself is unavailable, new photos
are kept in PostgreSQL (`media_files`) and move to R2 on their own once it works again; see `backend/README.md`.
`SITE_BASE_URL` must be set for this; do not remove or change it later, because articles keep `<SITE_BASE_URL>/media/…`
addresses of the photos added during an outage.
