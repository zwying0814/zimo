.PHONY: build run test vet

build:
	go build -trimpath -o bin/zimo ./cmd/zimo

run:
	go run ./cmd/zimo

test:
	go test ./...

vet:
	go vet ./...
