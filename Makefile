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
VERSION    ?= 0.2.0
COMMIT     ?=
BUILD_DATE ?=

LDFLAGS := -X maiclock/internal/app.version=$(VERSION)
ifneq ($(COMMIT),)
LDFLAGS += -X maiclock/internal/app.commit=$(COMMIT)
endif
ifneq ($(BUILD_DATE),)
LDFLAGS += -X maiclock/internal/app.buildDate=$(BUILD_DATE)
endif
RELEASE_FLAGS := -trimpath -ldflags "-s -w $(LDFLAGS)"

.PHONY: all check fmt fmt-check vet vet-all test build release run package-check clean

all: check

## check: formatting, vet, tests and a host build (run before committing)
check: fmt-check vet test build

## fmt: rewrite Go files with gofmt
fmt:
	$(GOFMT) -l -w .

## fmt-check: fail if any Go file is not gofmt-formatted
fmt-check:
	@out="$$($(GOFMT) -l .)"; \
	if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

vet:
	$(GO) vet ./...

## vet-all: type-check and vet linux, windows, darwin, and freebsd with CGO_ENABLED=0
vet-all:
	CGO_ENABLED=0 GOOS=linux $(GO) vet ./...
	CGO_ENABLED=0 GOOS=windows $(GO) vet ./...
	CGO_ENABLED=0 GOOS=darwin $(GO) vet ./...
	CGO_ENABLED=0 GOOS=freebsd $(GO) vet -gcflags="github.com/ebitengine/purego/internal/fakecgo=-std" ./...

test:
	$(GO) test ./...

## build: host debug build -> bin/maiclock
build:
	$(GO) build -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/$(EXE)$(shell $(GO) env GOEXE) ./cmd/app

## release: stripped host build -> bin/maiclock
release:
	$(GO) build $(RELEASE_FLAGS) -o $(BIN_DIR)/$(EXE)$(shell $(GO) env GOEXE) ./cmd/app

run: build
	./$(BIN_DIR)/$(EXE)$(shell $(GO) env GOEXE)

## package-check: validate desktop entries, AppStream metainfo, and packaging scripts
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
	@sh -n packaging/freebsd/install.sh
	@sh -n packaging/freebsd/build-pkg.sh

clean:
	rm -rf $(BIN_DIR) $(DIST_DIR)
