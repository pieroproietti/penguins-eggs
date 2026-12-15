# STEP 3 — End-to-End Debian Pipeline (`produce` / `src/ovary/`)

> **Architecture Notes**: This document explains how **Stage 1** (`PackageManager` × `InitramfsDriver` in `src/detect/`) and **Stage 2** (`Eternit` and `OverlayFS` in `src/sys/`, `mksquashfs` and `xorriso` in `src/ovary/`) come together in `produce` to build a bootable hybrid BIOS/UEFI Debian Live ISO with `CGO_ENABLED=0` and zero external Go runtime dependencies.

---

## 1. The 7-Step Pipeline (`src/ovary/ovary.go`)

`produce` runs the entire build under **Eternit** protection:

0. **Automatic prerequisite check (`src/ovary/prerequisites.go`)**  
   Because `eggs` ships as a single static binary (`CGO_ENABLED=0`), native `.deb`, `.rpm`, or `PKGBUILD` wrappers are unnecessary. Before preflight, `CheckPrerequisites` checks on disk for `mksquashfs`, `xorriso`, `mkfs.vfat`, `mtools`, `git`, `rsync`, live initramfs hooks (`live-boot`, `casper`, `dracut-live`, `archiso`, `manjaro-tools-iso`, `mkinitfs`), and bootloaders. When everything is present, it finishes in ~1ms; when tools are missing on a fresh host, it lists the exact native packages and prompts `[Y/n]` (or installs them unattended with `-y`).
1. **Side-effect-free preflight (`Preflight`, also available unprivileged via `--dry-run`)**  
   Verifies the distro profile (`apt + live-boot`), active or latest kernel in `/lib/modules`, required host binaries (`mksquashfs`, `xorriso`, `mkfs.vfat`, `mmd`, `mcopy`), and bootloader assets. Any missing requirement aborts *before* mounting a single directory.
2. **`StartEternitGuard` + `BootstrapLiveRoot` (`[1/7]`)**  
   Registers `SIGINT`/`SIGTERM`/`SIGHUP` traps and `defer guard.Close()`, cleans leftover mounts or artifacts from previous runs, and assembles `<WorkDir>/liveroot` with writable `OverlayFS` layers on `/usr` and `/var` plus physical copies of `/etc` and `/boot`.
3. **Chroot package cache cleanup (`[2/7]`)**  
   Calls `profile.PkgManager.CleanCache(liveRoot)`, clearing `archives` and `lists` inside the `OverlayFS` upperdir so the SquashFS stays compact without touching the host's real package cache.
4. **System sanitization and live user setup (`[3/7]`, `src/ovary/bleach.go`)**  
   Clears `fstab` and `crypttab`, ensures `localtime`/`locale`/`hostname` exist (preventing `systemd-firstboot` hangs on minimal CLI installs), stages `eggs` and live installer launchers (`src/krill/live_provision.go`), and in `standard` mode strips host human accounts and creates the `live` user with console/GUI autologin.
5. **Kernel copy and live initramfs generation (`[4/7]`)**  
   Copies `vmlinuz` into `<IsoDir>/<LiveDir>/vmlinuz` and runs `profile.Initramfs.Build(liveRoot, kver, initrdDest)`.
6. **BIOS/UEFI bootloader staging and `efi.img` (`[5/7]`, `src/ovary/bootloader.go`)**  
   Stages `ISOLINUX` (BIOS) and `GRUB` (UEFI `x86_64`/`arm64`/`riscv64`), writes the build UUID to `.disk/id`, renders `grub.cfg`, `isolinux.cfg`, and the embedded EFI bootstrap config from `BootParams`, and builds the FAT `EFI/BOOT/efi.img` image via `mkfs.vfat` + `mtools`.
7. **SquashFS compression, early decontamination, and ISO assembly (`[6/7]` – `[7/7]`)**  
   Writes `<WorkDir>/excludes.list`, compresses `liveroot` with `mksquashfs` (or encrypts the LUKS2 container in `src/ovary/luks.go` when `--crypted` is set), **immediately unmounts `liveroot` via `EternitDecontaminate`** (securing the host before final ISO packing begins), and builds the hybrid ISO with `xorriso`.

---

## 2. Debian-Specific Edge Cases Solved

### A. `live-update-initramfs` Diversion (`src/detect/init_liveboot.go`)
On Debian systems with `live-tools` installed, `/usr/sbin/update-initramfs` is diverted to `live-update-initramfs`, which often silently skips writing `/boot/initrd.img-*` inside a chroot.  
`LiveBootDriver.Build` avoids this directly:
- writes `RESUME=none` to `/etc/initramfs-tools/conf.d/resume` (preventing 90-second boot delays waiting for the host's swap UUID);
- ensures `virtio_pci`, `virtio_blk`, `virtio_scsi`, `isofs`, and `overlay` are listed in `/etc/initramfs-tools/modules` (required for QEMU/KVM/Proxmox virtualized boots);
- invokes **`mkinitramfs -o /boot/eggs-initrd.img <kver>`** directly when available (falling back to `update-initramfs` with a `/.live-build` marker only if `mkinitramfs` is absent).

### B. Minimal `PATH` under `su`/`sudo` (`src/sys/exec.go` and `src/ovary/bootloader.go`)
Non-login shells or `su`/`sudo` on Debian can omit `/usr/sbin` and `/sbin` from `PATH`, hiding `chroot`, `mkinitramfs`, and `mkfs.vfat`. All subprocesses explicitly inject `SafeSystemPath` (`PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin`).

### C. Pure-Go `$6$` SHA-512 Password Hashing (`src/sys/exec.go`)
To avoid pulling in C `libcrypt`, `CryptSHA512` in `src/sys/exec.go` implements the full 5000-round glibc `$6$` specification using standard-library `crypto/sha512` and `crypto/rand` (unit-tested against Ulrich Drepper's official test vectors).

### D. Out-of-the-Box Autologin on Minimal CLI and Desktop Systems (`src/ovary/bleach.go`)
In addition to removing host users (`UID/GID 1000..59999` across `passwd`, `shadow`, `group`, `gshadow`, `subuid`, `subgid`) and syncing the `root` password only if `root` login was already enabled on the host, `ConfigureStandardLiveUser` configures:
- systemd `getty@tty1.service.d/autologin.conf` drop-in (plus `/etc/inittab` fallback for SysVinit/Devuan/OpenRC) so minimal CLI ISOs boot straight to an interactive shell;
- autologin configs for `LightDM`, `SDDM`, and `GDM3`/`GDM` when installed.

### E. Dual-Path Bootloader Lookup (`src/ovary/bootloader.go`)
`StageBootloaders` uses `/usr/share/penguins-eggs/bootloaders` when present, and otherwise falls back cleanly on standard Debian installations to `/usr/lib/ISOLINUX`, `/usr/lib/syslinux/modules/bios`, and `/usr/lib/grub/<arch>-efi` (generating standalone EFI binaries via `grub-mkstandalone` when monolithic images are absent).

---

## 3. Verification Commands

```bash
# 1. Run full unit tests (including glibc $6$ SHA-512 vectors, users, kernel lookup, and menus)
CGO_ENABLED=0 go test -v ./...

# 2. Run host preflight without root or filesystem mounts
CGO_ENABLED=0 go run ./src/cmd produce --dry-run

# 3. Build static binary and produce a Live ISO
CGO_ENABLED=0 go build -o eggs ./src/cmd
sudo ./eggs produce
```
