# libghostty-vt is built with Zig 0.17 into .deps/ and linked statically.
LGV_VERSION := 1.0.2
ZIG_VERSION := 0.17
DEPS := $(CURDIR)/.deps
export PKG_CONFIG_PATH := $(DEPS)/lib/pkgconfig

.PHONY: build deps check ci clean
build: $(DEPS)/lib/libghostty-vt.a
	go build -o trex .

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
	GOWORK=off go build ./...

$(DEPS)/lib/libghostty-vt.a:
	@zig version 2>/dev/null | grep -q '^$(ZIG_VERSION)\.' || { echo "libghostty-vt needs Zig $(ZIG_VERSION).x; found: $$(zig version 2>/dev/null || echo none)"; exit 1; }
	mkdir -p $(DEPS)/src
	curl -fsSL https://release.files.ghostty.org/libghostty-vt/$(LGV_VERSION)/libghostty-vt-$(LGV_VERSION).tar.gz | tar -xz -C $(DEPS)/src
	cd $(DEPS)/src/libghostty-vt-$(LGV_VERSION) && zig build -Doptimize=ReleaseFast --prefix $(DEPS)

clean:
	rm -f trex
