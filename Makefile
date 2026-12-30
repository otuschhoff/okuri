VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo 0.1.0-dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: all vet test lint fmt web-install web-check web-test web-build build build-linux build-windows check-all clean

all: web-build vet test build

web-install:
	cd web/frontend && npm ci

web-check:
	cd web/frontend && npm run check

web-test:
	cd web/frontend && npm test

web-build:
	cd web/frontend && npm run build

vet:
	go vet ./...

test:
	go test -race -shuffle=on ./...

lint:
	golangci-lint run --allow-parallel-runners ./...

fmt:
	gofmt -s -w .

build: web-build build-linux build-windows

build-linux:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/okuri ./cmd/okuri

build-windows:
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/okuri.exe ./cmd/okuri

check-all: web-check web-test web-build vet test lint build-linux build-windows

clean:
	rm -rf bin/
