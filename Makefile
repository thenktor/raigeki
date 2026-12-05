ifneq (,$(wildcard ./.env))
    include .env
    export
endif

.PHONY: debug
debug:
	go run cmd/api/main.go

.PHONY: test
test:
	go test ./... -timeout 60s

.PHONY: build
build:
	CGO_ENABLED=0 go build -ldflags='-s -w' -o raigeki ./cmd/api/main.go

.PHONY: docs.dev
docs.dev:
	cd docs && yarn dev
