.PHONY: test vet build migrate

test:
	go test ./...

vet:
	go vet ./...

build:
	go build -o bin/workbench-service ./cmd/app
	go build -o bin/workbench-migrate ./cmd/migrate

migrate:
	go run ./cmd/migrate
