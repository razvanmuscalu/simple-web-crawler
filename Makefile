BINARY := bin/crawler

.PHONY: build test lint cover e2e bench

build:
	go build -o $(BINARY) ./cmd/crawler

test:
	go test ./...

lint:
	golangci-lint run

cover:
	go test -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out

e2e:
	go test -count=1 -run 'E2E' ./...

bench:
	go test -run=XXX -bench=. -benchmem -count=8 ./internal/...
