.PHONY: build install test dist

build:
	go build -trimpath -o bin/api-to-mcp .

install:
	go install -trimpath .

test:
	go test -race ./...
	go vet ./...

dist:
	sh scripts/build-dist.sh
