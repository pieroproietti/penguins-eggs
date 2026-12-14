# STEP 1 — Orthogonal Axes and Capability Detection (`src/detect/`)

> **Architecture Notes**: This document records the design decisions, files, and invariants of **Stage 1**, kept current with `src/detect/` and `src/sys/` for quick navigation.

---

## 1. Problem Statement

Legacy multi-distro code tends to harden into rigid family trees (`Debian family`, `Arch family`, `RedHat family`) riddled with distro-name exceptions (`if distro == "garuda"`, `if distro == "openkylin"`, `if distro == "ubuntu"`).

In practice, Linux remastering relies on **two orthogonal, independent mechanisms** (plus cross-cutting SELinux handling):
1. **Package and cache management** (`PackageManager`).
2. **Live initramfs generation and boot parameters** (`InitramfsDriver`).

Modeling these axes as minimal standard-library Go interfaces lets any combination—including cross-family setups like **Garuda Linux = `pacman` + `dracut`**—work naturally by composition without special-case branches.

---

## 2. Core Contracts (`src/detect/profile.go`)

All core abstractions live in `src/detect/profile.go`:

- **`PackageManager`** (`Name`, `Detect`, `CleanCache`, `IsInstalled`, `Install`, `Remove`)  
  Always operates against an explicit `rootDir` (`"/"` for the live host, or a chroot / `liveroot` path).
- **`InitramfsDriver`** (`Name`, `Detect`, `Build`, `BootConfig`)  
  Builds the initramfs image for a target kernel and returns `BootParams` (`LiveDir`, `KernelArgs`, `SquashFSName`, `InitramfsName`) for the bootloader.
- **`DetectProfile(rootDir, pkgDrivers, initDrivers)`**  
  Evaluates both driver slices in order, detects SELinux state (`src/detect/selinux.go`), and returns a `SystemProfile{PkgManager, Initramfs, SELinux}`.

Command execution (direct when `rootDir == "/"` or wrapped in `chroot <rootDir>` otherwise) and streaming file copies (`CopyFileStreaming` via `io.Copy`, avoiding high RAM usage on large initramfs images) are isolated in `src/sys/exec.go`.

---

## 3. Architectural Invariants

### A. One File per Concrete Package Manager (Separate `dnf` and `zypper`, No Generic `rpm`)
A shared `rpm` wrapper would force internal `switch` statements back into every method as soon as flags (`--no-recommends`) or bootloader package names diverge between Fedora and openSUSE.  
Instead, five branch-free implementations handle each package manager directly:
- `src/detect/pkg_apt.go` (`apt` + `dpkg-query`, with `DEBIAN_FRONTEND=noninteractive`)
- `src/detect/pkg_pacman.go` (`pacman -S --noconfirm --needed`, direct cleanup of `var/cache/pacman/pkg`)
- `src/detect/pkg_dnf.go` (`dnf` + `rpm -q`)
- `src/detect/pkg_zypper.go` (`zypper --non-interactive` + `rpm -q`)
- `src/detect/pkg_apk.go` (`apk` on Alpine Linux / `musl`)

### B. Registration Order in `DefaultInitramfsDrivers()` Matters
Derivative distributions often retain parent-distro scripts on disk (e.g., openKylin and Ubuntu ship `initramfs-tools` like Debian; Manjaro ships `mkinitcpio` like Arch).

To match the right driver without negative cross-checks ("if Debian and *not* Ubuntu and *not* openKylin..."), `DefaultInitramfsDrivers()` evaluates drivers **from most specific to most generic**:

1. `OpenKylinDriver` (`src/detect/init_openkylin.go`) — checks `ID=openkylin` in `/etc/os-release` or `kylin-os-installer`
2. `CasperDriver` (`src/detect/init_casper.go`) — checks Ubuntu/Mint `casper` scripts
3. `LiveBootDriver` (`src/detect/init_liveboot.go`) — checks standard Debian/Devuan `live-boot`
4. `MisoDriver` (`src/detect/init_miso.go`, shared engine `init_mkinitcpio.go`) — checks Manjaro `miso` hooks
5. `ArchisoDriver` (`src/detect/init_archiso.go`, shared engine `init_mkinitcpio.go`) — checks Arch `archiso` hooks
6. `AlpineDriver` (`src/detect/init_alpine.go`) — checks Alpine Linux `mkinitfs`
7. `DracutDriver` (`src/detect/init_dracut.go`) — checks `dracut` (`dmsquash-live`) for Fedora, openSUSE, Garuda, EndeavourOS

> **Rule of thumb**: When adding a specialized derivative, register it in `DefaultInitramfsDrivers()` **before** its parent family's generic driver and add a simulated rootfs under `testdata/roots/`.

---

## 4. Simulated Profiles (`testdata/roots/`)

To test detection in milliseconds without containers or root privileges, `testdata/roots/` provides 10 minimal rootfs trees verified by `src/detect/detect_test.go`:

| Profile | `PackageManager` | `InitramfsDriver` | Verification Notes |
| :--- | :--- | :--- | :--- |
| `alpine` | `apk` | `alpine` | `apk` + `mkinitfs` (`musl`) |
| `arch` | `pacman` | `archiso` | `usr/lib/initcpio/hooks/archiso` hook |
| `debian` | `apt` | `live-boot` | `initramfs-tools/scripts/live` script |
| `devuan` | `apt` | `live-boot` | Same as Debian, systemd-independent |
| `fedora` | `dnf` | `dracut` | `dnf` + `rpm` + `dracut` (+ SELinux) |
| `garuda` | `pacman` | `dracut` | Cross-family pairing: Arch packages + `dracut` |
| `manjaro` | `pacman` | `miso` | `usr/lib/initcpio/hooks/miso` hook |
| `openkylin` | `apt` | `openkylin` | Also includes `scripts/live` to verify priority over `live-boot` |
| `opensuse` | `zypper` | `dracut` | `zypper` + `rpm` + `dracut` |
| `ubuntu` | `apt` | `casper` | `initramfs-tools/scripts/casper` script |

---

## 5. Quick Verification

```bash
# Run the test suite across all 10 simulated profiles
go test -v ./src/detect

# Manually test detection on the current host or a simulated rootfs
go run ./src/cmd detect
go run ./src/cmd detect testdata/roots/garuda
```
