---
title: Access and keys
seoTitle: Users, OIDC SSO, SCIM & API Keys — OpenBooks Docs
description: Manage human accounts with invites, OIDC SSO, SCIM 2.0, and proxy auth alongside scoped API keys, five RBAC roles, six packs, and AES-256-GCM keys.
card: Users, SSO, roles, and scoped API keys.
---

OpenBooks separates **human accounts** (for owners, CPAs, bookkeepers, and viewers signing into the web UI) from **API keys** (for scripts, the CLI, and AI agents). Both enforce the same three independent checks on every CLI, REST, and MCP request: a **role**, an optional **API capability pack**, and an optional **company allowlist** (`--entities`). Effective permissions are the intersection of the role and the pack.

## People & access (human accounts)

In hosted mode, owners invite people from **Settings → People & access** or with `books user invite`. Each invite generates a one-time link (`/invite/...`, valid for 7 days) that you send through your own channel (email, Slack, or 1Password). Opening the link never consumes it; accepting sets an Argon2id password or links the person's OIDC SSO identity and starts an `HttpOnly` browser session.

```bash Invite a CPA scoped to one company with an automatic end date
books user invite \
  --email dana@cpa.example \
  --name "Dana Lee" \
  --role accountant \
  --pack tax-preparation \
  --entities northwind \
  --expires-at 2027-04-30T23:59:59Z

books user list
books user reinvite 01J...        # Issues a fresh invite or password-reset link
books user disable 01J...         # Immediately revokes all active browser sessions
books user revoke-sessions 01J...
```

Every action taken by a signed-in person is recorded in the SHA-256 audit log under their name and email. Disabling a person signs them out immediately without deleting their historical entries.

## Single Sign-On (OIDC), SCIM 2.0, and trusted proxies

OpenBooks supports three enterprise and homelab authentication patterns with zero external runtime dependencies:

- **OIDC SSO (Authorization Code + PKCE S256):** Set `BOOKS_OIDC_ISSUER`, `BOOKS_OIDC_CLIENT_ID`, optional `BOOKS_OIDC_CLIENT_SECRET`, `BOOKS_OIDC_DISPLAY_NAME`, and `BOOKS_PUBLIC_URL`. Works with Google Workspace, Okta, Microsoft Entra ID, Authentik, and Keycloak. Register `<BOOKS_PUBLIC_URL>/v1/auth/oidc/callback` as your IdP redirect URI. By default, only invited or SCIM-provisioned users can sign in; set `BOOKS_OIDC_ALLOWED_DOMAINS` and `BOOKS_OIDC_DEFAULT_ROLE` if you want domain-based auto-provisioning.
- **SCIM 2.0 provisioning (`/scim/v2`):** Set `BOOKS_SCIM_TOKEN` to activate RFC 7643/7644 `Users` and `Groups` endpoints (including Entra ID string-boolean `PATCH` support). Assigning users to groups named `OpenBooks Owners`, `OpenBooks Accountants`, `OpenBooks Bookkeepers`, or `OpenBooks Viewers` automatically syncs their role and pack; deactivating a user in your IdP revokes their active sessions immediately.
- **Trusted reverse-proxy headers:** Behind Tailscale, Cloudflare Access, Authelia, Authentik, or `oauth2-proxy`, set `BOOKS_TRUSTED_PROXY_CIDRS` (for example `127.0.0.1/32,10.0.0.0/8`), `BOOKS_TRUSTED_PROXY_EMAIL_HEADER` (default `Remote-Email`), and optional `BOOKS_TRUSTED_PROXY_NAME_HEADER` / `BOOKS_TRUSTED_PROXY_AUTO_PROVISION_ROLE`. Headers from peers outside the CIDR allowlist are ignored.

:::note CSRF and session cookie hardening
Browser session cookies (`obk_session`) are `HttpOnly`, `SameSite=Lax`, and `Secure` over HTTPS. All mutating requests authenticated by a session cookie or trusted proxy header require a matching same-origin `Origin` or `Sec-Fetch-Site` check.
:::

## Issue, inspect and revoke API keys

Use scoped API keys for scripts, CI pipelines, the CLI, and AI agents (like Claude or MCP clients):

```bash Issue scoped keys for an AI agent, a bank-sync job, and a read-only dashboard
books token create --label agent --role agent_proposer --pack bank-sync --entities northwind
books token create --label bi-dashboard --role read_only --pack reporting-only --entities northwind

books token list
books token revoke 01J...
```

:::note Access management requires an unscoped owner
Users or API keys restricted to specific companies (`--entities`) cannot manage users, issue or revoke API keys, or rotate encryption keys, even when their role is `owner`.
:::

<!-- @ref:access -->

## Encryption key lifecycle

OpenBooks uses field-level AES-256-GCM encryption (`CGO_ENABLED=0`, no SQLCipher dependency) to protect two classes of secrets at rest:

- Bank, card, processor, and payroll credentials (`sources.credentials_enc`)
- Counterparty tax IDs (`counterparties.encrypted_tin_blob`)

Your journal entries, reports, and chart of accounts are **never** locked by this key. On local machines, `books setup` and `books init` automatically generate a 32-byte key in your OS keychain (or encrypted file keyring when `BOOKS_KEYRING_BACKEND=file`).

```bash Back up, restore on a new machine, or rotate the key
books auth backup-key
books auth restore-key "OBK1-..."
books auth rotate-key
```

`books auth rotate-key` generates a fresh key and atomically re-encrypts every stored bank credential and vendor TIN inside one database transaction.

## Remote CLI sign-in

Authenticate your local CLI against a hosted OpenBooks server without storing bearer tokens in `config.toml` (tokens live in OS Keychain / encrypted keyring):

```bash Sign in via browser approval or an explicit bearer token
books login https://books.example.com
books login https://books.example.com --bearer-token obk_live_... --profile-name prod --default-entity northwind
books logout prod
```

If you are already signed into the web UI as an owner, `books login` lets you approve your CLI in one click without pasting an API key.

## Verify active credentials and key fingerprint

:::proof Inspect active actor, role, and encryption key
books auth status
---output---
FIELD           VALUE
mode            local
db              ./northwind/books.db
entity          northwind
actor_id        local:owner
+ role            owner
encryption_key  obk_fp_65759f238ae5
s3_configured   false
:::
