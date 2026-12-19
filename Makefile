VERSION ?= $(shell git describe --tags --always 2>/dev/null || echo dev)
COMMIT ?= $(shell git rev-parse --verify HEAD 2>/dev/null || echo unknown)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
VERSION_PKG := github.com/qubeekio/micro/pkg/version
LDFLAGS := -s -w -X $(VERSION_PKG).Version=$(VERSION) -X $(VERSION_PKG).Commit=$(COMMIT) -X $(VERSION_PKG).Date=$(BUILD_DATE)

export CGO_ENABLED := 1

.PHONY: build fmt fmt-check vet test race check docker
fmt:
	gofmt -w cli cmd core examples/embedded internal micro-core pkg webhook

fmt-check:
	@files="$$(gofmt -l cli cmd core examples/embedded internal micro-core pkg webhook)" && \
		{ test -z "$$files" || { printf 'Run make fmt:\n%s\n' "$$files"; exit 1; }; }

build:
	go build -mod=readonly -trimpath -ldflags '$(LDFLAGS)' -o micro ./cmd/micro

vet:
	go vet -mod=readonly ./...

test:
	go test -mod=readonly ./...

race:
	go test -mod=readonly -race ./...

check: fmt-check vet test race

docker:
	docker build --build-arg VERSION='$(VERSION)' --build-arg COMMIT='$(COMMIT)' \
		--build-arg BUILD_DATE='$(BUILD_DATE)' -t micro:local .
