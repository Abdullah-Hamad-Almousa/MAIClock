# MAIClock development commands.
#
# Go is not required to be on PATH: override GO, e.g.
#   make check GO=$$HOME/sdk/go1.27.4/bin/go
#
# Windows users without make can run the equivalent `go` commands listed in
# README.md.

GO       ?= go
GOFMT    ?= $(shell $(GO) env GOROOT)/bin/gofmt
EXE      := maiclock
BIN_DIR  ?= bin
DIST_DIR ?= dist
VERSION  ?= dev
RELEASE_VERSION ?= 0.1.0

LDFLAGS       := -X maiclock/internal/app.version=$(VERSION)
RELEASE_FLAGS := -trimpath -ldflags "-s -w $(LDFLAGS)"

UNAME_S := $(shell uname -s 2>/dev/null || echo Unknown)
ifeq ($(UNAME_S),Linux)
SYSROOT_BIN := $(CURDIR)/.cache/gio-sysroot/bin
export PATH := $(SYSROOT_BIN):$(PATH)
SYSROOT_DEP := ensure-sysroot
else
SYSROOT_DEP :=
endif

# Cross builds use CGO_ENABLED=0 across targets (`internal/ui` falls back to
# a stub where Gio requires CGo, while native Windows Gio builds work with or
# without CGo).
CROSS_CGO     ?= 0
CROSS_TARGETS ?= linux/amd64 linux/arm64 linux/riscv64 windows/amd64 windows/arm64 darwin/amd64 darwin/arm64

.PHONY: all check fmt fmt-check vet test build release run cross versions package-check clean ensure-sysroot

all: check

ensure-sysroot:
ifeq ($(UNAME_S),Linux)
	@./scripts/ensure-gio-sysroot.sh
endif

## check: formatting, vet, tests and a host build (run before committing)
check: fmt-check vet test build

## fmt: rewrite Go files with gofmt
fmt:
	$(GOFMT) -l -w .

## fmt-check: fail if any Go file is not gofmt-formatted
fmt-check:
	@out="$$($(GOFMT) -l .)"; \
	if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

vet: $(SYSROOT_DEP)
	$(GO) vet ./...

test: $(SYSROOT_DEP)
	$(GO) test ./...

## build: host debug build -> bin/maiclock
build: $(SYSROOT_DEP)
	$(GO) build -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/$(EXE)$(shell $(GO) env GOEXE) ./cmd/app

## release: stripped host build -> bin/maiclock
release: $(SYSROOT_DEP)
	$(GO) build $(RELEASE_FLAGS) -o $(BIN_DIR)/$(EXE)$(shell $(GO) env GOEXE) ./cmd/app

run: build
	./$(BIN_DIR)/$(EXE)$(shell $(GO) env GOEXE)

## cross: vet every package and build stripped binaries for all targets -> dist/
cross:
	@set -e; for t in $(CROSS_TARGETS); do \
		os=$${t%/*}; arch=$${t#*/}; ext=""; \
		if [ "$$os" = windows ]; then ext=".exe"; fi; \
		echo "==> $$os/$$arch (CGO_ENABLED=$(CROSS_CGO))"; \
		CGO_ENABLED=$(CROSS_CGO) GOOS=$$os GOARCH=$$arch $(GO) vet ./...; \
		CGO_ENABLED=$(CROSS_CGO) GOOS=$$os GOARCH=$$arch $(GO) build $(RELEASE_FLAGS) \
			-o $(DIST_DIR)/$(EXE)-$$os-$$arch$$ext ./cmd/app; \
	done

## versions: build multi-platform packages and installers into ~/Desktop/versions
versions:
	$(GO) run ./scripts/make_versions -version $(RELEASE_VERSION)

## package-check: validate Linux desktop entry, AppStream metainfo, and packaging scripts
package-check:
	@if command -v desktop-file-validate >/dev/null 2>&1; then \
		desktop-file-validate packaging/linux/maiclock.desktop; \
		desktop-file-validate packaging/linux/flatpak/io.maiclock.app.desktop; \
	fi
	@if command -v appstreamcli >/dev/null 2>&1; then \
		appstreamcli validate --no-net packaging/linux/io.maiclock.app.metainfo.xml; \
	fi
	@bash -n packaging/linux/install.sh
	@bash -n packaging/linux/appimage/build-appimage.sh
	@bash -n packaging/linux/flatpak/build-flatpak.sh
	@bash -n packaging/linux/arch/PKGBUILD
	@bash -n packaging/macos/build-app.sh
	@bash -n scripts/ensure-gio-sysroot.sh
	@bash -n scripts/ensure-linux-cross.sh
	@bash -n scripts/ensure-packaging-tools.sh

clean:
	rm -rf $(BIN_DIR) $(DIST_DIR)
