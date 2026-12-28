GO ?= go
VERSION ?= dev
.PHONY: build test vet package mcp-build mcp-test mcp-vet check-secrets check-okf check
build:
	CGO_ENABLED=0 $(GO) build -trimpath -o dist/avari-server-gate ./cmd/avari-server-gate

test:
	$(GO) test -race ./...

vet:
	$(GO) vet ./...

check-secrets:
	python3 scripts/check_no_secrets.py

package:
	mkdir -p dist
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags="-s -w -buildid= -X main.Version=$(VERSION)" -o dist/avari-server-gate ./cmd/avari-server-gate
	tar -czf dist/avari-server-gate-linux-amd64.tar.gz -C dist avari-server-gate -C ../packaging avari-server-gate.service README.md

mcp-build:
	mkdir -p dist
	cd mcp && CGO_ENABLED=0 $(GO) build -trimpath -o ../dist/avari-server-gate-mcp ./cmd/avari-server-gate-mcp

mcp-test:
	cd mcp && $(GO) test -race ./...

mcp-vet:
	cd mcp && $(GO) vet ./...

check-okf:
	$(GO) test -count=1 ./scripts/check_okf
	$(GO) run ./scripts/check_okf docs/okf

check: check-okf
	$(GO) test -race -count=1 ./...
	$(GO) vet ./...
	cd mcp && $(GO) test -race -count=1 ./...
	cd mcp && $(GO) vet ./...
	cd control-plane && $(GO) test -race -count=1 ./...
	cd control-plane && $(GO) vet ./...
	cd web && npm ci
	cd web && npm run typecheck
	cd web && npm test
	cd web && npm run build
	python3 scripts/check_docs.py
	python3 scripts/check_no_secrets.py
	bash -n packaging/scripts/install_amneziawg.sh
	scripts/awg-installer/test_reproducible.sh
