ifneq (,$(wildcard ./.env))
    include .env
    export
endif

.PHONY: all test clean build api.build api.debug api.test

api.debug:
	go run cmd/api/main.go

api.test:
	go test ./... -timeout 60s

api.build:
	CGO_ENABLED=0 go build -ldflags='-s -w' -o raigeki ./cmd/api/main.go

docs.dev:
	cd docs && yarn dev

test: api.test

build: api.build
