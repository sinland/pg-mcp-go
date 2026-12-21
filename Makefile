CONFIG ?= config.yaml

.PHONY: build run test

build:
	go build ./cmd/pg-mcp

run:
	go run ./cmd/pg-mcp -config "$(CONFIG)"

test:
	go test -race ./...
