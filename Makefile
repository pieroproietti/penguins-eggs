VERSION  ?= $(shell git describe --tags --always 2>/dev/null || echo "devel")
ARCHS    := amd64 arm64 riscv64
DIST_DIR ?= dist
GOFLAGS  := -trimpath
LDFLAGS  := -s -w -X main.AppVersion=$(VERSION)

LINUX_TARGETS := $(addprefix linux-,$(ARCHS))

.PHONY: all build eggs chef build-all cross dist \
	$(LINUX_TARGETS) \
	test vet check install install-eggs install-chef clean

all: build

build: eggs chef

eggs:
	CGO_ENABLED=0 go build $(GOFLAGS) -ldflags="$(LDFLAGS)" -o eggs ./src/cmd

chef:
	CGO_ENABLED=0 go build $(GOFLAGS) -ldflags="$(LDFLAGS)" -o chef ./src/cmd/chef

build-all: $(LINUX_TARGETS)

cross: build-all

dist: build-all

$(LINUX_TARGETS): linux-%:
	@mkdir -p $(DIST_DIR)/linux-$*
	CGO_ENABLED=0 GOOS=linux GOARCH=$* go build $(GOFLAGS) -ldflags="$(LDFLAGS)" -o $(DIST_DIR)/linux-$*/eggs ./src/cmd
	CGO_ENABLED=0 GOOS=linux GOARCH=$* go build $(GOFLAGS) -ldflags="$(LDFLAGS)" -o $(DIST_DIR)/linux-$*/chef ./src/cmd/chef
	@echo "==> Built static binaries for linux/$* in $(DIST_DIR)/linux-$*/"

test:
	CGO_ENABLED=0 go test ./...

vet:
	CGO_ENABLED=0 go vet ./...

check: vet test

install: install-eggs install-chef

install-eggs: eggs
	install -m 0755 eggs /usr/bin/eggs
	/usr/bin/eggs completion --install

install-chef: chef
	install -m 0755 chef /usr/bin/chef
	/usr/bin/chef completion --install

clean:
	rm -f eggs chef
	rm -rf $(DIST_DIR)
