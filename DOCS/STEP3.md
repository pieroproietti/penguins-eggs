# STEP 3 — Primo Ciclo Completo su Debian (`produce` / `src/ovary/`)

> **Filo di Arianna**: questo documento descrive come lo **Stadio 1** (i due assi `PackageManager` × `InitramfsDriver` in `src/detect/`) e lo **Stadio 2** (`Eternit` e `OverlayFS` in `src/sys/`, `mksquashfs` e `xorriso` in `src/ovary/`) si saldano in un ciclo completo capace di produrre una ISO live Debian ibrida BIOS/UEFI avviabile con `CGO_ENABLED=0` e zero dipendenze esterne a runtime.

---

## 1. La pipeline in 7 passi (`src/ovary/ovary.go`)

Il comando `produce` esegue l'intera catena sotto la sorveglianza di **Eternit**:

0. **Risoluzione automatica dei prerequisiti (`src/ovary/prerequisites.go`)**  
   Grazie al binario statico unico (`CGO_ENABLED=0`), non è più necessario distribuire `.deb`, `.rpm` o `PKGBUILD`: prima del preflight `CheckPrerequisites` controlla l'effettiva presenza su disco di `mksquashfs`, `xorriso`, `mkfs.vfat`, `mtools`, degli hook initramfs live (`live-boot`, `casper`, `dracut-live`, `archiso`, `manjaro-tools-iso`, `mkinitfs`) e dei bootloader. Se tutto c'è, prosegue in 1ms senza chiedere nulla; se manca qualcosa su una macchina vergine, elenca i pacchetti nativi esatti e chiede conferma `[S/n]` (oppure li installa direttamente con `-y`).
1. **Preflight senza effetti collaterali (`Preflight`, usabile anche via `--dry-run` da utente normale)**  
   Verifica profilo distribuzione (`apt + live-boot`), kernel attivo o più recente in `/lib/modules`, presenza dei binari host (`mksquashfs`, `xorriso`, `mkfs.vfat`, `mmd`, `mcopy`) e sorgenti bootloader. Se manca qualcosa, si ferma *prima* di montare qualunque directory.
2. **Attivazione `StartEternitGuard` + `BootstrapLiveRoot` (`[1/7]`)**  
   Aggancia subito i segnali `SIGINT`/`SIGTERM`/`SIGHUP` e il `defer guard.Close()`, ripulisce eventuali mount/residui di run precedenti e costruisce `<WorkDir>/liveroot` con `OverlayFS` scrivibili su `/usr` e `/var` e copie fisiche di `/etc` e `/boot`.
3. **Pulizia cache pacchetti nel chroot (`[2/7]`)**  
   Invoca `profile.PkgManager.CleanCache(liveRoot)`: svuota `archives` e `lists` dentro l'upperdir dell'`OverlayFS` così lo SquashFS nasce leggero senza toccare la cache reale dell'host.
4. **Sanitizzazione sistema e identità utente live (`[3/7]`, `src/ovary/bleach.go`)**  
   Azzera `fstab` e `crypttab`, garantisce `localtime`/`locale`/`hostname` (evitando blocchi di `systemd-firstboot` su installazioni *naked*), allestisce `eggs` e i launcher dell'installer live (`src/krill/live_provision.go`) e, in modalità `standard`, rimuove gli utenti umani dell'host iniettando l'utente `live` con autologin console/GUI.
5. **Copia Kernel e generazione Initramfs Live (`[4/7]`)**  
   Copia `vmlinuz` in `<IsoDir>/<LiveDir>/vmlinuz` e invoca `profile.Initramfs.Build(liveRoot, kver, initrdDest)`.
6. **Allestimento Bootloader BIOS/UEFI e `efi.img` (`[5/7]`, `src/ovary/bootloader.go`)**  
   Prepara `ISOLINUX` (BIOS) e `GRUB` (UEFI `x86_64`/`arm64`/`riscv64`), scrive `.disk/id` con l'UUID della build, genera `grub.cfg`, `isolinux.cfg` e il trampolino EFI guidati da `BootParams`, e formatta `EFI/BOOT/efi.img` (FAT) con `mkfs.vfat` + `mtools`.
7. **Compressione SquashFS, Decontaminazione anticipata e Packing ISO (`[6/7]` – `[7/7]`)**  
   Genera `<WorkDir>/excludes.list`, comprime `liveroot` con `mksquashfs` (o cifra il contenitore LUKS2 in `src/ovary/luks.go` se `--crypted`), **smonta subito `liveroot` con `EternitDecontaminate`** (così l'host è già in sicurezza prima ancora della fase finale) e assembla la ISO ibrida con `xorriso`.

---

## 2. Trappole specifiche di Debian risolte in questo stadio

### A. La diversione `live-update-initramfs` (`src/detect/init_liveboot.go`)
Sulle macchine Debian in cui è installato `live-tools`, `/usr/sbin/update-initramfs` è un symlink a `live-update-initramfs`, che dentro un chroot spesso salta silenziosamente la scrittura di `/boot/initrd.img-*`.  
`LiveBootDriver.Build` risolve il problema alla radice:
- imposta `RESUME=none` in `/etc/initramfs-tools/conf.d/resume` (evitando l'attesa di 90 secondi al boot per lo swap UUID dell'host);
- assicura in `/etc/initramfs-tools/modules` i driver `virtio_pci`, `virtio_blk`, `virtio_scsi`, `isofs`, `overlay` (indispensabili per il boot su QEMU/KVM/Proxmox);
- invoca direttamente **`mkinitramfs -o /boot/eggs-initrd.img <kver>`** quando disponibile (ripiegando su `update-initramfs` con marker `/.live-build` solo in assenza di `mkinitramfs`).

### B. `PATH` ridotto su Debian (`src/sys/exec.go` e `src/ovary/bootloader.go`)
Su Debian, ambienti non-login o `su`/`sudo` possono omettere `/usr/sbin` e `/sbin` dal `PATH`, rendendo invisibili `chroot`, `mkinitramfs`, `mkfs.vfat`. Tutti i sottoprocessi iniettano esplicitamente `SafeSystemPath` (`PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin`).

### C. Hash password `$6$` SHA-512 in Go puro (`src/sys/exec.go`)
Per non introdurre `libcrypt` in C, `CryptSHA512` in `src/sys/exec.go` implementa direttamente i 5000 round della specifica glibc `$6$` usando `crypto/sha512` e `crypto/rand` della standard library (verificata nei test unitari contro il vettore ufficiale di Ulrich Drepper).

### D. Autologin immediato sia su Debian *naked* (CLI) sia Desktop (`src/ovary/bleach.go`)
Oltre a rimuovere gli utenti host (`UID/GID 1000..59999` da `passwd`, `shadow`, `group`, `gshadow`, `subuid`, `subgid`) e allineare la password di `root` solo se `root` era già abilitato sull'host, `ConfigureStandardLiveUser` configura:
- il drop-in systemd `getty@tty1.service.d/autologin.conf` (e fallback `/etc/inittab` per SysVinit/Devuan/OpenRC) così una ISO *naked* entra subito in shell pronta all'uso;
- i file di autologin per `LightDM`, `SDDM` e `GDM3`/`GDM` se presenti.

### E. Doppio canale per i Bootloader (`src/ovary/bootloader.go`)
`StageBootloaders` utilizza automaticamente `/usr/share/penguins-eggs/bootloaders` (se presente), ma cade in piedi anche su una macchina Debian "nuda" pescando direttamente da `/usr/lib/ISOLINUX`, `/usr/lib/syslinux/modules/bios` e `/usr/lib/grub/<arch>-efi` (con generazione dinamica via `grub-mkstandalone` se manca il binario monolitico).

---

## 3. Comandi per testare lo Step 3

```bash
# 1. Test unitari completi (incluso vettore glibc $6$ SHA-512, utenti, kernel e menu)
CGO_ENABLED=0 go test -v ./...

# 2. Verifica preflight reale sull'host (senza root e senza montare nulla)
CGO_ENABLED=0 go run ./src/cmd produce --dry-run

# 3. Compilazione binario unico statico e generazione ISO reale
CGO_ENABLED=0 go build -o eggs ./src/cmd
sudo ./eggs produce
```
