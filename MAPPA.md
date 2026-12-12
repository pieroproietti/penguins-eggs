# Mappa per dominio operativo di `penguins-eggs` (Go)

La codebase è organizzata secondo il vocabolario operativo storico di **penguins-eggs** (`ovary`, `krill`, `chef`, `wizard`, `census`, `detect`, `sys`, `config`, `tools`, `mcp`, `cmd`), con quattro eseguibili statici indipendenti e disaccoppiati (`eggs` in `src/cmd/`, `chef` in `src/cmd/chef/`, `wizard` in `src/cmd/wizard/` e l'installer auto-contenuto `eggs-setup` in `src/cmd/eggs-setup/`):

- Grafo `eggs`: `sys`/`config` → `detect`/`census`/`tools` → `krill` → `ovary` → `mcp` → `cmd` (`eggs`)
- Grafo `chef`: `sys` → `chef/pkg/...` → `chef/cmd` → `cmd/chef` (`chef`)
- Grafo `wizard`: `wizard` → `cmd/wizard` (`wizard`, frontend TUI esterno dedicato a `eggs` nel `PATH` via `os/exec`)
- Grafo `eggs-setup`: `cmd/eggs-setup` (`eggs-setup`, installer statico `go:embed` con payload `eggs`, `chef`, `wizard` e setup completion)

```text
src/
├── cmd/                        # Comandi CLI di eggs (1 file per comando) ed entrypoint dei binari separati
│   ├── main.go                 # Entrypoint di eggs, versione, help globale, cleanup e dispatch
│   ├── detect.go               # Diagnostica driver, BootParams, stato live, rete e storage (--json)
│   ├── produce.go              # Produzione ISO live (--clone, --crypted) e verifica prerequisiti
│   ├── sysinstall.go           # Installazione su disco (Calamares GUI, Krill TUI/unattended e hook --finalize)
│   ├── luks_prompt.go          # Prompt interattivo profilo e passphrase LUKS2 (BELL)
│   ├── destroy.go              # Smontaggio Eternit e pulizia del nido (destroy)
│   ├── config.go               # Visualizzazione e modifica configurazione (/etc/penguins-eggs.d)
│   ├── export.go               # Esportazione ISO, pacchetti eggs-setup e log verso storage remoti (es. Proxmox)
│   ├── tools.go                # Sottocomandi di manutenzione (clean, skel, grub40)
│   ├── completion.go           # Autocompletamento shell per eggs (bash, zsh, fish e --install)
│   ├── adapt.go                # Adattamento risoluzione video in VM
│   ├── mcp.go                  # Gestione server Model Context Protocol per agenti AI
│   ├── tui.go                  # Primitive TUI condivise per i prompt CLI (select, confirm, password)
│   ├── chef/                   # Entrypoint CLI autonomo del binario separato `chef`
│   │   └── main.go             # Bootstrap di `penguins-eggs/src/chef/cmd` con versione build-time
│   ├── wizard/                 # Entrypoint CLI autonomo del binario TUI separato `wizard`
│   │   └── main.go             # Avvio plancia TUI per `eggs produce`, --dry-run e version
│   └── eggs-setup/             # Installer statico auto-contenuto (`eggs-setup-<ver>-<arch>`)
│       ├── main.go             # Estrazione atomica di eggs/chef/wizard, fallback /usr/bin, completion e --uninstall
│       └── payload/            # Directory staging go:embed popolata da `make setup` / `make release`
│
├── wizard/                     # Plancia TUI pure-Go per `eggs produce` (zero dipendenze interne)
│   ├── wizard.go               # Schermata unica Bubble Tea (header detect, form produce e anteprima CLI)
│   └── runner.go               # Esecutore os/exec con elevazione sudo/pkexec e log streaming live
│
├── chef/                       # Motore dichiarativo delle ricette YAML (penguins-chef, dipende solo da sys)
│   ├── cmd/                    # CLI Cobra di chef
│   │   ├── root.go             # Comando radice `chef`
│   │   ├── cook.go             # Esecuzione ricette (`chef cook`, picker TUI, --pull/--url/--branch, --dry-run)
│   │   ├── export.go           # Sottocomando `chef export`
│   │   ├── export_log.go       # Esportazione log/report di provisioning (`chef export log`)
│   │   ├── export_pkg.go       # Esportazione artefatti (`chef export pkg`)
│   │   ├── completion.go       # Autocompletamento shell per chef (bash, zsh, fish e --install)
│   │   ├── gen_docs.go         # Generazione documentazione CLI
│   │   └── version.go          # Stampa versione di chef
│   ├── pkg/
│   │   ├── chef/               # Risoluzione root ricette (~/.chef o locale) e clone/pull repository Git
│   │   │   ├── get.go          # Clone/update del repository ricette penguins-chef
│   │   │   └── get-chef-root.go # Ricerca root ricette, branch e remote origin
│   │   ├── distro/             # Rilevamento famiglia distribuzione per i profili ricetta
│   │   │   └── distro.go       # Mapping distro family tramite sys.ReadOSRelease
│   │   ├── provision/          # Motore di validazione ed esecuzione ricette
│   │   │   ├── recipe.go       # Modello YAML di ricette, profili, pacchetti, file, servizi e comandi
│   │   │   ├── engine.go       # Pianificazione ed esecuzione sequenziale dei passi di provisioning
│   │   │   ├── backends.go     # Backend gestori pacchetti (apt, pacman, dnf, zypper, apk)
│   │   │   └── sysroot.go      # Sincronizzazione overlay sysroot su host
│   │   ├── tui/                # Selettore interattivo ricette Bubble Tea
│   │   │   ├── picker.go       # Navigazione categorie e ricette in TUI
│   │   │   └── recipe.go       # Scansione catalogo ricette disponibili
│   │   └── utils/              # Esecuzione comandi e logging strutturato di chef
│   │       ├── exec.go         # Runner comandi di sistema
│   │       ├── logs.go         # Output console formattato
│   │       └── technical_logger.go # Report tecnico in /var/log/chef
│   └── recipes/                # Catalogo ricette YAML e overlay sysroot (base, costumes, de, dm, development, ...)
│
├── ovary/                      # Tutto ciò che "cova" e crea la ISO live
│   ├── ovary.go                # Flusso principale dei 7 step (Preflight, Produce, Destroy)
│   ├── naming.go               # Naming deterministico ISO, VolID dinamico e ricerca pattern per export
│   ├── prerequisites.go        # Controllo e auto-installazione guidata dei pacchetti mancanti
│   ├── squashfs.go             # Creazione filesystem.squashfs (zstd/xz/gzip)
│   ├── bootloader.go           # GRUB / EFI / ISOLINUX, UUID .disk/id ed efi.img FAT per la ISO
│   ├── xorriso.go              # Impacchettamento finale della ISO ibrida BIOS/UEFI
│   ├── bleach.go               # Sanitizzazione sistema, excludes.list, utente live e autologin
│   └── luks.go                 # Cifratura LUKS2 / BELL (--crypted) per live-boot
│
├── krill/                      # Tutto l'installer di sistema (TUI, unattended e Calamares)
│   ├── krill.go                # Orchestratore dell'installazione su disco e invio census sysinstall
│   ├── disks.go                # Rilevamento dischi, partizionamento GPT/MBR e formattazione
│   ├── finalizer.go            # Pulizia artefatti live, initramfs e bootloader sul disco target (Detect-first)
│   ├── tui.go                  # Interfaccia a terminale Bubble Tea e modalità unattended di Krill
│   ├── calamares.go            # Generatore dinamico della configurazione e branding Calamares 3.2/3.3
│   ├── live.go                 # Rilevamento sessione live, SquashFS sorgente, motore e metadati live.conf
│   ├── live_provision.go       # Iniezione binario eggs e launcher desktop `Install System` in liveroot
│   └── selinux_kamikaze.go     # Servizi one-shot di relabeling SELinux post-installazione
│
├── detect/                     # Gli "occhi" del sistema (due assi ortogonali + SELinux)
│   ├── profile.go              # Interfacce PackageManager / InitramfsDriver e DetectProfile
│   ├── pkg_apt.go              # APT / dpkg (Debian, Devuan, Ubuntu, Mint, openKylin)
│   ├── pkg_pacman.go           # Pacman (Arch, Manjaro, Garuda, CachyOS)
│   ├── pkg_dnf.go              # DNF / rpm (Fedora, RHEL, Rocky, AlmaLinux)
│   ├── pkg_zypper.go           # Zypper / rpm (openSUSE)
│   ├── pkg_apk.go              # APK (Alpine Linux)
│   ├── init_liveboot.go        # Initramfs live-boot (Debian, Devuan)
│   ├── init_casper.go          # Initramfs casper (Ubuntu, Mint)
│   ├── init_openkylin.go       # Initramfs openKylin
│   ├── init_archiso.go         # Initramfs archiso (Arch)
│   ├── init_miso.go            # Initramfs miso (Manjaro)
│   ├── init_mkinitcpio.go      # Motore comune mkinitcpio live con isolamento drop-in
│   ├── init_alpine.go          # Initramfs mkinitfs Alpine con iniezione Go-nativa paracadute live OA-SIDECAR
│   ├── init_dracut.go          # Initramfs dracut dmsquash-live (Fedora, openSUSE, Garuda)
│   └── selinux.go              # Rilevamento SELinux cross-distro e parametri boot live
│
├── sys/                        # Utility pure di basso livello (zero logica di dominio ISO/installer)
│   ├── mounts.go               # Bootstrap OverlayFS di liveroot e guardia Eternit su /proc/mounts
│   ├── exec.go                 # Esecuzione comandi (host/chroot), copia streaming, kernel, crypt $6$
│   ├── os_release.go           # Parser centralizzato /etc/os-release e rilevamento famiglia distro
│   └── live_medium.go          # Rilevamento dinamico mountpoint del supporto live e SquashFS
│
├── config/                     # Lettura/scrittura configurazione /etc/penguins-eggs.d
│   └── config.go               # Caricamento, default e persistenza YAML di custom.yaml
│
├── census/                     # Telemetria anonima (remaster/sysinstall), lineage parent_id e opt-out --anonymous
│   ├── census.go               # Costruzione payload e invio HTTP con timeout stretto
│   ├── detect.go               # Rilevamento distro, desktop, display server, virtualizzazione, init e live mode
│   ├── identity.go             # UUID v5 deterministico da machine-id e propagazione/lettura parent_id
│   ├── storage.go              # Salvataggio locale e copia census.json / parent-id sul sistema installato
│   └── types.go                # Strutture dati Payload, EventOptions e costanti endpoint
│
├── tools/                      # Utility di manutenzione host e shell completion
│   ├── clean.go                # Pulizia log, cache pacchetti e residui host (`eggs tools clean`)
│   ├── grub40.go               # Generazione entry loopback GRUB 40_custom per ISO (`eggs tools grub40`)
│   ├── skel.go                 # Sincronizzazione configurazione utente in /etc/skel (`eggs tools skel`)
│   └── completion.go           # Generatore e installer completamenti shell (bash, zsh, fish) per eggs
│
└── mcp/                        # Server JSON-RPC Model Context Protocol integrato
    ├── server.go               # Handler JSON-RPC stdio ed esecuzione sicura dei tool eggs
    ├── manager.go              # Gestione ciclo di vita, stato e configurazione client AI
    └── types.go                # Tipi protocollo MCP (Request, Response, Tool, InputSchema)
```
