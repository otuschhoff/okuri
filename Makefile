VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo 0.1.0-dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: all vet test lint fmt build build-linux build-windows check-all clean

all: vet test build

vet:
	go vet ./...

test:
	go test -race -shuffle=on ./...

lint:
	golangci-lint run --allow-parallel-runners ./...

fmt:
	gofmt -s -w .

build: build-linux build-windows

build-linux:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/okuri ./cmd/okuri

build-windows:
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/okuri.exe ./cmd/okuri

check-all: vet test lint build-linux

clean:
	rm -rf bin/
