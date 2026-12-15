# STEP 4 — Multi-Distro Expansion, Krill/Calamares Installer, and Static Suite

> **Architecture Notes**: This document records the design decisions, files, and invariants of **Stage 4**, extending the Debian-proven core (`STEP1`–`STEP3`) across major Linux families (including `musl`/Alpine and SELinux hosts), adding LUKS2 live encryption, unifying disk installation (`src/krill/`), and organizing the codebase into four standalone static binaries (`eggs`, `chef`, `wizard`, and `eggs-setup`).

---

## 1. Multi-Distro Drivers and LUKS2 Encryption (`src/detect/` and `src/ovary/luks.go`)

Beyond `apt` + `live-boot`, all Stage 1 drivers support full live initramfs generation and bootloader configuration:

### A. Non-Destructive Drop-in Isolation for `archiso` and `miso` (`src/detect/init_mkinitcpio.go`)
On Arch and Manjaro derivatives, drop-in files in `/{etc,usr/lib}/mkinitcpio.conf.d/*.conf` can override `HOOKS`, injecting `autodetect` or `fsck` and breaking live boot.  
`buildMkinitcpioLive` isolates the live build without altering the target SquashFS config:
1. temporarily stashes `*.conf` drop-ins (`stashMkinitcpioDropins`) and restores them via `defer`;
2. writes a dedicated `/etc/mkinitcpio-eggs.conf` while leaving **`/etc/mkinitcpio.conf` untouched**, so `mkinitcpio -P` on an installed system continues using the user's native settings;
3. builds `/boot/eggs-initrd.img` inside the chroot and streams it out to the ISO staging directory.

### B. `dracut` vs. `initramfs-tools` Coexistence (`src/detect/init_dracut.go`)
On Fedora, RHEL/Rocky/Alma, openSUSE, and Garuda, `DracutDriver` builds the live initramfs with `dmsquash-live`. Because `dracut` can also be installed passively alongside `initramfs-tools` on some Debian/Ubuntu systems, `PrefersInitramfsTools` keeps Debian-family hosts on `openkylin` / `casper` / `live-boot` whenever `initramfs-tools` is active.

### C. Alpine Linux (`musl`) and `OA-SIDECAR` Early-Boot Hook (`src/detect/init_alpine.go` and `pkg_apk.go`)
Alpine ships neither `live-boot` nor `dracut`. `AlpineDriver` drives `mkinitfs` and injects the pure-Go **`OA-SIDECAR`** early-boot script, which probes hardware modaliases and loads `virtio`/`usb`/`isofs`/`squashfs`/`overlay` modules, locates the live medium by `LABEL` (`alpinelivelabel=...`), mounts `tmpfs` + `OverlayFS` (including optional `toram`), and switches root into `/sysroot`.

### D. LUKS2 / BELL Live Encryption (`src/ovary/luks.go`, `--crypted`)
In `--crypted` mode (`ModeCrypted`), `Ovary` wraps the live SquashFS inside a **LUKS2** container (512-bit `aes-xts-plain64`, `argon2id` KDF, `sector-size 512` for loop-device compatibility during live boot) without ever writing the plaintext passphrase to disk. Interactive crypto-profile prompts live in `src/cmd/luks_prompt.go`.

---

## 2. `Krill` Installer, Dynamic Calamares, and SELinux "Kamikaze" (`src/krill/`)

Installing the live system to disk (`eggs sysinstall`, `eggs install`, or `eggs krill`) converges on `src/krill/`:

1. **Automatic Live Staging (`src/krill/live_provision.go` and `live.go`)**  
   During `eggs produce`, `Ovary` injects the static `eggs` binary, session metadata (`live.conf`), and an `Install System` desktop launcher into `liveroot`, making every produced ISO installable out of the box.
2. **`Krill` TUI and Unattended Engine (`src/krill/krill.go`, `disks.go`, `tui.go`)**  
   Handles disk discovery, GPT/MBR partitioning (full-disk `erase` or partition `replace` with optional `/home` preservation), filesystems (`ext4`, `btrfs`, `xfs`, `f2fs`), swap, networking, locale/timezone, user creation, and either an interactive Bubble Tea TUI or unattended execution.
3. **Unified *Detect-First* Finalizer (`src/krill/finalizer.go`)**  
   Both `Krill` (direct Go call) and **Calamares** (via `eggs sysinstall --finalize`) delegate post-extraction setup to `Finalize`:
   - resolves the target root mountpoint automatically (`ResolveTargetRoot`, supporting `/tmp/calamares-root-*` and `$ROOT`);
   - re-runs `detect` directly against the installed target root (`TargetProfile`);
   - strips live-only artifacts (`live` user, temporary autologin configs, installer desktop launchers, live configs);
   - generates `fstab`, rebuilds the target host's native initramfs, and installs BIOS/UEFI bootloaders (`x86_64`, `arm64`, `riscv64`, preserving Secure Boot/shim when available).
4. **Dynamic Calamares 3.2/3.3 Generator (`src/krill/calamares.go`)**  
   When `calamares` is present on the live system, `SetupCalamaresConfig` generates complete runtime module configs and branding under `/etc/penguins-eggs.d/installer.d` (including PNG branding assets rendered via standard-library `image/png`), adapting modules to BIOS/UEFI, `systemd`/SysVinit, and `standard`/`clone` modes.
5. **Two-Phase SELinux "Kamikaze" Restoration (`src/krill/selinux_kamikaze.go` and `src/detect/selinux.go`)**  
   On SELinux-enabled distros (Fedora, RHEL, Rocky, AlmaLinux), the Live ISO boots with `selinux=0` (`ApplySELinuxBootParams`) so live `OverlayFS` mounts work cleanly, leaving extracted disk files without updated SELinux xattr labels. At the end of installation, `armSELinuxKamikaze` schedules a transparent two-phase restore:
   - **Phase 1 (first disk boot)**: creates `/.autorelabel`, strips `selinux=0`, and temporarily sets `enforcing=0` and `GRUB_TIMEOUT=1` in `/etc/default/grub` so the SELinux policy loads and relabels the filesystem without boot denials;
   - **Phase 2 (one-shot `krill-selinux-cleanup.service`)**: once relabeling finishes, `krill-selinux-cleanup.sh` restores the original `GRUB_CMDLINE_LINUX` and `GRUB_TIMEOUT`, regenerates `grub.cfg`, deletes its own unit and script ("Kamikaze"), and reboots cleanly into **enforcing** mode.

---

## 3. Four-Binary Static Suite and Built-In Services

To keep package boundaries strict and prevent circular imports, the suite builds as four static binaries (`CGO_ENABLED=0`) with acyclic internal dependency graphs:

```text
- eggs:       sys/config → detect/census/tools → krill → ovary → mcp → cmd
- chef:       sys → detect → chef/pkg/... → chef/cmd → cmd/chef
- wizard:     wizard → cmd/wizard (os/exec to eggs, zero internal dependencies)
- eggs-setup: cmd/eggs-setup (go:embed of eggs, chef, wizard, and shell completions)
```

| Binary | Entrypoint | Core Packages | Role and Dependency Boundary |
| :--- | :--- | :--- | :--- |
| **`eggs`** | `src/cmd/` | `sys`, `config`, `detect`, `census`, `tools`, `krill`, `ovary`, `mcp` | Core Live ISO remastering engine, `Krill`/Calamares system installer, `export`, `tools`, and `mcp` server. |
| **`chef`** | `src/cmd/chef/` | `src/chef/{cmd,pkg,recipes}`, `src/detect`, `src/sys` | Declarative YAML system provisioning (`~/.chef` or embedded catalog, `sysroot` overlays, TUI picker). Detects the host `PackageManager` via `src/detect`; zero coupling to `ovary`/`krill`. |
| **`wizard`** | `src/cmd/wizard/` | `src/wizard/` | Bubble Tea TUI dashboard with **zero internal package dependencies**: invokes `eggs` from `PATH` via `os/exec` with CLI preview, `sudo`/`pkexec` elevation, and live log streaming. |
| **`eggs-setup`** | `src/cmd/eggs-setup/` | `src/cmd/eggs-setup/` | Self-contained universal installer (`go:embed` of `eggs`, `chef`, `wizard`): atomic install into `/usr/local/bin` (or `--usr-bin`), shell completions (`bash`, `zsh`, `fish`), and `--uninstall`. |

Two cross-cutting subsystems round out `eggs`:
- **`src/census/`**: anonymous telemetry (`remaster` and `sysinstall`) using deterministic UUID v5 IDs, `parent_id` lineage tracking between remastered ISOs and installed systems, strict non-blocking HTTP timeouts, and full opt-out via `--anonymous`.
- **`src/mcp/`**: built-in **Model Context Protocol** JSON-RPC server (`eggs mcp`) enabling AI agents and assistants to inspect system profiles and run structured builds or diagnostics.

---

## 4. Quick Verification

```bash
# 1. Run the full test suite across all packages (detect, sys, ovary, krill, chef, wizard, census, mcp)
CGO_ENABLED=0 go test -v ./...
CGO_ENABLED=0 go vet ./...

# 2. Build the 3 static binaries (eggs, chef, wizard) and the self-contained eggs-setup installer
make
make setup

# 3. Verify all three primary tools in unprivileged dry-run / version mode
./eggs produce --dry-run
./chef cook --dry-run base
./wizard --version
```
