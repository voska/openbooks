---
title: Interface
seoTitle: Embedded Web UI & CSS Theming — OpenBooks Docs
description: Use OpenBooks' embedded web UI as-is, override @layer books-base design tokens with --ui-css, serve your own frontend with --ui-dir, or run --no-ui.
card: Restyle the web UI, replace it, or turn it off.
---

OpenBooks embeds its web UI inside the Go binary at `/`. You can keep it, restyle it with a single CSS file, replace it with your own static build, or turn it off completely without forking the codebase.

## Override modes

| Flag | Environment variable | Result |
|---|---|---|
| `--ui-css ./brand.css` | `BOOKS_UI_CSS` | Serves your CSS at `/custom.css` and links it after `@layer books-base` |
| `--ui-dir ./dist` | `BOOKS_UI_DIR` | Serves your own static SPA directory at `/` while keeping `/v1/*` and `/mcp` intact |
| `--no-ui` | `BOOKS_NO_UI` | Disables the web UI; serves REST API and MCP only |
| `--cors-origin https://app.example.com` | `BOOKS_CORS_ORIGINS` | Allows browser requests from an externally hosted frontend (repeatable or comma-separated) |

## Restyle the built-in UI

Because the embedded stylesheet declares all base tokens inside `@layer books-base`, unlayered rules in your custom CSS win automatically without `!important`. Set overrides for both `:root` (light mode) and `[data-theme='dark']` (dark mode):

```css brand.css
:root {
  --accent: #7A3E12;
  --accent-hover: #5F2F0C;
  --accent-wash: #F7EBE1;
  --selected: #F2DFCF;
}

[data-theme='dark'] {
  --accent: #E3A777;
  --accent-hover: #EDBE98;
  --accent-wash: #3A2413;
  --selected: #432814;
  --on-accent: #2A1405;
}
```

Start the server with `--ui-css`:

```bash Serve with custom brand tokens
books serve --ui-css ./brand.css --allow-local-owner
```

## Bring your own frontend

- **Same-origin static SPA (`--ui-dir`):** Point `--ui-dir` at any static build folder containing `index.html`. Unknown non-API paths fall back to `index.html` for client-side routing while `/v1/*`, `/mcp`, and `/healthz` remain handled by Go.
- **Separate origin (`--no-ui` + `--cors-origin`):** Run OpenBooks purely as an API + MCP server behind your own Next.js, SwiftUI, or internal ops portal:

```bash Headless API + CORS for an external frontend
books serve --no-ui --cors-origin https://finance.example.com --bind 0.0.0.0:8080
```

<!-- @ref:tokens -->

## Verify custom CSS delivery

When `--ui-css` is active, OpenBooks serves your stylesheet at `/custom.css` and injects `<link rel="stylesheet" href="/custom.css">` into the embedded shell:

:::proof Confirm custom stylesheet is mounted
curl -sI http://127.0.0.1:8080/custom.css
---output---
+ HTTP/1.1 200 OK
Content-Type: text/css; charset=utf-8
Cache-Control: no-cache
:::
