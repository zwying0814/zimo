.PHONY: build run test vet docker-build docker-up docker-down docker-logs

build:
	cd apps/api && go build -trimpath -o ../../bin/zimo ./cmd/zimo

run:
	cd apps/api && go run ./cmd/zimo

test:
	cd apps/api && go test ./...

vet:
	cd apps/api && go vet ./...

docker-build:
	docker build -f apps/api/Dockerfile -t zimo:local .

docker-up:
	docker compose up -d --build

docker-down:
	docker compose down

docker-logs:
	docker compose logs -f --tail=200 zimo
