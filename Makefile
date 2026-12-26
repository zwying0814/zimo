.PHONY: build run test vet docker-build docker-up docker-down docker-logs

build:
	go build -trimpath -o bin/zimo ./cmd/zimo

run:
	go run ./cmd/zimo

test:
	go test ./...

vet:
	go vet ./...

docker-build:
	docker build -t zimo:local .

docker-up:
	docker compose up -d --build

docker-down:
	docker compose down

docker-logs:
	docker compose logs -f --tail=200 zimo
