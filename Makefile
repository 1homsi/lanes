.PHONY: build test install

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/lanes ./cmd/lanes

test:
	go vet ./...
	go test -race ./...

install: build
	install -m 755 bin/lanes $(HOME)/.local/bin/lanes
