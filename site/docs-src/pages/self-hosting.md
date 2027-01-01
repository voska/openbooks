---
title: Self-hosting
description: Deploy OpenBooks with Docker Compose (PostgreSQL 16 + RustFS) or Kubernetes Helm, configure TLS and the built-in scheduler, run clean backups, and upgrade safely.
---

The same `books` binary serves local single-file SQLite folders and multi-user hosted PostgreSQL servers. Background sync jobs run inside `books serve` using a database lease table — no Redis or external worker queue is required.

## Docker Compose (PostgreSQL 16 + RustFS)

The bundled `docker-compose.yml` builds the server image from source and pairs it with PostgreSQL 16 and RustFS (Apache-2.0 S3-compatible object storage for receipts and statements):

```bash Clone, configure secrets, and start the stack
git clone https://github.com/voska/openbooks.git
cd openbooks
cp .env.example .env
# Replace every placeholder in .env before starting:
#   POSTGRES_PASSWORD
#   RUSTFS_ACCESS_KEY / RUSTFS_SECRET_KEY
#   BOOKS_MASTER_KEY (generate with: openssl rand -base64 32)
docker compose up -d
```

:::warning Replace the sample key in .env.example
`.env.example` ships an all-zero placeholder `BOOKS_MASTER_KEY` in valid base64 format. Always generate a fresh 32-byte key with `openssl rand -base64 32` before storing bank tokens or vendor TINs.
:::

On first boot, create the `openbooks-blobs` bucket in the RustFS console at `http://127.0.0.1:9001` so receipt and statement uploads succeed, then bootstrap your company and owner token:

```bash Create your first entity and owner browser token
docker compose exec books books entity create northwind \
  --name "Northwind Advisory, LLC" \
  --type smllc

docker compose exec books books token create \
  --label owner \
  --role owner
```

Sign in at `http://127.0.0.1:8080` with the printed `obk_live_...` token (or run `books login https://books.example.com` from your workstation).

## Kubernetes (Helm)

The official Helm chart lives in `charts/openbooks` and publishes to `oci://ghcr.io/voska/charts/openbooks` on release tags. It supports dedicated CloudNativePG clusters, external PostgreSQL, local PVCs or S3/RustFS blob storage, Gateway API `HTTPRoute`, and NetworkPolicies:

```bash Install or upgrade with Helm
helm upgrade --install openbooks oci://ghcr.io/voska/charts/openbooks \
  -n openbooks --create-namespace \
  -f ./deploy/k8s/example.values.yaml
```

Supply `BOOKS_MASTER_KEY` (and `BOOKS_DB` / S3 credentials when using external Postgres or S3) through a Kubernetes Secret referenced by `secrets.existingSecret` (default `openbooks-secrets`).

## Scheduler, TLS and reverse proxies

- **Background sync scheduler:** `books serve --enable-scheduler --sync-interval 6h` runs DB-leased sync sweeps (`SELECT ... FOR UPDATE SKIP LOCKED` on PostgreSQL so multi-replica Kubernetes deployments never double-sync). Note that the scheduler is **off** by default in Docker Compose and **on** (`6h`) by default in Helm; the first sweep runs after one full interval.
- **TLS:** Bind OpenBooks to `127.0.0.1:8080` (or an internal cluster service) behind Caddy, nginx, Traefik, or Envoy Gateway for TLS termination.
- **No `--allow-local-owner` in production:** Leave `--allow-local-owner` disabled whenever the port is reachable beyond loopback.

## Backups and upgrades

OpenBooks does not ship a dedicated backup subcommand — use your database engine's native online snapshot plus your blob store and key backup:

:::tabs backup-mode
@tab SQLite folder
Use SQLite's online `.backup` command (safe while WAL mode is active) alongside `blobs/` and your `OBK1-...` recovery code:
```bash Online SQLite backup
sqlite3 ./northwind/books.db ".backup './northwind-backup.db'"
tar -czf northwind-2026-12-31.tar.gz ./northwind-backup.db ./northwind/blobs
books auth backup-key
```
@tab PostgreSQL + S3
Snapshot PostgreSQL with `pg_dump` in custom format and replicate your `openbooks-blobs` bucket (or PVC) plus `BOOKS_MASTER_KEY`:
```bash PostgreSQL backup
pg_dump --format=custom --file=openbooks-2026-12-31.dump "$BOOKS_DB"
```
:::

**Upgrades:** Database migrations run automatically and idempotently on startup (`books serve` or any CLI command). Always take a database snapshot before upgrading to a new minor release.

## Verify a live deployment

:::proof Confirm healthz and storage dialect on the server
curl -s http://127.0.0.1:8080/healthz
---output---
+ {"status":"ok","version":"0.2.0","dialect":"postgres"}
:::
