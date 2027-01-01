---
title: Self-hosting
seoTitle: Self-Hosting with Docker & Helm — OpenBooks Docs
description: Deploy OpenBooks with Docker Compose (PostgreSQL 16 + RustFS) or Kubernetes Helm, with OIDC SSO, SCIM 2.0, reverse proxies, TLS, and online backups.
card: Run it with Docker Compose or Helm.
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
#   BOOKS_PUBLIC_URL (e.g. https://books.example.com)
docker compose up -d
```

:::warning Replace the sample key in .env.example
`.env.example` ships an all-zero placeholder `BOOKS_MASTER_KEY` in valid base64 format. Always generate a fresh 32-byte key with `openssl rand -base64 32` before storing bank tokens or vendor TINs.
:::

On first boot, create the `openbooks-blobs` bucket in the RustFS console at `http://127.0.0.1:9001` so receipt and statement uploads succeed.

When a fresh hosted server starts with zero users, `books serve` prints a one-time setup code to its log (`First-run owner setup code: OBK-SETUP-...`, or set `BOOKS_BOOTSTRAP_CODE` explicitly):

1. Open `https://books.example.com/setup` in your browser.
2. Enter the setup code, your name, email, and password to create the owner account.
3. Add your first company right in the browser, then invite your CPA or bookkeeper from **Settings → People & access**.

Prefer the CLI? You can also create users and companies directly:

```bash Optional CLI bootstrap
docker compose exec books books user create \
  --email owner@northwind.example \
  --name "Alex Owner" \
  --role owner \
  --password "replace-with-a-strong-passphrase"

docker compose exec books books entity create northwind \
  --name "Northwind Advisory, LLC" \
  --type smllc
```

## Enabling OIDC SSO, SCIM 2.0, or a reverse proxy

Set these environment variables on `books serve` (or pass the equivalent flags):

```env Example hosted auth configuration
BOOKS_PUBLIC_URL=https://books.example.com

# Optional OIDC SSO (Google Workspace, Okta, Entra ID, Authentik)
# Redirect URI to register at your IdP: https://books.example.com/v1/auth/oidc/callback
BOOKS_OIDC_ISSUER=https://accounts.google.com
BOOKS_OIDC_CLIENT_ID=your-client-id.apps.googleusercontent.com
BOOKS_OIDC_CLIENT_SECRET=your-client-secret
BOOKS_OIDC_DISPLAY_NAME=Google

# Optional SCIM 2.0 provisioning (Base URL: https://books.example.com/scim/v2)
BOOKS_SCIM_TOKEN=replace-with-long-random-secret

# Optional trusted reverse-proxy headers (Tailscale, Cloudflare Access, Authelia)
BOOKS_TRUSTED_PROXY_CIDRS=127.0.0.1/32,10.0.0.0/8
BOOKS_TRUSTED_PROXY_EMAIL_HEADER=Remote-Email
BOOKS_TRUSTED_PROXY_NAME_HEADER=Remote-Name
```

See [Access and keys](/docs/access/) for group-to-role mapping and security guarantees.

## Kubernetes (Helm)

The official Helm chart lives in `charts/openbooks` and publishes to `oci://ghcr.io/voska/charts/openbooks` on release tags. It supports dedicated CloudNativePG clusters, external PostgreSQL, local PVCs or S3/RustFS blob storage, Gateway API `HTTPRoute`, and NetworkPolicies:

```bash Install or upgrade with Helm
helm upgrade --install openbooks oci://ghcr.io/voska/charts/openbooks \
  -n openbooks --create-namespace \
  -f ./deploy/k8s/example.values.yaml
```

Supply `BOOKS_MASTER_KEY` (and `BOOKS_DB`, OIDC/SCIM secrets, or S3 credentials) through a Kubernetes Secret referenced by `secrets.existingSecret` (default `openbooks-secrets`).

## Scheduler, TLS and reverse proxies

- **Background sync scheduler:** `books serve --enable-scheduler --sync-interval 6h` runs DB-leased sync sweeps (`SELECT ... FOR UPDATE SKIP LOCKED` on PostgreSQL so multi-replica Kubernetes deployments never double-sync). Note that the scheduler is **off** by default in Docker Compose and **on** (`6h`) by default in Helm; the first sweep runs after one full interval.
- **TLS:** Bind OpenBooks to `127.0.0.1:8080` (or an internal cluster service) behind Caddy, nginx, Traefik, or Envoy Gateway for TLS termination, and set `BOOKS_PUBLIC_URL=https://books.example.com` so invite links, OIDC callbacks, and `Secure` session cookies use HTTPS.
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
