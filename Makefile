# Static, dependency-free builds: pure Go (CGO_ENABLED=0), stripped, reproducible paths.
# Only Go (>= 1.27) is needed to build; the binary needs nothing but `helm` (and `kubectl` config) at runtime.

BIN      := helm-menu
# Tool version: semver in ./VERSION (bump it + CHANGELOG.md on every change), plus build info.
VERSION  ?= $(shell cat VERSION)
COMMIT   ?= $(shell git log -1 --format=%h -- . 2>/dev/null || echo unknown)$(shell git diff --quiet HEAD -- . 2>/dev/null || echo +dirty)
DATE     ?= $(shell date -u +%Y-%m-%d)
LDFLAGS  := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.date=$(DATE)
GOFLAGS  := -trimpath
export CGO_ENABLED := 0

PLATFORMS := darwin/arm64 darwin/amd64 linux/arm64 linux/amd64

.PHONY: build dist install test vet tidy clean run

build: ## build for this machine -> bin/helm-menu
	go build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o bin/$(BIN) .

dist: ## cross-compile all platforms -> dist/helm-menu-<os>-<arch>
	@mkdir -p dist
	@for p in $(PLATFORMS); do \
		os=$${p%/*}; arch=$${p#*/}; \
		echo "build $$os/$$arch"; \
		GOOS=$$os GOARCH=$$arch go build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o dist/$(BIN)-$$os-$$arch . || exit 1; \
	done

install: ## install into $(GOPATH)/bin (or $GOBIN)
	go install $(GOFLAGS) -ldflags '$(LDFLAGS)' .

run: build
	./bin/$(BIN)

test:
	go test ./...

vet:
	go vet ./...

tidy:
	go mod tidy

clean:
	rm -rf bin dist
