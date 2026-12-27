VERSION ?= dev
LDFLAGS := -s -w -X github.com/1homsi/lanes/internal/cli.version=$(VERSION)
PLATFORMS := darwin/arm64 darwin/amd64 linux/arm64 linux/amd64

export CGO_ENABLED = 0

.PHONY: build test install dist

build:
	go build -trimpath -ldflags="$(LDFLAGS)" -o bin/lanes ./cmd/lanes

test:
	go vet ./...
	CGO_ENABLED=1 go test -race ./...

install: build
	mkdir -p $(HOME)/.local/bin
	install -m 755 bin/lanes $(HOME)/.local/bin/lanes

# One archive per platform, plus checksums.
dist:
	rm -rf dist && mkdir dist
	set -e; for p in $(PLATFORMS); do \
		name=lanes_$${p%/*}_$${p#*/}; \
		GOOS=$${p%/*} GOARCH=$${p#*/} go build -trimpath -ldflags="$(LDFLAGS)" -o dist/$$name/lanes ./cmd/lanes; \
		cp LICENSE README.md dist/$$name/; \
		tar -C dist/$$name -czf dist/$$name.tar.gz lanes LICENSE README.md; \
		rm -r dist/$$name; \
	done
	cd dist && shasum -a 256 *.tar.gz > checksums.txt
