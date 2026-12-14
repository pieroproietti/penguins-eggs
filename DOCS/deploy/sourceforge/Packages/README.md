[![Penguins' Eggs](https://penguins-eggs.net/img/penguins-header.png)](https://penguins-eggs.net)

# Penguins' Eggs — Universal Packages

[![Latest GitHub Release](https://img.shields.io/github/v/release/pieroproietti/penguins-eggs?label=latest%20release&color=0366d6)](https://github.com/pieroproietti/penguins-eggs/releases/latest)
[![Latest Release Downloads](https://img.shields.io/github/downloads/pieroproietti/penguins-eggs/latest/total?label=downloads%40latest&color=28a745)](https://github.com/pieroproietti/penguins-eggs/releases/latest)
[![Total GitHub Downloads](https://img.shields.io/github/downloads/pieroproietti/penguins-eggs/total?label=total%20downloads&color=007ec6)](https://github.com/pieroproietti/penguins-eggs/releases)

> **⚠️ Please download from GitHub Releases:** To make sure you always get the most recent official build (and so release downloads are properly counted), please download `eggs-setup` directly from **[GitHub Releases — Latest](https://github.com/pieroproietti/penguins-eggs/releases/latest)** (currently [`v26.12.12`](https://github.com/pieroproietti/penguins-eggs/releases/tag/v26.12.12) or newer).

This directory provides the **universal static installers** (`eggs-setup`) for **Penguins' Eggs**.

Built in pure Go (`CGO_ENABLED=0`) with zero external runtime dependencies, Penguins' Eggs no longer requires distribution-specific packages (`.deb`, `.rpm`, `.pkg.tar.zst`, or `.apk`). A single self-contained installer binary per CPU architecture runs out of the box on **any Linux distribution** — across both `glibc` and `musl` systems.

---

## 1. Choose Your Architecture

Pick the `eggs-setup-<version>-<arch>` file matching your machine's CPU architecture (run `uname -m` if you are unsure):

| Installer Filename | `uname -m` | Hardware / Platform |
| :--- | :--- | :--- |
| `eggs-setup-<version>-amd64` | `x86_64` | 64-bit Intel & AMD PCs, servers, and virtual machines |
| `eggs-setup-<version>-arm64` | `aarch64` | 64-bit ARM (Raspberry Pi 4/5, Apple Silicon VMs, ARM servers/SBCs) |
| `eggs-setup-<version>-riscv64` | `riscv64` | 64-bit RISC-V boards and virtual machines |

---

## 2. Installation

Download the binary for your architecture, mark it as executable, and run it with root privileges:

```bash
chmod +x eggs-setup-*-amd64
sudo ./eggs-setup-*-amd64
```

Or directly from the command line with `curl` from [GitHub Releases](https://github.com/pieroproietti/penguins-eggs/releases/latest) (replace `<version>` with the latest version, e.g. `26.12.12`):

```bash
curl -fLO https://github.com/pieroproietti/penguins-eggs/releases/latest/download/eggs-setup-<version>-amd64
chmod +x eggs-setup-<version>-amd64
sudo ./eggs-setup-<version>-amd64
```

> **Tip for `sudo` PATH compatibility:** By default, `eggs-setup` installs binaries into `/usr/local/bin` (falling back automatically to `/usr/bin` if `/usr/local/bin` is not writable). On distributions where `/usr/local/bin` is excluded from `sudo`'s `secure_path` (such as Fedora, RHEL, or default Debian configurations), pass `--usr-bin` to install directly into `/usr/bin`:
>
> ```bash
> sudo ./eggs-setup-*-amd64 --usr-bin
> ```

### Installer Options

| Option | Description |
| :--- | :--- |
| *(no flags)* | Atomically installs `eggs`, `chef`, and `wizard` into `/usr/local/bin` and configures shell completions (`bash`, `zsh`, `fish`). |
| `--usr-bin` | Installs binaries directly into `/usr/bin` (recommended when `/usr/local/bin` is not in `sudo`'s `secure_path`). |
| `--prefix <dir>` | Installs binaries into a custom target directory. |
| `--uninstall` | Cleanly removes `eggs`, `chef`, `wizard`, and all system shell completion files. |
| `-v`, `--version` | Prints the embedded version, target OS/architecture, and payload status without installing. |
| `-h`, `--help` | Displays usage instructions and examples. |

### Upgrading & Uninstalling

- **To upgrade:** Download the new `eggs-setup-<version>-<arch>` release and run it with `sudo` (using the same `--usr-bin` or `--prefix` flag if you used one previously). Existing binaries are replaced atomically in place.
- **To uninstall:**
  ```bash
  sudo ./eggs-setup-*-amd64 --uninstall
  ```
  *(Add `--usr-bin` or `--prefix <dir>` if you installed outside `/usr/local/bin`.)*

---

## 3. What's Inside `eggs-setup`

A single `eggs-setup` binary embeds and installs the complete pure-Go Penguins' Eggs suite along with native tab-completion for `bash`, `zsh`, and `fish`:

```text
                    Running Linux System
                             │
                ┌────────────┴────────────┐
                ▼                         ▼
              chef                     wizard
     (YAML system recipes)       (interactive TUI)
                │                         │
                └────────────┬────────────┘
                             ▼
                           eggs
                 (core remastering engine)
                             │
                             ▼
              Hybrid BIOS/UEFI Bootable Live ISO
              (Krill TUI / Calamares installer)
```

### 🥚 `eggs` — The Core Remastering Engine & System Installer

Transforms a running Linux system into a bootable, installable hybrid BIOS/UEFI Live ISO. It snapshots the live filesystem via OverlayFS under automatic mount protection (*Eternit*), builds the live initramfs and SquashFS image (`zstd`, `xz`, or `gzip`), supports standard, full-clone (`--clone`), and LUKS2-encrypted (`--crypted`) modes, and includes the built-in **Krill** TUI/unattended system installer as well as dynamic **Calamares** integration.

### 🪄 `wizard` — Interactive Terminal Dashboard (TUI)

A zero-dependency terminal interface for `eggs produce`. It displays your detected distribution profile at a glance, lets you configure ISO options interactively, previews the exact CLI command, handles privilege elevation (`sudo`/`pkexec`), and streams live build logs.

### 👨‍🍳 `chef` — Declarative System Provisioning

Configures and customizes a Linux system by applying declarative YAML recipes (base setups, desktop environments, window managers, costumes, and development stacks). Recipes are fetched automatically into `~/.chef` and can be browsed interactively or applied directly from the CLI.

---

## 4. Supported Distributions & Automatic Prerequisites

In earlier generations, distribution-specific packages existed mainly to declare external ISO build dependencies (`squashfs-tools` vs. `squashfs`, `xorriso` vs. `libisoburn`, bootloaders, and live initramfs hooks). Now `eggs` detects your host's package manager, initramfs framework, and SELinux setup at runtime, offering to install any missing tools natively on demand:

| Package Manager | Supported Distribution Families | Live Boot / Initramfs Drivers |
| :--- | :--- | :--- |
| `apt` | Debian, Devuan, Ubuntu, Linux Mint, openKylin, and derivatives | `live-boot`, `casper`, `openkylin` |
| `pacman` | Arch Linux, Manjaro, Garuda, CachyOS, BigLinux, and derivatives | `archiso`, `miso`, `dracut` |
| `dnf` | Fedora, RHEL, AlmaLinux, Rocky Linux (with automatic SELinux relabeling) | `dracut` (`dmsquash-live`) |
| `zypper` | openSUSE Tumbleweed & Leap | `dracut` (`dmsquash-live`) |
| `apk` | Alpine Linux (`musl`) | `alpine` (`mkinitfs`) |

---

## 5. Quick Start

Once `eggs-setup` completes, you can immediately inspect your system or produce your first Live ISO:

```bash
# 1. Verify detected OS profile, package manager, and initramfs driver
eggs detect

# 2. Run a non-destructive preflight and prerequisite check (no root required)
eggs produce --dry-run

# 3. Produce a bootable Live ISO (prompts [Y/n] if host build tools are missing)
sudo eggs produce

#    Or install missing prerequisites automatically without prompts:
sudo eggs produce -y

# 4. Prefer an interactive terminal interface? Launch Wizard:
wizard

# 5. Provision or customize a system with YAML recipes using Chef:
chef cook
```

---

**Links:** [Official Website](https://penguins-eggs.net) · [GitHub Releases (Latest)](https://github.com/pieroproietti/penguins-eggs/releases/latest) · [GitHub Repository](https://github.com/pieroproietti/penguins-eggs) · [SourceForge Project](https://sourceforge.net/projects/penguins-eggs/)
