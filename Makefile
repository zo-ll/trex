# libghostty-vt is built with Zig 0.17 into .deps/ and linked statically.
LGV_VERSION := 1.0.2
ZIG_VERSION := 0.17
# The CPU that the local libghostty-vt is for. CI sets baseline: it caches
# the library, and the next run can get a machine with an older CPU.
LGV_CPU ?= native
DEPS := $(CURDIR)/.deps
LGV_SRC := $(DEPS)/src/libghostty-vt-$(LGV_VERSION)
# The build of libghostty-vt takes the git tags of its folder for its own. The
# folder is in the repository of trex, so keep git from finding that.
LGV_GIT := GIT_CEILING_DIRECTORIES='$(DEPS)/src'
# The version in the path makes a version change rebuild the release libraries.
RELEASE_DEPS := $(DEPS)/lgv-$(LGV_VERSION)
export PKG_CONFIG_PATH := $(DEPS)/lib/pkgconfig
# Go caches the path of libghostty-vt, but takes no notice when it changes: a
# build could look for the library in another checkout, also one that is gone.
# It does take notice of CGO_LDFLAGS, so each checkout gets its own cache.
build ci check bench: export CGO_LDFLAGS := -O2 -g '-L$(DEPS)/lib'
# VERSION is what trex -version prints: the tag of a release, or the last tag
# and the commit after it. Without tags, it is only the commit.
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo unknown)
VERSION_FLAG := -X github.com/zo-ll/trex/internal/session.version=$(VERSION)

# Release binaries link musl statically, so they run on any Linux.
# zig cc cross-compiles them; zigarch maps a Go arch to a Zig arch.
RELEASE_ARCHES := amd64 arm64
zigarch = $(if $(filter amd64,$1),x86_64,aarch64)

ZIG_CHECK = @zig version 2>/dev/null | grep -q '^$(ZIG_VERSION)\.' || { echo "libghostty-vt needs Zig $(ZIG_VERSION).x; found: $$(zig version 2>/dev/null || echo none)"; exit 1; }

.PHONY: build install uninstall deps check ci bench release clean FORCE
.PRECIOUS: $(RELEASE_DEPS)/linux-%/lib/libghostty-vt.a
build: $(DEPS)/lib/libghostty-vt.a
	go build -ldflags '$(VERSION_FLAG)' -o trex .

# install puts the local build in INSTALL_DIR.
INSTALL_DIR ?= $(HOME)/.local/bin
install uninstall: export INSTALL_DIR := $(INSTALL_DIR)
install: build
	scripts/install.sh --dir "$$INSTALL_DIR" --file trex

uninstall:
	scripts/install.sh --dir "$$INSTALL_DIR" --uninstall

deps: $(DEPS)/lib/libghostty-vt.a

# check runs what every change must pass. The integration tests need a
# running personal Rex server (rex server start).
check: ci
	go test -race -count=1 -tags integration ./...

# ci runs every check that needs no Rex server.
ci: $(DEPS)/lib/libghostty-vt.a
	@test -z "$$(gofmt -l .)" || { gofmt -l .; echo "gofmt: format the files above"; exit 1; }
	go vet ./...
	go vet -tags integration ./...
	go test -race -count=1 ./...
	scripts/install_test.sh
	GOWORK=off go build ./...

# bench compares trex with tmux. It needs tmux and rex, and takes minutes.
bench: build
	go build -o .deps/bench ./bench
	.deps/bench -trex ./trex

# release builds dist/trex-linux-<arch>, their licenses, and dist/SHA256SUMS.
release: $(RELEASE_ARCHES:%=dist/trex-linux-%) dist/THIRD_PARTY_LICENSES
	cd dist && sha256sum $(RELEASE_ARCHES:%=trex-linux-%) THIRD_PARTY_LICENSES > SHA256SUMS

# The sources of libghostty-vt have all their parts only after a build.
dist/THIRD_PARTY_LICENSES: FORCE
	mkdir -p dist
	scripts/licenses.sh $(LGV_SRC) > $@.tmp
	mv $@.tmp $@

# release-deps-<arch> builds only the library, which CI then caches.
release-deps-%: $(RELEASE_DEPS)/linux-%/lib/libghostty-vt.a
	@:

# Go does not hash the contents of C libraries, so its build cache can hold
# a binary linked with an older libghostty-vt. -a makes Go rebuild it.
dist/trex-linux-%: $(RELEASE_DEPS)/linux-%/lib/libghostty-vt.a FORCE
	GOWORK=off CGO_ENABLED=1 GOOS=linux GOARCH=$* \
	PKG_CONFIG_PATH=$(RELEASE_DEPS)/linux-$*/lib/pkgconfig \
	CC="zig cc -target $(call zigarch,$*)-linux-musl" \
	go build -a -trimpath -ldflags '$(VERSION_FLAG) -s -w -linkmode external -extldflags "-static -s"' -o $@ .

$(LGV_SRC)/build.zig:
	$(ZIG_CHECK)
	mkdir -p $(DEPS)/src
	curl -fsSL https://release.files.ghostty.org/libghostty-vt/$(LGV_VERSION)/libghostty-vt-$(LGV_VERSION).tar.gz | tar -xz -C $(DEPS)/src

# The .pc files have the path of .deps in them. In a .deps that came from
# another folder that path is wrong, and the linker fails: build it again.
LGV_PC := $(DEPS)/lib/pkgconfig/libghostty-vt-static.pc
MOVED_DEPS := $(shell test ! -f '$(LGV_PC)' || grep -qxF 'prefix=$(DEPS)' '$(LGV_PC)' || echo FORCE)

$(DEPS)/lib/libghostty-vt.a: $(LGV_SRC)/build.zig $(MOVED_DEPS)
	$(ZIG_CHECK)
	cd $(LGV_SRC) && $(LGV_GIT) zig build -Doptimize=ReleaseFast -Dcpu=$(LGV_CPU) --prefix $(DEPS)

$(RELEASE_DEPS)/linux-%/lib/libghostty-vt.a: $(LGV_SRC)/build.zig
	$(ZIG_CHECK)
	cd $(LGV_SRC) && $(LGV_GIT) zig build -Doptimize=ReleaseFast -Dtarget=$(call zigarch,$*)-linux-musl --prefix $(RELEASE_DEPS)/linux-$*

clean:
	rm -f trex
	rm -rf dist
