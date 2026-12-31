VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  := $(shell git rev-parse --short=12 HEAD 2>/dev/null || echo "")
DATE    := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.date=$(DATE)
BIN     := bin/books

GOFUMPT       := .tools/gofumpt
GOIMPORTS     := .tools/goimports
GOLANGCI_LINT := $(shell if [ -x .tools/golangci-lint ]; then echo .tools/golangci-lint; elif command -v golangci-lint >/dev/null 2>&1; then command -v golangci-lint; else echo .tools/golangci-lint; fi)

.PHONY: build build-web test-web fmt fmt-check lint test ci tools clean

build-web:
	@cd web && pnpm install --frozen-lockfile && pnpm build

test-web:
	@cd web && pnpm test

build:
	@mkdir -p bin
	@CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/books

fmt: tools
	@$(GOIMPORTS) -local github.com/voska/openbooks -w .
	@$(GOFUMPT) -w .

fmt-check: tools
	@test -z "$$($(GOIMPORTS) -local github.com/voska/openbooks -l .)" || { echo "Unformatted (goimports):"; $(GOIMPORTS) -local github.com/voska/openbooks -l .; exit 1; }
	@test -z "$$($(GOFUMPT) -l .)" || { echo "Unformatted (gofumpt):"; $(GOFUMPT) -l .; exit 1; }

lint: tools
	@$(GOLANGCI_LINT) run ./...

test:
	@go test -race -vet=off ./...

ci: fmt-check lint test build

tools:
	@mkdir -p .tools
	@test -x $(GOFUMPT) || GOBIN=$(CURDIR)/.tools go install mvdan.cc/gofumpt@latest
	@test -x $(GOIMPORTS) || GOBIN=$(CURDIR)/.tools go install golang.org/x/tools/cmd/goimports@latest
	@test -x "$(GOLANGCI_LINT)" || GOBIN=$(CURDIR)/.tools go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest

clean:
	rm -rf bin/ dist/
