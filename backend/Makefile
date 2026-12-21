.PHONY: run test build migrate

run:
	go run ./cmd/server

test:
	go test -race ./...

build:
	go build -o bin/zuno-server ./cmd/server

migrate:
	psql "$(DATABASE_URL)" -f migrations/001_init.sql
	psql "$(DATABASE_URL)" -f migrations/002_phase2_indexes.sql
	psql "$(DATABASE_URL)" -f migrations/003_phase3_ecosystem.sql
	psql "$(DATABASE_URL)" -f migrations/004_dm_conversations.sql
	psql "$(DATABASE_URL)" -f migrations/005_groups.sql
	psql "$(DATABASE_URL)" -f migrations/006_phase4.sql
