# STEP 2 — Pure-Go Low-Level Engine and Eternit (`src/sys/` and `src/ovary/`)

> **Architecture Notes**: This document covers the low-level engine (`mount`, `OverlayFS`, and `Eternit` in `src/sys/`; `mksquashfs` and `xorriso` in `src/ovary/`), why a separate C binary is unnecessary, and the safety invariants that protect the host on failure or interruption.

---

## 1. Why Static Go Binaries (`CGO_ENABLED=0`)

An earlier experimental branch split execution across two binaries (`coa` in Go and `oa` in C) communicating via JSON plans over pipes (`coa ell`). Auditing `oa` showed that only unmounting (`eternit.c`) and user account edits (`native.c`) actually ran in C, while `mksquashfs` and `xorriso` were already driven from Go.

On Linux, Go's `syscall.Mount` and `syscall.Unmount` (including `syscall.MNT_DETACH` and `syscall.EBUSY` handling) invoke **Linux kernel syscalls directly**, just like `<sys/mount.h>` in C.  
Using pure Go (`CGO_ENABLED=0`):
- eliminates `gcc`, `libc`, `cJSON`, and inter-process JSON serialization;
- produces **universal static binaries** (`eggs`, `chef`, `wizard`, `eggs-setup`) that cross-compile cleanly for `amd64`, `arm64`, and `riscv64` and run on both `glibc` and `musl`.

---

## 2. Eternit (`src/sys/mounts.go`) — Mount Safety Net

During remastering, critical host paths (`/dev`, `/proc`, `/sys`, `/run`, `/usr`, `/var`, and in `clone`/`crypted` modes even `/home`) are bind-mounted inside `workDir` (e.g., `/home/eggs`). If the process dies mid-run leaving active mounts behind, a subsequent `rm -rf` or retry could damage the host filesystem.

**Eternit** decontaminates the workspace through four defense layers in `src/sys/mounts.go`:

1. **Strict boundary validation (`ValidateWorkDir` and `isUnderWorkDir`)**  
   - Rejects empty, relative, or `"/"` paths.
   - Enforces exact directory boundaries (`mp == cleanWorkDir || strings.HasPrefix(mp, cleanWorkDir+"/")`): unmounting `/home/eggs` **never touches** `/home/eggs-backup` or `/home`.
   - Decodes `/proc/mounts` octal escape sequences (`\040` for spaces, `\011`, `\134`, etc.).

2. **Bottom-Up + LIFO ordering (`parseWorkDirMounts`)**  
   - Reads `/proc/mounts` and sorts mounts from deepest path (e.g., `/home/eggs/.overlay/lowerdir/usr` or `/home/eggs/liveroot/proc`) up to `/home/eggs/liveroot`.
   - Ties on identical mountpoints (such as stacked self-binds) unmount in reverse mount order (**LIFO**).

3. **Blocking `EBUSY` retries + `MNT_DETACH` fallback (`umountPath`)**  
   - Attempts a blocking `syscall.Unmount(path, 0)`.
   - On `EBUSY` (e.g., a child process still closing file descriptors), retries up to **10 times at 100ms intervals**.
   - Only if still busy after 1 second does it fall back to `syscall.Unmount(path, syscall.MNT_DETACH)` (lazy detach) followed by `syscall.Sync()`.

4. **Signal guard (`StartEternitGuard`) and `cleanup` / `destroy` CLI commands**  
   - `StartEternitGuard(workDir)` traps `SIGINT` (Ctrl+C), `SIGTERM`, and `SIGHUP`, paired with `defer guard.Close()` for normal returns, errors, or `panic`s.
   - A `sync.Mutex` + `sync.Once` prevents races: a second Ctrl+C while Eternit is unmounting waits for decontamination to finish before calling `os.Exit`.
   - Manual recovery commands remain available at any time:
     ```bash
     sudo go run ./src/cmd cleanup /home/eggs
     sudo go run ./src/cmd destroy
     ```

---

## 3. Isolated `liveroot` Bootstrap (`src/sys/mounts.go`)

`BootstrapLiveRoot(BootstrapOptions)` assembles a complete, isolated view of the host inside `<WorkDir>/liveroot` without copying gigabytes of system data:

1. **Internal rollback**: a local `defer` immediately triggers `EternitDecontaminate` if any mount step fails mid-bootstrap.
2. **Self-bind + `MS_PRIVATE` on `liveroot`**: lets chrooted tools like `pacman` (`CheckSpace`) see `/` as a real mountpoint, while `MS_PRIVATE` blocks mount propagation back to the host.
3. **Physical copy of `/etc`, `/boot`, and kernel symlinks**: copied in pure Go (`CopyTreePreserving`) while preserving symlinks (including relative/dangling ones), permissions, sticky/setuid bits, and `uid/gid`, allowing live configs, users, and initramfs images to be regenerated without touching the host.
4. **`usrmerge` symlinks and system bind-mounts**: for `bin`, `sbin`, `lib`, `lib64`, `opt`, `root`, and `srv`, recreates top-level symlinks on `usrmerge` hosts or performs idempotent bind-mounts otherwise.
5. **Anti-mount-bomb protection on `/home` (`ModeClone` / `ModeCrypted` only)**: mounts `/home` with `MS_BIND` → `MS_SLAVE` → `MS_REMOUNT|MS_BIND|MS_RDONLY`, preventing infinite recursion when `WorkDir` itself lives under `/home/eggs`.
6. **OverlayFS on `/usr` and `/var`**: bind-mounts host directories into `.overlay/lowerdir/<dir>` and mounts writable `overlay` filesystems onto `liveroot/<dir>`, allowing package installs, removals, and cache cleanups inside the chroot with zero impact on the host.
7. **Kernel API filesystems and `/tmp`**: mounts `proc` and `sysfs`, bind-mounts `/dev` and `/run`, and initializes `/tmp` with `1777` permissions (plus optional `tmpfs`).

---

## 4. Compression and ISO Packaging (`src/ovary/squashfs.go` and `src/ovary/xorriso.go`)

- **`src/ovary/squashfs.go`**:
  - Uses `1M` blocks (maximum compression block size supported by `mksquashfs`), all CPU cores (`runtime.NumCPU()`), and injects empty `/dev`, `/proc`, `/run`, `/sys`, `/tmp`, `/mnt`, and `/media` pseudo-directories in a single pass.
  - Defaults to `zstd` level `3`.
  - When `xz` is requested, enables the `-Xbcj x86` executable filter **only on `amd64` and `386`**: on `arm64` or `riscv64`, that filter performs no conversion while causing `mksquashfs` to compress every block twice.
- **`src/ovary/xorriso.go`**:
  - Inspects staged files in `SourceDir` and automatically selects one of three boot layouts:
    - **Hybrid BIOS + UEFI** (`isolinux.bin` + `isohdpfx.bin` + `efi.img` with `-isohybrid-gpt-basdat`);
    - **BIOS-only** (`isolinux`);
    - **Pure UEFI** (no `isolinux`, required on `arm64`, `riscv64`, and UEFI-only `x86_64` systems).
  - Invokes `exec.Command("xorriso", args...)` directly without `sh -c`, avoiding shell-escaping issues on paths with spaces or special characters.

---

## 5. Quick Verification

```bash
# Verify pure static builds and unit tests for sys and ovary
CGO_ENABLED=0 go test -v ./src/sys ./src/ovary
CGO_ENABLED=0 go vet ./...

# Test emergency cleanup CLI on a temporary directory
CGO_ENABLED=0 go run ./src/cmd cleanup /tmp/eggs-test
```
