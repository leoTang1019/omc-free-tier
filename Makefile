PLUGIN_ID ?= omc-free-tier
VERSION ?= $(shell python3 .github/scripts/release_metadata.py)
GOOS ?= $(shell go env GOOS)
GOARCH ?= $(shell go env GOARCH)
GO_LDFLAGS ?= -s -w -X main.pluginVersion=$(VERSION)
PLUGIN_EXT = $(if $(filter darwin,$(GOOS)),dylib,$(if $(filter windows,$(GOOS)),dll,so))
AISTUDIO_SM_VERSION ?= v159.0-aistudio2api.7
AISTUDIO_WEBP_VERSION ?= v1.6.0-aistudio2api.1
AISTUDIO_DEPS_ROOT ?= $(CURDIR)/build/aistudio-deps
AISTUDIO_TOOLCHAIN_DIR := $(CURDIR)/build/aistudio-toolchain
AISTUDIO_ZIG ?= $(shell command -v zig 2>/dev/null)
# Zig's bundled mingw does not provide synchronization.lib, so Windows builds
# rely on an explicit LLVM-MinGW/MinGW toolchain via CC/CXX.
AISTUDIO_ZIG_AUTO := $(if $(filter linux darwin,$(GOOS)),$(AISTUDIO_ZIG),)

ifeq ($(GOOS)/$(GOARCH),linux/amd64)
  AISTUDIO_SM_PLATFORM := linux-amd64-glibc228
else ifeq ($(GOOS)/$(GOARCH),linux/arm64)
  AISTUDIO_SM_PLATFORM := linux-arm64-glibc228
else
  AISTUDIO_SM_PLATFORM := $(GOOS)-$(GOARCH)
endif

AISTUDIO_ZIG_TARGET_linux_amd64 := x86_64-linux-gnu.2.28
AISTUDIO_ZIG_TARGET_linux_arm64 := aarch64-linux-gnu.2.28
AISTUDIO_ZIG_TARGET_darwin_amd64 := x86_64-macos.13.0
AISTUDIO_ZIG_TARGET_darwin_arm64 := aarch64-macos.13.0
AISTUDIO_ZIG_TARGET_windows_amd64 := x86_64-windows-gnu
AISTUDIO_ZIG_TARGET_windows_arm64 := aarch64-windows-gnu
AISTUDIO_ZIG_TARGET := $(AISTUDIO_ZIG_TARGET_$(GOOS)_$(GOARCH))

AISTUDIO_DEPS_DIR := $(AISTUDIO_DEPS_ROOT)/$(AISTUDIO_SM_PLATFORM)
AISTUDIO_CGO_CPPFLAGS ?= -I$(AISTUDIO_DEPS_DIR)/spidermonkey/include -I$(AISTUDIO_DEPS_DIR)/libwebp/include
AISTUDIO_CGO_LDFLAGS ?= -L$(AISTUDIO_DEPS_DIR)/spidermonkey/lib -L$(AISTUDIO_DEPS_DIR)/libwebp/lib

# When no compiler was supplied and Zig is installed, wrap Zig so the prebuilt
# clang/libc++ AI Studio static libraries link on Linux as well as macOS.
ifeq ($(origin CC),default)
  AISTUDIO_CC = $(if $(AISTUDIO_ZIG_AUTO),$(AISTUDIO_TOOLCHAIN_DIR)/cc,$(CC))
else
  AISTUDIO_CC = $(CC)
endif
ifeq ($(origin CXX),default)
  AISTUDIO_CXX = $(if $(AISTUDIO_ZIG_AUTO),$(AISTUDIO_TOOLCHAIN_DIR)/cxx,$(CXX))
else
  AISTUDIO_CXX = $(CXX)
endif

.PHONY: test vet check-release aistudio-deps aistudio-toolchain build package clean

aistudio-deps:
	@set -e; \
	dir="$(AISTUDIO_DEPS_DIR)"; \
	if [ ! -d "$$dir/spidermonkey/include" ] || [ ! -d "$$dir/libwebp/include" ]; then \
		mkdir -p "$$dir/spidermonkey" "$$dir/libwebp"; \
		case "$(AISTUDIO_SM_PLATFORM)" in \
			linux-amd64-glibc228|linux-arm64-glibc228|windows-arm64) \
				sm_base="https://github.com/jianli9158/cpa-plugin-aistudio2api/releases/download/deps-v1"; \
				webp_base="$$sm_base" ;; \
			*) \
				sm_base="https://github.com/Mag1cFall/firefox/releases/download/$(AISTUDIO_SM_VERSION)"; \
				webp_base="https://github.com/Mag1cFall/libwebp/releases/download/$(AISTUDIO_WEBP_VERSION)" ;; \
		esac; \
		curl -fsSL "$$sm_base/spidermonkey-$(AISTUDIO_SM_VERSION)-$(AISTUDIO_SM_PLATFORM).tar.gz" | tar -xz -C "$$dir/spidermonkey"; \
		curl -fsSL "$$webp_base/libwebp-$(AISTUDIO_WEBP_VERSION)-$(AISTUDIO_SM_PLATFORM).tar.gz" | tar -xz -C "$$dir/libwebp"; \
	fi

aistudio-toolchain:
	@if [ -n "$(AISTUDIO_ZIG_AUTO)" ] && { [ "$(origin CC)" = "default" ] || [ "$(origin CXX)" = "default" ]; }; then \
		mkdir -p "$(AISTUDIO_TOOLCHAIN_DIR)"; \
		printf '#!/bin/sh\nexec "%s" cc -target %s "$$@"\n' "$(AISTUDIO_ZIG)" "$(AISTUDIO_ZIG_TARGET)" > "$(AISTUDIO_TOOLCHAIN_DIR)/cc"; \
		printf '#!/bin/sh\nexec "%s" c++ -target %s "$$@"\n' "$(AISTUDIO_ZIG)" "$(AISTUDIO_ZIG_TARGET)" > "$(AISTUDIO_TOOLCHAIN_DIR)/cxx"; \
		chmod +x "$(AISTUDIO_TOOLCHAIN_DIR)/cc" "$(AISTUDIO_TOOLCHAIN_DIR)/cxx"; \
	fi

test: aistudio-deps aistudio-toolchain
	cd go && CC="$(AISTUDIO_CC)" CXX="$(AISTUDIO_CXX)" CGO_ENABLED=1 CGO_CPPFLAGS="$(AISTUDIO_CGO_CPPFLAGS)" CGO_LDFLAGS="$(AISTUDIO_CGO_LDFLAGS)" GOPROXY=off GOSUMDB=off go test ./...
	python3 -m unittest discover -s .github/scripts -p 'test_*.py'

vet: aistudio-deps aistudio-toolchain
	cd go && CC="$(AISTUDIO_CC)" CXX="$(AISTUDIO_CXX)" CGO_ENABLED=1 CGO_CPPFLAGS="$(AISTUDIO_CGO_CPPFLAGS)" CGO_LDFLAGS="$(AISTUDIO_CGO_LDFLAGS)" GOPROXY=off GOSUMDB=off go vet ./...

check-release:
	python3 .github/scripts/release_metadata.py --version "$(VERSION)" --ldflags "$(GO_LDFLAGS)"

build: aistudio-deps aistudio-toolchain check-release
	mkdir -p build
	cd go && CC="$(AISTUDIO_CC)" CXX="$(AISTUDIO_CXX)" CGO_ENABLED=1 CGO_CPPFLAGS="$(AISTUDIO_CGO_CPPFLAGS)" CGO_LDFLAGS="$(AISTUDIO_CGO_LDFLAGS)" GOOS=$(GOOS) GOARCH=$(GOARCH) go build -trimpath -buildmode=c-shared -ldflags "$(GO_LDFLAGS)" -o ../build/$(PLUGIN_ID).$(PLUGIN_EXT) .
	rm -f build/$(PLUGIN_ID).h
	python3 .github/scripts/release_metadata.py --version "$(VERSION)" --library build/$(PLUGIN_ID).$(PLUGIN_EXT)
	if [ "$(GOOS)/$(GOARCH)" = "$$(go env GOHOSTOS)/$$(go env GOHOSTARCH)" ]; then python3 .github/scripts/smoke-native.py --library build/$(PLUGIN_ID).$(PLUGIN_EXT) --version "$(VERSION)"; fi

package: build
	python3 .github/scripts/package-release.py --library build/$(PLUGIN_ID).$(PLUGIN_EXT) --archive build/$(PLUGIN_ID)_$(VERSION)_$(GOOS)_$(GOARCH).zip --checksum build/$(PLUGIN_ID)_$(VERSION)_$(GOOS)_$(GOARCH).zip.sha256 --descriptor build/$(PLUGIN_ID).omc.json --version "$(VERSION)"

clean:
	rm -rf build
