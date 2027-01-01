---
title: Install
seoTitle: Install OpenBooks (Homebrew, Docker, Helm) — OpenBooks Docs
description: Install OpenBooks with Homebrew, Scoop, Linux packages, Docker, or from source. Every release bundles the CLI, REST API, MCP server, and embedded web UI.
card: Homebrew, Scoop, Docker, or from source.
---

No external database, runtime, or daemon is required for local SQLite books. Prefer to have an agent do it? [Copy the setup prompt](/docs/quickstart/#set-up-with-a-coding-agent).

## Package managers and containers

:::tabs install
@tab Homebrew
```bash macOS and Linux
brew install voska/tap/books
```
@tab Scoop
```bash Windows
scoop bucket add voska https://github.com/voska/scoop-bucket
scoop install books
```
@tab Linux packages
Download the `.deb` or `.rpm` for `amd64` or `arm64` from [GitHub Releases](https://github.com/voska/openbooks/releases):
```bash Debian / Ubuntu
curl -LO https://github.com/voska/openbooks/releases/download/v0.3.0/openbooks_0.3.0_linux_amd64.deb
sudo dpkg -i openbooks_0.3.0_linux_amd64.deb
```
@tab Docker
Multi-arch (`linux/amd64` and `linux/arm64`) distroless images publish to GHCR on every release tag:
```bash Docker
docker pull ghcr.io/voska/openbooks:0.3.0
docker run --rm ghcr.io/voska/openbooks:0.3.0 version --json
```
@tab Source
Building from source requires Go 1.24+ and Node 22+ with `pnpm` so the embedded web UI is compiled into `internal/webui/dist` before `go build`:
```bash Build from source
git clone https://github.com/voska/openbooks.git
cd openbooks
make build-web build
./bin/books version
```
:::

:::note Source builds require build-web
Running `make build` alone compiles the Go binary without compiling the React frontend in `web/`. Run `make build-web build` whenever you build from a clean checkout so the embedded web UI is bundled.
:::

## Prebuilt release archives

Every [GitHub Release](https://github.com/voska/openbooks/releases) includes static binaries for `darwin`, `linux`, and `windows` (`amd64` and `arm64`) along with `checksums.txt`. Verify the checksum before placing `books` on your `PATH`:

```bash Verify archive checksum
curl -LO https://github.com/voska/openbooks/releases/download/v0.3.0/books_0.3.0_darwin_arm64.tar.gz
curl -LO https://github.com/voska/openbooks/releases/download/v0.3.0/checksums.txt
shasum -a 256 --check --ignore-missing checksums.txt
tar -xzf books_0.3.0_darwin_arm64.tar.gz
install -m 755 books /usr/local/bin/books
```

## Verify the binary

Confirm the binary is on your `PATH` and reports its build metadata:

:::proof Check installed binary
books version
---output---
FIELD    VALUE
+ version  0.3.0
commit   311be30471ac
date     2027-01-01T13:41:20Z
go       go1.27.5
:::

Continue to the [Quickstart](/docs/quickstart/) to create your first company folder and post a balanced entry.
