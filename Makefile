GO ?= go
VERSION ?= dev
.PHONY: build test vet package
build:
	CGO_ENABLED=0 $(GO) build -trimpath -o dist/avari-server-gate ./cmd/avari-server-gate

test:
	$(GO) test -race ./...

vet:
	$(GO) vet ./...

package:
	mkdir -p dist
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags="-s -w -buildid= -X main.Version=$(VERSION)" -o dist/avari-server-gate ./cmd/avari-server-gate
	tar -czf dist/avari-server-gate-linux-amd64.tar.gz -C dist avari-server-gate -C ../packaging avari-server-gate.service README.md
