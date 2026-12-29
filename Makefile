GO ?= go
GOFMT ?= gofmt
VERSION ?= $(shell cat VERSION)
LDFLAGS_GATE := -X main.Version=$(VERSION)
LDFLAGS_CP := -X main.version=$(VERSION)
LDFLAGS_BOT := -X main.version=$(VERSION)
LDFLAGS_PROBE := -X main.version=$(VERSION)
LDFLAGS_MCP := -X main.version=$(VERSION) -X avari-mcp/internal/server.serverVersion=$(VERSION) -X avari-mcp/internal/cpclient.clientVersion=$(VERSION)
TAG ?= v$(VERSION)
REPO ?= OstKost/avari-server-gate
RELEASE_OUTPUT ?= dist
.PHONY: build build-all cp-build bot-build probe-build mcp-build package release-build release-manifest \
	fmt fmt-check test vet sync-version generate-contracts check-generated check-repo check-release \
	check-docs check-secrets check-okf check

build:
	mkdir -p dist
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS_GATE)" -o dist/avari-server-gate ./cmd/avari-server-gate

cp-build:
	mkdir -p dist
	cd control-plane && CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS_CP)" -o ../dist/avari-control-plane ./cmd/avari-control-plane

bot-build:
	mkdir -p dist
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS_BOT)" -o dist/avari-bot ./cmd/avari-bot

probe-build:
	mkdir -p dist
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS_PROBE)" -o dist/avari-probe-sensor ./cmd/avari-probe-sensor

mcp-build:
	mkdir -p dist
	cd mcp && CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS_MCP)" -o ../dist/avari-server-gate-mcp ./cmd/avari-server-gate-mcp

build-all: build cp-build mcp-build bot-build probe-build

fmt:
	$(GOFMT) -w cmd internal scripts
	cd control-plane && $(GOFMT) -w .
	cd mcp && $(GOFMT) -w .

fmt-check:
	@set -eu; \
	out="$$($(GOFMT) -l cmd internal scripts)"; \
	if [ -n "$$out" ]; then echo "Go files need gofmt (root):"; echo "$$out"; exit 1; fi
	@set -eu; \
	out="$$(cd control-plane && $(GOFMT) -l .)"; \
	if [ -n "$$out" ]; then echo "Go files need gofmt (control-plane):"; echo "$$out"; exit 1; fi
	@set -eu; \
	out="$$(cd mcp && $(GOFMT) -l .)"; \
	if [ -n "$$out" ]; then echo "Go files need gofmt (mcp):"; echo "$$out"; exit 1; fi

test:
	$(GO) test -race -count=1 ./...

vet:
	$(GO) vet ./...

sync-version:
	python3 scripts/sync_version.py

generate-contracts:
	$(GO) run ./scripts/contracts

check-generated:
	$(GO) run ./scripts/contracts -check
	$(GO) test -race -count=1 -tags contracts_integration ./scripts/contracts

check-repo:
	python3 scripts/sync_version.py --check
	$(GO) test -count=1 ./scripts/check_repo
	$(GO) run ./scripts/check_repo

package:
	mkdir -p dist
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags="-s -w -buildid= $(LDFLAGS_GATE)" -o dist/avari-server-gate ./cmd/avari-server-gate
	tar -czf dist/avari-server-gate-linux-amd64.tar.gz -C dist avari-server-gate -C ../packaging avari-server-gate.service README.md

release-build:
	python3 scripts/release.py --version "$(VERSION)" --tag "$(TAG)" --repo "$(REPO)" --output "$(RELEASE_OUTPUT)"

release-manifest:
	python3 scripts/release.py --manifest-only --version "$(VERSION)" --tag "$(TAG)" --repo "$(REPO)" --output "$(RELEASE_OUTPUT)"

check-release:
	python3 -m unittest discover -s scripts -p 'test_release.py'

check-docs:
	python3 -m unittest discover -s scripts -p 'test_check_docs.py'
	python3 scripts/check_docs.py

mcp-test:
	cd mcp && $(GO) test -race -count=1 ./...

mcp-vet:
	cd mcp && $(GO) vet ./...

check-secrets:
	python3 scripts/check_no_secrets.py

check-okf:
	$(GO) test -count=1 ./scripts/check_okf
	$(GO) run ./scripts/check_okf docs/okf

check: check-okf check-repo check-release check-docs fmt-check
	$(GO) test -race -count=1 ./...
	$(GO) vet ./...
	cd mcp && $(GO) test -race -count=1 ./...
	cd mcp && $(GO) vet ./...
	cd control-plane && $(GO) test -race -count=1 ./...
	cd control-plane && $(GO) vet ./...
	cd web && npm ci
	$(MAKE) check-generated
	cd web && npm run typecheck
	cd web && npm test
	cd web && npm run build
	python3 scripts/check_no_secrets.py
	bash -n packaging/scripts/install_amneziawg.sh
	scripts/awg-installer/test_reproducible.sh
