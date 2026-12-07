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
		suffix=""; \
		if [ "$$arch" = "arm64" ]; then suffix="-arm64"; fi; \
		bin_out="$(CURDIR)/$(DIST_DIR)/$(APP_NAME)$$suffix"; \
		echo "Building $$bin_out (GOOS=linux GOARCH=$$arch)..."; \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -ldflags="$(LDFLAGS)" -o "$$bin_out" $(PKG_CMD); \
		stage="$$stage_root/$$arch"; \
		mkdir -p "$$stage"; \
		cp "$$bin_out" "$$stage/$(APP_NAME)"; \
		chmod 0755 "$$stage/$(APP_NAME)"; \
		tar -C "$$stage" -czf "$(CURDIR)/$(DIST_DIR)/$(APP_NAME)$$suffix.tar.gz" "$(APP_NAME)"; \
		tar -C "$$stage" -cJf "$(CURDIR)/$(DIST_DIR)/$(APP_NAME)$$suffix.tar.xz" "$(APP_NAME)"; \
		tar -C "$$stage" --zstd -cf "$(CURDIR)/$(DIST_DIR)/$(APP_NAME)$$suffix.tar.zst" "$(APP_NAME)"; \
		(cd "$$stage" && zip -q "$(CURDIR)/$(DIST_DIR)/$(APP_NAME)$$suffix.zip" "$(APP_NAME)"); \
		nfpm_cfg="$$stage_root/nfpm-$$arch.yaml"; \
		sed -e "s|\$${NFPM_ARCH}|$$arch|g" \
			-e "s|\$${PKG_VERSION}|$(PKG_VERSION)|g" \
			-e "s|\$${BINARY_PATH}|$$bin_out|g" \
			packaging/nfpm.yaml > "$$nfpm_cfg"; \
		"$$nfpm_bin" package -f "$$nfpm_cfg" -p deb -t "$(DIST_DIR)/$(APP_NAME)$$suffix.deb"; \
		"$$nfpm_bin" package -f "$$nfpm_cfg" -p rpm -t "$(DIST_DIR)/$(APP_NAME)$$suffix.rpm"; \
		"$$nfpm_bin" package -f "$$nfpm_cfg" -p apk -t "$(DIST_DIR)/$(APP_NAME)$$suffix.apk"; \
		"$$nfpm_bin" package -f "$$nfpm_cfg" -p archlinux -t "$(DIST_DIR)/$(APP_NAME)$$suffix.pkg.tar.zst"; \
	done
	@(cd $(DIST_DIR) && LC_ALL=C sha256sum $(APP_NAME) $(APP_NAME).* $(APP_NAME)-* | sort -k2 > SHA256SUMS)
	@ls -lh $(DIST_DIR)

clean:
	rm -rf $(BIN_DIR) $(DIST_DIR)
