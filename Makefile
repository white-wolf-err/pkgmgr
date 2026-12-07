APP_NAME    ?= rig
PKG_CMD     ?= ./cmd/rig
BIN_DIR     ?= bin
DIST_DIR    ?= dist
INSTALL_DIR ?= $(HOME)/.local/bin

VERSION     ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "1.0.0-dev")
COMMIT      ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "none")
BUILD_DATE  ?= $(shell date -u +"%Y-%m-%dT%H:%M:%SZ")

LDFLAGS     := -s -w \
	-X github.com/white-wolf-err/rig/internal/appmeta.Version=$(VERSION) \
	-X github.com/white-wolf-err/rig/internal/appmeta.Commit=$(COMMIT) \
	-X github.com/white-wolf-err/rig/internal/appmeta.BuildDate=$(BUILD_DATE)

.PHONY: all deps fmt fmt-check vet test check build install release-artifacts clean

all: build

deps:
	go mod download

fmt:
	gofmt -s -w .

fmt-check:
	@unformatted=$$(gofmt -l .); \
	if [ -n "$$unformatted" ]; then \
		echo "Unformatted files:"; echo "$$unformatted"; exit 1; \
	fi

vet:
	go vet ./...

test:
	go test -race ./...

check: fmt-check vet test

build:
	@mkdir -p $(BIN_DIR)
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o $(BIN_DIR)/$(APP_NAME) $(PKG_CMD)

install: build
	install -Dm755 $(BIN_DIR)/$(APP_NAME) $(INSTALL_DIR)/$(APP_NAME)

release-artifacts:
	@mkdir -p $(DIST_DIR)
	@for arch in amd64 arm64; do \
		out="$(DIST_DIR)/$(APP_NAME)-linux-$$arch"; \
		echo "Building $$out..."; \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -ldflags="$(LDFLAGS)" -o "$$out" $(PKG_CMD); \
		tar -C $(DIST_DIR) -czf "$(DIST_DIR)/$(APP_NAME)-linux-$$arch.tar.gz" "$(APP_NAME)-linux-$$arch"; \
	done
	@(cd $(DIST_DIR) && sha256sum $(APP_NAME)-linux-* > SHA256SUMS)
	@ls -lh $(DIST_DIR)

clean:
	rm -rf $(BIN_DIR) $(DIST_DIR)
