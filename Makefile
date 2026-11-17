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

LDFLAGS       := -X maiclock/internal/app.version=$(VERSION)
RELEASE_FLAGS := -trimpath -ldflags "-s -w $(LDFLAGS)"

# The scaffold is pure Go, so cross builds use CGO_ENABLED=0. This will change
# once CGo-dependent UI/tray code lands (see README.md, "Native dependencies").
CROSS_CGO     ?= 0
CROSS_TARGETS ?= linux/amd64 linux/arm64 windows/amd64 windows/arm64 darwin/amd64 darwin/arm64

.PHONY: all check fmt fmt-check vet test build release run cross clean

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

clean:
	rm -rf $(BIN_DIR) $(DIST_DIR)
