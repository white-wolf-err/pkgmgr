APP_NAME    ?= rig
PKG_CMD     ?= ./cmd/rig
BIN_DIR     ?= bin
DIST_DIR    ?= dist
INSTALL_DIR ?= $(HOME)/.local/bin

VERSION     ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "1.0.0-dev")
PKG_VERSION ?= $(patsubst v%,%,$(VERSION))
COMMIT      ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "none")
BUILD_DATE  ?= $(shell date -u +"%Y-%m-%dT%H:%M:%SZ")
NFPM_VER    ?= v2.46.1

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
	@rm -rf $(DIST_DIR)
	@mkdir -p $(DIST_DIR)
	@set -eu; \
	nfpm_bin="$$(command -v nfpm 2>/dev/null || true)"; \
	tmp_tools=""; \
	stage_root="$$(mktemp -d)"; \
	trap 'rm -rf "$$stage_root" "$$tmp_tools"' EXIT; \
	if [ -z "$$nfpm_bin" ]; then \
		echo "Installing nfpm $(NFPM_VER) into temporary tool directory..."; \
		tmp_tools="$$(mktemp -d)"; \
		GOBIN="$$tmp_tools" go install "github.com/goreleaser/nfpm/v2/cmd/nfpm@$(NFPM_VER)"; \
		nfpm_bin="$$tmp_tools/nfpm"; \
	fi; \
	for arch in amd64 arm64; do \
		out="$(DIST_DIR)/$(APP_NAME)-linux-$$arch"; \
		echo "Building $$out..."; \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -ldflags="$(LDFLAGS)" -o "$$out" $(PKG_CMD); \
		stage="$$stage_root/$$arch"; \
		mkdir -p "$$stage/completions"; \
		cp "$$out" "$$stage/$(APP_NAME)-linux-$$arch"; \
		cp README.md CHANGELOG.md "$$stage/"; \
		cp completions/* "$$stage/completions/"; \
		tar -C "$$stage" -czf "$(CURDIR)/$(DIST_DIR)/$(APP_NAME)-linux-$$arch.tar.gz" \
			"$(APP_NAME)-linux-$$arch" completions README.md CHANGELOG.md; \
		tar -C "$$stage" -cJf "$(CURDIR)/$(DIST_DIR)/$(APP_NAME)-linux-$$arch.tar.xz" \
			"$(APP_NAME)-linux-$$arch" completions README.md CHANGELOG.md; \
		tar -C "$$stage" --zstd -cf "$(CURDIR)/$(DIST_DIR)/$(APP_NAME)-linux-$$arch.tar.zst" \
			"$(APP_NAME)-linux-$$arch" completions README.md CHANGELOG.md; \
		(cd "$$stage" && zip -q -r "$(CURDIR)/$(DIST_DIR)/$(APP_NAME)-linux-$$arch.zip" \
			"$(APP_NAME)-linux-$$arch" completions README.md CHANGELOG.md); \
		nfpm_cfg="$$stage_root/nfpm-$$arch.yaml"; \
		sed -e "s|\$${NFPM_ARCH}|$$arch|g" \
			-e "s|\$${PKG_VERSION}|$(PKG_VERSION)|g" \
			-e "s|\$${BINARY_PATH}|$$out|g" \
			packaging/nfpm.yaml > "$$nfpm_cfg"; \
		for fmt in deb rpm apk archlinux; do \
			"$$nfpm_bin" package -f "$$nfpm_cfg" -p "$$fmt" -t "$(DIST_DIR)/"; \
		done; \
	done
	@(cd $(DIST_DIR) && LC_ALL=C sha256sum $(APP_NAME)-* $(APP_NAME)_* | sort -k2 > SHA256SUMS)
	@ls -lh $(DIST_DIR)

clean:
	rm -rf $(BIN_DIR) $(DIST_DIR)
