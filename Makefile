BUILD_TIME  := $(shell date +%y.%m.%d-%H%M)
VERSION     ?= $(BUILD_TIME)
PKG_VERSION := $(patsubst v%,%,$(patsubst setup-%,%,$(VERSION)))
APP_VERSION := $(if $(filter devel,$(PKG_VERSION)),devel,v$(PKG_VERSION))
ARCHS       := amd64 arm64 riscv64 loong64
HOST_ARCH   := $(shell go env GOARCH)
TARGET_ARCH ?= $(HOST_ARCH)
DIST_DIR    ?= dist
PAYLOAD_DIR := src/cmd/eggs-setup/payload
GOFLAGS     := -trimpath
LDFLAGS     := -s -w -X main.AppVersion=$(APP_VERSION)

LINUX_TARGETS := $(addprefix linux-,$(ARCHS))

.NOTPARALLEL:

.PHONY: all build eggs chef wizard setup release build-all cross dist \
	$(LINUX_TARGETS) \
	test vet check install install-eggs install-chef install-wizard clean

all: build

build: eggs chef wizard

eggs:
	CGO_ENABLED=0 go build $(GOFLAGS) -ldflags="$(LDFLAGS)" -o eggs ./src/cmd

chef:
	CGO_ENABLED=0 go build $(GOFLAGS) -ldflags="$(LDFLAGS)" -o chef ./src/cmd/chef

wizard:
	CGO_ENABLED=0 go build $(GOFLAGS) -ldflags="$(LDFLAGS)" -o wizard ./src/cmd/wizard

setup:
	@set -e; \
	trap 'rm -f $(PAYLOAD_DIR)/eggs $(PAYLOAD_DIR)/chef $(PAYLOAD_DIR)/wizard' EXIT; \
	echo "==> Building payload binaries (eggs, chef, wizard) for linux/$(TARGET_ARCH)..."; \
	CGO_ENABLED=0 GOOS=linux GOARCH=$(TARGET_ARCH) go build $(GOFLAGS) -ldflags="$(LDFLAGS)" -o $(PAYLOAD_DIR)/eggs ./src/cmd; \
	CGO_ENABLED=0 GOOS=linux GOARCH=$(TARGET_ARCH) go build $(GOFLAGS) -ldflags="$(LDFLAGS)" -o $(PAYLOAD_DIR)/chef ./src/cmd/chef; \
	CGO_ENABLED=0 GOOS=linux GOARCH=$(TARGET_ARCH) go build $(GOFLAGS) -ldflags="$(LDFLAGS)" -o $(PAYLOAD_DIR)/wizard ./src/cmd/wizard; \
	echo "==> Embedding payload into eggs-setup-$(PKG_VERSION)-$(TARGET_ARCH) ($(APP_VERSION))..."; \
	CGO_ENABLED=0 GOOS=linux GOARCH=$(TARGET_ARCH) go build $(GOFLAGS) -ldflags="$(LDFLAGS)" -o eggs-setup-$(PKG_VERSION)-$(TARGET_ARCH) ./src/cmd/eggs-setup; \
	if [ "$(TARGET_ARCH)" = "$(HOST_ARCH)" ]; then \
		cp -f eggs-setup-$(PKG_VERSION)-$(TARGET_ARCH) eggs-setup; \
		echo "==> Built static installer: ./eggs-setup-$(PKG_VERSION)-$(TARGET_ARCH) (and ./eggs-setup)"; \
	else \
		echo "==> Built static installer: ./eggs-setup-$(PKG_VERSION)-$(TARGET_ARCH)"; \
	fi

build-all: $(LINUX_TARGETS)

cross: build-all

dist: build-all

$(LINUX_TARGETS): linux-%:
	@mkdir -p $(DIST_DIR)/linux-$*
	CGO_ENABLED=0 GOOS=linux GOARCH=$* go build $(GOFLAGS) -ldflags="$(LDFLAGS)" -o $(DIST_DIR)/linux-$*/eggs ./src/cmd
	CGO_ENABLED=0 GOOS=linux GOARCH=$* go build $(GOFLAGS) -ldflags="$(LDFLAGS)" -o $(DIST_DIR)/linux-$*/chef ./src/cmd/chef
	CGO_ENABLED=0 GOOS=linux GOARCH=$* go build $(GOFLAGS) -ldflags="$(LDFLAGS)" -o $(DIST_DIR)/linux-$*/wizard ./src/cmd/wizard
	@echo "==> Built static binaries for linux/$* in $(DIST_DIR)/linux-$*/"

release: $(LINUX_TARGETS)
	@set -e; \
	trap 'rm -f $(PAYLOAD_DIR)/eggs $(PAYLOAD_DIR)/chef $(PAYLOAD_DIR)/wizard' EXIT; \
	rm -f $(DIST_DIR)/eggs-setup-*; \
	for arch in $(ARCHS); do \
		echo "==> Packaging self-contained installer $(DIST_DIR)/eggs-setup-$(PKG_VERSION)-$$arch ($(APP_VERSION), linux/$$arch)..."; \
		cp -f $(DIST_DIR)/linux-$$arch/eggs $(PAYLOAD_DIR)/eggs; \
		cp -f $(DIST_DIR)/linux-$$arch/chef $(PAYLOAD_DIR)/chef; \
		cp -f $(DIST_DIR)/linux-$$arch/wizard $(PAYLOAD_DIR)/wizard; \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build $(GOFLAGS) -ldflags="$(LDFLAGS)" -o $(DIST_DIR)/eggs-setup-$(PKG_VERSION)-$$arch ./src/cmd/eggs-setup; \
		rm -f $(PAYLOAD_DIR)/eggs $(PAYLOAD_DIR)/chef $(PAYLOAD_DIR)/wizard; \
	done; \
	install -m 0755 fresh-eggs.sh $(DIST_DIR)/fresh-eggs.sh; \
	echo "==> Release assets ready in $(DIST_DIR)/eggs-setup-$(PKG_VERSION)-{amd64,arm64,riscv64,loong64} and $(DIST_DIR)/fresh-eggs.sh ($(APP_VERSION))"

test:
	CGO_ENABLED=0 go test ./...

vet:
	CGO_ENABLED=0 go vet ./...

check: vet test

install: install-eggs install-chef install-wizard

install-eggs: eggs
	install -m 0755 eggs /usr/bin/eggs
	/usr/bin/eggs completion --install

install-chef: chef
	install -m 0755 chef /usr/bin/chef
	/usr/bin/chef completion --install

install-wizard: wizard
	install -m 0755 wizard /usr/bin/wizard

clean:
	rm -f eggs chef wizard eggs-setup eggs-setup-*
	rm -f $(PAYLOAD_DIR)/eggs $(PAYLOAD_DIR)/chef $(PAYLOAD_DIR)/wizard
	rm -rf $(DIST_DIR)
