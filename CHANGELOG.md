See AI context: https://penguins-eggs.net/llms.txt

# Changelog

## Release Notes: penguins-eggs v26.12.30-1006-rc1 - 2026-12-30

This pre-release hardens live early-boot (`casper` and `live-boot`), BELL LUKS containers, and Krill post-install cleanup across Ubuntu, Debian, and openKylin; adds automatic `casper` fallback when `live-boot` is absent from APT repositories; makes optional `sshpass` installation non-blocking; and expands the multi-arch Furnace CI matrix with `openkylin-arm64` and `ubuntu-arm64`.

### 🛡️ Live Early-Boot (`casper` / `live-boot`), openKylin & Krill Hardening
* **Self-Cleaning Initramfs Overrides for Ubuntu `casper` & Debian `live-boot` (`src/detect/init_casper.go`, `src/detect/init_liveboot.go`, `src/ovary/bleach.go`, `src/ovary/luks.go`, `src/krill/`, `src/tools/grub40.go`)**: Added temporary `initramfs-tools` hooks (`zz-eggs-casper` and `zz-eggs-liveboot`) removed immediately after `mkinitramfs` so dpkg-owned files in `liveroot` stay untouched while neutralizing conflicting early-boot scripts inside the live `initrd` (`FLAVOUR="penguins-eggs"` hostname/user preservation and conflicting `casper-bottom` pruning on Ubuntu; `NONETWORKING="true"`, `LIVE_SWAP="false"`, stray `uuid.conf`/`crypttab` cleanup, `live-config` sanitization, and BELL LUKS hardening on Debian), refined live kernel parameters (`noprompt`, `noeject nonetworking`, `fsck.mode=skip`, `toram`), and extended Krill post-install cleanup.
* **Automatic `casper` Fallback on openKylin & APT Derivatives (`src/detect/init_openkylin.go`, `src/detect/init_casper.go`, `src/ovary/prerequisites.go`)**: Queried `apt-cache policy` and APT `Packages` indices to fall back automatically from `live-boot` to `casper` (plus `busybox-initramfs` when required) on openKylin (`arm64`) and APT distributions where `live-boot` is unavailable.
* **Default Unpacked Hostname Preservation in Krill (`src/krill/`)**: Left Krill's default target hostname empty unless explicitly set via `--hostname` or TUI input, preserving the remastered `/etc/hostname` unpacked from SquashFS.

### 🧰 Prerequisites & Multi-Arch Furnace CI
* **Non-Blocking Optional `sshpass` & `fresh-eggs.sh` URL Update (`src/ovary/prerequisites.go`, `src/cmd/produce.go`, `.github/RELEASE_TEMPLATE.md`, `DOCS/deploy/`)**: Separated `sshpass` into a best-effort `OptionalPackages` tier in `eggs prerequisites` so missing optional utilities never block setup, and aligned `fresh-eggs.sh` download URLs across release notes and deployment docs.
* **New `arm64` Furnace Targets & `SSH_ASKPASS` Fallback (`.github/workflows/furnace.yml`, `.github/workflows/furnace-all.yml`)**: Added `openkylin-arm64` (VM 321) and `ubuntu-arm64` (VM 322) to the Proxmox Furnace CI pipeline and introduced a non-interactive `SSH_ASKPASS` fallback when `sshpass` is not available on target VMs.

## Release Notes: penguins-eggs v26.12.27-2057 - 2026-12-27

This release eliminates hardcoded build-host network interface bindings across produced live ISOs and installed systems, ensures deterministic wired Ethernet DHCP bring-up across all supported network stacks, and aligns Furnace CI with the pure-Go `lab` CLI under a global sequential concurrency lock.

### 🌐 Deterministic Wired DHCP & Build-Host Network Sanitization
* **Cross-Format Build-Host Interface & MAC Sanitization (`src/sys/network.go`, `src/ovary/bleach.go`, `src/krill/`)**: Automatically strips hardcoded build-host wired interface names (`eth*`, `en*`, `em*`) and pinned MAC addresses from `ifupdown` (`/etc/network/interfaces` and `/etc/network/interfaces.d/*`), `netplan` (`/etc/netplan/*.yaml`), `NetworkManager` connection profiles, `sysconfig` `ifcfg-*` files, and `systemd`/`udev` persistent link rules while preserving loopback, wireless, virtual/bridge interfaces, and explicit static network configurations selected in Krill.
* **Manager-Aware Generic Wired DHCP Bring-Up (`src/sys/network.go`, `src/krill/finalizer_clean.go`, `src/ovary/bleach.go`)**: Configures portable wired Ethernet DHCP across live ISOs (`ovary`) and installed systems (`krill` / `calamares`) following detected manager priority (`NetworkManager` -> `systemd-networkd` -> `dhcpcd` -> lightweight OpenRC / SysVinit / `if-up.d` `eggs-wired-dhcp` fallback), including automatic `/etc/resolv.conf` DNS lease synchronization (`eggs-networkd-resolv`) on `systemd-networkd` systems without `systemd-resolved`.

### 🏭 Furnace CI & `penguins-lab` Integration
* **Go `lab` CLI / FHS Alignment & Sequential Lock (`.github/workflows/furnace.yml`, `.github/workflows/furnace-all.yml`)**: Updated `riscv64` and `loong64` VM orchestration to invoke the FHS-installed pure-Go `lab` CLI (`--lang en`, `loong64` arch identifier, non-interactive `sudo` elevation for lifecycle subcommands, and `/var/lib/penguins-lab` runtime logs) and enforced a global sequential `fabrica-furnace` concurrency group (`max-parallel: 1`) across all Furnace runs.

## Release Notes: penguins-eggs v26.12.26-1850 - 2026-12-26

> [!IMPORTANT]
> **New Architecture — LoongArch64 (`loong64` / `loongarch64`) Support!** Penguins' Eggs now ships universal static `eggs-setup` installers and full Pure-UEFI / GPT live ISO production (`ovary`) and disk installation (`krill` / `calamares`) for **64-bit LoongArch (`loong64`)**, joining `amd64`, `arm64`, and `riscv64` as a first-class supported architecture.

This release introduces first-class **LoongArch64 (`loong64` / `loongarch64`) Pure-UEFI** support across the entire suite and build pipeline, adds the one-step `fresh-eggs.sh` installer/updater and automated GitHub Release workflow, integrates `penguins-lab` into Furnace CI for `riscv64` and `loong64`, and refreshes the multi-arch SourceForge and Basket deployment documentation.

### 🐉 New Architecture: LoongArch64 (`loong64` / `loongarch64`) Pure-UEFI Support
* **Pure-UEFI Live ISO Production & Bootloader Staging (`src/ovary/bootloader.go`, `src/ovary/prerequisites.go`, `src/ovary/xorriso.go`, `src/sys/`)**: Added `loongarch64-efi` (`BOOTLOONGARCH64.EFI`, `grubloongarch64.efi` / `gcdloongarch64.efi` signed & monolithic fallbacks) staging, PE/EFI kernel discovery (`vmlinuz.efi-*`, `vmlinux.efi-*`), `loongarch64` live medium SquashFS paths, and cross-distro UEFI GRUB prerequisite mappings (`grub-efi-loong64-bin` with automatic `grub-efi-loongarch64-bin` dpkg detection for openKylin/Loongnix on `apt`; `grub2-efi-loongarch64` + `grub2-efi-loongarch64-modules` + `grub2-tools-extra` on `dnf`; `grub2-loongarch64-efi` on `zypper`).
* **Unified GPT/ESP Disk Installation (`src/krill/disks.go`, `src/krill/finalizer.go`, `src/krill/calamares.go`)**: Enforced mandatory UEFI + GPT/ESP validation on `loong64`, added `loongarch64-efi` (`BOOTLOONGARCH64.EFI` / `shimloongarch64.efi`) target and removable NVRAM fallback support in Krill's bootloader finalizer, and added `/usr/lib/loongarch64-linux-gnu/qml` (alongside `riscv64-linux-gnu`) to Calamares QML module search paths.
* **4-Arch Universal Static Installers & Export (`Makefile`, `src/sys/exec.go`, `src/cmd/export.go`)**: Added `NormalizeArch` / `IsLoong64` / `LinuxUnameArch` (`loong64` <-> `loongarch64`), updated `eggs export` package resolution, and expanded `make release` and CI builds to ship `eggs-setup-<version>-{amd64,arm64,riscv64,loong64}`.

### 🚀 Automated Release Pipeline, `fresh-eggs.sh` & Multi-Arch Docs
* **`fresh-eggs.sh` & Automated GitHub Releases (`fresh-eggs.sh`, `.github/workflows/release.yml`, `.github/RELEASE_TEMPLATE.md`)**: Added `fresh-eggs.sh` to auto-detect host architecture (`amd64`, `arm64`, `riscv64`, `loong64`), verify GitHub Release SHA-256 asset digests, and install or upgrade `penguins-eggs` in one command, paired with an automated tag-driven GitHub Release workflow and structured release template.
* **`penguins-lab` Furnace CI Integration (`.github/workflows/furnace.yml`, `.github/workflows/furnace-all.yml`, `.github/workflows/ci.yml`)**: Integrated `penguins-lab` remote QEMU builders (`riscv64` and `loong64`) with explicit SSH connection/command timeouts and expanded the unified `furnace-all` matrix to 14 targets (`debian-loong64` alongside `debian-arm64`, `debian-riscv64`, and 11 `amd64` distributions).
* **SourceForge & Basket Multi-Arch Deployment Docs (`DOCS/deploy/`)**: Rewrote the SourceForge and Basket `README` pages for multi-arch `eggs-setup` installers and `naked` / `colibri` live ISO catalogs.

## Release Notes: penguins-eggs v26.12.23-1952 - 2026-12-23

This release preserves Snap packages by default in produced live ISOs (critical for Ubuntu and Snap-enabled distributions) and unifies the 13-target multi-arch Proxmox Furnace CI pipeline (`amd64`, `arm64`, `riscv64`) into a single streamlined workflow job and matrix.

### 🥚 Live ISO & Snap Preservation
* **Snap Package Preservation in Live ISOs (`src/ovary/bleach.go`, `src/sys/mounts.go`, `src/config/config.go`, `src/ovary/squashfs_test.go`)**: Preserved installed Snap packages (`var/lib/snapd/*`, `var/snap/*`, `snap/*`) during SquashFS staging—excluding only `var/lib/snapd/cache/*` by default—added `/snap` to `BootstrapLiveRoot` isolated read-only bind mounts, and documented commented-out Snap exclusion lines in `DefaultExcludeTemplate` for users who prefer leaner Snap-free ISOs.

### 🏭 Multi-Arch Furnace CI
* **Unified 13-Target `<distro>-<arch>` Matrix & Single-Job Pipeline (`.github/workflows/furnace.yml`, `.github/workflows/furnace-all.yml`)**: Centralized `debian-arm64` and `debian-riscv64` alongside all 11 `amd64` distributions into a single job in `furnace.yml` (eliminating duplicate workflow code and skipped GitHub Actions graph nodes) and standardized explicit `<distro>-<arch>` target identifiers (`alpine-amd64` through `ubuntu-amd64`, `debian-arm64`, `debian-riscv64`) across `furnace.yml` and `furnace-all.yml`.

## Release Notes: penguins-eggs v26.12.22-2017 - 2026-12-22

This release hardens bootloader normalization (Arch UKI presets, `systemd-boot`, and stale UEFI NVRAM pruning), filesystem/mount isolation, and privilege boundaries across `ovary`, `krill`, `chef`, `wizard`, and `mcp`, while modularizing the core `sys` and `krill` packages and expanding automated GitHub Actions & multi-arch Furnace CI (`amd64`, `arm64`, `riscv64`).

### 🛡️ Installer, Bootloader & Live Pipeline Hardening
* **Arch UKI Normalization, `systemd-boot` & UEFI NVRAM Pruning (`src/krill/finalizer_*.go`)**: Normalized Arch Linux `mkinitcpio` UKI `.preset` configurations and `/etc/grub.d` hooks for clean installed GRUB boot, added `systemd-boot` handling, and pruned stale/duplicate UEFI NVRAM boot entries (`efibootmgr`) during installation.
* **Ephemeral File Tolerance & Mount Isolation (`src/sys/mounts.go`, `src/sys/kernel.go`)**: Hardened mount propagation isolation, switched kernel discovery to natural version sorting, and updated `CopyTreePreserving` to skip ephemeral resolver tempfiles and vanished (`ENOENT`) entries during live filesystem staging.
* **Security, Validation & LUKS/Wizard Resilience (`src/ovary/`, `src/krill/`, `src/tools/skel.go`, `src/cmd/`, `src/chef/`, `src/mcp/`, `src/wizard/`)**: Hardened account/hostname/path validation, `/etc/skel` synchronization, `eggs export`, MCP config updates, `chef` privilege elevation, RAM/LUKS2 preflight & container cleanup, and `wizard` `--crypted` / `SIGINT` handling.
* **Boot Menu Branding & Architecture Display (`src/ovary/bootloader.go`, `src/krill/`)**: Prefixed live ISO boot menu entries with `chick of ` and added target system architecture reporting in Krill's installation UI.

### 🏗️ Modular Architecture & Multi-Arch CI
* **Core Package Modularization (`src/krill/`, `src/sys/`, `build.sh`)**: Split `finalizer.go` (`bootloader`, `initramfs`, `nvram`, `clean`) and `sys/exec.go` (`crypt_sha512`, `efi`, `kernel`, `real_user`), deduplicated shared helpers, pruned dead code, and restored multi-arch `make release` as the default in `build.sh`.
* **GitHub Actions CI & Multi-Arch Furnace Matrix (`.github/workflows/ci.yml`, `furnace.yml`, `furnace-all.yml`)**: Added standard GitHub Actions CI (`go vet`, `go test -race`, and `amd64`/`arm64`/`riscv64` static `eggs-setup` builds) and expanded Proxmox Furnace CI with `debian-arm64`, `debian-riscv64` (detached SSH QEMU launch), and `pkg_source` selection.

## Release Notes: penguins-eggs v26.12.20-1843 - 2026-12-20

This release completes first-class **`riscv64` Pure-UEFI / GPT / RVA23 (BRS)** support across ISO production (`ovary`), system diagnostics (`eggs detect`), and disk installation (`krill` / `calamares`), while expanding the automated Proxmox Furnace CI matrix to 11 distributions with Deepin.

### 🖥️ `riscv64` Pure-UEFI, GPT & RVA23 / BRS Support
* **Unified `riscv64` UEFI/GPT Pipeline & ISO Naming (`src/ovary/`, `src/krill/`)**: Unified `riscv64` with `amd64` and `arm64` around standard `.iso` naming and GPT + ESP disk layouts, removing legacy raw U-Boot/SBC partition schemes. Added `riscv64` UEFI GRUB package mappings (`grub-efi-riscv64-bin`, `grub-common`, and `grub2-common` on `apt`; `grub2-efi-riscv64` + `grub2-efi-riscv64-modules` + `grub2-tools-extra` on `dnf`; `grub2-riscv64-efi` on `zypper`) and signed monolithic `BOOTRISCV64.EFI` staging fallbacks.
* **GRUB UEFI NVRAM Fallback Chain (`src/krill/finalizer.go`)**: Added automatic `--no-nvram` and `--removable --no-nvram` retries (plus unconditional `/EFI/BOOT/BOOTRISCV64.EFI` population) when NVRAM variable registration fails on QEMU `RISCV_VIRT_CODE.fd` without writable VARS pflash or U-Boot UEFI firmware lacking runtime `SetVariable`.
* **RVA23 ISA Profile & UEFI/BRS Diagnostics (`src/sys/riscv.go`, `src/cmd/detect.go`, `src/ovary/ovary.go`, `src/krill/`)**: Added pure-Go `/proc/cpuinfo` ISA classification (`RVA23U64`, `RVA22U64`, `RVA20U64` with multi-hart intersection and missing RVA23 extension reporting) and `/sys/firmware` BRS probing (`efi`, `efivars`, `ACPI` vs `DeviceTree`) in `eggs detect` (CLI & `--json`) and `eggs produce` preflight, replaced `"BIOS Legacy"` labels with `"Non-UEFI"` on non-x86 hosts, and added fail-fast UEFI/BRS validation in `krill` and `calamares` before modifying disks.

### 🏭 Furnace CI
* **11-Distro Proxmox Matrix (`.github/workflows/furnace.yml`, `furnace-all.yml`)**: Added `deepin` (`VMID 304`) and realigned Proxmox VM IDs (`301`–`311`).

## Release Notes: penguins-eggs setup-26.12.18-0959 (v26.12.18-0959) - 2026-12-18

This release integrates automatic host prerequisites checking into `eggs-setup`, adds a built-in `eggs uninstall` (`--purge`) command for clean suite removal without retaining the installer binary, refreshes the repository layout documentation, and introduces the `setup-*` release tag convention alongside `naked-*` ISO releases.

### 📦 `eggs-setup` Prerequisites & Built-in `eggs uninstall`
* **Automatic Host Prerequisites Check (`src/cmd/eggs-setup/main.go`)**: After installing binaries and shell completions, `eggs-setup` now invokes `eggs prerequisites` interactively (`[Y/n]`), with `-y` / `--yes` for unattended host package installation and `--no-prerequisites` for offline or air-gapped environments.
* **Built-in `eggs uninstall` & `--purge` (`src/cmd/uninstall.go`, `src/tools/uninstall.go`, `src/cmd/eggs-setup/main.go`)**: Added `sudo eggs uninstall` (and shared `eggs-setup --uninstall` / `--purge` logic) to remove `eggs`, `chef`, and `wizard` across `/usr/local/bin` and `/usr/bin`, all six `bash`/`zsh`/`fish` system completions, and local `~/.chef` recipe caches, while preserving `/etc/penguins-eggs.d` unless `--purge` is specified.

### 📚 Documentation & Furnace CI
* **Repository Layout & Setup Tag Compatibility (`README.md`, `.github/workflows/furnace.yml`)**: Refreshed the `src/` repository layout in `README.md` and updated Furnace CI to support `setup-*` release tags and unattended `eggs-setup --usr-bin -y` execution.

## Release Notes: penguins-eggs v26.12.16-1035 - 2026-12-16

This pre-release hardens SELinux offline relabeling and openSUSE `98selinux-microos` post-install workflows, fixes Syslinux 4.x prerequisite detection on openSUSE, improves `eggs-setup` automatic `/usr/bin` selection under `sudo` `secure_path`, and updates Furnace CI to test the newest pre-release installers.

### 🛡️ SELinux Offline Relabeling & openSUSE Support
* **Offline `setfiles` & openSUSE `98selinux-microos` Workflow (`src/detect/selinux.go`, `src/krill/selinux_kamikaze.go`, `src/krill/finalizer.go`, `src/ovary/bleach.go`)**: Confined SELinux configuration and policy symlink resolution inside `targetRoot` (supporting absolute symlinks such as `/etc/selinux/config -> /usr/etc/selinux/config`), added offline `setfiles -m -F` filesystem relabeling during Krill installation when policy contexts are available, adapted `Kamikaze` post-install relabeling/cleanup for openSUSE's `98selinux-microos` dracut module (`autorelabel=1` and `/etc/selinux/.autorelabel`), and excluded stale `.autorelabel` / `.relabelled` markers from SquashFS live images.
* **Syslinux 4.x BIOS Detection (`src/ovary/prerequisites.go`)**: Accepted `/usr/share/syslinux/vesamenu.c32` and `menu.c32` (which ship without `ldlinux.c32` in Syslinux 4.x) as valid BIOS bootloader modules on openSUSE.

### 📦 `eggs-setup` Installer & Furnace CI
* **Automatic `/usr/bin` Selection & Duplicate Cleanup (`src/cmd/eggs-setup/main.go`, `README.md`)**: `eggs-setup` now automatically installs into `/usr/bin` whenever `/usr/local/bin` is absent from `PATH` (e.g., under `sudo`'s `secure_path`) and removes stale duplicate `eggs`, `chef`, and `wizard` binaries across `/usr/local/bin` and `/usr/bin` on upgrade or `--uninstall`.
* **Pre-Release Resolution in Furnace CI (`.github/workflows/furnace.yml`)**: Prioritized non-draft releases from `/releases?per_page=10` ahead of `/releases/latest` so Proxmox test VMs automatically fetch the newest `eggs-setup` pre-release.

## Release Notes: penguins-eggs v26.12.15-1811 - 2026-12-15

This release adds kernel SquashFS `zstd` capability detection with automatic fallback to `--compression xz`, includes `rsync` in `eggs` runtime prerequisites, and introduces package alternative (`|`) resolution in `chef` for openEuler compatibility.

### 🥚 Kernel SquashFS `zstd` Detection & Prerequisites
* **Automatic SquashFS `zstd` -> `xz` Fallback (`src/sys/exec.go`, `src/ovary/ovary.go`, `src/cmd/produce.go`, `src/wizard/wizard.go`)**: Inspects the target kernel's configuration (`/boot/config-*`, `/usr/lib/modules/<kver>/config`, `/proc/config.gz`), `squashfs.ko*` ELF symbols, and `/proc/kallsyms` for `CONFIG_SQUASHFS_ZSTD`. When the active kernel lacks SquashFS `zstd` support (e.g., openEuler), `eggs detect` reports `[squashfs zstd: no -> xz]` and `eggs produce`, `eggs config`, and `wizard` automatically default/fall back to `--compression xz` to prevent unbootable live ISOs.
* **`rsync` Prerequisite (`src/ovary/prerequisites.go`)**: Added `rsync` alongside `git` to runtime prerequisite checks across all supported package managers (`apt`, `pacman`, `dnf`, `zypper`, `apk`).

### 👨‍🍳 `chef` & Furnace CI
* **Package Alternatives (`|`) & openEuler Compatibility (`src/chef/pkg/provision/`, `src/chef/recipes/base/base.yaml`)**: Added `pkgA | pkgB` fallback syntax across recipe execution and generated POSIX scripts, enabling seamless `wget2-wget | wget` resolution on `dnf` distributions such as openEuler.
* **Furnace 10-Distro Matrix (`.github/workflows/furnace.yml`, `furnace-all.yml`)**: Added `openeuler` (`VMID 307`) to the automated Proxmox ISO production matrix (`301`–`310`) and updated VMs to resolve and download the latest `eggs-setup` binary directly from GitHub Releases.

## Release Notes: penguins-eggs v26.12.15-1236 - 2026-12-15

This release overhauls the `chef` CLI and recipe engine around direct root execution, multi-recipe composition, POSIX script generation, and package-manager profiles, alongside SquashFS and Dracut live boot fixes.

### 👨‍🍳 `chef` — Declarative Provisioning & CLI Overhaul
* **Direct Root Command & Streamlined CLI (`src/chef/cmd/`)**: `chef [recipe.yaml]...` now cooks recipes directly (removing legacy `cook`, `export`, and `_gen_docs` subcommands) with a concise 5-flag interface (`-s/--script`, `-t/--target`, `-p/--pull`, `-v/--version`, `-h/--help`).
* **Multi-Recipe Composition (`src/chef/pkg/tui/`, `src/chef/cmd/cook.go`)**: Select and merge multiple recipes into a single atomic provisioning plan interactively in the TUI or via CLI (`chef colibri devel calamares` or `chef colibri,devel,calamares`), supporting leaf names, `category/name`, and file paths with dynamic shell completion.
* **POSIX Script Generator (`-s, --script`) & Cross-Target Profiles (`-t, --target`)**: Replaced `--dry-run` with executable POSIX installation script generation to `stdout`, supporting host auto-detection and cross-distro script rendering via `-t <pkg>[:<init>]` (e.g., `apt`, `pacman`, `dnf`, `zypper`, `apk:openrc`, `apt:sysvinit`).
* **Package-Manager Profiles + `apk` & `openrc` Support (`src/chef/recipes/`)**: Migrated the entire recipe catalog from distro-family keys to canonical package-manager keys (`apt`, `pacman`, `dnf`, `zypper`, `apk`) with `:init` subprofile overrides (`systemd`, `openrc`, `sysvinit`).
* **Automatic Privilege Elevation & Sparse-Checkout Catalog (`src/chef/pkg/chef/`)**: Unprivileged `chef` runs auto-elevate via `sudo`/`doas`/`pkexec`/`su` while preserving the calling user's `~/.chef` context; recipe catalog updates sparse-checkout `src/chef/recipes` directly from the `penguins-eggs` monorepo.

### 🥚 `eggs` — Live ISO & Core Improvements
* **Single-Pass SquashFS Mountpoints & Dracut Live Boot (`src/ovary/squashfs.go`, `src/detect/init_dracut.go`)**: Recreated virtual mountpoint directories (`/dev`, `/proc`, `/run`, `/sys`, `/tmp`, `/mnt`, `/media`) in a single `mksquashfs` pass via `-p` pseudo-definitions and enabled `rd.live.overlay.overlayfs=1` for Dracut live ISOs.
* **`git` Prerequisite & MCP Cleanup (`src/ovary/prerequisites.go`, `src/mcp/server.go`)**: Added `git` to `eggs prerequisites`, removed obsolete CLI flag aliases, and renamed the MCP tool from `chef_cook` to `chef` (retaining backward-compatible alias handling).

## Release Notes: penguins-eggs v26.12.14-1048 - 2026-12-14

This release standardizes the entire codebase and documentation in US English, aligns MCP server configurations for AI IDE integrations, and unifies the multi-distro Furnace CI pipeline around universal `eggs-setup` installers.

### 🌐 Codebase Standardization & Documentation
* **Full US English Localization (`src/`, `DOCS/`, `README.md`)**: Translated all CLI output, Bubble Tea TUI views, code comments, unit tests, workflows, and architecture guides (`STEP1.md`–`STEP4.md`) to US English.
* **Deployment & Universal Installer Docs (`DOCS/deploy/`)**: Added SourceForge and Basket directory READMEs with GitHub release badges and quick-start instructions for `eggs-setup`.

### 🤖 MCP Server, Census & CI Pipeline
* **JSONC Config Preservation & Schema Alignment (`src/mcp/`)**: Preserved user comments/JSONC formatting when registering `eggs mcp`, aligned Antigravity and Zed MCP configuration schemas, and updated MCP tool definitions for the current CLI.
* **Unified Furnace CI Workflow (`.github/workflows/furnace.yml`)**: Consolidated per-distro workflows into a single reusable Proxmox build pipeline powered by `eggs-setup`, adding automatic virtual CD-ROM ejection before VM boot and `kdump-tools` postinst diversion on openKylin.
* **Version Prefixing & Census (`Makefile`, `src/census/`)**: Standardized `v`-prefixed `AppVersion` strings across binaries and census reports while retaining clean `YY.MM.DD-HHMM` package filenames.

## Release Notes: penguins-eggs v26.12.12 - 2026-12-12

This milestone release introduces the **third ground-up rewrite of penguins-eggs**: a 100% pure-Go (`CGO_ENABLED=0`) static engine with zero external Go runtime or C library dependencies, distributed as a single self-contained universal installer (`eggs-setup`) for `amd64`, `arm64`, and `riscv64` (`glibc` and `musl`).

### 🚀 Pure-Go Engine & Universal Static Suite (`eggs-setup`)
* **Self-Contained `eggs-setup` Installer (`src/cmd/eggs-setup/`, `Makefile`)**: Bundles static `eggs`, `chef`, and `wizard` binaries via `go:embed` (`eggs-setup-<YY.MM.DD-HHMM>-<arch>`), installing binaries and `bash`/`zsh`/`fish` completions atomically without distro-specific `.deb`, `.rpm`, `PKGBUILD`, or `APKBUILD` wrappers.
* **Orthogonal Capability Detection (`src/detect/`)**: Replaced distro-name branching with three independent runtime axes:
  1. `PackageManager`: `apt`, `pacman`, `dnf`, `zypper`, `apk`.
  2. `InitramfsDriver` (evaluated specific-to-generic): `openkylin`, `casper`, `live-boot`, `miso`, `archiso`, `alpine`, `dracut`.
  3. `SELinuxStatus`: automatic live disablement (`selinux=0`) and post-install `Kamikaze` policy restoration and relabeling (`src/krill/selinux_kamikaze.go`).
* **On-Demand Host Prerequisites (`src/ovary/prerequisites.go`)**: Inspects host binaries, initramfs live hooks, and BIOS/UEFI bootloader assets at runtime, mapping only missing tools to native distro packages with interactive (`[Y/n]`) or unattended (`-y`) installation.

### 🛡️ Eternit Safety, Ovary Pipeline & BELL LUKS2 Encryption
* **Eternit Mount Guard & OverlayFS Bootstrap (`src/sys/`, `src/ovary/`)**: Protects the host via `SIGINT`/`SIGTERM`/`SIGHUP` traps and bottom-up `/proc/mounts` decontamination (`EBUSY` retries + `MNT_DETACH` fallback), assembling an isolated `liveroot` before early decontamination prior to final ISO packing.
* **Dynamic ISO Identity & Hybrid Boot (`src/ovary/naming.go`, `bootloader.go`, `xorriso.go`)**: Generates unique `.disk/id` build UUIDs, dynamic ISO9660 `VolID` labels, canonical `egg-of-<distro>-<codename>-<host>` filenames, EFI vendor configs (including openKylin signed GRUB), and hybrid BIOS/UEFI images.
* **Encrypted Live Containers (`--crypted`, `src/ovary/luks.go`)**: Added pure-Go `$6$` SHA-512 crypt user sanitization (`bleach.go`) and BELL LUKS2-encrypted SquashFS container support on `live-boot` systems.

### 💿 Krill, Calamares, Alpine, Wizard & Chef Integration
* **Bubble Tea TUIs (`src/krill/tui.go`, `src/wizard/`, `src/cmd/config.go`)**: Built cohesive terminal interfaces for **Krill** (interactive & unattended disk installer with GPT/MBR partitioning, BIOS/UEFI GRUB, static/DHCP networking, keyboard variants, and Alpine `musl`/`openrc` support), **`eggs config`**, and the standalone zero-internal-dependency **`wizard`** dashboard.
* **Dynamic Calamares & Lineage Census (`src/krill/calamares.go`, `src/census/`)**: Added runtime Calamares 3.2/3.3 module/branding generation with a `Detect`-first `eggs sysinstall --finalize` hook, plus anonymous `parent_id` lineage telemetry (`--anonymous` opt-out).

## Release Notes: penguins-eggs v26.11.26-1 - 2026-11-26

This patch release refines live session privilege escalation, Polkit rules, and desktop installer launching for reliable execution across distributions such as Linux Mint.

### 🔐 Live Session Privileges & Installer Launcher
* **Sudoers Environment Preservation (`coa/brain.d/base.yaml.tmpl`)**: Renamed the live sudoers drop-in to `/etc/sudoers.d/99-live` and added `Defaults env_keep += "DISPLAY XAUTHORITY WAYLAND_DISPLAY XDG_RUNTIME_DIR"` so graphical installers retain display environment variables under `sudo`.
* **Polkit Rules & YAML Structure (`coa/brain.d/base.yaml.tmpl`)**: Fixed YAML indentation for `polkit-policy` and `polkit-rules`, and updated `/usr/share/polkit-1/rules.d/49-penguins-eggs.rules` to allow `eggs` execution for `sudo`, `wheel`, and `live` users while still requiring admin authentication for `--clone` and `--crypted`.
* **Desktop Installer Launcher (`coa/brain.d/base.yaml.tmpl`)**: Updated the desktop launcher `Exec` command to grant local root X11 access (`xhost +si:localuser:root 2>/dev/null`) and invoke `sudo -E eggs sysinstall`.

## Release Notes: penguins-eggs v26.10.30 - 2026-10-30

This release eliminates the need to download bootloaders on every remastering flight by introducing an FHS-compliant multi-tier lookup hierarchy, bundling bootloaders directly into native packages and AppImage, and persisting fallback caches across runs.

### 🚀 Bootloader Architecture & Offline Remastering
* **Elimination of Runtime Downloads**: Bootloaders are now packaged directly in native distribution packages (`.deb`, `.rpm`, `.apk`, Arch) and AppImage under `/usr/share/penguins-eggs/bootloaders`, enabling completely offline remastering out-of-the-box without network calls.
* **FHS Multi-Tier Cascade Lookup (`coa/pkg/utils/ensure-bootloaders.go`)**: Implemented robust hierarchical fallback resolution:
  1. Packaged system location (`/usr/share/penguins-eggs/bootloaders`)
  2. Local repository assets (`coa/pkg/assets/bootloaders` or `assets/bootloaders` for development)
  3. Persistent system cache (`/var/cache/penguins-eggs/bootloaders`)
  4. Persistent user cache (`~/.cache/penguins-eggs/bootloaders`)
  5. Network retrieval (only as a last resort, extracted into persistent cache to avoid future re-downloads)
* **Replaced Volatile `/tmp` Storage**: Replaced transient `/tmp/coa/bootloaders` with persistent cache paths, preventing bootloader assets from being lost across reboots or cleared by OS temporary file cleanups.
* **Dynamic Template & Script Resolution (`coa/brain.d/base.yaml.tmpl`, `bootloader-copy.sh`)**: The resolved bootloader directory is propagated dynamically via `ctx.BootloadersDir` into Brain workflow templates and helper copy scripts.

### 📦 Multi-Distro Packaging Hardening
* **RPM Auto-Dependency Filter (`coa/pkg/builder/templates/fedora.tmpl`, `opensuse.tmpl`)**: Filtered out `/usr/share/penguins-eggs` from automatic RPM `Requires` and `Provides` generation to prevent embedded cross-architecture bootloader binaries from injecting extraneous dynamic library dependencies (such as foreign `libc.so.6`).
* **Alpine Packaging Safeguards (`coa/pkg/builder/templates/alpine.tmpl`)**: Added `!check !tracedeps !strip` options to bypass `abuild`/`scanelf` binary inspection and prevent corruption or stripping of heterogenous EFI binaries.
* **AppImage & System Staging (`coa/pkg/builder/staging.go`, `packaging/appimage/`)**: Bundled bootloaders into staging workflows, native packaging recipes, and AppImage `install-system` routines.

### 🧬 Census & Telemetry Refinement
* **Lineage & Source Resolution (`coa/pkg/census/identity.go`)**: Prioritized source and live-media squashfs search paths in `DetectParentIDFromSource` before falling back to system parent IDs, ensuring proper multi-generation lineage tracking in live and derived remasters.

## Release Notes: penguins-eggs v26.10.25 - 2026-10-25

This release refactors the `coa/pkg/census` package into dedicated, modular domain files and hardens display server detection (`wayland`, `x11`, `cli`) when `eggs` is invoked under `sudo` or non-systemd environments.

### 🧩 Census Package Modularization (`coa/pkg/census/`)
* **Functional Package Split**: Reorganized the monolithic `census.go` and `census_test.go` into focused, maintainable units:
  - `types.go`: Telemetry data structures (`Payload`, `SystemInfo`, `OptionsInfo`, `StorageInfo`).
  - `identity.go` & `identity_test.go`: Anonymized deterministic `machine-id` generation, multi-generation `parent_id` lineage resolution, SquashFS/ISO injection, and background telemetry dispatch.
  - `detect.go` & `detect_test.go`: Desktop environment normalization, display server sensing, virtualization detection, init system identification, and live source mode inspection.
  - `storage.go`: Block device, filesystem, and disk geometry inspection.

### 🖥️ Sudo-Resilient Display Server Detection
* **Active Socket & Desktop Session Fallbacks (`coa/pkg/census/detect.go`)**: Enhanced `detectDisplayServer()` to accurately identify `wayland` and `x11` sessions even when `sudo` strips `WAYLAND_DISPLAY`, `XDG_SESSION_TYPE`, and `DISPLAY` from the environment:
  - Inspects active Wayland sockets (`/run/user/*/wayland-[0-9]*`) and X11 UNIX domain sockets (`/tmp/.X11-unix/X[0-9]*`).
  - Falls back to desktop-aware heuristics (`hyprland`, `sway`, `cosmic` → `wayland`; `xfce`, `cinnamon`, `mate`, `i3`, `openbox`, `lxde`, `dwm`, `jwm`, `fly` → `x11`) cross-referenced with installed `/usr/share/wayland-sessions` and `/usr/share/xsessions` descriptors.
  - Added `EGGS_WAYLAND_SOCKETS_DIR` and `EGGS_X11_SOCKETS_DIR` environment hooks for isolated unit testing in `detect_test.go`.

## Release Notes: penguins-eggs v26.10.24 - 2026-10-24

This release introduces multi-generation `parent_id` lineage tracking across `remaster` and `sysinstall` flights, adds display server detection (`wayland`, `x11`, `cli`) to the Census telemetry engine, streamlines the anonymous telemetry payload, and enhances hierarchical `custom.yaml` configuration loading.

### 🧬 Census Lineage Tracking (`parent_id`)
* **SquashFS & ISO Lineage Injection (`coa/pkg/census/census.go`, `coa/pkg/worker/mksquashfs.go`, `bootstrap-liveroot.sh`)**: During `remaster`, the host's anonymized deterministic `machine-id` (`GetAnonymizedMachineID`) is written both to the ISO9660 staging tree (`isodir/parent_id`, `isodir/live/parent_id`) and directly inside the Live SquashFS root (`<liveRoot>/etc/penguins-eggs.d/parent-id` via `InjectParentIDToLiveRoot`). Strict path guards prevent modifying `/etc/penguins-eggs.d/parent-id` on the host's real filesystem.
* **Bootloader-Agnostic `sysinstall` Propagation**: Both Krill (`krill.go`, `sysinstall_krill.go`) and Calamares (`router.go`, `sysinstall_calamares.go`) automatically resolve `parent_id` via `DetectParentIDFromSource` from the running Live SquashFS, live media mountpoints, or archive streams (ensuring compatibility with standard boots, GRUB loopback, and Ventoy).
* **Target Persistence & Second-Generation Remasters (`saveTargetPayload`, `remaster.go`)**: `sysinstall` persists `<targetRoot>/etc/penguins-eggs.d/parent-id` onto the newly installed system while purging stale `.census_id` residues. Subsequent `remaster` runs on derived installations (or live sessions) invoke `DetectParentIDFromSource("")` to report their parent lineage while stamping their own UUID as the parent of newly produced ISOs.

### 📊 Display Server Sensing & Telemetry Refinement
* **Display Server Detection (`display_server`)**: Added `detectDisplayServer()` to `SystemInfo` in `coa/pkg/census/census.go`, sensing `wayland`, `x11`, or `cli` across environment variables (`WAYLAND_DISPLAY`, `XDG_SESSION_TYPE`, `DISPLAY`), `loginctl` session types, and Wayland runtime sockets, properly prioritizing Wayland when XWayland sets `DISPLAY`.
* **Streamlined Anonymous Telemetry Payload**: Simplified `OptionsInfo` to report only `clone` status (removing `compression`, `coexist`, and `crypted` properties) and enforced silent telemetry bypass on `--crypted` remaster and installation flights.

### ⚙️ Configuration & Testing
* **Hierarchical `custom.yaml` Merging (`coa/pkg/parser/parser.go`)**: Upgraded `LoadCustomSettings` to merge system-wide `/etc/penguins-eggs.d/custom.yaml` settings with user-level overrides in `~/.config/penguins-eggs/custom.yaml` (supporting both `.yaml` and `.yml` extensions, `XDG_CONFIG_HOME`, and `SUDO_USER` resolution).
* **Unit Test Coverage (`coa/pkg/census/census_test.go`, `coa/pkg/parser/parser_test.go`)**: Added `TestInjectParentIDToLiveRoot`, `TestLineageChainRootToDerivedRemaster`, `TestParentIDTelemetry`, `TestDetectDisplayServer`, `TestAnonymousCensusPayloadStrict`, and `TestLoadCustomSettings_Anonymous`.

## Release Notes: penguins-eggs v26.10.23 - 2026-10-23

This release unifies and expands desktop environment normalization and sensing across all major Linux desktops and compositors for the Census telemetry engine, while integrating an EFI boot fallback safeguard for Debian installations.

### 📊 Census Telemetry & Desktop Sensing
* **Comprehensive Desktop Normalization (`coa/pkg/census/census.go`)**: Implemented canonical normalization for all major desktop environments and modern Wayland compositors (`cinnamon`, `budgie`, `pantheon`, `cosmic`, `gnome`, `kde`/`plasma`, `xfce`, `mate`, `lxqt`, `lxde`, `deepin`/`dde`, `ukui`, `enlightenment`, `hyprland`, `sway`, `i3`, `openbox`).
* **Intelligent Hierarchy & Hybrid Desktop Handling**: Prioritizes `budgie`, `pantheon`, and `cosmic` before generic GNOME matching, correctly categorizing compound sessions like `Budgie:GNOME` and `Pantheon:GNOME`.
* **Universal Session & Window Manager Fallback**: Automatically strips prefixes (`x-`) and session/display server suffixes (`-x11`, `-wayland`, `-xorg`, `-session`), ensuring window managers and compositors (e.g. `qtile`, `bspwm`, `river`, `dwm`) are neatly identified.
* **Extended Desktop Binary Sniffing**: Expanded PATH detection heuristics in `desktopBins` to detect installed sessions including `Hyprland`, `sway`, `i3`, `enlightenment`, `budgie`, `ukui`, `deepin`, and `openbox`.
* **Exhaustive Unit Test Coverage (`coa/pkg/census/census_test.go`)**: Added `TestNormalizeDesktop` table-driven test matrix verifying 44 desktop strings, compound aliases, and edge cases.

### 🥾 Live System Installation & EFI Boot
* **Debian EFI Boot Fallback Safeguard (`coa/brain.d/modules/debian/install.bash.tmpl`)**: Added automated EFI fallback bootloader installation (`bootx64.efi`) for Debian target installations to ensure reliable UEFI booting across diverse firmware implementations.

## Release Notes: penguins-eggs v26.10.22 - 2026-10-22

This release refines desktop environment detection for the Census telemetry engine, filters non-desktop display manager session wrappers, normalizes desktop family aliases, and hardens exclude list generation for unprivileged builds and test suites.

### 📊 Census Telemetry & Desktop Sensing
* **Desktop Session Sanitization (`coa/pkg/census/census.go`)**: Filters out generic display manager session wrappers (`lightdm-xsession`, `xsession`, `default`, `custom`, `ssh`, `none`) from `XDG_CURRENT_DESKTOP`, `DESKTOP_SESSION`, and `XDG_SESSION_DESKTOP`.
* **Standardized Desktop Normalization**: Automatically unifies desktop names into standard families (`plasma`/`kde` → `kde`, `xfce`, `cinnamon`, `mate`, `lxqt`, `lxde`, `budgie`, `ubuntu`/`pop` → `gnome`, `cosmic`, `deepin`/`dde`).
* **Binary Sniffing & Session Prioritization**: Cross-references candidate session desktop entries with installed binaries on `PATH` to accurately distinguish between installed and active desktop environments, falling back gracefully to `cli` on headless/server hosts.
* **Test Isolation via Environment Hooks**: Added `EGGS_XSESSIONS_PATH` and `EGGS_WAYLAND_SESSIONS_PATH` overrides for unit test environments, backed by comprehensive testing in `TestDetectDesktop` (`coa/pkg/census/census_test.go`).

### 🛠️ Engine & Packaging Hygiene
* **Exclude List Permission Resilience (`coa/pkg/planner/create-exclude-list.go`)**: Added `EGGS_EXCLUDE_LIST_PATH` environment override and an automatic fallback to user-writable temporary files (`coa-excludes-*.list`) when writing to `/tmp/coa/excludes.list` fails (e.g. unprivileged unit test execution following root remaster operations).

## Release Notes: penguins-eggs v26.10.21 - 2026-10-21

This release resolves the terminal stuttering during SquashFS creation by restoring transparent TTY inheritance to worker subprocesses, ensures clean log segregation without polluting disk logs with carriage return sequences, and enforces explicit progress reporting for `penguins-gui` streaming.

### ⚡ Engine & TTY Stream Optimization
* **Direct Worker Execution (`oa/src/engine.c`)**: Removed the shell pipeline wrapper (`bash -c "set -o pipefail; coa ell 2>&1 | tee -a /var/log/penguins-eggs.log"`) when dispatching Go worker tasks from the C engine. `oa` now invokes `execlp("coa", "coa", "ell", NULL)` directly.
* **Fluid Progress Refresh**: Restored direct TTY descriptor inheritance (`isatty(1) == 1`) during terminal-based remaster flights. By eliminating the intermediary pipe to `tee`, `mksquashfs` bypasses 4KB/64KB libc block buffering and renders its live compression progress bar smoothly in real time without micro-stutters.
* **Clean Log File Segregation**: Terminated the raw capture of animated `\r` (carriage return) sequences into `/var/log/penguins-eggs.log`. Structured log messages (`[coa]`, `[WARNING]`, `[ERROR]`) are now persisted cleanly and stripped of ANSI escape codes directly by Go's centralized logging system (`coa/pkg/utils/logs.go`).
* **Enforced Progress for GUI Automation**: Explicitly appended the `-progress` flag to `mksquashfs` invocations (`coa/pkg/worker/mksquashfs.go`), guaranteeing steady progress bar emission when stdout is captured via pipes by `penguins-gui`.

## Release Notes: penguins-eggs v26.10.20 - 2026-10-20

This release eliminates false squashfs exclusion warnings at startup on freshly initialized or redirected workspaces (#149), introduces Joliet filesystem support and extensible CLI arguments in the xorriso worker (#152), and updates documentation to reflect the modern companion ecosystem (`penguins-gui` and `penguins-chef`) alongside dynamic census telemetry badges.

### 🧹 Engine & Workspace Cleanup Hygiene
* **Stat-Aware Squashfs Exclusions (`#149`)**: Dynamically resolves the remaster workspace in `GenerateExcludeList` (`coa/pkg/planner/create-exclude-list.go`) and validates `liveroot` existence via `os.Stat` before appending it to `/tmp/coa/excludes.list`. When a workspace is clean, initialized for the first time, or redirected via `--target-dir` / `custom.yaml`, `mksquashfs` no longer emits the misleading warning: `cannot stat /home/eggs/liveroot, because no such file or directory, ignoring`.
* **Safe Destroy Teardown (`eggs destroy`)**: `handledestroy` now honors custom `remaster.work_dir` configurations and checks `os.Stat(workPath)` before attempting physical removal, cleanly notifying when the workspace is already absent.
* **Exclude List Unit Testing**: Added comprehensive unit test coverage (`coa/pkg/planner/create-exclude-list_test.go`) validating dynamic exclusion handling for missing and present `liveroot` folders, custom paths, and backwards-compatible invocations.

### 💿 ISO Mastering & Filesystem Extensions
* **Joliet Extension Support (`#152`)**: Added `-J` and `-joliet-long` flags to the `xorriso` ISO mastering engine (`coa/pkg/worker/xorriso.go`), guaranteeing long Unicode file and folder name compatibility across Windows and older optical disc utilities without path truncation.
* **Extensible Xorriso Invocations (`extra_args`)**: Added support for passing custom arbitrary parameters to the xorriso worker, backed by a comprehensive unit test matrix in `coa/pkg/worker/xorriso_test.go`.

### 📚 Ecosystem & Documentation Modernization
* **Companion Ecosystem Alignment**: Updated README and developer guardrails to highlight `penguins-gui` (lightweight desktop GUI in Go/Fyne) and `penguins-chef` (system provisioning via YAML recipes), retiring legacy references to tailor and wardrobe.
* **Worldwide Census Badges**: Integrated dynamic shields badges into the README linking directly to the real-time telemetry dashboard on `penguins-eggs.net` (tracking remasters, sysinstall events, country adoption, and top distributions).
* **Refined Narrative Structure**: Streamlined the introductory architecture and philosophy documentation to clarify `penguins-eggs` as an agile, C/Go-native remastering and reinstallation system.

## Release Notes: penguins-eggs v26.10.19 - 2026-10-19

This release introduces **Census** — a privacy-first, anonymous telemetry system (`coa/pkg/census`) designed to help map distribution adoption, architectures, desktop environments, and installation modes across the `penguins-eggs` ecosystem — alongside openKylin integration in the automated Proxmox "Furnace" CI pipeline.

### 📊 Census: Anonymous Telemetry & Privacy-First Opt-Out
* **Anonymous Telemetry Engine (`coa/pkg/census`)**: Dispatches lightweight, non-blocking JSON telemetry (`remaster` and `sysinstall` events) to `https://penguins-eggs.net/api/census` with a strict `2.5s` timeout. Network failures or offline environments fail silently without ever delaying or altering CLI execution.
* **Privacy & Multi-Level Opt-Out (`--anonymous`)**:
  - **CLI Flag**: Added `--anonymous` to `eggs remaster`, `eggs sysinstall` (`krill` and `calamares`), `eggs coexist install`, and `eggs wizard`.
  - **Automatic LUKS Privacy Guard**: Encrypted remastering flights (`--crypted`) and installations from LUKS-encrypted live images automatically enforce `anonymous = true`, skipping all telemetry transmission.
  - **Global Opt-Out**: Full support for environment variable (`EGGS_ANONYMOUS=1` / `true` / `yes`) and persistent configuration (`anonymous: true` in `/etc/penguins-eggs.d/custom.yaml`).
* **Transparent Local Payload Inspection (`census.json`)**: Every transmitted payload is saved locally with proper user ownership (`SUDO_UID`/`SUDO_GID` and `PKEXEC_UID` resolution) in `~/.config/penguins-eggs/census.json` and `/etc/penguins-eggs/census.json`, allowing users to inspect the exact data sent.
* **Pre-Umount Emission & Target Root Persistence (`sysinstall`)**:
  - **Krill Pre-Umount Hook (`BeforeUmount`)**: Dispatches `sysinstall` telemetry and persists `census.json` + `.census_id` directly into the newly installed target root (`/etc/penguins-eggs/census.json` and `/home/<user>/.config/penguins-eggs/census.json`) before filesystems are unmounted or an immediate reboot is triggered.
  - **Calamares Chroot Runner Integration**: Emits `sysinstall` telemetry via the `ell` dispatcher at the end of `krill-chroot-runner.sh` while `/tmp/calamares-root-*` is still mounted, preventing reboot preemption and persisting `census.json` into the installed system.
* **Squashfs Exclusion Hygiene**: Added `.census_id` and `census.json` paths to `GenerateExcludeList` so remastered live ISOs never leak the host's telemetry UUID or local payload cache into child images.

### 🏭 Continuous Integration ("The Furnace")
* **openKylin Pipeline & Matrix Alignment**: Added dedicated `.github/workflows/furnace-openkylin.yml` workflow and integrated openKylin (VMID 307) and Ubuntu (VMID 309) into `furnace-all.yml` and the developer CI documentation.

## Release Notes: penguins-eggs v26.10.14 - 2026-10-14

This release introduces native support for **openKylin** and expanded Debian-family derivatives, restores original GNU GRUB installer execution bypassing vendor ESP restrictions, fixes virtual machine mouse alignment in `eggs adapt` via SPICE guest agent resets, enriches live initramfs boot module provisioning, and adds an automated documentation sync pipeline for SourceForge and web mirrors.

### 🐉 openKylin & Derivative Distribution Support
* **Distribution Sensing & brain.d Dynamic Indexing**: Added first-class detection for openKylin (`openkylin`) mapped to the Debian family in `coa/pkg/distro/distro.go`. Introduced dynamic profile index resolution via `brain.d/index.yaml` allowing derivatives to inherit family definitions automatically, alongside expanded static fallbacks for Devuan, Kali, Linux Mint, Pop!_OS, Quirinux, Abellha, Nobara (Fedora), and openSUSE Slowroll / Tumbleweed.
* **Bypass Vendor ESP Hardcoded Lock**: OpenKylin ships a custom Python wrapper around `grub-install` that aborts whenever the target ESP UUID does not match a hardcoded value (`2C9D-17A5`). Eggs now automatically detects diverted or wrapped `grub-install` executables, purges OEM installer hooks (`42_openkylin_multiboot`, `/etc/openkylin-installer`), and restores standard GNU `grub-install` during live system installation, allowing Krill to successfully write EFI bootloaders to newly partitioned disks.
* **Krill Target Device Propagation**: Passed `KRILL_TARGET_DEVICE` and installation mode variables through Krill execution chroots and worker environments, ensuring robust device fallback during bootloader installation when `grub-probe` cannot resolve the disk automatically.

### 🖥️ Display Adaptation & Guest Agent Integration
* **Automatic SPICE Mouse Realignment (`eggs adapt`)**: Solved mouse pointer coordinate desynchronization following dynamic `xrandr` resolution changes inside virtual machines (KVM/QEMU). `eggs adapt` now detects and restarts `spice-vdagent`, instantly realigning the cursor and input bounding box without requiring a session logout/login.

### 📦 Packaging & Live Boot Initialization
* **Debian/Ubuntu Initramfs Module Assurance**: Enhanced `distro_initramfs_cmd` in `remaster.bash.tmpl` to dynamically generate `/boot/oa-initrd.img` and ensure required virtual storage and live filesystem modules (`virtio_pci`, `virtio_blk`, `virtio_scsi`, `isofs`, `overlay`) are explicitly registered in `/etc/initramfs-tools/modules`.
* **Packaging Dependency Optimization**: Replaced legacy or unavailable initramfs package references with `busybox-initramfs | busybox-static` in Debian packaging definitions, and integrated `libcrypt-dev` into local developer toolchains.

### 🌐 Documentation & Mirror Synchronization
* **SourceForge & Web Mirror Sync Pipeline**: Added `upload/sync.py` and `make sync-upload` to automatically mirror documentation from `upload/sourceforge` to `upload/penguins-eggs.net`.
* **UTF-8 HTML Generation & Modern Typography**: Generates clean, responsive HTML documentation with UTF-8 character encoding, Apache `.htaccess` directives to prevent charset mojibake, and updated links to official penguins-eggs portals.

## Release Notes: penguins-eggs v26.10.7 - 2026-10-07

This release standardizes the default EFI System Partition (ESP) sizing across Krill and Calamares to 512 MiB, avoiding disk waste while guaranteeing reliable bootloader headroom for Arch and other distributions, and integrates official repository configuration into CI workflows.

### 🦐 Installer & EFI System Partition
* **Standardized 512 MiB ESP Default**: The default EFI System Partition size is now set to **512 MiB** across Krill's automated whole-disk partitioning (`runErase` in `partition.go`) and Calamares module templates (`partition.conf.tmpl`). This guarantees full compatibility and safety for distributions using `systemd-boot` (such as Arch Linux / Kiro profiles) where kernels and initramfs reside in the ESP, while keeping disk usage lean and aligned with Coexist multi-boot slots.

### 🏭 Continuous Integration ("The Furnace")
* **Repository Provisioning**: Added automatic configuration of the official penguins-eggs repository before remastering flights in the Furnace core pipeline workflow (`furnace-core.yml`).

## Release Notes: penguins-eggs v26.10.5 - 2026-10-05

This release introduces dynamic live user configuration and root password synchronization for standard remasters, optimizes xz compression performance on non-x86 architectures, fixes Calamares `machine-id` setup on non-systemd systems, and improves bootloader download resilience.

### 👤 Live User & Credentials Handling
* **Configured Live User**: `remaster.user` from `custom.yaml` is now respected across the installer and live system stack (`removeuser.conf`, SUDO_USER fallback, live sudoers template, GECOS and `/home/<user>` in native C engine), eliminating orphan "live" user accounts when a custom live user is configured (#145, #147).
* **Live Root Password Synchronization**: In standard remaster mode, root's password in the live `/etc/shadow` is automatically synchronized with the live user's password (if root is password-enabled on the distribution), ensuring the live ISO does not inherit the host master's root password (#147).

### ⚡ Squashfs & Architecture Optimizations
* **Target-Aware BCJ Filter**: The `-Xbcj x86` filter for `mksquashfs` is now applied only on x86/amd64 systems. On non-x86 architectures (such as ARM64 and RISC-V), this halves the xz compression duration by skipping redundant dual-pass filtering on non-x86 code (#148).
* **Compression Configuration**: Clarified `custom.yaml` settings regarding xz (which uses optimal 1M dictionary/blocks) and corrected the valid level range for zstd (1-22).

### 🛠️ Installer & System Stability
* **Non-Systemd Machine-ID (Calamares)**: Detected init system now takes precedence over costume overlay configurations, preventing Calamares on non-systemd distributions (e.g. Devuan) from aborting with exit code 127 when calling `systemd-machine-id-setup` (#147).
* **Bootloader Download Timeout**: Increased HTTP client timeout from 30s to 5m in `EnsureBootloaders`, preventing transfer timeouts (`context deadline exceeded`) on slow or high-latency network connections (#146).

## Release Notes: penguins-eggs v26.9.29 - 2026-09-29

* **Debian/Ubuntu installer dependencies**: Declare `fdisk` as a required package, ensuring the `sfdisk` executable is installed with eggs on Debian, Ubuntu, and derivatives such as Zorin.
* **Live and installed system locale**: Preserve the source system's locale in live boot parameters and avoid network-dependent language fallbacks in Krill.
* **Documentation**: Update companion GUI guidance and Coexist source links.
* **Packaging CI**: Stop generating AppImage artifacts; retain native distribution packages.

## Release Notes: penguins-eggs v26.9.24 - 2026-09-24
This release fixes Calamares custom branding template rendering in `sysinstall` (#140), introduces openSUSE support for Coexist multi-boot installations, adds non-interactive LUKS passphrase automation, strengthens Polkit security for system cloning, and refines distro-specific remastering rules.

### 🎨 Calamares & Installer Branding Overlays (Fixes #140)
* **Dynamic Template Rendering for Overlays**: When a custom vendor or user branding overlay is placed at `/etc/penguins-eggs.d/branding/calamares/branding` mirroring `branding.default`, any `branding.desc.tmpl` is now properly parsed and rendered with dynamic `BrandingConfig` variables (`ProductName`, `Version`, URLs, etc.) into `branding.desc`, cleaning up the `.tmpl` file.
* **Full Overlay Honor**: Custom `productName`, images, styles, and modern Calamares `slideshowAPI: 2` settings are now fully applied in `eggs sysinstall`, fixing the bug where Calamares fell back to generic "eggs" defaults.
* **Branding Path Fallbacks & Protections**: Added robust discovery for `/etc/penguins-eggs.d/branding/calamares` and legacy `/etc/penguins-eggs.d/brain.d/assets/calamares`. Protected Calamares branding directories from being polluted by module definitions.
* **Clear User Feedback**: Added centralized logging (`utils.LogNormal`) confirming when custom Calamares branding is detected and applied.

### 🦎 Coexist Multi-Boot: openSUSE Support
* **openSUSE Bootloader Isolation**: Enabled Coexist slot installations for openSUSE with isolated GRUB bootloader configuration and vendor identification.

### 🔒 Security, Polkit & Encryption Automation
* **Non-Interactive LUKS Passphrase**: Added support for the `EGGS_LUKS_PASSPHRASE` environment variable, enabling fully automated, non-interactive encrypted remastering flights in CI/CD pipelines and scripts.
* **Polkit Admin Authentication**: Enforced administrator authentication (`AUTH_ADMIN`) via Polkit for system cloning (`--clone`) and crypted cloning (`--crypted`) actions to safeguard host user data.

### 🐧 Distro Optimizations & Remastering Cleanups
* **Fedora Exclusions & SELinux Advice**: Excluded Fedora rescue kernel images and `dnf` cache directories from live squashfs builds; recommended SELinux permissive mode during checks on Fedora to avoid runtime blocks.
* **Alpine Linux Dependency Templates**: Refined Alpine packaging and dependency templates.

## Release Notes: penguins-eggs v26.9.17 - 2026-09-20
This release introduces full support for **Pre-partitioned disk** installations in Krill with multi-ESP dual-boot and separate `/home` preservation, adds `--target-dir` redirection for remastering flights, modernizes MCP logging, and improves overall installer reliability.

### 🦐 Krill: Pre-partitioned Disk Installation & Dual-Boot Enhancements
* **Pre-partitioned Mode**: Evolved the legacy "Replace a partition" mode into the comprehensive **"Pre-partitioned disk"** mode, designed for advanced partitioning workflows (e.g. prepared via GParted, cfdisk, or dual-boot setups).
* **Multi-ESP & Dual-Boot Protection**: In UEFI systems with multiple EFI System Partitions (e.g., Windows ESP alongside a dedicated Linux ESP), Krill automatically detects all ESPs, intelligently pre-selects the Linux/secondary ESP, and guarantees that Windows ESPs and other existing bootloaders remain completely untouched.
* **Separate Existing `/home` Preservation**: Added support for attaching an existing `/home` partition. The user can mount their dedicated home partition, which is preserved without formatting, integrated into `/etc/fstab`, and protected from user deletion modules.
* **Granular Safety & Candidate Filtering**: Automatically filters out Windows system partitions (MSR, Windows C:, BitLocker, Recovery) from Root candidate lists. The summary view clearly specifies that only the Root partition is formatted while Home and other partitions are strictly preserved.

### 🍳 Remastering: External Target Directory & Artifact Redirection
* **`--target-dir` Flag**: Added `-t` / `--target-dir` to `eggs remaster`, allowing users to redirect the build nest (`isodir`) and final ISO output to an external directory, secondary disk, or network share. This solves disk space limitations on hosts with small root or `/home` volumes.
* **Clean Remaster Trees**: Excluded the `.disk` metadata directory from squashfs builds to prevent carrying over stale installer artifacts from previous flights.

### 🤖 Model Context Protocol (MCP) & Agent Protocol
* **Modernized Log Path**: Standardized the daemon and runtime log location to `/var/log/penguins-eggs.log` and exposed the unified `eggs://log` MCP resource.
* **Autonomous Diagnosis Protocol**: Added a conditional log inspection protocol in `AGENTS.md` guiding AI agents to autonomously diagnose errors from logs only upon non-zero exit codes while reporting cleanly on success.

### 🛡️ Usability & Reliability
* **Squashfs Preflight Guidance**: Improved `eggs sysinstall` to detect missing squashfs images upfront when run on a host system, advising the user to first execute `eggs remaster`.
* **Clean Terminal Summary**: Refined and simplified the Coexist summary screen layout for enhanced legibility across different terminal dimensions.

## Release Notes: penguins-eggs v26.9.16 - 2026-09-16
This release brings full end-to-end support for installing system clones (`--clone`) into **Coexist** slots, eliminates machine-id duplication across virtual machines / hypervisors, and refines the Pure Slots user documentation with comprehensive visual diagrams.

### 👥 Krill: Clone Mode Support for Coexist
* **Dynamic Sibling Mode Discovery**: Krill now inspects `sibling.yaml` directly from the target squashfs image being installed instead of assuming the running host's mode.
* **Preservation of Cloned Users & Display Manager**: When installing a clone image, Krill automatically bypasses the `users`, `removeuser`, and `displaymanager` modules. Cloned user accounts, passwords, home directories, and desktop session settings are completely preserved without prompting or risking unintended deletions.
* **Strict Source Validation**: Rejects unreadable or corrupted squashfs markers upfront before launching the installer, preventing silent fallback to standard mode.

### 🆔 Unique Machine-ID & Hypervisor Collision Prevention
* **Cryptographic 128-bit Machine-ID**: Krill explicitly generates a random 128-bit hexadecimal machine-id at install time rather than leaving an empty file.
* **Hypervisor Duplication Fix**: Prevents systemd from falling back to the hypervisor's DMI `product_uuid` under KVM/Proxmox, ensuring Coexist clones residing on the same virtual machine receive distinct machine IDs.
* **D-Bus Integration & Entropy Isolation**: Automatically provisions the `/var/lib/dbus/machine-id` symlink and excludes `/var/lib/systemd/random-seed` from squashfs builds to ensure clean cryptographic seeding.

### 📚 Documentation & Developer Workflows
* **Pure Slots Visual Guide**: Added illustrated diagrams detailing disk layouts and partition schemes to the Coexist user manual (`DOCS/2-user-manual/5-coexist.md`).
* **Real-World Journey Workflow**: Documented the complete end-to-end host-to-clone development and verification flight in `DOCS/3-developer-manual/workflow/viaggio-coexist-2026-09-16.md`.

## Release Notes: penguins-eggs v26.9.15 - 2026-09-15
This release radically simplifies Krill's **Coexist** multi-boot architecture based on multi-disk real-world testing. The complex `SHARED_HOMES` and bind-mount architecture has been completely replaced by a **"Pure Slots"** design, accompanied by the new dedicated **`eggs coexist`** CLI command suite and dynamic Coexist detection in Krill.

### 🦐 Krill: Pure Slots Multi-Boot Architecture
* **Pure Slots Layout**: A Coexist drive now consists solely of 1 ESP (512 MiB FAT32) + N ROOT slots (ext4 or btrfs) with uniform sizing (default 10 GiB), GPT PARTLABEL `coexist-N`, and filesystem labels `rootN`.
* **Native, Independent `/home`**: Removed `SHARED_HOMES` and bind-mount mechanisms (`/srv/homes/<id>`). Each distribution maintains its own self-contained `/home` within its root filesystem, eliminating cross-distribution UID/GID permission collisions and artificial partition size constraints.
* **Unlimited Coexist Disks**: Because disks are now completely self-contained with no global singleton `SHARED_HOMES` label, any number of Coexist disks can coexist in the same machine without label or dependency conflicts.
* **Simplified Command Interface**: Removed obsolete `--unattended`, `--target-part`, `--home-part`, and `--id` flags in favor of interactive and structured slot management.

### 🧭 New `eggs coexist` Command Suite
* **`eggs coexist init <device>`**: Initializes a physical disk for Coexist with UEFI GPT layout (512 MiB ESP and uniform ROOT slots). Supports `--size` (GiB, default 10), `--fstype` (ext4/btrfs), and `-y`/`--yes` to bypass interactive confirmation. Includes strict safety guards against wiping live media or active host disks.
* **`eggs coexist info [device]`**: Inspects connected block devices and displays a clean table of Coexist disks, ESP details, slots, filesystems, labels, and availability status (Available vs. Installed with System ID).
* **`eggs coexist install [slot]`**: Launches the Krill installer directly in Coexist mode to install the current system into a Coexist slot. Can optionally target a specific slot (e.g., `/dev/sda2`).

### ⚡ Krill: Dynamic Coexist Detection & Smart Slot Identity
* **Dynamic Mode Detection**: Krill scans connected disks on startup; if any Coexist-formatted disk is detected, the "Coexist" partitioning mode is automatically made available and pre-selected, even when launched from an installed host without explicit flags.
* **Automatic System Name (ID)**: Krill automatically proposes a standardized `<part>-<distro>` System Name (ID) (e.g. `sda2-debian`, `sdb3-arch`) adhering to ext4 16-character label limits, while still allowing full manual customization.

## Release Notes: penguins-eggs v26.9.14 - 2026-09-14
This release consolidates and matures the **Coexist** multi-boot architecture in Krill, introducing host-to-disk installations directly from installed systems, automated UEFI NVRAM boot entry registration, host bootloader synchronization, unattended non-interactive deployment, and flexible shared or local `/home` storage configurations with robust device protections.

### 🦐 Krill: Host-to-Disk Coexist Deployment & Unattended Automation
* **Installed Host Deployment (`--coexist`)**: Extended `eggs sysinstall` and `eggs sysinstall krill` to allow installing a distribution directly from an already running, installed host system without requiring live boot media.
* **Automatic Squashfs Discovery**: Automatically detects local remaster squashfs images located at `/home/eggs/isodir/live/filesystem.squashfs` when deploying from an installed host.
* **Unattended Coexist Deployment**: Added `--unattended` support for non-interactive Coexist installations featuring automatic available root slot detection, poweroff suppression, and automated completion.
* **CLI Parameterization for Automation**: Introduced `--target-part`, `--id`, and `--home-part` command-line flags to enable fully scripted, non-interactive deployments.

### 🥾 UEFI Firmware NVRAM Registration & Bootloader Sync
* **Automatic UEFI NVRAM Registration**: Integrated direct UEFI NVRAM boot entry registration (`efibootmgr`) via `RegisterCoexistNVRAM` before filesystem unmount, ensuring Coexist boot entries are registered into system firmware.
* **Orphaned Slot Autodiscovery**: Automatically scans the ESP for existing unlisted Coexist installations and registers them into firmware NVRAM.
* **Host Bootloader Synchronization**: Automatically invokes host bootloader reconfiguration (`update-grub`, `grub-mkconfig`, or `grub2-mkconfig`) upon completing a Coexist installation from an installed host.

### 💾 Flexible Storage Architecture & ROOT Protections
* **Optional Shared vs. Local `/home`**: Coexist now supports keeping `/home` directly on the root partition or mapping it to a shared `/home` partition (`/srv/homes/<id>`).
* **`SHARED_HOMES` Autodiscovery**: Scans all connected disks and block devices for an ext4 `SHARED_HOMES` partition with `blkid` and `PARTLABEL` support, preventing duplicate filesystem labels.
* **External HOME Partition Support**: Allows reusing a pre-existing ext4 partition on another disk as shared HOME without reformatting or resizing.
* **Strict ROOT Protections**: Explicitly prevents selecting `SHARED_HOMES`, ESP, swap, live media devices, read-only partitions, or active/busy mounts as root target slots.
* **Strict Disk & ESP Binding**: Binds Coexist ROOT and ESP strictly to the selected target disk, blocking cross-device partition mismatches.

### 🖥️ Interface & Usability Refinements
* **Separated Preparation & Installation Flows**: Distinct user paths for disk preparation (`Prepare a disk for multiple distributions`) and installation (`Install a distribution on an existing disk`).
* **Console Viewport Optimization**: Fine-tuned layout and form rendering to guarantee complete visibility on standard 80×24 consoles without clipping.
* **Increased Default Slot Sizing**: Raised default root slot allocation to 10 GiB (configurable from 4 GiB upwards).

## Release Notes: penguins-eggs v26.9.13 - 2026-09-13
This release introduces the experimental **Coexist** multi-boot installation mode in Krill (the native TUI installer), allowing multiple Linux distributions to share a disk and common `/home` namespace with isolated UEFI GRUB configurations. In addition, `eggs config` now features interactive installer selection with automatic Calamares dependency installation on save.

### 🦐 Krill: Experimental "Coexist" Multi-Boot Mode
* **Multi-Distribution Layout Architecture**: Added Coexist partitioning and installation support allowing several Linux distributions to reside on independent root slots (`ROOT1`, `ROOT2`, `ROOT3`, etc.) while sharing a unified `/home` partition (`/srv/homes/<id>`) on UEFI systems.
* **Coherent Identity Mapping**: Enforces a clean 1-to-1 convention: `Installation ID = ROOT filesystem label = EFI directory (EFI/<id>) = HOME namespace (/srv/homes/<id>)`, ensuring each distribution maintains an isolated UEFI bootloader and clean per-system home storage.
* **Disk Initialization Wizard**: Integrated an interactive `Initialize disk for Coexist` workflow in Krill to prepare an ESP (512 MiB), multiple root slots (customizable from 4 GiB upwards, default 8 GiB), and dedicate the remaining disk space (>16 GiB) for shared `/home`.
* **Safe Slot Reinstallation & Previous Cleanup**: When replacing or reinstalling an occupied slot, Krill detects previous Coexist labels and purges the old installation's EFI directory, NVRAM boot entries via `efibootmgr`, and `/srv/homes/<old_id>`, displaying a clear `PURGE PREVIOUS` warning in the confirmation summary.
* **Rigorous Preflight Validations**: Performs extensive preflight checks for UEFI firmware, supported distribution families (Debian, Arch and Manjaro families), storage layout geometry, block device collision detection across all attached disks, and mount safety before any writes occur.
* **Manjaro Coexist Support**: Enabled Manjaro and recognized derivatives, including explicit BigLinux and BigCommunity detection. The shared Arch/Manjaro bootloader dispatcher selects GRUB for Coexist with the chosen EFI identity, preserving sibling EFI directories and `EFI/BOOT`; missing UEFI or a mounted ESP stops bootloader installation. Added simulated template and family-detection coverage; VM boot validation remains pending.
* **Documentation**: Added comprehensive technical documentation and review in `DOCS/4-krill-coexist-mode.md`.

### ⚙️ Configuration TUI: Selectable Installer & Calamares Auto-Install
* **Interactive Installer Selection**: Made the `Installer` field navigable and selectable in `eggs config` TUI, allowing users to toggle between `‹ krill ›` and `‹ calamares ›`.
* **Automated Calamares Installation**: If `calamares` is selected on Debian-based hosts but not currently present, the TUI displays a `(install on save)` indicator and automatically installs it via `apt-get` upon saving.
* **Persistent Preference**: Preserves the configured installer setting in `/etc/penguins-eggs.d/custom.yaml` regardless of whether the binary is pre-installed at configuration load time.

## Release Notes: penguins-eggs v26.9.11 - 2026-09-11
This release refines console output during the bootloader verification stage of remastering by eliminating redundant log messages, and updates configuration header comments in `custom.exclude.list` to clarify include/exclude semantics for live ISO filesystem generation.

### 📦 Bootloader Download Feedback
* **Streamlined Console Output**: Removed duplicate log messages when downloading bootloaders during `eggs remaster`, presenting a clean "Downloading bootloaders..." status only when an actual download is necessary.

### 📝 Configuration Clarification
* **Custom Exclude List Documentation**: Clarified header instructions in `/etc/penguins-eggs.d/custom.exclude.list` (`coa/pkg/assets/configs/custom.exclude.list`) detailing that paths are excluded from `filesystem.squashfs` by default and commenting them out includes them in the live image.

## Release Notes: penguins-eggs v26.9.10 - 2026-09-10
This release introduces a dedicated "Replace a partition" installation mode in Krill (the native TUI installer) allowing safe installations into existing partitions alongside other operating systems, and restores complete compatibility for Garuda Linux and Arch-family dracut systems across live ISO remastering and disk installation with Calamares and Krill.

### 🦐 Krill: "Replace a Partition" Installation Mode
* **Targeted Partition Replacement**: Added an interactive partition selector in Krill allowing users to install the system into a chosen existing partition without repartitioning or wiping the entire disk, preserving other operating systems and partitions.
* **Automated ESP & Subvolume Handling**: Automatically detects and mounts the system EFI System Partition (ESP) on UEFI systems and configures clean mount layouts and bootloader entries for the replaced root partition.

### 🦅 Garuda Linux & Dracut Live Remastering & Installation Fixes
* **Live Storage & Boot Modules in Dracut**: Enforced explicit kernel module bundling (`--add-drivers "sr_mod iso9660 squashfs loop overlay"`) and kernel version matching (`--kver "$KERNEL_VERSION"`) during live initramfs generation on Garuda Linux and EndeavourOS, guaranteeing seamless live media boot without dropping into dracut emergency shells.
* **Installer Initramfs Naming & Bootloader Compatibility**: After generating the target initramfs via dracut during disk installation, automatically links standard Arch kernel image names (`/boot/initramfs-$PKG_NAME.img` such as `initramfs-linux-zen.img` and `/boot/initramfs-$SUFFIX.img`), enabling GRUB (`/etc/grub.d/10_linux`), Limine, and systemd-boot to detect the initramfs and configure bootloader entries properly.
* **Deterministic Distro Mapping**: Restored explicit mapping for Arch Linux derivatives (`garuda`, `endeavouros`, `cachyos`, `archcraft`, `rebornos`) in `coa/brain.d/index.yaml` and `coa/pkg/distro/distro.go`, ensuring direct recognition without relying solely on fallback resolution.

## Release Notes: penguins-eggs v26.9.9 - 2026-09-09
This release addresses Calamares automatic partitioning issues on GPT/UEFI systems (resolving root partition calculation failures on Ubuntu Noble / Linux Mint 22.x) and guarantees universal desktop installer icon resolution by adding fallback installation into `/usr/share/pixmaps` and refreshing the hicolor icon cache in the live filesystem.

### 💿 Calamares Partitioning & GPT/UEFI Layout Fix
* **Deterministic Root Partition Layout**: Explicitly defined `partitionLayout` with `mountPoint: "/"` and `size: 100%` in `coa/pkg/sysinstall/setup/template/partition.conf.tmpl`. This resolves an upstream geometry calculation bug in Calamares 3.3.5 (shipped with Ubuntu 24.04 Noble and Linux Mint 22.x) where automatic partitioning failed to allocate the root partition on GPT disk layouts.
* **Cross-Distribution Installation Parity**: Validated and tested end-to-end installation flights across Debian (Trixie, Calamares 3.3.14) and Linux Mint 22.3 (Noble, Calamares 3.3.5).

### 🎨 Universal Icon Resolution in Live Environment
* **Direct Pixmaps Fallback**: Injected `penguins-eggs.svg` (and active costume branding `penguins-eggs.png`) directly into `/usr/share/pixmaps/` within `coa/brain.d/base.yaml.tmpl` (step 15 `eggs-icon`), ensuring that desktop managers (XFCE Thunar/xfdesktop, Cinnamon Nemo, MATE Caja, GNOME, etc.) immediately resolve `Icon=penguins-eggs` via XDG filesystem fallback without relying on pre-compiled theme caches.
* **Hicolor Icon Cache Refresh**: Added automatic execution of `gtk-update-icon-cache` inside the live root chroot, ensuring the newly injected scalable icon is properly indexed in `/usr/share/icons/hicolor/icon-theme.cache`.

## Release Notes: penguins-eggs v26.9.5 - 2026-09-05
This release introduces dynamic Calamares version detection (supporting both legacy Calamares 3.2.x on Debian Bookworm / Devuan Daedalus and modern Calamares 3.3.x on Debian Trixie / Ubuntu Noble / Arch / Fedora), providing specialized `mount.conf` templates for full backwards and cross-distribution installer compatibility.

### 🐧 Calamares 3.2 & 3.3 Dynamic Compatibility
* **Dedicated Mount Templates**: Split `mount.conf` into version-specific templates `mount.conf.3.2.tmpl` (using scalar mount options and `extraMountsEfi` for 3.2.x compatibility) and `mount.conf.3.3.tmpl` (featuring array mount options, `btrfsSubvolumes`, and `efi: true` for 3.3.x).
* **Headless & Package Manager Detection**: Implemented robust detection querying distribution package managers (`dpkg-query`, `pacman`, `rpm`) and falling back to headless offscreen execution (`QT_QPA_PLATFORM=offscreen calamares --version`), preventing Qt display abort errors when running under `sudo` or in terminal environments.
* **Unit Test Coverage**: Added comprehensive test cases in `coa/pkg/sysinstall/setup/mount-conf_test.go` covering version string parsing and template rendering for both Calamares generations.

## Release Notes: penguins-eggs v26.9.4 - 2026-09-04
This release consolidates live-system identity into a layered branding model, with a complete built-in default and optional `penguins-tailor` overrides. It also removes the historical assets and Calamares vendor hooks from `brain.d`, leaving distribution logic separate from visual identity.

### 🎨 Layered Branding Architecture
* **Packaged Default Branding**: Added `/etc/penguins-eggs.d/branding.default` with the standard installer launcher, application icon, live boot artwork, and Calamares presentation.
* **Tailor Overlay**: The optional `/etc/penguins-eggs.d/branding` supplied by a costume now cleanly overrides the packaged defaults for the live desktop, boot menus, and Calamares branding.
* **Dynamic Installer Launcher**: Standardized launcher templates around `pkexec eggs sysinstall`, with terminal behavior rendered for the selected installer.
* **Safe Package Permissions**: Normalized packaged asset permissions by removing group and other write bits while preserving executable files.

### 🧹 Brain Asset Removal
* **Removed Historical Assets**: Deleted `coa/brain.d/assets`; splash images and boot themes now come exclusively from active or default branding.
* **Removed Obsolete Vendor Hooks**: Deleted the legacy Calamares `finish.sh`, `users.conf`, weak-password marker, and menu-string override paths tied to `brain.d/assets`.
* **Bootloader Alignment**: Updated Arch-family Limine and openSUSE installers to use the active branding first and `branding.default` as fallback.

### ✅ End-to-End Validation
* Built and boot-tested ISO images both without a Tailor costume and with a Tailor branding overlay.
* Verified successful C/Go compilation, Go tests, Debian package generation, and absence of `brain.d/assets` from the resulting package.

## Release Notes: penguins-eggs v26.8.29 - 2026-08-29
This release introduces an interactive remaster wizard (`eggs wizard` / `eggs remaster -w`), decouples the wardrobe/costumes subsystem to the standalone `penguins-tailor` companion CLI, hardens Debian/Ubuntu initramfs generation and live-tools handling in Krill sysinstall, speeds up installed system startup (disabling wait-online services and zeroing GRUB recordfail timeout), extends XDG skel profile cloning to Openbox desktop sessions, and refines documentation across the suite.

### 🧙 Interactive Remaster Wizard & Compression Selector
* **Interactive Wizard CLI**: Added `eggs wizard` and the `-w` / `--wizard` flag to `eggs remaster` (`coa/pkg/cmd/wizard.go`, `remaster.go`), providing a guided 3-step interactive TUI for selecting remaster flight mode (Standard, Clone, Crypted) and SquashFS compression levels (Fast, Standard, Maximum).
* **Direct Compression Flag**: Added `-c` / `--compression` flag to `eggs remaster` to dynamically adjust SquashFS compression algorithm and ratio directly from CLI invocations.
* **CLI Uniformity (eggs as Primary Command)**: Standardized root command usage, examples, error suggestions, and man pages across all commands to consistently present `eggs` instead of internal `coa` references.
* **Unit Testing**: Added test coverage in `coa/pkg/cmd/wizard_test.go` to validate wizard argument parsing and interactive selection logic.

### ✂️ Ecosystem Decoupling: Standalone penguins-tailor
* **Wardrobe Removal & Replacement**: Removed legacy in-tree `wardrobe` commands and `coa/pkg/tailor` implementation from `penguins-eggs`, fully replacing them with the new standalone package [penguins-tailor](https://github.com/pieroproietti/penguins-tailor) (providing the `tailor` CLI command).
* **Dedicated Companion Tool**: Delegated desktop customization, costume wear, and accessory configurations to the external standalone companion CLI [penguins-tailor](https://github.com/pieroproietti/penguins-tailor) (`tailor` command), drawing from the [penguins-wardrobe](https://github.com/pieroproietti/penguins-wardrobe) ateliers.
* **Clean Architectural Boundaries**: Focused `penguins-eggs` strictly on core live system generation, ISO remastering, and deployment engines.

### 🌀 Debian/Ubuntu Initramfs & Krill Sysinstall Hardening
* **Live-Tools Diversion Bypass**: Bypassed the `live-tools` initramfs wrapper during Krill target disk installation (`coa/brain.d/modules/debian/install.bash.tmpl`) by executing `/usr/sbin/update-initramfs.orig.initramfs-tools` or creating temporary `/.live-build`, ensuring full initramfs regeneration for all installed kernels (`-k all`).
* **Dynamic Resume / Swap UUID Resolution**: Automatically parsed `/etc/fstab` in Krill target installation to extract swap partition UUID and set `RESUME=UUID=<id>` in `/etc/initramfs-tools/conf.d/resume`, preventing boot delays and missing resume device warnings on installed systems.
* **Sanitized Live Root Resume**: Enforced `RESUME=none` during live system sanitization in `/home/eggs/liveroot` to ensure reliable live ISO boot behavior.
* **Preserved Live-Boot Initrd in Remaster**: Streamlined Debian live ISO remastering (`coa/brain.d/modules/debian/remaster.bash.tmpl`) by directly leveraging host `live-boot` initrd without redundant regeneration steps.
* **Universal Kernel & Initrd Copy**: Enhanced kernel and initrd copy routines in `remaster.bash.tmpl` to locate versioned files in `$LIVEROOT/boot/` with automatic fallback.

### ⚡ System Startup & Bootloader Optimizations
* **GRUB Recordfail Timeout Elimination**: Injected `GRUB_RECORDFAIL_TIMEOUT=0` into `/etc/default/grub` across installed systems to eliminate the 30-second hang on subsequent reboots after an ungraceful shutdown.
* **Disabled Blocking Network Wait-Online Services**: Automatically masked/disabled `systemd-networkd-wait-online.service` and `NetworkManager-wait-online.service` on installed targets, drastically reducing system boot times on offline or slow network configurations.
* **Hardened Worker Shell PATH**: Ensured complete standard PATH environment `/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin` in `coa/pkg/worker/shell.go`.

### 🪟 XDG Desktop Profiles & Openbox Support
* **Openbox Session Support**: Extended desktop session detection in `HandleSkel()` (`coa/pkg/xdg/skel.go`) to recognize Openbox sessions (such as Mabox Linux), correctly synchronizing Openbox, Tint2, and Conky desktop configurations into `/etc/skel`.

### 📚 Documentation & Architecture Specs
* **MCP Integration Specs**: Added comprehensive developer documentation for the Model Context Protocol architecture in `DOCS/3-developer-manual/architecture/8-mcp.md` and user manual guides.
* **Ecosystem Reference Updates**: Updated documentation, manpages, and `AGENTS.md` guidelines to reflect `penguins-tailor` and `penguins-wardrobe` ateliers workflows.

## Release Notes: penguins-eggs v26.8.14 - 2026-08-14
This release introduces BIOS filesystem restriction to ext4 in Calamares partition configuration, Model Context Protocol (MCP) server integration for AI-assisted workflows, streamlined "Just-ISO" bootloader and packaging architecture, full RISC-V / Spacemit K1 (MUSE-Book) hardware support, multi-architecture builder hardening, and a restructured documentation suite.

### 💿 Calamares & BIOS Partition Configuration
* **BIOS Ext4 Enforcement**: Restricted `availableFileSystemTypes` in `partition.conf` strictly to `ext4` on standard BIOS (`msdos` partition table) systems (`coa/pkg/sysinstall/setup/partition-conf.go`), preventing incompatible filesystem selections on legacy BIOS installations while maintaining full dynamic filesystem discovery on UEFI (`gpt`).
* **Btrfs Mount Optimization**: Enhanced default Btrfs mount options in `mount.conf.tmpl` with `compress=zstd:1`, async discard (`discard=async`) on SSDs, and `autodefrag` on HDDs.
* **Unit Test Coverage**: Added unit tests in `coa/pkg/sysinstall/setup/partition-conf_test.go` to validate `partition.conf` generation and filesystem filtering across firmware modes.

### 🤖 Model Context Protocol (MCP) Integration
* **Native MCP Server**: Implemented a built-in Model Context Protocol server in `coa/pkg/mcp/` (`server.go`, `manager.go`, `types.go`), enabling AI assistants and LLMs to interact with `penguins-eggs` directly via standardized MCP tools and resources.
* **MCP CLI Management**: Added `eggs mcp start`, `eggs mcp stop`, `eggs mcp status`, `eggs mcp enable`, and `eggs mcp disable` commands for full background daemon lifecycle control.

### 🚀 ISO Engine & Bootloader Consolidation
* **Consolidated Bootloader Staging**: Refactored `bootloader-copy.sh` and distribution module scripts across Alpine, Arch-family, Debian, Fedora, and openSUSE (`coa/brain.d/modules/`) for unified EFI/BIOS bootloader staging and reliable live booting.

### 💻 RISC-V & Spacemit K1 (MUSE-Book) Port
> Note: I have just a Spacemit Musebook M1 unable to boot on UEFI, so unfortunately can't test and debug ISO images, this need Spacemit k3 processor and I don't have it. 

* **6-Partition Layout & bootfs**: Added full support for Spacemit K1 partition layout in Krill (`coa/pkg/sysinstall/krill/engine/partition.go`), provisioning `bootinfo`, `fsbl`, `env`, `opensbi`, `uboot`, `bootfs`, and `rootfs`.
* **U-Boot & NVMe Integration**: Implemented NVMe boot scanning and U-Boot environment templating (`spacemit/env_k1-x.mustache`, `env_k1-x.26.3.11.mustache`).
* **sfdisk Alignment & Fallback**: Configured `first-lba: 256` in sfdisk partition generation for GPT alignment and implemented sfdisk fallback when `sgdisk` is unavailable.
* **Kernel Symlink Resolution**: Resolved versioned kernel paths and symlinks for U-Boot execution in Krill's `runSystem()`.
* **Hardware Tooling & Guides**: Added Wi-Fi autoconnect scripts and comprehensive installation documentation under `spacemit/DOCS/`.

### 📦 Multi-Arch Builder & CI Hardening
* **Multi-Arch Packaging**: Enhanced `coa/pkg/builder/` for multi-architecture package generation (Debian, Fedora, openSUSE), generating compliant control dependencies and architecture-specific GRUB packages.
* **Scoped Dependencies**: Restricted `genimage` dependencies to ARM and RISC-V architectures.
* **CI Workflow Fixes**: Resolved `GITHUB_WORKSPACE` expansion in non-root execution environments within `.github/workflows/hammers.yml`.

### 📚 Documentation Reorganization
* **Structured Hierarchy**: Reorganized `DOCS/` into structured sections: Philosophy (`1-philosophy/`), User Manual (`2-user-manual/`), and Developer Manual (`3-developer-manual/`).
* **Numbered Navigation**: Added numerical prefixes to documentation files for clear reading order, translated `DOCS/README.md` to English, and positioned the *Manifestum* as the opening document.

## Release Notes: penguins-eggs v26.7.31 - 2026-07-31
This release introduces offline locale detection and neutral `en_US.UTF-8` fallback handling in Krill, system-wide NetworkManager connection teardown during target installation, and XDG `/etc/skel` user profile credential sanitization.

### 🌐 Krill Offline Locale & Neutral Fallback
* **Network Connectivity Rationale**: Added `utils.HasNetworkConnectivity()` in `coa/pkg/utils/network.go` to probe TCP connectivity against public DNS endpoints (`8.8.8.8`, `1.1.1.1`, `9.9.9.9`).
* **Neutral Default Selection**: Updated `DetectLanguage()` in `coa/pkg/sysinstall/krill/config.go` to default to `en_US.UTF-8` when offline, avoiding host build locale defaults (e.g. `it_IT.UTF-8`) on offline live environments.
* **Resilient Locale Engine**: Enhanced `runLocale()` in `coa/pkg/sysinstall/krill/engine/system.go` to fall back to `en_US.UTF-8` in `/etc/default/locale` and `/etc/locale.conf` if network is inactive or if `locale-gen` fails.

### 🧹 NetworkManager & /etc/skel Credential Sanitization
* **System Connections Teardown**: Automatically purges stale live session connection keyfiles in `/etc/NetworkManager/system-connections/` during Krill's `runNetworkcfg` phase to prevent credential leaks and static IP conflicts.
* **XDG Skel Sanitization**: Updated `HandleSkel()` in `coa/pkg/xdg/skel.go` to remove NetworkManager configurations, KDE network management state, and GNOME Keyring artifacts (`.config/NetworkManager`, `.local/share/networkmanagement`, `.local/share/keyrings`) from `/etc/skel`.
* **Unit Test Coverage**: Added tests in `network_test.go` and `config_test.go` to validate network detection and connection cleanup routines.

## Release Notes: penguins-eggs v26.7.30 - 2026-07-30
This release introduces display manager autologin engine enhancements across Krill and live desktop systems (adding MDM, LXDM, SLiM, Greetd, and plasmalogin support), streamlines Calamares display manager module asset management, refactors autologin GUI worker logic, and adds comprehensive unit tests.

### 🔐 Display Manager Autologin Engine (Krill TUI)
* **Expanded DM Compatibility**: Added autologin configuration support in Krill (`coa/pkg/sysinstall/krill/engine/users.go`) for **MDM** (Mint Display Manager), **LXDM**, **SLiM**, **Greetd**, and **plasmalogin** (used on KDE/SDDM distributions like Soplos OS).
* **Configuration Safety**: Implemented resilient parsing and configuration injection for `/etc/mdm/mdm.conf`, `/etc/lxdm/lxdm.conf`, `/etc/slim.conf`, and `/etc/greetd/config.toml`.
* **Unit Testing**: Added dedicated test coverage in `users_test.go` to validate autologin configuration routines across supported display managers.

### ⚙️ Calamares Display Manager Asset Simplification
* **Static Module Asset**: Replaced runtime dynamic template generation for `displaymanager.conf` with a clean, static asset module in `coa/pkg/assets/calamares_base/modules/displaymanager.conf`.
* **Setup Orchestration**: Streamlined `coa/pkg/sysinstall/setup/orchestrator.go` by removing obsolete template generation steps.

### 🖥️ Live Desktop & Launcher Refinements
* **GUI Autologin Worker**: Refactored `autologin-gui` worker logic in `coa/pkg/worker/autologin-gui.go` for cleaner execution.
* **Desktop Launcher Icons**: Updated `coa/brain.d/base.yaml.tmpl` to handle terminal launcher visibility based on installer framework availability (Calamares vs Krill).
* **Documentation**: Updated installer design specifications in `DOCS/design/installer.md`.

## Release Notes: penguins-eggs v26.7.29 - 2026-07-29
This release introduces dynamic hostname resolution for Calamares installer modules, automatic distro family fallback for derivatives via `ID_LIKE` / `LIKE_ID`, post-installation desktop launcher cleanup, Calamares slideshow visual refinements, interactive command execution fixes, and Chromebook support documentation.

### 🌐 Calamares Hostname Integration
* **Dynamic Hostname Default**: Configured `users.conf` module generation (`user-conf.go` and `users.conf.tmpl`) to dynamically pass `${host}` template macro, enabling Calamares to evaluate and pre-fill the live host's name from `/etc/hostname` during user setup.

### 🐧 Distro Family Fallback & Derivative Support
* **Derivative Auto-Detection**: Enabled automatic distro family fallback in `coa` for derivatives using `ID_LIKE` and added `LIKE_ID` compatibility matching to improve multi-distro remastering resilience.

### 🧹 Post-Installation Cleanup & Desktop Integration
* **Desktop Launcher Teardown**: Automatically removed live desktop launcher artifacts after installation completes in `sysinstall`.

### 🎨 Calamares Slideshow & UI Refinements
* **Slideshow Styling**: Centered slideshow text and panels, added translucent background panels behind slide text, and polished typography and hyperlink accents across Calamares installation slides.

### 📚 Documentation & System Hardening
* **Chromebook Documentation**: Added Chromebook support documentation to the user manual.
* **Interactive Command Stdin**: Fixed stdin stream handling for interactive execution commands.

## Release Notes: penguins-eggs v26.7.26 
This release brings major enhancements to the Limine bootloader stack, installer auto-detection and confirmation workflows in `sysinstall`, support for Archcraft derivative environments, hardened `makepkg` packaging, LightDM/SDDM autologin PAM fixes, and safe `liveroot` chroot mounting.

### 🥾 Limine Bootloader & NVRAM Integration
* **NVRAM & EFI Synchronization**: Added UEFI NVRAM registration via `efibootmgr` for Limine installations and synchronized wallpaper configuration across EFI mount paths.
* **Menu Hierarchy & Wallpapers**: Preserved hierarchical tree structures in boot menus and improved splash wallpaper configuration injection.
* **ESP Path & Target Root UUID**: Ensured exact `ESP_PATH` and target partition root UUID injection into Limine configuration files, maintaining consistent `limine.conf` copies across EFI paths.
* **Bootloader Transparency**: Implemented the Principle of Transparency across bootloader configuration modules.

### 💾 sysinstall & Krill Installer Enhancements
* **Installer Auto-Detection & Launchers**: Added automatic installer detection, `pkexec` desktop launcher support, and an explicit interactive confirmation summary step before proceeding with Krill installation.
* **Dynamic EFI Bootloader Labels**: Dynamically resolved host `DistroID` for EFI bootloader registration to prevent hardcoded `oa-live` labels.
* **Hostname Resolution**: Updated Krill hostname resolution to read default hostname from `/etc/hostname` with fallback to `naked`.

### 🏹 Archcraft Derivative Support & Packaging Hardening
* **Archcraft Recognition**: Added distro recognition for **Archcraft** under the Arch family definitions (`brain.d/index.yaml`).
* **Makepkg Output Enforcement**: Explicitly forced `PKGDEST` and `PKGEXT` environment settings during `makepkg` execution to align with Alpine packaging conventions, ensuring packages built on Arch derivatives (such as BigLinux) are correctly located in stage.

### 🔐 Display Manager & PAM Autologin Fixes
* **LightDM Non-Interactive Autologin**: Prepended a service-scoped `pam_permit.so` rule to `lightdm-autologin` PAM stack to eliminate non-interactive login failures ("conversation failed") without touching live user SSH/PAM defaults.
* **SDDM Configuration Guard**: Corrected SDDM autologin setup condition to only write SDDM autologin configurations when SDDM is present.

### 🐧 Chroot & Mount Propagation Safeguards
* **Liveroot Self-Bind**: Enforced a private bind-mount of `liveroot` onto itself before `chroot` execution with `--make-private` propagation. This ensures tools requiring `/` to be a distinct mountpoint (such as `pacman`'s disk space check) succeed while preventing mount propagation leaks during teardown.
* **Brain Distro Structure**: Split distribution module templates into dedicated `remaster/` and `install/` subdirectories for clearer separation of concerns.

## Release Notes: penguins-eggs v26.7.24 - 2026-07-24
This release brings full compatibility and end-to-end remastering support for Arch Linux and its major derivatives (**Arch, EndeavourOS, Garuda Linux and CachyOS**), alongside critical bootloader enhancements for Limine, systemd-boot, and GRUB, installer refinements, and robust initramfs module handling.

### 🏹 Broad Arch-Family & Derivative Parity (Arch, EndeavourOS, Garuda, CachyOS)
* **Distro Detection**: Extended distribution identification in [coa/pkg/utils/os.go](file:///home/artisan/forge/penguins-eggs/coa/pkg/utils/os.go) to explicitly recognize **CachyOS** and **RebornOS** as members of the Arch family via both `ID` and `ID_LIKE` parameters.
* **Dracut Target Support**: Enabled seamless `dracut` initramfs generation for **EndeavourOS** and **Garuda Linux** within [coa/brain.d/modules/arch-family.bash.tmpl](file:///home/artisan/forge/penguins-eggs/coa/brain.d/modules/arch-family.bash.tmpl), providing explicit target initramfs output paths during installation.
* **Live Storage Drivers**: Added `isofs` and `sr_mod` kernel modules into the live `mkinitcpio` configuration for Arch-family hosts, guaranteeing reliable ISO boot from optical and USB live media.
* **Initramfs Cleanups**: Removed obsolete `fsck` hooks from Arch/Manjaro live `mkinitcpio.conf` templates and ensured kernel version detection uses `uname -r` for accurate initramfs correlation.

### 🥾 Bootloader Engine Refinements (GRUB, Limine & systemd-boot)
* **Bootloader Selection & Ordering**: Optimized default bootloader prioritization to favor systemd-boot and GRUB, while resolving Limine partition UUID resolution and `fstab` parsing issues.
* **Limine Syntax & Staging**: Fixed Limine configuration syntax (replacing invalid `initramfs_path` with `module_path`, ensuring leading slashes in entry titles), and corrected ESP kernel/initramfs staging.
* **EFI Trampoline Fix**: Corrected copying of the EFI trampoline `grub.cfg` directly into `efi.img` for UEFI bootable media.
* **Symlink Dereferencing**: Ensured `krill` dereferences kernel symlinks (`/boot/vmlinuz-*`) when preparing systemd-boot and Limine boot parameters.
* **Dynamic Distro Labels**: Configured systemd-boot and Limine boot entries to dynamically fetch and display the host's `PRETTY_NAME` from `/etc/os-release`.

### 🛠️ Krill Installer & Remastering Teardown
* **Simplified Installer Flow**: Streamlined the `krill` TUI installer sequence by removing the manual network configuration screen and defaulting to automatic DHCP configuration.
* **Teardown Error Handling**: Enforced complete unmount sequence during `destroy` teardown operations and properly propagated teardown failures to prevent stale mount points.
* **Alpine Btrfs Hook**: Added `btrfs` initramfs feature generation for Alpine Linux targets running on Btrfs file systems.

## Release Notes: penguins-eggs v26.7.18 - 2026-07-18
This release transitions the versioning scheme from semantic versioning (`v0.9.x`) to calendar-based versioning (`vYY.M.D`).

### 📅 Versioning Scheme Update
* **Transition to CalVer**: Switched the package versioning pattern to calendar-based versioning `vYY.M.D` matching the release date (year, month, day).
* **AUR Compatibility & Versioning**: Adopted this calendar-based format to resolve dependency and update conflicts with the legacy `penguins-eggs` package currently present in the Arch User Repository (AUR). The previous `v0.9.x` versions were treated as older/inferior compared to the old TypeScript-based `penguins-eggs` package versions already in AUR, preventing installation. CalVer solves this upgrade compatibility issue immediately and avoids the need to artificially inflate standard release numbers.

## Release Notes: penguins-eggs v0.9.6 - 2026-07-16
This release introduces a new **Go-based Incubator CI** for automated ISO testing, alongside critical bootloader installer fixes, user creation safeguards, vendor branding custom steps, and wardrobe permission enhancements.

### 🐣 Go-based Incubator CI
* **Native Go Testing**: Replaced the legacy 400-line bash script (`ci/incubator.sh`) with a native Go orchestrator (`incubator-go`) installed on Proxmox.
* **Refined Test Matrix**: Configured automated test runs for `ext4` BIOS, `ext4` UEFI, and `btrfs` UEFI target installs sequentially to prevent server overload.
* **Integrated GHA Reports**: Automatically fetches Markdown test logs from Proxmox and merges them directly into the GitHub Actions step summary using [.github/workflows/incubator-go.yml](file:///home/artisan/forge/penguins-eggs/.github/workflows/incubator-go.yml).

### 💾 sysinstall & Bootloader Improvements
* **Resilient UEFI Boot**: Tolerate NVRAM registry failures during `grub-install` on UEFI target environments and always populate the `EFI/BOOT/BOOTX64.EFI` fallback inside [coa/brain.d/modules/arch-family.bash.tmpl](file:///home/artisan/forge/penguins-eggs/coa/brain.d/modules/arch-family.bash.tmpl), [coa/brain.d/modules/alpine.bash.tmpl](file:///home/artisan/forge/penguins-eggs/coa/brain.d/modules/alpine.bash.tmpl), and [coa/brain.d/modules/debian.bash.tmpl](file:///home/artisan/forge/penguins-eggs/coa/brain.d/modules/debian.bash.tmpl).
* **Arch UEFI Fallback Fix**: Restored vendor directory and NVRAM registrations for Arch Linux targets by running a standard install first, followed by manual fallback file copying (bypassing the limiting `--removable` flag).
* **systemd-boot Microcode Fix**: Resolved a kernel file corruption issue in systemd-boot configuration templates inside [coa/brain.d/modules/arch-family.bash.tmpl](file:///home/artisan/forge/penguins-eggs/coa/brain.d/modules/arch-family.bash.tmpl) where the microcode initrd line was appended to the kernel line without a newline.
* **Target Network Activation**: Added a dedicated step to enable `NetworkManager` and `systemd-resolved` units inside the chroot in [coa/brain.d/base.yaml.tmpl](file:///home/artisan/forge/penguins-eggs/coa/brain.d/base.yaml.tmpl), ensuring DNS and network work out-of-the-box on the installed target.
* **Mount Bind Fix**: Corrected `extraMounts` options in [coa/pkg/sysinstall/setup/template/mount.conf.tmpl](file:///home/artisan/forge/penguins-eggs/coa/pkg/sysinstall/setup/template/mount.conf.tmpl) back to a YAML list, fixing broken `/dev` and `/run/udev` bind mounts inside Calamares.

### ⚙️ Calamares & User Management
* **User Creation Collision Fix**: Moved the `removeuser` module right after `unpackfs` in [coa/pkg/assets/calamares_base/settings.conf](file:///home/artisan/forge/penguins-eggs/coa/pkg/assets/calamares_base/settings.conf). This avoids conflicts and failures (exit 9) when creating the new target user with the same username as the live user.
* **Target Failures Monitoring**: The chroot runner script now returns a non-zero exit code if any execution step fails, ensuring installation failures are visible in logs.
* **Autologin Recovery**: Enabled `chroot: true` for the `autologin-gui` module in [coa/brain.d/base.yaml.tmpl](file:///home/artisan/forge/penguins-eggs/coa/brain.d/base.yaml.tmpl) and updated [RunAutologin()](file:///home/artisan/forge/penguins-eggs/coa/pkg/worker/autologin-gui.go#L12) to dynamically handle the custom live username instead of using a hardcoded placeholder.

### 👔 Wardrobe Ateliers & Tailor Integration
* **su Elevation Support**: Enhanced `getWardrobeRoot()` to resolve the real user's home directory using kernel audit `logname` and `/etc/passwd` scanning, ensuring wardrobe functions work on distros using `su` instead of `sudo`.
* **Early Privilege Check**: Force costume wearing to exit immediately if executed without root privileges, removing redundant internal `sudo` command executions.
* **skel Sync Permissions**: Sincronized `/etc/skel` files using `rsync` with explicit non-root user chown arguments, preventing target home folder assets from being locked by root ownership.

### 🎨 Custom Vendor Branding
* **Vendor Custom Finish Step**: Support executing a custom vendor `finish.sh` script via [vendorFinishStep()](file:///home/artisan/forge/penguins-eggs/coa/pkg/sysinstall/setup/vendor-finish.go#L25) during the Calamares sequence before the bootloader installation, allowing costumes to customize configuration templates.
* **Branding Asset Overlays**: Allow costumes from wardrobe ateliers (e.g. `penguins-wardrobe`) to supply customized logos, slideshows, and `branding.desc` descriptors under the `/etc/penguins-eggs.d/brain.d/assets/calamares/` path.

### 🛠️ Core Optimizations
* **Native SHA-512 Hashing**: Replaced external `openssl` shell calls with the native Go `sha512_crypt` library in [hashPassword()](file:///home/artisan/forge/penguins-eggs/coa/pkg/planner/hash-password.go#L10) for hashing password inputs during planning.

## Release Notes: penguins-eggs v0.9.5 - 2026-07-14
This release introduces **Universal Btrfs Support** across all distributions, along with bootloader customizations, compression optimizations, installer flexibility, and critical robustness enhancements.

### 💾 Universal Btrfs Support
* **Btrfs GRUB Boot Symlink**: Automatically creates a `/boot` to `/@/boot` symbolic link at the Btrfs partition root level for Arch Linux and Manjaro. This resolves boot failures when GRUB boots from the generic removable UEFI path.
* **Krill Btrfs Detection**: Improved detection logic within the Krill installer to reliably configure Btrfs hooks and initramfs settings when executing inside a chroot environment.
* **Btrfs Batch CI Integration**: Fully automated and verified Btrfs UEFI template cloning and testing within the Incubator Batch CI framework.

### 🗜️ Compression & Boot Customizations
* **XZ Compression Filter**: Applies the x86 BCJ filter (`-Xbcj x86`) when squashing filesystems using the `xz` algorithm, significantly improving compression ratios on x86/x64 systems.
* **RAM Mode Toggle**: Added configuration options to allow disabling the 'RAM mode' (toram) entry in the generated GRUB and ISOLINUX bootloader menus.
* **Vendor Theme Customization**: Supported custom, vendor-supplied GRUB and ISOLINUX themes and menu labels (`menu-strings.conf`) for complete branding of the boot process.

### 🛠️ Remastering Robustness
* **Resilient Builds**: Automatically clean up residual mountpoints and staging assets from previous interrupted runs to prevent build contamination.
* **Bypass systemd-firstboot**: Automatically pre-populate essential settings (defaulting `localtime` to UTC, generating a basic locale and hostname) when they are missing in the build source, preventing interactive systemd setup prompts on boot.
* **Idempotent Bootstrapping**: Improved safety and idempotency of the live root bootstrap script.
* **Non-Interactive Tailoring**: Passes `--force-confold` during package installation tasks to guarantee non-interactive executions on Debian-family hosts.

### ⚙️ sysinstall & Calamares Enhancements
* **Init-Aware machine-id**: Dynamically configures the machine ID setup module based on the host's running init system (supporting both systemd and non-systemd setups).
* **Vendor Users.conf Override**: Allows vendors and costumes to override default Calamares user configurations and password UI requirements.
* **Group Membership Safeguards**: Resolves a bug where the live user could lose their default groups if the remaster was executed from a root shell.
* **Calamares Mount Options Fix**: Fixed a template bug by correcting `extraMounts` options type from list to string.

### 🏹 Distribution & TUI Adjustments
* **Garuda Linux**: Included full setup support for Garuda Linux in the Arch-family module.
* **Quirinux**: Properly recognized Quirinux as a Debian-family derivative.
* **Sudo-less Wardrobes**: Fixed path resolution for wardrobe configuration detection on systems running without `sudo`.
* **TUI Navigation**: Fixed configuration TUI navigation bugs when skipping hidden fields.

## Release Notes: penguins-eggs v0.9.3 - 2026-07-09
This release introduces **Incubator Batch CI**, a new automated testing framework, along with extensive improvements to the `sysinstall` architecture, Krill installer, security defaults, and cross-distribution support.

### 🐣 Incubator Batch CI (Automated ISO Testing)
* Developed the **Incubator Batch CI** (`ci/incubator.sh` and `.github/workflows/incubator.yml`) to orchestrate automated, end-to-end testing of remastered live ISOs on a Proxmox VE host.
* Deploys and configures a clean QEMU virtual machine for each distribution, booting the generated ISO and executing a fully automated `krill` unattended installation.
* Interacts with the VM via QEMU Guest Agent (`qemu-guest-agent`) to monitor execution, collect installer output, retrieve serial logs, and verify successful boot of the installed system.
* Automatically captures console outputs (`console-SUCCESS-*.log`/`console-FAILED-*.log`) and publishes comprehensive batch reports to GitHub Actions.

### 🛠️ sysinstall & Krill Installer
* **Filesystem & Partitioning**:
  * Added `--fstype` flag to specify partition filesystem type (e.g., ext4, btrfs) during unattended install.
  * Added automatic partition signature wiping and specified filesystem mount types to prevent Btrfs volume collisions.
  * Integrated dedicated, modular bootloader templates for GRUB, systemd-boot, and Limine on Fedora, openSUSE, Arch, and Manjaro.
  * Full support for Btrfs subvolumes in Krill.
* **Network & Adaptations**:
  * Added Netplan configuration support and fixed DNS formatting in `resolv.conf`.
  * Fallback to active physical network interfaces when the default network route is missing.
  * Improved static IP configuration for Arch Linux (covering dhcpcd, NetworkManager, and systemd-networkd).
* **Hardware & CLI**:
  * Added poweroff option to unattended installations to support automated VM shutdown.
  * Added support for StarFive/Spacemit RISC-V platforms.
  * Dynamic plan execution in the installer using `coa ell`.
  * Configured `calamares` and live-user options directly via the TUI configuration module.

### 🐧 Distribution Compatibility
* **Fedora**: Implemented a "Kamikaze" service to bypass SELinux blocking during the first post-installation boot, automatically restoring SELinux enforcing mode once the relabel process is complete.
* **openSUSE**: Fixed UEFI/Btrfs bootloader installation and disabled SELinux by default.
* **Devuan**: Added full Devuan support as a Debian-family distribution.
* **Non-systemd Distros**: Enabled tty/console support by forcing `inittab` reloading and hot-reloading configurations.

### 🔒 Security & Autologin
* Removed `autologin-gui` from default plans to disable automatic GUI login by default, enhancing security.
* Restored desktop autologin wrapper to preserve passwords for CLI and SSH logins.
* Fixed live user sudo permissions by adding explicit passwordless rules for `liveuser`, `linux`, `wheel`, and `sudo` groups in the templates.
* Enabled `nullok` in PAM configuration files during autologin setups to support passwordless credentials.

## Release Notes: penguins-eggs v0.9.2 - 2026-06-29
The package officially changed its name from **oa-tools** to **penguins-eggs**.

### 🚨 BREAKING CHANGE:
A manual uninstallation of the old penguins-eggs package is required prior to installing this release. Ensure your system is clean from the previous version before proceeding.

### Alpine Linux — fully stable
Alpine live boot is now fully working. A custom **OA-SIDECAR** is injected into the initramfs during remastering: it intercepts Alpine's standard init after `recovery_shell()`, locates the ISO via `findfs LABEL=OA_LIVE`, mounts the squashfs with an overlayFS layer, and performs `switch_root` into the live system. All six supported distributions (Alpine, Arch, Debian, Fedora, Manjaro, openSUSE) are now stable.

## Release Notes: penguins-eggs v0.9.1 - "Functional parity" 2026-06-20
penguins-eggs (C/Go) has reached functional parity with penguins-eggs (legacy).

### Features
- **Interactive config command** — `coa config` TUI for compression, iso_prefix, password settings
- **Polkit policy** — passwordless installer launch on live/clone/crypted systems
- **Disk space pre-check** — validates free space before remastering starts
- **gshadow/subuid/subgid support** — full user database handling in native C module
- **Comprehensive exclude list** — extended exclusions for cleaner squashfs

### Improvements
- **`export iso` uses iso_prefix from config** — no longer builds pattern from distro info when a custom prefix is set
- **`custom.yaml` field-level merge** — individual settings override defaults without replacing the entire block
- **Compression settings from config** — planner injects algorithm/level from config, removed hardcoded values
- **Full mksquashfs command in logs** — replaces summary profile line for better debugging
- **Reordered base.yaml.tmpl** — polkit as its own step, sequential numbering

### Code cleanup
- Removed ~370 lines of redundant comments, dead code, and unused struct fields across Go and C
- Added include guard to `logger.h`, fixed double `OE_UID_HUMAN_MIN` define
- Removed tracked `.o` files

### Translation
- All Italian user-facing messages translated to English (Go + C)

**Full Changelog**: https://github.com/pieroproietti/penguins-eggs/compare/v0.9.0...v0.9.1

###   added  ISO size and time in a single success line;


## Release Notes: penguins-eggs v0.9.0 - "The Installer" 2026-06-19

### Overview
This release introduces **Krill**, the native TUI installer, and completes a deep reorganization of the installation architecture with the `sysinstall` package. It also includes LUKS encryption support, full English internationalization, and significant security hardening.

### Krill - TUI Installer
- Native TUI installer with interactive screens for Disk, Users, and Network with real system data
- Reads shared configuration generated by the preparation pipeline
- Full support for both BIOS and UEFI systems
- Unified preparation pipeline shared between Calamares and Krill

### sysinstall Architecture
- Complete refactoring: `calamares` → `sysinstall/core`, `sysinstall/calamares`, `sysinstall/krill`
- systemd-boot support
- Prevent sysinstall calamares/krill from running on already installed systems

### Security & LUKS
- Full LUKS encryption support with algorithm selection via TUI
- Passphrase passed via stdin, never written to disk
- Fixed security vulnerabilities in C code

### CLI & Internationalization
- Translated all Go messages and prompts from Italian to English
- Translated `base.yaml.tmpl`
- CLI cleanup: removed `detect` and `config` commands, hidden internal commands, added `produce` alias
- Hidden `wardrobe` command
- Centralized hardcoded paths in `pkg/config`
- Replaced `--mode` with boolean flags `--clone` and `--crypted`

### Remastering & Build
- ISO naming now includes variant (clone/crypted) before the architecture
- Reduced verbose output from dracut/mkinitramfs during remastering
- Clean up residual autologin entries in lightdm.conf
- Locale selection and usage support
- Makefile refactoring
- Universal Calamares configuration

## Release Notes: penguins-eggs v0.8.6 - "The Logic Tractor" 2026-06-10

### Overview
This release marks a fundamental shift in the development lifecycle of `penguins-eggs`. We have transitioned from a monolithic, script-based approach to a highly orchestrated, multi-layered architecture. By separating high-level planning from mechanical execution, we have transformed the build process into a robust, predictable pipeline.

### The Architectural Shift
In developing this version, we embraced a design philosophy rooted in the separation of concerns:

* **The Declarative Layer (JSON/Plan):** We now define *what* the system should achieve through a declarative JSON-based plan. This is the "knowledge" of the build—a high-level map that remains agnostic of the underlying implementation details.
* **The Orchestration Layer (Go):** This acts as the "Logic Tractor." It parses the high-level plan and translates it into specific, deterministic actions. By isolating the logic from the mechanics, we have eliminated the fragility of tightly coupled scripts, ensuring that the control flow remains consistent regardless of the environment.
* **The Mechanical Layer (Bash/C):** This layer handles the "heavy lifting." By delegating the execution to focused, modular Bash scripts, we have replaced complex inline templating with clean, testable, and reliable procedures.

### Key Technical Achievements
* **Decoupled Orchestration:** Moving from hardcoded logic to a modular, plan-driven execution model has drastically reduced build failures and increased system observability.
* **Universal Bootloader Logic:** We have standardized the bootloader installation process. By injecting a unified, self-contained installation script (`oa-bootloader.sh`) into the target chroot, we successfully resolved the long-standing cross-compatibility issues between BIOS/Legacy and UEFI systems.
* **Atomic Cleanup:** Through the integration of the final cleanup phase directly into the deployment logic, we have ensured that no live artifacts persist in the installed environment. The system is now as clean as a fresh, official distribution install, with zero manual overhead.

### Reflection
Building this system has been an exercise in structural engineering. Just as modern intelligent systems rely on the separation of data, logic, and execution, `penguins-eggs` now follows these fundamental laws. The "Logic Tractor" no longer struggles with the "hoe"—the separation of the orchestrator from the machinery has granted us a level of scalability and stability that was previously unattainable.

This release is not just a collection of bug fixes; it is the foundation for a professional-grade build infrastructure.

## Release v0.8.5: The Declarative Evolution 🚀 2026-06-06
This release marks a fundamental architectural milestone for the framework. We have successfully transitioned from a heavily imperative Bash-scripted workflow to a clean, highly robust **declarative YAML orchestration** model. 

The engine is now smarter, the codebase is significantly lighter, and the remastering flight plan is easier to read, maintain, and extend.

### 🌟 Key Architectural Changes

* **The Declarative Engine (`base.yaml.tmpl`)**: The entire live ISO generation process is now orchestrated by a master YAML plan. This provides an Ansible-like, step-by-step clear overview of the remastering and installation hooks.
* **The `oa_ell` Bridge**: Upgraded the internal Go worker (`cmd/ell.go`) to act as a flawless bridge between the C engine and the system. It features a new, indestructible JSON router capable of seamlessly handling tasks like dynamic templating, file copying, and native shell execution.
* **Massive Bash Reduction**: Hundreds of lines of complex, imperative Bash logic have been retired. Core configurations—including bootloader staging (GRUB/ISOLINUX), sudoers setup, trusted desktop launchers, universal autologin, and SVG icon generation—are now handled purely through declarative `ell-actions.tmpl` tasks.

### 🛠️ Core Improvements & Fixes

* **Unified Squashfs Compression**: Streamlined the root filesystem compression logic (`core_squashfs`). Dropped legacy container-build workarounds in favor of a highly optimized, dynamically injected local profile (defaulting to multi-core `zstd` with automatic fallback configurations).
* **Bulletproof YAML Parsing**: Resolved deep-level scope and Go-template injection edge-cases (`{{- include ... }}`). The `pilot` engine now generates the exact JSON flight plan flawlessly, immune to invisible characters or indentation mismatches.
* **Library Standardization**: Reorganized the template libraries with clear roles and strict 80-column headers (`base.yaml.tmpl`, `scripts.tmpl`, `ell-actions.tmpl`), establishing a clean standard for future open-source contributions.
* **Smarter User Identity Handling**: The internal worker now reliably maps and sanitizes user data, executing native identity injection (e.g., creating the `live` user with specific groups and GID/UID) without dropping to shell scripts.

### 🎯 What's Next?
With the YAML/Go/C orchestration bridge now fully operational and stable, the framework's foundation is rock-solid. Adding new features or supporting new distributions is now just a matter of adding a few declarative lines to the YAML plan.


## [0.8.4] - 2026-06-03

### Added
- **New universal `coa tools grub40` command**: Introduced an advanced feature to automate loopback booting of any Linux ISO directly from the host's GRUB menu, eliminating the need for USB flashing during remastering tests.
  - **Ultra-fast inspection via `bsdtar`**: Switched from `xorriso` to native `bsdtar` parsing. The tool now dissects the target ISO in milliseconds, extracting the real paths of Kernel and Initrd from internal configuration files (`grub.cfg`, `isolinux.cfg`).
  - **Dynamic handling for Arch Linux (Kiro/Archiso)**: Resolved the recovery shell boot hang (`device did not show up`) by injecting the GRUB `probe` module. GRUB dynamically calculates the host partition's UUID at runtime, passing it to Archiso via `img_dev` and `img_loop` parameters.
  - **Native Debian/Ubuntu integration**: Seamless support for the `live-boot` engine by automatically mapping the `findiso` boot parameter.
  - **Automation with `--write` / `-w` flag**: Added the ability to directly inject the generated `menuentry` into `/etc/grub.d/40_custom`.
  - **Surgical replacement using markers**: The injection mechanism uses unique identifier comments based on the ISO filename (`# >>> penguins-eggs start...`). This automatically overwrites existing entries when rebuilding the same ISO, preventing file clutter while strictly preserving file execution permissions (`0755`).
  - **Smart host distro detection**: Automatically identifies the host operating system to suggest or run the correct bootloader update command (`update-grub` on Debian/Ubuntu, `grub-mkconfig` on Arch/Fedora).
  

## [0.8.3] - 2026-06-01 

### Added
- **The Furnace CI**: Fully automated Proxmox/GitHub Actions pipeline for unattended ISO generation.
- Support for automated build matrices across Arch, Debian, Alpine, and Fedora.
- Dynamic IP discovery in CI via targeted ARP sweep (bypassing static MAC/IP configurations).
- `repo add` and `repo rm` commands for cross-distribution repository management.
- Bugfix: Resolved an issue where the ISO dropped to (initramfs) in VirtualBox by implementing the proper .disk/info and .disk/id metadata for Debian live-boot.
- Build: Cleaned up the release version naming in the Makefile by removing the commit hash from the generated tags.
- Added coa tools grub40 command to automatically generate universal GRUB 40_custom entries for booting ISOs via loopback.

### Fixed
- Handled missing `/etc/skel` and BusyBox `cp` limitations during the creation of the live user home directory on Alpine Linux.
- Bypassed Linux kernel ping broadcast restrictions during automated CI network discovery.

### Changed
- Improved SELinux compatibility during the remastering process for Fedora-based systems.

### Deprecated / Beta
- `repo add/rm` commands are currently in Beta for openSUSE and Alpine Linux pending minor compatibility fixes.

## 🚀 penguins-eggs v0.8.2: Packaging fixes, dynamic exclusions & Config rollout

I believe these new features will be highly interesting for many users: the ability to change the live user password and customize the compression algorithm, as well as easily add or remove custom exclusions during the remastering process.

* **feat(config):** officially published the configuration file (`/etc/penguins-eggs.d/custom.yaml`, previously omitted by mistake). Users can now easily customize system-wide settings, including the live user password, as well as mksquashfs compression algorithms and parameters.
* **feat(engine):** revamped `/etc/penguins-eggs.d/custom.exclude.list` with robust parsing (elegantly ignoring comments and blank lines) and populated it with default exclusions for heavy container engines (Docker, Podman, LXC/LXD) and Snap. Users can easily disable these defaults or expand the list at will to keep their generated ISOs perfectly lean.

## 🚀 penguins-eggs v0.8.0: The Architectural Leap & Expanded Horizons

This is a fundamental release for `penguins-eggs`, introducing a rock-solid template architecture and extended support for new distributions.

### ✨ Key Features & Improvements
* **Bulletproof Template Architecture:** Introduced strict `core_` and `hook_` nomenclature for all templates. This eliminates silent "shadowing" conflicts and provides a highly scalable foundation (ready for the upcoming Bianbu OS / RISC-V porting).
* **Alpine "Sidecar" Parachute:** Implemented a native recovery system in the initramfs for Alpine Linux, ensuring stable OverlayFS mounting and virtual filesystem relocation right before OpenRC boot.
* **openSUSE Support:** Added full support for openSUSE, bringing `penguins-eggs` on par with the historical parent distributions supported by `penguins-eggs`.
* **CLI & UX Enhancements (Cobra):** * Native shell auto-completion (Bash/Zsh/Fish) dynamically generated during `.deb` packaging for both `coa` and the legacy `eggs` alias.
    * New `coa export log` command to instantly extract debug logs to a remote host via SSH.
* **Semantic Polish:** Renamed the destructive command to `eggs destroy` to align with standard DevOps terminology.


### 🐧 penguins-eggs v0.7.9 - The CI/CD & Architecture Release

**Evolution Architecture**
* **Decoupled Engine & Pilot:** Completely refactored the Go architecture to eliminate import cycles. Environmental awareness (like detecting GitHub Actions) is now handled natively by the `cmd` package (Command Bridge), leaving `engine` and `pilot` strictly agnostic and modular.
* **Dynamic Template Injection:** The `TemplateContext` now dynamically receives environmental flags to adapt script generation on the fly without logic duplication.

**CI/CD & Automation Breakthrough**
* **GitHub Actions Turbo Mode:** Introduced automatic CI detection. When running on GitHub Actions, the system auto-injects a "Turbo" profile for `mksquashfs`, applying aggressive zstd compression and smart exclusions to slash ISO size (down to 6.4GB) and drastically reduce build times.

## 🐧 penguins-eggs v0.7.8 - 

- **Smart Desktop Management**: Installation links are now dynamically handled and automatically removed after a successful installation, keeping the target `/etc/skel` clean.

### Evolution Architecture
- **Modular Template Engine**: Decoupled YAML orchestration from Bash logic using a new "Helm-style" system.
- **Enhanced Bash Isolation**: Moved all scripts to dedicated `.bash.tmpl` files with zero-margin indentation for better maintainability.

### Technical Improvements
- **Cross-Distro Stability**: Verified seamless support for Debian, Arch, Fedora, and Manjaro using the new architecture.
- **Pilot Logic**: Added `include` and `indent` functions to the Go engine for perfect YAML syntax generation.

## Release v0.7.7

**Core Engine & Remastering**
* **Fixed SquashFS Exclusions:** Corrected wildcard expansion rules (`.*`) in `mksquashfs` exclude lists that previously caused the unintended removal of vital directories (like `/mnt`, `/media`, and `/root`) during the live filesystem compression.

**Live System & Templates**
* **Universal Autologin:** Replaced distro-specific workarounds with a unified, robust LightDM autologin bypass. It successfully handles PAM restrictions and locked passwords across Debian, Arch Linux, and Fedora live sessions.
* **Trusted Desktop Launcher:** Implemented an automated background script ("Secret Agent") that dynamically applies GIO metadata and checksums to authorize the Calamares installer icon across all major Desktop Environments (XFCE, GNOME, KDE, Cinnamon, etc.) without security warnings.
* **Dynamic 3D SVG Icon:** The live system now dynamically generates a high-quality, 3D-styled SVG egg icon directly from the YAML template.

**Calamares Installer**
* **Slideshow Redesign:** Overhauled the `show.qml` presentation with a new "Arctic Gold" aesthetic, featuring improved typography and high-contrast text outlines for perfect readability over snow/bright backgrounds.
* **Responsive Image Scaling:** Introduced a dynamic mathematical container in QML. Slideshow images now scale perfectly to fit the installer window while locking the text inside the image boundaries, eliminating text overflow and blank borders.

## Release v0.7.6: New Template Architecture** - 2026-05-10

This release marks a fundamental structural shift for `penguins-eggs`: the transition to a modular build system. 

We have separated the system logic using templates:
* **Universal framework:** Actions common to all systems are now centralized in `brain.d/base.yaml.tmpl`.
* **Specific modules:** Code unique to each distribution (Debian, Arch, Fedora, Manjaro) has been isolated within `brain.d/modules/`.

This approach drastically reduces code complexity compared to previous versions and simplifies readability. Beyond stabilizing our current work, this architectural cleanup provides the structural foundation necessary to explore new developments and support scenarios that were previously out of reach.

## [0.7.5] - 2026-05-03

### Added
- **Universal Boot Branding**: Integrated support for custom splash screens (`splash.png`) and Unicode fonts (`unicode.pf2`) for both BIOS (Isolinux) and UEFI (GRUB).
- **Enhanced GRUB Layout**: Added a dynamic title and visual spacing to the GRUB menu for a professional look.
- **Dynamic OS Detection**: Boot menus now automatically display the distribution name (via `$PRETTY_NAME`).
- **Comprehensive Shell Support**: Full completions for Bash, Zsh, and Fish, including automatic 'eggs' alias registration.
- **Fedora UI Fixes**: Added `google-noto-emoji-fonts` as a dependency in the RPM builder to ensure correct symbol rendering in the terminal.

### Fixed
- **Fedora UEFI Visibility**: Added `efi_gop` and `efi_uga` modules to GRUB configuration to fix splash screen issues in UEFI mode.
- **Isolinux Compatibility**: Standardized the `APPEND` syntax for boot parameters, ensuring a successful boot on Fedora and other non-Debian systems even when using Debian bootloaders.
- **RPM Asset Packaging**: Updated the Go builder to correctly package and deploy branding assets into `/etc/penguins-eggs.d/brain.d/assets/`.

### Technical Notes
- The "oa" dialect is now fully established for egg-based eggs-bananas remastering.
- All configurations are now centralized in the "brain" directory for better portability.

# Release 0.7.4: The Great Refactoring

Fedora is now aligned to the others distros: arch, debian and manjaro.  

This release marks a turning point for **penguins-eggs**. We have moved beyond chasing the specific quirks of individual distributions to build a universal, fluid, and frictionless infrastructure. 

### 🏗️ Architectural Evolution
The core has been surgically redesigned to separate concerns between the "Brain" and the "Muscle":

*   **The Orchestrator (Go)**: Now acts as the project's intelligence. It parses profiles, manages logic, and generates a perfect "flight plan" (**oa-plan.json**). Its predictive logic prevents failures before they even begin.
*   **The Engine (C)**: The `oa` binary is the operational arm. It consumes the JSON plan and interacts directly with the OS with the speed and precision of C, handling mounts, chroots, and identity injection in a secure, isolated environment.
*   **Unified Dialect**: We have standardized how tasks are defined. The keys `action`, `description`, and `run_command` now drive every operation, making profiles significantly more readable and maintainable.

### 🔮 Coming Soon: Profile Simplification
While this release solidifies the backend, we are already looking ahead. **The next step is a massive simplification of the profile structure.** By implementing **Go Templates**, we will drastically reduce boilerplate code, allowing a single profile to adapt dynamically to different environments and architectures without manual duplication.

### 🛠️ Technical Highlights
| Feature | Description |
| :--- | :--- |
| **Cross-Distro Validated** | Full support for Debian (Trixie), Arch, Fedora, and Manjaro. |
| **Robust Chroot Environment** | Automatic `PATH` handling and *UsrMerge* link replication to ensure post-install success. |
| **JSON-Driven Execution** | Complete decoupling of task definition from operational execution. |
| **Advanced Emergency Cleanup** | Improved "nest" clearing to ensure the system returns to a clean state after every run. |

## [0.7.3] - 2026-05-01

### **Core Improvements & Fixes**
Full compatibility achieved with Linux Mint, the Ubuntu family, and its derivatives.

## [0.7.2] - 2026-05-01

### **Core Improvements & Fixes**
*   **Standardized Sudo Privileges**: Implemented a unified "Arch-style" sudo configuration for the live user, ensuring seamless operation of **oa** tools across Arch, Debian, and Manjaro bases.
*   **Enhanced Build Cleanup**: Integrated a "tabula rasa" policy during the remastering process to automatically remove legacy or malformed configuration files (e.g., `00_artisan`) that previously caused syntax errors in the sudoers directory.
*   **Post-Installation Optimization**: Added an automated cleanup routine to the **FINALIZE** stage. This ensures that the installed system is stripped of live-environment "ghost" files, leaving only the necessary installer-generated permissions.
*   **Permission Hardening**: Enforced strict `0440` permissions for generated sudoers files to comply with security standards and prevent them from being ignored by the system.

---

This release marks a significant step in the **eggs-bananas** philosophy, delivering a cleaner, more professional transition from the live environment to the final installation.


## [0.7.1] - 2026-04-30
### "The Streamlined Artisan" Update

This minor release focuses on code purification and structural robustness, following our core "Eggs & Bananas" philosophy. We've removed redundant configuration files and refined the distro-agnostic engine for better performance and reliability.

### Added
- **Smart Directory Management**: The Arch Linux and Manjaro builders now correctly install the `brain.d` logic directory into `/etc/penguins-eggs.d/`, ensuring agnostic mapping is available immediately after installation.
- **Enhanced Distro Detection**: Integration with system `ID_LIKE` metadata allows for seamless recognition of derivative distributions without external mapping files.

### Changed
- **Code Purification**: Removed the `DistroUniqueID` field and the `derivatives.yaml` dependency. The system now relies on pure `/etc/os-release` data, making the codebase leaner and easier to maintain.
- **Refactored NewDistro**: Optimized the recognition logic to prioritize system-provided identity over manual overrides.

### Fixed
- Fixed a missing directory copy in the Arch Linux `PKGBUILD` that prevented `coa` from finding its core logic.
- Improved error handling in the `distro` package: the system now enters a "Generic" mode instead of exiting when encountering an unmapped distribution.

---

## Release Note: oa 0.7.1 - Simplicity is the Ultimate Sophistication

With **oa 0.7.1**, we continue to strip away the unnecessary. By moving the distribution mapping directly into the core logic and leveraging system metadata, we've eliminated the need for external configuration files. 

This release ensures that your "Artisan" environment on Arch Linux is configured perfectly from the first `makepkg`. It’s faster, cleaner, and more robust.

**The artisan's tool just got sharper.**

## [0.7.0] - 2026-04-29
### "The Agnostic Artisan" Release

This release implements the **"Eggs & Bananas"** philosophy: reducing maintenance costs by 90% while retaining the power of the original wardrobe. The tailor logic is now lighter, faster, and ready for a multi-distro world.

### Added
- **Distro Agnosticism**: `oa` now detects the running distribution and adapts its "tailoring" strategy.
- **AI-Assisted Tailoring**: For non-Debian systems (like Arch Linux), `oa` now generates a comprehensive `AIPrompt.txt` directly in the user's Home directory.
- **Hardware-Aware Prompts**: The AI prompt now includes `lspci` data (VGA/3D controllers) and available `xsessions` to help the AI suggest the correct drivers and display manager configurations.
- **Smart APT Filtering**: On Debian-based systems, `oa` now verifies package existence via `apt-cache` before attempting installation, preventing a single missing package from breaking the entire process.
- **Robust Path Resolution**: Post-installation scripts (using `../../scripts/` syntax) are now automatically resolved to absolute paths and granted execution permissions.
- **Persistent Logging**: Added `/var/log/coa-tailor.log` for background auditing and improved user-facing logs.

### Changed
- **Flat YAML Structure**: Deprecated the nested `sequence`/`finalize` blocks in favor of a flat, clean `index.yaml` at the root of each costume/accessory.
- **Simplified Wardrobe**: Removed legacy repository management from the wardrobe logic to favor system-native tools or AI guidance.
- **Refactored Tailor Engine**: The `wear` logic is now 90% simpler to maintain while remaining 90% as convenient as the original implementation.

### Fixed
- Fixed script execution errors where relative paths were not found by the shell.
- Fixed `sudo` environment issues: `AIPrompt.txt` and synced home files now correctly belong to the real user even when run with root privileges.

---

## Release Note: oa 0.7.0 - The Agnostic Artisan

We are proud to announce the release of **oa 0.7.0**. 

In the spirit of pragmatism, we have stripped away the complexity that made cross-distro support difficult. By embracing the "Eggs & Bananas" approach, we've created a "Tailor" that isn't just a package installer, but an intelligent assistant.

Whether you are on a "naked" Debian or a fresh Arch Linux installation, `oa` helps you dress your system with your favorite costumes. If it can't install a package automatically, it provides you with a "Medical Record" of your system (`AIPrompt.txt`) to hand over to an AI assistant, ensuring you get the perfect configuration for your specific hardware (including tricky ones like QXL or Nvidia).

**It's time to sow the seeds of a truly universal Linux customizer.**
`
Ho sistemato il Changelog includendo tutti i punti chiave discussi. Buona semina per questa versione 0.7.0! 🐧🚀
## [0.6.5] - 2026-04-15

### 🚀 Added
- **"eggs" Alias Support**: Implemented dual binary identity. The package now installs symlinks and shell completion patches (Bash/Zsh/Fish) to allow using the `eggs` command as an alias for `coa`.
- **Standardized Naming Engine**: Isolated naming logic into `naming.go`. ISOs now follow the format: `egg-of_[distro]-[codename]-[hostname]_[arch]_[timestamp].iso`.

### 🛠 Changed
- **CLI Semantic Refactoring**: Renamed core commands for clarity: `produce` is now **`remaster`** and `krill` is now **`sysinstall`**.
- **Build System Decoupling**: Split the monolithic `build.go` into distribution-specific handlers (`build_debian.go`, `build_arch.go`, `build_fedora.go`) for granular dependency and metadata management.
- **Universal Boot Extraction**: Refactored boot file extraction to natively support Arch, Debian, and Fedora structures during the `remaster` phase.
- **Arch Linux Initrd Refactor**: Optimized ramdisk generation on Arch via deeper `mkinitcpio` integration.

### 🐛 Fixed
- **Fedora 43 Boot (BLS/EXT4)**: Resolved "grub rescue" issues by forcing the deactivation of *Boot Loader Specification* (`GRUB_ENABLE_BLSCFG=false`) and applying EXT4 compatibility flags (`^metadata_csum_seed`, `^orphan_file`) during formatting.
- **Installer Hang (Sync & Cleanup)**: Fixed a deadlock during the final Krill phase on Fedora by making `/var/lib/live` cleanup selective for Debian and introducing a forced `sync` before unmounting partitions.
- **Chroot Pathing**: Fixed path resolution errors during `oa_shell` execution in chroot environments, ensuring correct injection of hostname and sudoers.

### Packaging
- **RPM Dependency Mapping**: Corrected Fedora RPM metadata by mapping `sgdisk` requirements to the `gdisk` package.
- **Symlink Integration**: All native packages now include symlinks for binaries, man pages, and shell completions for the `eggs` alias.

## [0.6.1] - 2026-04-10

### Fixed
- **Arch Linux Live Boot**: Resolved a critical issue causing Kernel Panic on boot. The ramdisk generation now correctly includes the `archiso` hook.
- **Initramfs Chroot Enforcement**: Fixed a bug where `mkinitcpio` and `mkinitramfs` were reading host system configurations instead of the target `liveroot` configurations. Commands are now explicitly forced to use `-c` or `-d` flags pointing to the chroot.
- **Bootloaders Tarball Extraction**: Restored the directory flattening logic (`parts[1:]`) in the `extractTarGz` utility to prevent nested root folders when downloading from GitHub releases.
- **Engine Logs**: Suppressed false-positive `cp` error outputs (`stderr`) in the C engine (`lay_livestruct.c`) during fallback kernel extraction attempts, resulting in cleaner build logs.

### Changed
- **Universal Bootloaders Path**: Unified the `BootloadersPath` assignment across all distribution families (Debian, Arch, Fedora, openSUSE). All environments now consistently use the universal `BootloaderRoot` (`/tmp/coa/bootloaders`).

### Packaging
- **Dependency Fixes (Arch)**: Added `archiso`, `dosfstools`, and `mtools` as mandatory dependencies in the `PKGBUILD` to ensure successful live ISO generation and UEFI support.
- **Dependency Fixes (Debian)**: Added `dosfstools` and `mtools` to the Debian `control` file. 
- **Legacy Conflict**: Added an explicit conflict with the `penguins-eggs` package in both Debian and Arch builds to prevent overlap and ensure a clean `oa` ecosystem.

## [0.6.0] - 2026-04-09

### 🚀 Added
- **Universal Agnostic Partitioning**: The C engine now always initializes target disks with a 3-partition GPT table (`BIOSBOOT`, `EFI`, `ROOT`), ensuring universal compatibility and disk portability regardless of the host firmware.
- **Legacy BIOS Support**: Implemented the `hatch_bios.c` action to execute `grub-install --target=i386-pc` directly onto the physical disk.
- **Dynamic Routing (Krill)**: The Go orchestrator dynamically detects the presence of `/sys/firmware/efi` and injects the correct bootloader installation action (`hatch_uefi` or `hatch_bios`) into the JSON flight plan.
- **Dynamic Squashfs Detection**: The orchestrator (The Mind) automatically locates the pristine `filesystem.squashfs` image based on standard live distro mount points (e.g., `/run/live/medium/...`) and passes the exact path to the C engine.

### 🛠 Changed
- **Pristine Install Architecture (Unpack)**: Replaced `rsync` with `unsquashfs` in `hatch_unpack.c`. The installer no longer clones the actively running (and potentially polluted) Live system, but extracts the pure factory image for a clean, pristine installation.
- **Unpack Progress Bar**: Restored the standard output of `unsquashfs` during the hatch phase to display the native progress bar to the user.
- **EFI Image Size**: Increased the `efi.img` file size for hybrid ISO generation from 4MB to 10MB to safely accommodate larger modern bootloaders.
- **FAT16 Compliance**: Forced the EFI image for hybrid boot into the `-F 16` format to satisfy strict validation checks by modern UEFI firmwares (such as OVMF on Proxmox).

### 🐛 Fixed
- **Hybrid ISO Boot**: Fixed UEFI boot failures on the generated ISO. Added the `-append_partition 2 0xef` flag to `xorriso` to physically inject the EFI partition into the ISO's GPT table, making it universally bootable as both a CD-ROM and a USB drive (Raw Disk).
- **Removable Media Fallback**: Corrected the UEFI bootloader path inside the ISO to strictly comply with the removable media standard (`/EFI/BOOT/bootx64.efi`).
- **Partition Syncing**: Fixed a bug in `hatch_partition.c` where the BIOSBOOT partition (2MB) creation was skipped, which caused an index shift and subsequent formatting failures.

## [0.5.1] - 2026-04-08

### [coa] Orchestrator (The Mind)
- **New Build System**: Added `coa build` to automate C/Go compilation and native packaging (`.deb`, `PKGBUILD`).
- **Dynamic Exclusions**: Now generates runtime exclusion lists for SquashFS, moving logic away from the C engine.
- **Auto-Docs**: Integrated `coa docs` to generate man pages and shell completions (Bash, Zsh, Fish).
- **Version Controller**: Established as the Single Source of Truth for the entire project versioning.

### [oa] Engine (The Body)
- **Decoupled Logic**: Removed hardcoded exclusion arrays in `lay_squash.c` in favor of dynamic `-ef` flags.
- **Version Injection**: The engine now receives its version string during compilation via Makefile macros.
- **Streamlined Execution**: Focused the C core on pure system actions, delegating policy-making to the orchestrator.

### [General]
- **Git Hygiene**: Optimized `.gitignore` to keep the repository clean from build artifacts.
- **Single Source of Truth**: Centralized versioning in `build.go`.

## [v0.5.0] - 2026-04-02

### 🚀 Added
- **Smart Surgical Unmount**: `action_cleanup` now dynamically reads `/proc/mounts` to perform an inside-out unmount (`MNT_DETACH`). It specifically targets only `liveroot` and `.overlay` branches, eliminating "zombie mounts" safely without affecting user network shares or external drives.
- **Absolute Path Support for ISO**: `action_iso` now detects if the `output_iso` parameter is an absolute path (starts with `/`). This allows the engine to write the final ISO directly to external mounts (like a remote NAS or USB drive) bypassing local storage entirely, removing the need for `.mnt` hidden folders or symlinks.
- **Agnostic Bootloader Injection**: Introduced the `bootloaders_path` JSON parameter. `action_uefi` and `action_isolinux` can now dynamically pull bootloader binaries (like Debian's `grubx64.efi` and `isolinux.bin`) from an external path provided by the orchestrator, enabling universal booting for non-Debian host systems.
- **Hybrid UEFI/BIOS ISO Master**: `action_iso` now automatically detects the presence of UEFI payloads and dynamically generates a 4MB FAT `efi.img` (via `dd`, `mkfs.vfat`, and loop mount) to inject into `xorriso` using the `-eltorito-alt-boot` flag.
- **UEFI Trampoline Configuration**: Added a secondary `grub.cfg` inside the `EFI/BOOT/` directory to act as a trampoline. This redirects the firmware to the main `/boot/grub/grub.cfg` on the ISO9660 filesystem, completely avoiding the dreaded `grub rescue>` prompt.

### 🛠 Changed
- **Single Responsibility Principle Enforced**: Completely removed legacy, hardcoded cleanup routines from `action_prepare.c`. Now `prepare` only mounts, and `cleanup` only unmounts.
- **Plan JSONs Updated**: All JSON templates (`plan-standard.json`, `plan-clone.json`, `plan-crypted.json`) have been updated to include the `bootloaders_path` key and the correct modern modular actions.
- **Code Refactoring**: Removed the legacy monolithic `action_remaster` logic completely, distributing its responsibilities natively into `action_livestruct`, `action_isolinux`, and `action_uefi`.

### 🐛 Fixed
- **Missing GRUB Modules**: Fixed an issue in `action_uefi` where `*.mod` and `*.lst` files were not copied to the `x86_64-efi` directory, causing boot failures.

### 📚 Documented
- **Universal Strategy Manifesto**: Created `docs/UNIVERSAL_STRATEGY.md` outlining the 4 pillars of the *penguins-eggs* ecosystem (Debian Passepartout, Yocto-style identity, Initramfs abstraction, and the Orchestrator role).
- **Architecture Guide Update**: Added details about the `tmpfs` Anti-Inception shield and dynamic `/home` handling to `docs/ARCHITECTURE.md`.
- **Actions Reference**: Completely overhauled `docs/ACTIONS.md` to reflect the new C engine modules (added `cleanup`, `crypted`, `scan`, `suspend`).
- **README and Roadmap**: Cleaned up `README.md`, moved future goals to a dedicated `docs/ROADMAP.md`, and added links to the philosophical architecture.

## [0.2.0] - 2026-04-01

### Added
- **Anti-Recursion Shield (Inception Fix)**: Implemented a global `tmpfs` mask in `action_prepare.c` to hide the working directory (`LiveRoot`) from `mksquashfs` and `nftw`. This definitively prevents infinite filesystem loops when the workspace is located inside a bind-mounted host directory (like `/home`).
- **Native Group Injection**: Added the `yocto_add_user_to_groups` helper in `oa-yocto.c` to natively append the live user to secondary groups (e.g., `sudo`, `cdrom`) directly into `/etc/group`, completely bypassing host binaries.
- **Skeleton Population**: `action_users` now correctly populates the live user's home directory by copying hidden configuration files from `/etc/skel` and applying recursive ownership.

### Changed
- **Smart `/home` Handling**: Refactored `action_prepare.c` to handle the `/home` directory dynamically based on the execution `mode`. It is now mounted read-only for `clone` and `crypted` modes, but created as an empty directory for `standard` mode to host the newly injected live user.
- **Cleanup Fortification**: Updated `action_cleanup` to safely unmount the new anti-recursion masks and the `/home` directory using `umount2(..., MNT_DETACH)`.

### Fixed
- **Missing Live Home in ISO**: Fixed a bug in `action_squash.c` where the `home/*` exclusion was aggressively deleting the freshly created live user's home during the `mksquashfs` compression in `standard` mode.

## [0.1.0] - 2026-03-30

### Added
- contest.sh create a context.XXX.txt to restore GEMINI contest;
- **Modular Architecture**: Decoupled core logic into `src/actions/`, making the project significantly more scalable and maintainable.
- **Execution Engine**: Implemented the `execute_verb` dispatch system in `main.c` to process the `plan.json` workflow.
- TODO: **Parameter Inheritance**: Added dual-pointer support (`cJSON *root` and `cJSON *task`) allowing actions to access both Global settings and Local task overrides.
- **Dynamic Initrd Action**: Support for command templates using `{{out}}` and `{{ver}}` placeholders for flexible initramfs generation.
- TODO: **System User Discovery**: Added `action_users` to scan for "human" users (UID >= 1000) using the POSIX `getpwent()` API.

### Changed
- **Buffer Hardening**: Introduced `PATH_SAFE` (8192) and `CMD_MAX` (32768) constants in `oa.h` to ensure safety during complex `system()` command construction.
- **Centralized Definitions**: Consolidated all system headers and function prototypes into a single master header (`include/oa.h`).
- **Mount Fortification**: Refactored `action_prepare` to use `MS_PRIVATE` bind mounts and improved OverlayFS directory structures.

### Fixed
- **Warning Purgatory**: Resolved all GCC warnings related to `-Wformat-truncation` and `-Wunused-parameter`, resulting in a "Zen" build.
- **Logic Correction**: Fixed the Megabyte calculation in `action_scan.c` by replacing the incorrect `PATH_MAX` divisor with a proper `1024*1024` calculation.
- **JSON Key Sincronization**: Fixed a bug in `action_iso.c` where the ISO filename and Volume ID were ignored due to a mismatch between JSON keys and C code.

---
*"Code is poetry, but the changelog is the history."*

### blog
* [https://penguins-eggs.net](https://penguins-eggs.net)
* [llms.txt](https://penguins-eggs.net/llms.txt)
