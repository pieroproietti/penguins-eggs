VERSION  ?= $(shell git describe --tags --always 2>/dev/null || echo "devel")
ARCHS    := amd64 arm64 riscv64
DIST_DIR ?= dist
GOFLAGS  := -trimpath
LDFLAGS  := -s -w -X main.AppVersion=$(VERSION)

LINUX_TARGETS := $(addprefix linux-,$(ARCHS))

.PHONY: all build eggs chef wizard build-all cross dist \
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

build-all: $(LINUX_TARGETS)

cross: build-all

dist: build-all

$(LINUX_TARGETS): linux-%:
	@mkdir -p $(DIST_DIR)/linux-$*
	CGO_ENABLED=0 GOOS=linux GOARCH=$* go build $(GOFLAGS) -ldflags="$(LDFLAGS)" -o $(DIST_DIR)/linux-$*/eggs ./src/cmd
	CGO_ENABLED=0 GOOS=linux GOARCH=$* go build $(GOFLAGS) -ldflags="$(LDFLAGS)" -o $(DIST_DIR)/linux-$*/chef ./src/cmd/chef
	CGO_ENABLED=0 GOOS=linux GOARCH=$* go build $(GOFLAGS) -ldflags="$(LDFLAGS)" -o $(DIST_DIR)/linux-$*/wizard ./src/cmd/wizard
	@echo "==> Built static binaries for linux/$* in $(DIST_DIR)/linux-$*/"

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
	mkdir -p /usr/share/bash-completion/completions /usr/share/zsh/vendor-completions /usr/share/fish/vendor_completions.d
	/usr/bin/chef completion bash > /usr/share/bash-completion/completions/chef
	/usr/bin/chef completion zsh > /usr/share/zsh/vendor-completions/_chef
	/usr/bin/chef completion fish > /usr/share/fish/vendor_completions.d/chef.fish

install-wizard: wizard
	install -m 0755 wizard /usr/bin/wizard

clean:
	rm -f eggs chef wizard
	rm -rf $(DIST_DIR)
