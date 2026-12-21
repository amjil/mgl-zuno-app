.PHONY: run test build migrate

run:
	go run ./cmd/server

test:
	go test -race ./...

build:
	go build -o bin/zuno-server ./cmd/server

migrate:
	psql "$(DATABASE_URL)" -f migrations/001_init.sql
