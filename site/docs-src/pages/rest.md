---
title: REST API
seoTitle: REST API Reference (OpenAPI 3.1) — OpenBooks Docs
description: OpenAPI 3.1 HTTP API at /v1 with Bearer auth, integer-cent money encoding, Idempotency-Key support, and RFC 9457 Problem Details error responses.
card: An OpenAPI 3.1 API with exact money values.
---

`books serve` mounts the API at `/v1`, serves the OpenAPI 3.1 schema at `/v1/openapi.json`, and serves interactive Scalar docs at `/v1/docs`.

## Authentication and headers

Only four routes are public without a token: `GET /healthz`, `GET /v1/packs`, `POST /v1/auth/login-sessions`, and `GET /v1/auth/login-sessions/{id}`. Every other `/v1/*` route — including `POST /v1/auth/login-sessions/{id}/approve`, attachment downloads, and CPA packet exports — requires an `Authorization: Bearer obk_live_...` header (unless running locally with `--allow-local-owner`).

```bash Check active actor and effective permissions
curl http://127.0.0.1:8080/v1/whoami \
  -H "Authorization: Bearer $BOOKS_TOKEN"
```

:::note Idempotency keys
The `Idempotency-Key` request header is declared on `POST /v1/entities/{entity}/entries` (and CLI `--idempotency-key` on `books entry post`). Replaying the same key with the same body returns the original posted entry; replaying with a different body returns HTTP `409 Conflict` (`idempotency_conflict`).
:::

## Money and date representation

- **Money:** Every monetary figure includes both integer minor units (`amount_minor`, `int64`) and a formatted decimal string (`amount`, e.g. `"2750.00"`), plus an ISO-4217 `currency` code. Never send floats.
- **FX rates:** Stored as nano-scale integers (`fx_rate_nanos`, where `1.0` = `1000000000`) and accepted as exact decimal strings (e.g. `"0.7250"`).
- **Dates:** Calendar dates use `YYYY-MM-DD` (never UTC midnight timestamps) so year-end boundaries never drift across timezones.

## Errors (RFC 9457 Problem Details)

Error responses use `application/problem+json`. The machine-readable error code lives in the `type` URN (`urn:openbooks:error:<code>`), the human explanation is in `detail`, and any actionable hint appears in `errors[0].message` with `"location": "hint"`:

```json Example 404 Problem Details response
{
  "type": "urn:openbooks:error:entity_not_found",
  "title": "Not Found",
  "status": 404,
  "detail": "entity \"does-not-exist\" not found",
  "errors": [
    {
      "message": "Run `books entity list` to see available entities.",
      "location": "hint"
    }
  ]
}
```

See [Exit codes and errors](/docs/errors/#http-status-mapping) for the full HTTP-to-exit-code table.

## Verify the API server

:::proof Check health and storage dialect
curl -s http://127.0.0.1:8080/healthz
---output---
+ {"status":"ok","version":"0.2.0","dialect":"sqlite"}
:::

<!-- @ref:rest -->
