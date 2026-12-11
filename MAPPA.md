# Mappa per dominio operativo di `penguins-eggs` (Go)

La codebase è organizzata secondo il vocabolario operativo storico di **penguins-eggs** (`ovary`, `krill`, `census`, `detect`, `sys`, `cmd`), con un grafo di dipendenze lineare (`sys`/`config` → `detect`/`census` → `krill` → `ovary` → `cmd`):

```text
src/
├── cmd/                  # Solo i comandi CLI (1 file per comando)
│   ├── main.go           # Entrypoint, versione, help globale e dispatch
│   ├── detect.go         # Diagnostica driver, BootParams, stato live, rete e storage
│   ├── produce.go        # Produzione ISO live (--clone, --crypted) e prerequisiti
│   ├── sysinstall.go     # Installazione su disco (Calamares GUI o Krill TUI/unattended)
│   ├── wizard.go         # Wizard interattivo a 3 step per la rimasterizzazione
│   ├── luks_prompt.go    # Prompt interattivo profilo e passphrase LUKS2 (BELL)
│   ├── destroy.go        # Smontaggio Eternit e pulizia del nido (destroy / kill)
│   ├── config.go         # Visualizzazione e modifica configurazione (/etc/penguins-eggs.d)
│   ├── export.go         # Esportazione ISO, binari e log verso storage remoti (es. Proxmox)
│   ├── tools.go          # Sottocomandi di manutenzione (clean, repo, skel, grub40)
│   ├── completion.go     # Autocompletamento shell (bash, zsh, fish)
│   ├── adapt.go          # Adattamento risoluzione video in VM
│   ├── mcp.go            # Gestione server Model Context Protocol per agenti AI
│   └── tui.go            # Primitive TUI condivise per i menu CLI
│
├── ovary/                # Tutto ciò che "cova" e crea la ISO
│   ├── ovary.go          # Il flusso principale dei 7 step (Preflight, Produce, Destroy)
│   ├── prerequisites.go  # Controllo e installazione guidata dei pacchetti mancanti
│   ├── squashfs.go       # Creazione filesystem.squashfs (zstd/xz/gzip)
│   ├── bootloader.go     # GRUB / EFI / ISOLINUX ed efi.img FAT per la ISO
│   ├── xorriso.go        # Impacchettamento finale della ISO ibrida BIOS/UEFI
│   ├── bleach.go         # Pulizia file temporanei, excludes.list e utente live
│   └── luks.go           # Cifratura LUKS2 / BELL (--crypted) per live-boot
│
├── krill/                # Tutto l'installer di sistema (TUI, unattended e Calamares)
│   ├── krill.go          # Orchestratore dell'installazione su disco
│   ├── disks.go          # Rilevamento dischi, partizionamento GPT/MBR e formattazione
│   ├── finalizer.go      # Pulizia artefatti live, initramfs e bootloader sul disco target
│   ├── tui.go            # Interfaccia a terminale interattiva di Krill
│   ├── calamares.go      # Generatore dinamico della configurazione Calamares
│   ├── live.go           # Rilevamento sessione live, SquashFS sorgente e metadati
│   ├── live_provision.go # Iniezione binario eggs e launcher desktop nella live
│   └── selinux_kamikaze.go # Servizi one-shot di relabeling SELinux post-installazione
│
├── detect/               # Gli "occhi" del sistema (due assi ortogonali + SELinux)
│   ├── profile.go        # Interfacce PackageManager / InitramfsDriver e DetectProfile
│   ├── pkg_apt.go        # APT / dpkg (Debian, Devuan, Ubuntu, openKylin)
│   ├── pkg_pacman.go     # Pacman (Arch, Manjaro, Garuda, CachyOS)
│   ├── pkg_dnf.go        # DNF / rpm (Fedora, RHEL, Rocky, AlmaLinux)
│   ├── pkg_zypper.go     # Zypper / rpm (openSUSE)
│   ├── init_liveboot.go  # Initramfs live-boot (Debian, Devuan)
│   ├── init_casper.go    # Initramfs casper (Ubuntu, Mint)
│   ├── init_openkylin.go # Initramfs openKylin
│   ├── init_archiso.go   # Initramfs archiso (Arch)
│   ├── init_miso.go      # Initramfs miso (Manjaro)
│   ├── init_mkinitcpio.go # Motore comune mkinitcpio live con isolamento drop-in
│   ├── init_dracut.go    # Initramfs dracut dmsquash-live (Fedora, openSUSE, Garuda)
│   └── selinux.go        # Rilevamento SELinux cross-distro e parametri boot live
│
├── sys/                  # Utility pure di basso livello (zero logica di dominio ISO/installer)
│   ├── mounts.go         # Bootstrap OverlayFS di liveroot e guardia Eternit su /proc/mounts
│   └── exec.go           # Esecuzione comandi (host/chroot), copia streaming, kernel, crypt $6$
│
├── config/               # Lettura/scrittura configurazione /etc/penguins-eggs.d
├── census/               # Telemetria anonima (remaster/sysinstall), lineage parent_id e opt-out --anonymous
├── tools/                # Utility di manutenzione host (clean/bleach, repo, skel, grub40, completion)
└── mcp/                  # Server JSON-RPC Model Context Protocol integrato
```
