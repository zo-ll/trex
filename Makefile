# libghostty-vt is built with Zig 0.17 into .deps/ and linked statically.
LGV_VERSION := 1.0.2
DEPS := $(CURDIR)/.deps
export PKG_CONFIG_PATH := $(DEPS)/lib/pkgconfig

.PHONY: build deps clean
build: $(DEPS)/lib/libghostty-vt.a
	go build -o trex .

deps: $(DEPS)/lib/libghostty-vt.a

$(DEPS)/lib/libghostty-vt.a:
	mkdir -p $(DEPS)/src
	curl -fsSL https://release.files.ghostty.org/libghostty-vt/$(LGV_VERSION)/libghostty-vt-$(LGV_VERSION).tar.gz | tar -xz -C $(DEPS)/src
	cd $(DEPS)/src/libghostty-vt-$(LGV_VERSION) && zig build -Doptimize=ReleaseFast --prefix $(DEPS)

clean:
	rm -f trex
