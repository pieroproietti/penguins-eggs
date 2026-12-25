[![Penguins' Eggs](https://penguins-eggs.net/img/penguins-header.png)](https://penguins-eggs.net)

# Penguins' Eggs — Live ISO Images

[![Latest GitHub Release](https://img.shields.io/github/v/release/pieroproietti/penguins-eggs?label=latest%20release&color=0366d6)](https://github.com/pieroproietti/penguins-eggs/releases/latest)
[![Latest Release Downloads](https://img.shields.io/github/downloads/pieroproietti/penguins-eggs/latest/total?label=downloads%40latest&color=28a745)](https://github.com/pieroproietti/penguins-eggs/releases/latest)
[![Total GitHub Downloads](https://img.shields.io/github/downloads/pieroproietti/penguins-eggs/total?label=total%20downloads&color=007ec6)](https://github.com/pieroproietti/penguins-eggs/releases)

This directory hosts bootable, installable Live ISO images built with **Penguins' Eggs** across **`amd64`**, **`arm64`**, and **`riscv64`**.

> **🔐 Live Session Credentials:** All ISO images boot automatically into the live session (**autologin** enabled) with **`user=live`** and **`password=evolution`** (`sudo` privileges enabled).

---

## 1. Available Editions on SourceForge

SourceForge hosts the complete ISO catalog: **`naked`** minimal CLI bases for **all three architectures**, plus pre-built **`colibri`** graphical Xfce4 desktop editions for **`arm64`** and **`riscv64`**:

| Edition | Architectures Here | Environment | Installer | Best For |
| :--- | :--- | :--- | :--- | :--- |
| **`naked`** | `amd64`, `arm64`, `riscv64` | Minimal CLI system | **Krill** TUI (`sudo eggs sysinstall`) | Clean Linux base to customize with `chef`, servers, VMs, or custom remasters |
| **`colibri`** | `arm64`, `riscv64` | **Xfce4** desktop (`LightDM` + Whisker Menu) | **Calamares** GUI & **Krill** TUI | Ready-to-use lightweight desktop on ARM64 and RISC-V UEFI systems |

---

## 2. Edition Guide

### `naked` — The Bare Penguin (`amd64`, `arm64`, `riscv64`)

A `naked` ISO is a **minimal, reproducible, CLI-oriented system** kept free of desktop bloat and updated up to the build date. Think of `naked` as the **bare penguin**: fully functional, bootable, and installable out of the box, ready to be dressed however you like.

1. **Install to disk:** Boot the ISO and launch the built-in **Krill** system installer:
   ```bash
   sudo eggs sysinstall
   ```
2. **Customize with `chef` (optional):** After rebooting into the installed system, apply a complete desktop *costume* or any combination of YAML recipes in a single command:
   ```bash
   sudo chef colibri     # Lightweight Xfce4 desktop (LightDM + Whisker Menu)
   sudo chef             # Interactive TUI to pick and combine recipes
   ```

   Available desktop costumes in `chef` include:
   * `colibri` — **Xfce4** lightweight desktop
   * `albatros` — **KDE Plasma** desktop
   * `duck` — **Cinnamon** desktop
   * `eagle` — **GNOME** desktop
   * `sparrow` — **MATE** desktop
   * `swallow` — **LXQt** desktop

### `colibri` — Lightweight Xfce4 Desktop (`arm64` & `riscv64`)

On **`arm64`** and **`riscv64`**, downloading and installing an entire desktop environment over emulated VMs or board links can take time. SourceForge therefore provides ready-to-boot **`colibri`** editions pre-configured via `chef colibri`, featuring:

* **Xfce4** desktop environment with **LightDM** autologin, Whisker Menu, audio integration, and Penguins artwork;
* Full **Penguins' Eggs** suite (`eggs`, `chef`, `wizard`) pre-installed for disk installation or further remastering.

---

## 3. Distribution Identity & Filename Format

Every ISO follows a deterministic naming pattern:

```text
egg-of-<distro>-<release>-<edition>-<arch>-<YYYY-MM-DD_HHMM>.iso
```

Examples:

```text
egg-of-debian-forky-naked-amd64-2026-12-25_1000.iso
egg-of-fedora-44-naked-amd64-2026-12-25_1015.iso
egg-of-opensuse-slowroll-naked-amd64-2026-12-25_1030.iso
egg-of-debian-forky-naked-arm64-2026-12-25_1045.iso
egg-of-debian-forky-colibri-arm64-2026-12-25_1100.iso
egg-of-debian-forky-colibri-riscv64-2026-12-25_1130.iso
```

**Distribution matters:** Penguins' Eggs does not flatten different distributions into one generic OS. Each ISO is a faithful live remaster of the distribution named in the filename, preserving its native package manager (`apt`, `pacman`, `dnf`, `zypper`, `apk`), kernel, initramfs framework (`live-boot`, `casper`, `openkylin`, `archiso`, `miso`, `dracut`, `mkinitfs`), and SELinux policies.

---

## 4. Architecture & Firmware Notes

| Architecture | Boot Mode | Target Hardware & Virtualization |
| :--- | :--- | :--- |
| **`amd64`** (`x86_64`) | Hybrid **BIOS** (MBR / ISOLINUX) + **UEFI** (`BOOTX64.EFI` / GPT) | Standard 64-bit Intel/AMD PCs, bare-metal servers, Proxmox, QEMU/KVM, VirtualBox, VMware |
| **`arm64`** (`aarch64`) | Pure **UEFI** (`BOOTAA64.EFI` / GPT) | UEFI ARM64 SBCs & servers, Proxmox/QEMU (`AAVMF` / `edk2-aarch64`), Apple Silicon VMs (UTM, VMware, Parallels) |
| **`riscv64`** (`riscv64`) | Pure **UEFI** (`BOOTRISCV64.EFI` / GPT / BRS) | UEFI/BRS RISC-V boards and QEMU (`qemu-system-riscv64 -M virt` with EDK2 `RISCV_VIRT_CODE.fd`) |

---

**Links:** [Official Website](https://penguins-eggs.net) · [Universal Installers (`eggs-setup`)](../Packages/) · [GitHub Releases (Latest)](https://github.com/pieroproietti/penguins-eggs/releases/latest) · [GitHub Repository](https://github.com/pieroproietti/penguins-eggs)
