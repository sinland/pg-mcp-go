CONFIG ?= config.yaml
LINUX_ARCH ?= amd64

.PHONY: build linux-build run test

build:
	go build -o ./bin/pg-mcp ./cmd/pg-mcp

linux-build:
	CGO_ENABLED=0 GOOS=linux GOARCH=$(LINUX_ARCH) go build -o ./bin/pg-mcp-linux ./cmd/pg-mcp

run:
	go run ./cmd/pg-mcp -config "$(CONFIG)"

test:
	go test -race ./...
