### 🐧 Support penguins-eggs
`penguins-eggs` is a professional, independent remastering tool. If it saves you time or you use it in a professional context, consider supporting its infrastructure and ongoing development.  
👉 **[Learn how to support the project or become a corporate sponsor](https://penguins-eggs.net/docs/donate)**

# penguins-eggs

[![Latest Release](https://img.shields.io/github/v/release/pieroproietti/penguins-eggs?label=Latest&color=2ea44f)](https://github.com/pieroproietti/penguins-eggs/releases/latest) [![Latest Downloads](https://img.shields.io/github/downloads/pieroproietti/penguins-eggs/latest/total?label=Downloads&color=blue)](https://github.com/pieroproietti/penguins-eggs/releases/latest)
[![census](https://img.shields.io/badge/penguins--eggs-census-blue?style=flat-square)](https://penguins-eggs.net/api/census)
[![donate](https://img.shields.io/badge/Donate-00457C?style=for-the-badge&logo=paypal&logoColor=white)](https://paypal.me/penguinseggs)

This is the third ground-up rewrite of the **penguins-eggs** engine.

The goal is twofold: start from a clean pure-Go codebase (`CGO_ENABLED=0`) with zero external runtime dependencies, and ship static binaries that run on any Linux distribution without native distro packaging.

---

## Core Design: Detect Capabilities Instead of Distro Names

Instead of branching by distribution name with long `if/else` chains, the engine separates three independent dimensions detected in `src/detect/`:

1. **`PackageManager`** — How packages are managed and caches cleaned before building SquashFS:
   - `apt` (Debian, Devuan, Ubuntu, Linux Mint, openKylin)
   - `pacman` (Arch Linux, Manjaro, CachyOS, Garuda, BigLinux)
   - `dnf` (Fedora, RHEL, Rocky, AlmaLinux)
   - `zypper` (openSUSE Tumbleweed / Leap)
   - `apk` (Alpine Linux)

2. **`InitramfsDriver`** — How the live initramfs is built and which kernel boot parameters (`BootParams`) it uses:
   - `openkylin` (`update-initramfs` with UKUI/Kylin hooks)
   - `casper` (Ubuntu, Linux Mint)
   - `live-boot` (Debian, Devuan)
   - `miso` (Manjaro)
   - `archiso` (Arch Linux and direct derivatives)
   - `alpine` (Alpine Linux `mkinitfs`)
   - `dracut` (Fedora, openSUSE, Garuda, and `dmsquash-live` systems)

3. **`SELinuxStatus`** — How SELinux is handled in live mode and after installation (`src/detect/selinux.go`):
   - detected directly from `/etc/selinux/config`, `/usr/etc/selinux/config`, and `/sys/fs/selinux/enforce` (Fedora, RHEL/Rocky/Alma, openSUSE Tumbleweed, or any SELinux-enabled distro);
   - automatically disabled on the Live ISO (`selinux=0`) and restored on the installed system via automatic first-boot relabeling (`src/krill/selinux_kamikaze.go`).

### Detection Priority Order

Derivative distributions often retain files from their parent distro (e.g., Ubuntu and openKylin ship `initramfs-tools` like Debian; Manjaro ships `mkinitcpio` like Arch). `DetectProfile` therefore evaluates drivers **from most specific to most generic**:

```text
openkylin ──▶ casper ──▶ live-boot
miso      ──▶ archiso
alpine
dracut
```

List ordering alone selects the right variant in `DetectProfile`, keeping individual drivers free of cross-distro exclusions.

---

## From Native Packages to Static Binaries

In earlier generations, shipping **penguins-eggs** meant building and maintaining separate native packages for every distribution family (`.deb` for Debian/Ubuntu/Devuan, `.rpm` for Fedora/openSUSE, `PKGBUILD`/AUR for Arch/Manjaro, `APKBUILD` for Alpine), complete with dedicated repositories and hardcoded dependency lists.

The pure-Go rewrite (`CGO_ENABLED=0`) removes that entire layer:

1. **Universal static binaries (`glibc` and `musl`)** — `eggs`, `chef`, and `wizard` compile with no C dependencies or external runtimes. The exact same binary for a given architecture (`amd64`, `arm64`, `riscv64`, `loong64`) runs across Debian, Fedora, Arch, openSUSE, and Alpine Linux without recompilation or shared-library mismatches.
2. **Single self-contained installer (`eggs-setup`)** — Using `go:embed`, one static binary (`eggs-setup-<version>-<arch>`) bundles the full suite (`eggs`, `chef`, `wizard`). Copy it to any Linux machine and run `sudo ./eggs-setup-<version>-<arch>` to atomically install the binaries, configure shell completions (`bash`, `zsh`, `fish`), check and offer to install host ISO prerequisites (`eggs prerequisites`, or unattended with `-y`), or uninstall/purge cleanly (`--uninstall` / `--purge`).
3. **Host dependencies resolved at runtime** — Native `.deb` and `.rpm` packages previously existed mainly to pull in external ISO build tools (`squashfs-tools` vs. `squashfs`, `xorriso` vs. `libisoburn`, `live-boot` vs. `casper`/`archiso`/`dracut`, BIOS/UEFI bootloaders). Now `eggs` (`src/ovary/prerequisites.go`) checks on disk at runtime and, only when tools are missing, maps them to the host distro's native packages and offers to install them via the detected `PackageManager` (`[Y/n]` or `-y`).

---

## Installation

No dedicated repositories or `.deb`, `.rpm`, AUR, or `.apk` packages are needed. A single static installer (`eggs-setup`) works on any Linux distribution (`glibc` and `musl`) for `amd64` (`x86_64`), `arm64` (`aarch64`), `riscv64`, and `loong64` (`loongarch64`).

### 1. Universal Binary (`eggs-setup`)

Download the latest universal installer for your architecture from **[GitHub Releases (Latest)](https://github.com/pieroproietti/penguins-eggs/releases/latest)**, make it executable, and run it with `sudo`:

```bash
chmod +x eggs-setup-*-amd64
sudo ./eggs-setup-*-amd64
```

By default, binaries are installed atomically into `/usr/local/bin` (automatically selecting `/usr/bin` when `/usr/local/bin` is excluded from `sudo`'s `secure_path` or not writable, and removing any stale duplicates across `/usr/local/bin` and `/usr/bin`) along with completion files for `bash`, `zsh`, and `fish`:

- **Force `/usr/bin` (`--usr-bin`)**: explicitly install into `/usr/bin` even when `/usr/local/bin` is in `PATH`:
  ```bash
  sudo ./eggs-setup-*-amd64 --usr-bin
  ```
- **Unattended or offline setup (`-y` / `--no-prerequisites`)**: after installing the binaries and completions, `eggs-setup` runs `eggs prerequisites` interactively (`[Y/n]`); pass `-y` (`--yes`) to install missing host packages automatically, or `--no-prerequisites` to skip the check on offline/air-gapped hosts:
  ```bash
  sudo ./eggs-setup-*-amd64 -y
  ```
- **Upgrading, uninstalling, and purging**: re-run a newer `eggs-setup` to upgrade in place. To remove all binaries (from both `/usr/local/bin` and `/usr/bin`), shell completions, and local `~/.chef` recipe caches — even after deleting `eggs-setup` — run `sudo eggs uninstall` (keeps `/etc/penguins-eggs.d`) or `sudo eggs uninstall --purge` (also removes `/etc/penguins-eggs.d`):
  ```bash
  sudo eggs uninstall           # or: sudo ./eggs-setup-*-amd64 --uninstall (keeps /etc/penguins-eggs.d)
  sudo eggs uninstall --purge   # or: sudo ./eggs-setup-*-amd64 --purge     (also removes /etc/penguins-eggs.d)
  ```

### 2. From Source

Requires only Go (`>= 1.24`):

```bash
make setup
sudo ./eggs-setup          # or: sudo ./eggs-setup --usr-bin
```

### Installed Tools

Once `eggs-setup` completes, three standalone, complementary tools are available:

- **`eggs`** — **Remastering engine and system installer**: detects the distro profile (`eggs detect`), resolves missing host tools on demand, builds hybrid BIOS/UEFI Live ISOs (`eggs produce`, including `--clone` and LUKS2-encrypted `--crypted` modes), and installs the live system to disk via **Krill** (TUI/unattended) or **Calamares** (`eggs sysinstall`).
- **`chef`** — **Declarative YAML provisioning**: configures and customizes a Linux system using declarative recipes (`chef [recipe]...`, supporting multi-recipe selection in the interactive TUI or CLI workflows such as `chef colibri devel calamares`, automatic catalog management in `~/.chef`, direct package-manager profiles (`apt`, `pacman`, `dnf`, `zypper`, `apk`), and `sysroot` overlays for desktop environments, window managers, *costumes*, and development stacks).
- **`wizard`** — **Interactive terminal dashboard (TUI)**: single-screen guided frontend for `eggs produce`; displays the detected profile, configures ISO options with a real-time CLI command preview, handles `sudo`/`pkexec` elevation, and streams live build logs.

---

## Repository Layout

```text
.
├── DOCS/
│   ├── deploy/
│   │   ├── basket/                  # HTML directory index pages for basket (Packages & Isos)
│   │   └── sourceforge/             # Markdown directory READMEs for SourceForge (Packages & Isos)
│   ├── STEP1.md                     # Stage 1 architecture: orthogonal axes and driver priority (src/detect)
│   ├── STEP2.md                     # Stage 2 architecture: pure Go, Eternit safety, OverlayFS, ISO (src/sys, src/ovary)
│   ├── STEP3.md                     # Stage 3 architecture: produce pipeline, users/$6$, bootloaders, Debian boot (src/ovary)
│   └── STEP4.md                     # Stage 4 architecture: multi-distro, LUKS2, krill/Calamares/SELinux, static suite
├── build.sh                         # Multi-arch release build and local eggs-setup installation
├── CHANGELOG.md                     # Project release history and architectural milestones
├── go.mod
├── LICENSE
├── Makefile                         # Static builds (eggs, chef, wizard) and self-contained eggs-setup packaging
├── README.md
├── testdata/
│   └── roots/                       # 10 simulated rootfs profiles (alpine, arch, debian, devuan, fedora, garuda, manjaro, openkylin, opensuse, ubuntu)
└── src/
    ├── cmd/                         # eggs CLI commands and standalone binary entrypoints
    │   ├── main.go                  # Root CLI dispatcher (prerequisites/deps, cleanup, version, help)
    │   ├── {detect,produce,sysinstall,config,export,tools,uninstall,destroy,adapt,completion,mcp}.go
    │   ├── {tui,luks_prompt}.go     # Interactive Bubble Tea prompts and LUKS2 passphrase input
    │   ├── chef/                    # Standalone CLI entrypoint for `chef` (`main.go`)
    │   ├── wizard/                  # Standalone CLI entrypoint for the `wizard` TUI frontend (`main.go`)
    │   └── eggs-setup/              # Self-contained static installer (`main.go`, `payload/` via go:embed, completions, prerequisites, --uninstall/--purge)
    ├── wizard/                      # Pure-Go TUI dashboard for `eggs produce` (via os/exec, zero internal dependencies)
    │   ├── wizard.go                # Single-screen Bubble Tea UI (detect header, produce form, CLI preview)
    │   └── runner.go                # os/exec runner with sudo/pkexec elevation and live log streaming
    ├── chef/                        # Declarative YAML recipe engine (penguins-chef, decoupled from ovary/krill)
    │   ├── cmd/                     # Cobra CLI (`root.go`, `cook.go`, `completion.go`, `version.go`)
    │   ├── pkg/
    │   │   ├── chef/                # Recipe catalog resolution and sparse-checkout Git sync (`get.go`, `get-chef-root.go`)
    │   │   ├── provision/           # YAML model, planner, `--script` generator, backends, and `sysroot` sync (`recipe.go`, `engine.go`, `backends.go`, `sysroot.go`, `script.go`)
    │   │   ├── tui/                 # Interactive Bubble Tea multi-recipe selector (`picker.go`, `recipe.go`)
    │   │   └── utils/               # Command execution and stderr log helpers (`exec.go`, `logs.go`)
    │   └── recipes/                 # YAML recipes and sysroot overlays (base, costumes, de, development, dm, education, game, graphics, multimedia, network, office, settings, system, utility)
    ├── ovary/                       # ISO remastering and build pipeline
    │   ├── ovary.go                 # Main 7-step workflow (Preflight, Produce, Destroy)
    │   ├── naming.go                # Deterministic ISO naming, dynamic VolID, and search patterns
    │   ├── prerequisites.go         # Prerequisite checks and guided auto-install ([Y/n] or -y)
    │   ├── squashfs.go              # filesystem.squashfs builder (zstd/xz/gzip, virtual mountpoints, kernel zstd fallback)
    │   ├── bootloader.go            # GRUB / EFI / ISOLINUX staging, .disk/id UUID, and FAT efi.img
    │   ├── xorriso.go               # Final hybrid BIOS/UEFI ISO assembly
    │   ├── bleach.go                # System sanitization, excludes.list, live user, and autologin
    │   └── luks.go                  # LUKS2 / BELL encryption (--crypted) for live-boot
    ├── krill/                       # System installer (TUI, unattended, and Calamares)
    │   ├── krill.go                 # Disk installation orchestrator and sysinstall census reporting
    │   ├── disks.go                 # Disk discovery and GPT/MBR partitioning
    │   ├── finalizer.go             # Initramfs, live artifact cleanup, and bootloader setup on target disk
    │   ├── tui.go                   # Bubble Tea TUI and unattended execution for Krill
    │   ├── calamares.go             # Dynamic Calamares 3.2/3.3 configuration and branding generator
    │   ├── live.go                  # Live environment detection, source SquashFS, and live.conf metadata
    │   ├── live_provision.go        # Staging of eggs binary and desktop launcher inside liveroot
    │   └── selinux_kamikaze.go      # Post-install SELinux restoration (offline `setfiles` and first-boot relabeling)
    ├── detect/                      # System detection (PackageManager, InitramfsDriver, SELinux)
    │   ├── profile.go               # Core interfaces and DetectProfile
    │   ├── pkg_{apt,pacman,dnf,zypper,apk}.go
    │   ├── init_{liveboot,casper,openkylin,archiso,miso,mkinitcpio,alpine,dracut}.go
    │   └── selinux.go               # Universal SELinux policy, config, and relabel-hook detection
    ├── sys/                         # Low-level pure-Go system utilities
    │   ├── mounts.go                # OverlayFS liveroot bootstrap and Eternit mount guard
    │   ├── exec.go                  # Host/chroot execution, file copy, kernel/SquashFS probes, and $6$ crypt
    │   ├── os_release.go            # Centralized /etc/os-release parser and distro family mapping
    │   └── live_medium.go           # Dynamic live medium and SquashFS mountpoint detection
    ├── config/                      # /etc/penguins-eggs.d configuration management (`config.go`)
    ├── census/                      # Anonymous telemetry, parent_id lineage, and --anonymous opt-out (`census.go`, `detect.go`, `identity.go`, `storage.go`, `types.go`)
    ├── tools/                       # Maintenance, completions, and suite uninstall/purge (`clean.go`, `skel.go`, `grub40.go`, `completion.go`, `uninstall.go`)
    └── mcp/                         # Built-in Model Context Protocol JSON-RPC server (`server.go`, `manager.go`, `types.go`)
```

---

## Quick Usage

Detect the local system profile (`/`):

```bash
go run ./src/cmd detect
```

Detect a chroot or any of the 10 simulated profiles (no root privileges required for `detect`):

```bash
go run ./src/cmd detect testdata/roots/alpine
go run ./src/cmd detect testdata/roots/garuda
go run ./src/cmd detect testdata/roots/openkylin
```

Safely unmount a leftover workspace after an interrupted run (`Eternit`):

```bash
sudo go run ./src/cmd cleanup /home/eggs
```

Inspect the remastering plan (`--dry-run`), check prerequisites, or build a bootable Live ISO (on fresh hosts, `eggs` prompts to install only missing packages, or installs them unattended with `-y`):

```bash
make                        # Build standalone static binaries ./eggs, ./chef, and ./wizard (CGO_ENABLED=0)
make setup                  # Build self-contained static installer ./eggs-setup-<ver>-<arch> (and ./eggs-setup)
make release                # Build dist/eggs-setup-<ver>-{amd64,arm64,riscv64,loong64} release installers
./eggs prerequisites
./eggs produce --dry-run
sudo ./eggs produce         # Prompts [Y/n] if host packages are missing
sudo ./eggs produce -y      # Unattended mode (ideal for fresh VMs and CI)
./chef --script base        # Generate an installation shell script for a YAML recipe
./wizard                    # Launch the standalone TUI frontend for eggs produce
```

Run the test suite across all simulated distributions and run static analysis:

```bash
go test -v ./...
go vet ./...
```

---

## Architecture Roadmap

- [x] **Stage 1 — Capability Detection (`src/detect/`)** → see [DOCS/STEP1.md](./DOCS/STEP1.md)  
  `PackageManager` and `InitramfsDriver` interfaces, detectors for 5 package managers (`apt`, `pacman`, `dnf`, `zypper`, `apk`), 7 initramfs frameworks + SELinux, `detect` CLI command, and tests across 10 simulated rootfs profiles.
- [x] **Stage 2 — Low-Level Pure-Go Engine (`src/sys/` and `src/ovary/`, `CGO_ENABLED=0`)** → see [DOCS/STEP2.md](./DOCS/STEP2.md)  
  Zero-C low-level primitives: `Eternit` (bottom-up unmounting from `/proc/mounts` with `EBUSY` retries, `MNT_DETACH` fallback, and automatic `SIGINT`/`SIGTERM`/`SIGHUP` + `defer` guards), `OverlayFS` `liveroot` bootstrap, `mksquashfs`, and hybrid BIOS/UEFI ISO generation with `xorriso`.
- [x] **Stage 3 — End-to-End Debian Pipeline (`produce` / `src/ovary/`)** → see [DOCS/STEP3.md](./DOCS/STEP3.md)  
  Full pipeline from running host to bootable hybrid BIOS/UEFI ISO: `--dry-run` preflight, user sanitization (`bleach.go`) + pure-Go `$6$` SHA-512 crypt (`sys/exec.go`), TTY1/GUI autologin, diversion-safe Debian `mkinitramfs` with `virtio`/`overlay` modules, bootloader staging + FAT `efi.img`, `mksquashfs` compression, and `xorriso` packing under Eternit protection.
- [x] **Stage 4 — Multi-Distro Expansion & Static Suite (`krill`, `chef`, `wizard`, `eggs-setup`)** → see [DOCS/STEP4.md](./DOCS/STEP4.md)  
  Multi-distro drivers (`casper`, `archiso`, `miso`, `alpine`, `dracut`, `openkylin`) and LUKS2 encryption (`ovary/luks.go`), `krill` TUI/unattended installer with dynamic Calamares config and SELinux restoration (`src/krill/`), `chef` YAML recipe engine (`src/chef/`), `wizard` TUI dashboard (`src/wizard/`), `census` telemetry, `mcp` server, and universal `eggs-setup` static installer.

---

## License

Dual-licensed under **MIT / GPL-2.0** (see [LICENSE](./LICENSE)), matching the rest of the **penguins-eggs** project.
