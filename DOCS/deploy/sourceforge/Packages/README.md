[![Penguins' Eggs](https://penguins-eggs.net/img/penguins-header.png)](https://penguins-eggs.net)

# Penguins' Eggs — Universal Static Installers (`eggs-setup`)

[![Latest GitHub Release](https://img.shields.io/github/v/release/pieroproietti/penguins-eggs?label=latest%20release&color=0366d6)](https://github.com/pieroproietti/penguins-eggs/releases/latest)
[![Latest Release Downloads](https://img.shields.io/github/downloads/pieroproietti/penguins-eggs/latest/total?label=downloads%40latest&color=28a745)](https://github.com/pieroproietti/penguins-eggs/releases/latest)
[![Total GitHub Downloads](https://img.shields.io/github/downloads/pieroproietti/penguins-eggs/total?label=total%20downloads&color=007ec6)](https://github.com/pieroproietti/penguins-eggs/releases)

> **💡 Tip — Always get the newest release:** For automatic SHA-256 verification and the very latest build (and so release downloads are accurately counted), use `fresh-eggs.sh` or download directly from **[GitHub Releases — Latest](https://github.com/pieroproietti/penguins-eggs/releases/latest)**.

This directory hosts all three architectures (**`amd64`**, **`arm64`**, **`loong64`** and **`riscv64`**) of the **universal static installer** (`eggs-setup`) for **Penguins' Eggs**.

Built in pure Go (`CGO_ENABLED=0`) with zero external runtime dependencies, Penguins' Eggs requires no distribution-specific packages (`.deb`, `.rpm`, `.pkg.tar.zst`, or `.apk`). A single self-contained binary per CPU architecture runs out of the box on **any Linux distribution** — across both `glibc` and `musl` systems.

---

## 1. Available Architectures

All three `eggs-setup` builds are published here. Pick the file matching your CPU architecture (check with `uname -m`):

| Installer Filename | `uname -m` | Hardware / Platform |
| :--- | :--- | :--- |
| `eggs-setup-<version>-amd64` | `x86_64` | 64-bit Intel & AMD PCs, servers, and virtual machines (Hybrid BIOS & UEFI) |
| `eggs-setup-<version>-arm64` | `aarch64` | 64-bit ARM64 SBCs (Raspberry Pi 4/5), Apple Silicon VMs, and ARM servers (UEFI / GPT) |
| `eggs-setup-<version>-riscv64` | `riscv64` | 64-bit RISC-V boards and QEMU/KVM virtual machines (Pure UEFI / GPT / RVA23 & BRS) |

---

## 2. Installation

### Option A — Automatic Install & Upgrade (`fresh-eggs.sh`)

`fresh-eggs.sh` detects your architecture (`amd64`, `arm64`, or `riscv64`), downloads the newest `eggs-setup` release from GitHub, verifies its **SHA-256** checksum, and runs it with `sudo`:

```bash
curl -fsSL https://raw.githubusercontent.com/pieroproietti/penguins-eggs/main/fresh-eggs.sh -o fresh-eggs.sh
chmod +x fresh-eggs.sh
./fresh-eggs.sh
```

*(Any arguments are forwarded to `eggs-setup`, e.g. `./fresh-eggs.sh -y` for unattended prerequisite installation or `./fresh-eggs.sh --usr-bin`; set `FORCE=1` to reinstall the current version.)*

### Option B — Direct Binary Installation

Download `eggs-setup-<version>-<arch>` for your architecture from this directory (or [GitHub Releases](https://github.com/pieroproietti/penguins-eggs/releases/latest)), mark it executable, and run it as root:

```bash
chmod +x eggs-setup-*-amd64
sudo ./eggs-setup-*-amd64
```

*(Replace `amd64` with `arm64` or `riscv64` on ARM64 and RISC-V hosts.)*

> **Automatic `PATH` & `sudo` compatibility:** By default, `eggs-setup` installs binaries into `/usr/local/bin`, **automatically selecting `/usr/bin`** whenever `/usr/local/bin` is absent from `sudo`'s `secure_path` (such as on Debian, Fedora, or RHEL) or not writable, and cleaning up any duplicate binaries across `/usr/local/bin` and `/usr/bin`. Pass `--usr-bin` if you always want `/usr/bin` explicitly.

### Installer Options (`eggs-setup`)

| Option | Description |
| :--- | :--- |
| *(no flags)* | Atomically installs `eggs`, `chef`, and `wizard`, configures `bash`/`zsh`/`fish` completions, and checks host ISO prerequisites (`[Y/n]`). |
| `-y`, `--yes` | Automatically installs any missing host ISO build prerequisites without prompting. |
| `--no-prerequisites` | Skips checking and installing host prerequisites (ideal for offline or air-gapped systems). |
| `--usr-bin` | Forces installation directly into `/usr/bin`. |
| `--prefix <dir>` | Installs binaries into a custom target directory. |
| `--uninstall` | Removes `eggs`, `chef`, `wizard`, shell completions, and `~/.chef` caches (keeps `/etc/penguins-eggs.d`). |
| `--purge` | Full uninstallation including `/etc/penguins-eggs.d` configuration files. |
| `-v`, `--version` | Prints the embedded version, target OS/architecture, and payload status without installing. |
| `-h`, `--help` | Displays usage instructions and examples. |

### Upgrading & Uninstalling

* **Upgrade:** Run `./fresh-eggs.sh` or execute a newer `eggs-setup-<version>-<arch>` binary with `sudo` — existing binaries and completions are updated atomically in place.
* **Uninstall (no installer file needed):**
  ```bash
  sudo eggs uninstall           # keeps /etc/penguins-eggs.d
  sudo eggs uninstall --purge   # also removes /etc/penguins-eggs.d
  ```

---

## 3. What's Inside `eggs-setup`

Each `eggs-setup` binary embeds the complete Penguins' Eggs suite (`go:embed`) along with native tab-completion for `bash`, `zsh`, and `fish`:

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
             (remastering engine & installer)
                             │
                             ▼
                 Bootable Live ISO Image
              (Krill TUI / Calamares installer)
```

* **🥚 `eggs` — Core Remastering Engine & System Installer:** Snapshots the live filesystem via OverlayFS under automatic mount protection (*Eternit*), builds the live initramfs and SquashFS image (`zstd` with automatic `xz` fallback when needed, `xz`, or `gzip`), supports standard, full-clone (`--clone`), and LUKS2-encrypted (`--crypted`) modes, and installs the live system to disk via **Krill** (TUI/unattended) or dynamic **Calamares** (`sudo eggs sysinstall`).
* **👨‍🍳 `chef` — Declarative YAML Provisioning:** Configures and dresses up a Linux system using declarative recipes (`sudo chef` interactive multi-recipe TUI, `sudo chef colibri`, or `chef -s <recipe>` POSIX script generation) across all major package managers.
* **🪄 `wizard` — Interactive Terminal Dashboard (TUI):** Guided single-screen terminal interface for `eggs produce` with detected OS profile, live CLI preview, `sudo`/`pkexec` privilege elevation, and real-time build logs.

---

## 4. Supported Distributions & Runtime Prerequisites

Instead of hardcoding distro package dependencies, `eggs` detects your host's package manager, initramfs framework, and SELinux setup at runtime, offering to install missing ISO build tools on demand (`eggs prerequisites`):

| Package Manager | Supported Distribution Families | Live Boot / Initramfs Drivers |
| :--- | :--- | :--- |
| `apt` | Debian, Devuan, Ubuntu, Linux Mint, Deepin, openKylin, and derivatives | `live-boot`, `casper`, `openkylin` |
| `pacman` | Arch Linux, Manjaro, Garuda, CachyOS, BigLinux, and derivatives | `archiso`, `miso`, `dracut` |
| `dnf` | Fedora, openEuler, RHEL, AlmaLinux, Rocky Linux (with automatic SELinux relabeling) | `dracut` (`dmsquash-live`) |
| `zypper` | openSUSE Tumbleweed, Slowroll & Leap (with automatic SELinux relabeling) | `dracut` (`dmsquash-live`) |
| `apk` | Alpine Linux (`musl`) | `alpine` (`mkinitfs`) |

---

## 5. Quick Start

```bash
# 1. Inspect detected OS profile, package manager, initramfs driver, and firmware
eggs detect

# 2. Run a non-destructive preflight check (no root required)
eggs produce --dry-run

# 3. Produce a bootable Live ISO (prompts [Y/n] if host build tools are missing, or use -y)
sudo eggs produce -y

# 4. Launch the interactive TUI frontend for eggs produce
wizard

# 5. Browse or apply system recipes and desktop costumes with Chef
sudo chef
```

---

**Links:** [Official Website](https://penguins-eggs.net) · [GitHub Releases (Latest)](https://github.com/pieroproietti/penguins-eggs/releases/latest) · [GitHub Repository](https://github.com/pieroproietti/penguins-eggs) · [SourceForge Project](https://sourceforge.net/projects/penguins-eggs/)
