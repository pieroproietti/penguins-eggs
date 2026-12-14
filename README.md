# penguins-eggs

[![country](https://img.shields.io/badge/dynamic/json?url=https%3A%2F%2Fpenguins-eggs.net%2Fapi%2Fcensus&query=%24.total_countries&label=country&color=orange)](https://penguins-eggs.net/api/census#country)
[![distro](https://img.shields.io/badge/dynamic/json?url=https%3A%2F%2Fpenguins-eggs.net%2Fapi%2Fcensus&query=%24.total_distros&label=distro&color=blueviolet)](https://penguins-eggs.net/api/census#distro)
[![remaster](https://img.shields.io/badge/dynamic/json?url=https%3A%2F%2Fpenguins-eggs.net%2Fapi%2Fcensus&query=%24.by_action.remaster&label=remaster&color=007ec6)](https://penguins-eggs.net/api/census#remaster)
[![sysinstall](https://img.shields.io/badge/dynamic/json?url=https%3A%2F%2Fpenguins-eggs.net%2Fapi%2Fcensus&query=%24.by_action.sysinstall&label=sysinstall&color=28a745)](https://penguins-eggs.net/api/census#sysinstall)
[![recent-events](https://img.shields.io/badge/recent-events-informational)](https://penguins-eggs.net/api/census#recent-events)
[![donate](https://img.shields.io/badge/Donate-00457C?style=for-the-badge&logo=paypal&logoColor=white)](https://paypal.me/penguinseggs)

Questa è la terza riscrittura totale del motore di **penguins-eggs**.

L'obiettivo è duplice: ripartire da una base pulita in Go puro (`CGO_ENABLED=0`), con zero dipendenze esterne a runtime, ed ottenere eseguibili statici validi per ogni distribuzione senza la necessità di creare pacchetti nativi.

---

## L'idea: rilevare le caratteristiche anzichè dipendere dalla distribuzione

Invece di ramificare il codice per singola distribuzione con lunghe catene di `if/else`, il sistema separa nettamente tre dimensioni indipendenti rilevate in `src/detect/`:

1. **`PackageManager`** — Come si gestiscono i pacchetti e si pulisce la cache prima dello squashfs:
   - `apt` (Debian, Devuan, Ubuntu, Linux Mint, openKylin)
   - `pacman` (Arch Linux, Manjaro, CachyOS, Garuda, BigLinux)
   - `dnf` (Fedora, RHEL, Rocky, AlmaLinux)
   - `zypper` (openSUSE Tumbleweed / Leap)
   - `apk` (Alpine Linux)

2. **`InitramfsDriver`** — Come si costruisce l'initramfs live e con quali parametri fa il boot (`BootParams`):
   - `openkylin` (`update-initramfs` con hook UKUI/Kylin)
   - `casper` (Ubuntu, Linux Mint)
   - `live-boot` (Debian, Devuan)
   - `miso` (Manjaro)
   - `archiso` (Arch Linux e derivate dirette)
   - `alpine` (`mkinitfs` Alpine Linux)
   - `dracut` (Fedora, openSUSE, Garuda e sistemi `dmsquash-live`)

3. **`SELinuxStatus`** — Come si gestisce SELinux in live e dopo l'installazione (`src/detect/selinux.go`):
   - rilevato direttamente da `/etc/selinux/config`, `/usr/etc/selinux/config` e `/sys/fs/selinux/enforce` (Fedora, RHEL/Rocky/Alma, openSUSE Tumbleweed o qualunque distro con SELinux attivo);
   - disattivato automaticamente sulla ISO live (`selinux=0`) e ripristinato sul sistema installato tramite relabeling automatico al primo boot (`src/krill/selinux_kamikaze.go`).

### Ordine di priorità nel rilevamento

Alcune derivate contengono anche file della distribuzione madre (es. Ubuntu e openKylin hanno `initramfs-tools` come Debian; Manjaro ha `mkinitcpio` come Arch). Per questo `DetectProfile` valuta i driver **dal più specifico al più generico**:

```text
openkylin ──▶ casper ──▶ live-boot
miso      ──▶ archiso
alpine
dracut
```

In questo modo basta l'ordine della lista passata a `DetectProfile` per intercettare la variante giusta, senza sporcare i singoli driver con eccezioni incrociate.

---

## Dai pacchetti nativi agli eseguibili statici

Nelle generazioni precedenti distribuire **penguins-eggs** significava costruire e mantenere pacchetti nativi distinti per ogni famiglia di distribuzioni (`.deb` per Debian/Ubuntu/Devuan, `.rpm` per Fedora/openSUSE, `PKGBUILD`/AUR per Arch/Manjaro, `APKBUILD` per Alpine), con repository dedicati e liste di dipendenze cablate sui nomi dei pacchetti di ciascuna distro.

Con la riscrittura in Go puro (`CGO_ENABLED=0`) questo intero livello di complessità scompare:

1. **Binari statici universali (`glibc` e `musl`)** — `eggs`, `chef` e `wizard` sono compilati senza dipendenze C o runtime esterni. Lo stesso identico eseguibile per una data architettura (`amd64`, `arm64`, `riscv64`) funziona su qualunque distribuzione Linux — da Debian, Fedora, Arch e openSUSE fino ad Alpine Linux — senza ricompilazioni né problemi di compatibilità tra versioni delle librerie di sistema.
2. **Un unico installer auto-contenuto (`eggs-setup`)** — Tramite `go:embed`, un singolo binario statico (`eggs-setup-<versione>-<arch>`) racchiude l'intera suite (`eggs`, `chef`, `wizard`). Basta copiarlo su qualsiasi macchina Linux ed eseguirlo (`sudo ./eggs-setup-<versione>-<arch>`) per installare atomicamente gli eseguibili, configurare le shell completion (`bash`, `zsh`, `fish`) o rimuovere tutto in modo pulito (`--uninstall`), senza passare dal gestore pacchetti della distribuzione.
3. **Dipendenze di sistema risolte a runtime** — Ciò che in passato obbligava a impacchettare `.deb` o `.rpm` specifici era soprattutto l'elenco degli strumenti esterni richiesti per creare la ISO (`squashfs-tools` vs `squashfs`, `xorriso` vs `libisoburn`, `live-boot` vs `casper`/`archiso`/`dracut`, bootloader BIOS/UEFI). Ora è `eggs` stesso (`src/ovary/prerequisites.go`) a verificare a runtime cosa è già presente su disco e, solo se manca qualcosa, a tradurlo nei pacchetti nativi della distro ospite proponendone l'installazione tramite il `PackageManager` rilevato (`[S/n]` oppure `-y`).

---

## Installazione

Non servono repository dedicati né pacchetti `.deb`, `.rpm`, AUR o `.apk`: un unico installer statico (`eggs-setup`) funziona su qualsiasi distribuzione Linux (`glibc` e `musl`) per `amd64` (`x86_64`), `arm64` (`aarch64`) e `riscv64`.

### 1. Da binario universale (`eggs-setup`)

Scarica l'installer per la tua architettura da [penguins-eggs.net/basket/packages/](https://penguins-eggs.net/basket/packages/) (vedi anche [DOCS/README.md](./DOCS/README.md)), rendilo eseguibile e avvialo con `sudo`:

```bash
chmod +x eggs-setup-*-amd64
sudo ./eggs-setup-*-amd64
```

Di default gli eseguibili vengono installati atomicamente in `/usr/local/bin` (con fallback automatico su `/usr/bin`) insieme ai file di autocompletamento per `bash`, `zsh` e `fish`:

- **Compatibilità `sudo` (`--usr-bin`)**: sulle distribuzioni che escludono `/usr/local/bin` dal `secure_path` di `sudo` (es. Fedora, RHEL o Debian standard), installa direttamente in `/usr/bin`:
  ```bash
  sudo ./eggs-setup-*-amd64 --usr-bin
  ```
- **Aggiornamento e disinstallazione**: per aggiornare basta rieseguire il nuovo `eggs-setup`; per rimuovere eseguibili e completamenti shell in modo pulito:
  ```bash
  sudo ./eggs-setup-*-amd64 --uninstall
  ```

### 2. Da sorgenti

Richiede solo Go (`>= 1.24`), senza `gcc` né librerie C:

```bash
make setup
sudo ./eggs-setup          # oppure: sudo ./eggs-setup --usr-bin
```

### Gli strumenti installati

Una volta completato `eggs-setup`, nel sistema sono subito disponibili tre strumenti indipendenti e complementari:

- **`eggs`** — **Motore di rimasterizzazione e installer di sistema**: rileva il profilo della distro (`eggs detect`), risolve su richiesta gli strumenti host mancanti, genera la ISO live ibrida BIOS/UEFI (`eggs produce`, anche in modalità `--clone` o cifrata LUKS2 `--crypted`) e installa la live su disco tramite **Krill** TUI/unattended o **Calamares** (`eggs sysinstall`).
- **`chef`** — **Provisioning dichiarativo tramite ricette YAML**: configura e personalizza un sistema Linux applicando ricette dichiarative (`chef cook`, con catalogo automatico in `~/.chef`, selettore interattivo TUI, pacchetti multi-distro e overlay `sysroot` per desktop environment, window manager, *costumes* e stack di sviluppo).
- **`wizard`** — **Plancia interattiva a terminale (TUI)**: interfaccia guidata a schermata unica per `eggs produce`; mostra il profilo rilevato, permette di impostare le opzioni della ISO con anteprima in tempo reale del comando CLI, gestisce l'elevazione `sudo`/`pkexec` e trasmette lo streaming live dei log di build.

---

## Alberatura attuale

```text
.
├── DOCS/
│   ├── README.md                    # Guida utente agli installer statici universali (eggs-setup)
│   ├── README.html                  # Versione HTML per la pagina dei pacchetti universali
│   ├── STEP1.md                     # Filo di Arianna Stadio 1: i due assi ortogonali e priorità driver (src/detect)
│   ├── STEP2.md                     # Filo di Arianna Stadio 2: Go puro, sicurezza Eternit, OverlayFS, ISO (src/sys, src/ovary)
│   ├── STEP3.md                     # Filo di Arianna Stadio 3: pipeline produce, utenti/$6$, bootloader e boot Debian (src/ovary)
│   └── STEP4.md                     # Filo di Arianna Stadio 4: multi-distro, LUKS2, krill/Calamares/SELinux ed ecosistema statico
├── build.sh                         # Build release multi-arch e installazione locale di eggs-setup
├── go.mod
├── LICENSE
├── Makefile                         # Build statica (eggs, chef, wizard) e packaging auto-contenuto eggs-setup
├── README.md
├── testdata/
│   └── roots/                       # 10 profili filesystem simulati (alpine, arch, debian, devuan, fedora, garuda, manjaro, openkylin, opensuse, ubuntu)
└── src/
    ├── cmd/                         # Comandi CLI di eggs (main, detect, produce, sysinstall, config, export, tools, ...)
    │   ├── chef/                    # Entrypoint CLI autonomo per l'eseguibile indipendente `chef`
    │   ├── wizard/                  # Entrypoint CLI autonomo per il frontend TUI indipendente `wizard`
    │   └── eggs-setup/              # Installer statico auto-contenuto (go:embed di eggs, chef, wizard + completion)
    ├── wizard/                      # Plancia TUI pure-Go per `eggs produce` (via os/exec, zero dipendenze interne)
    │   ├── wizard.go                # Schermata unica Bubble Tea (header detect, form produce e anteprima CLI)
    │   └── runner.go                # Esecutore os/exec con elevazione sudo/pkexec e streaming log live
    ├── chef/                        # Motore dichiarativo delle ricette YAML (penguins-chef, disaccoppiato da ovary/krill)
    │   ├── cmd/                     # Comandi CLI Cobra (`cook`, `export`, `completion`, `version`, `gen-docs`)
    │   ├── pkg/
    │   │   ├── chef/                # Risoluzione catalogo ricette e clone/pull repository Git (`~/.chef`)
    │   │   ├── distro/              # Rilevamento famiglia distribuzione tramite `sys.ReadOSRelease`
    │   │   ├── provision/           # Modello YAML, pianificazione step, backend pacchetti e sync `sysroot`
    │   │   ├── tui/                 # Selettore interattivo ricette Bubble Tea
    │   │   └── utils/               # Runner comandi e logging tecnico
    │   └── recipes/                 # Ricette YAML e overlay sysroot (base, costumes, de, dm, development, ...)
    ├── ovary/                       # Tutto ciò che "cova" e crea la ISO
    │   ├── ovary.go                 # Flusso principale dei 7 step (Preflight, Produce, Destroy)
    │   ├── naming.go                # Naming deterministico ISO, VolID dinamico e pattern di ricerca
    │   ├── prerequisites.go         # Verifica e auto-installazione guidata ([S/n] o -y) dei pacchetti mancanti
    │   ├── squashfs.go              # Creazione filesystem.squashfs (zstd/xz/gzip)
    │   ├── bootloader.go            # GRUB / EFI / ISOLINUX, UUID .disk/id ed efi.img FAT per la ISO
    │   ├── xorriso.go               # Impacchettamento finale della ISO ibrida BIOS/UEFI
    │   ├── bleach.go                # Sanitizzazione sistema, excludes.list, utente live e autologin
    │   └── luks.go                  # Cifratura LUKS2 / BELL (--crypted) per live-boot
    ├── krill/                       # Tutto l'installer (TUI, unattended e Calamares)
    │   ├── krill.go                 # Orchestratore dell'installazione su disco e invio census sysinstall
    │   ├── disks.go                 # Rilevamento dischi e partizionamento GPT/MBR
    │   ├── finalizer.go             # Initramfs, pulizia artefatti live e bootloader sul sistema installato
    │   ├── tui.go                   # Interfaccia a terminale Bubble Tea e modalità unattended di Krill
    │   ├── calamares.go             # Generatore dinamico configurazione e branding Calamares 3.2/3.3
    │   ├── live.go                  # Rilevamento ambiente live, SquashFS sorgente e metadati live.conf
    │   ├── live_provision.go        # Allestimento binario eggs e launcher desktop in liveroot
    │   └── selinux_kamikaze.go      # Ripristino e relabeling SELinux post-installazione
    ├── detect/                      # Gli "occhi" del sistema (PackageManager, InitramfsDriver, SELinux)
    │   ├── profile.go               # Interfacce e DetectProfile
    │   ├── pkg_{apt,pacman,dnf,zypper,apk}.go
    │   ├── init_{liveboot,casper,openkylin,archiso,miso,mkinitcpio,alpine,dracut}.go
    │   └── selinux.go               # Rilevamento SELinux universale
    ├── sys/                         # Utility pure di basso livello
    │   ├── mounts.go                # Bootstrap OverlayFS di liveroot e guardia Eternit
    │   ├── exec.go                  # Esecuzione host/chroot, copia file, rilevamento kernel e crypt $6$
    │   ├── os_release.go            # Parser centralizzato /etc/os-release e famiglie distro
    │   └── live_medium.go           # Rilevamento dinamico mountpoint del supporto live e SquashFS
    ├── config/                      # Gestione configurazione /etc/penguins-eggs.d (`config.go`)
    ├── census/                      # Telemetria anonima (remaster/sysinstall), lineage parent_id e opt-out --anonymous
    ├── tools/                       # Strumenti di manutenzione e completion (`clean.go`, `skel.go`, `grub40.go`, `completion.go`)
    └── mcp/                         # Server JSON-RPC Model Context Protocol integrato (`server.go`, `manager.go`, `types.go`)
```

---

## Uso rapido

Rilevare il profilo del sistema locale (`/`):

```bash
go run ./src/cmd detect
```

Rilevare il profilo di un chroot o di uno dei 10 profili simulati (senza bisogno di permessi speciali per il solo `Detect`):

```bash
go run ./src/cmd detect testdata/roots/alpine
go run ./src/cmd detect testdata/roots/garuda
go run ./src/cmd detect testdata/roots/openkylin
```

Smontare in sicurezza un'area di lavoro rimasta appesa dopo un'interruzione (`Eternit`):

```bash
sudo go run ./src/cmd cleanup /home/eggs
```

Verificare il piano di rimasterizzazione (`--dry-run`), controllare i prerequisiti o produrre una ISO live avviabile (su macchine vergini `eggs` propone di installare i soli pacchetti mancanti, oppure li installa direttamente con `-y` rendendo superflui i pacchetti `.deb`/`.rpm`):

```bash
make                        # Compila i binari statici indipendenti ./eggs, ./chef e ./wizard (CGO_ENABLED=0)
make setup                  # Genera l'installer statico auto-contenuto ./eggs-setup-<ver>-<arch> (e ./eggs-setup)
make release                # Genera in dist/ gli installer eggs-setup-<ver>-{amd64,arm64,riscv64}
./eggs prerequisites
./eggs produce --dry-run
sudo ./eggs produce         # Chiede conferma [S/n] se mancano pacchetti
sudo ./eggs produce -y      # Non interattivo (ideale per VM vergini e CI)
./chef cook --dry-run base  # Valida il piano di provisioning di una ricetta YAML
./wizard                    # Avvia il frontend TUI autonomo per eggs produce
```

Eseguire la suite di test su tutte le distribuzioni simulate e verificare la pulizia statica:

```bash
go test -v ./...
go vet ./...
```

---

## Roadmap "scatola per scatola"

- [x] **Stadio 1 — Il rilevamento (`src/detect/`)** → vedi [DOCS/STEP1.md](./DOCS/STEP1.md)  
  Contratti `PackageManager` e `InitramfsDriver`, rilevatori per i 5 gestori pacchetti (`apt`, `pacman`, `dnf`, `zypper`, `apk`), i 7 framework initramfs + SELinux, CLI `detect` e test sui 10 profili simulati.
- [x] **Stadio 2 — Il guscio Low-level (`src/sys/` e `src/ovary/`, `CGO_ENABLED=0`)** → vedi [DOCS/STEP2.md](./DOCS/STEP2.md)  
  Primitive a basso livello senza dipendenze C esterne: `Eternit` (smontaggio bottom-up da `/proc/mounts` con retry `EBUSY`, fallback `MNT_DETACH` e guardia automatica su `SIGINT`/`SIGTERM`/`SIGHUP` + `defer`), bootstrap `liveroot` in `OverlayFS`, `mksquashfs` e generazione ISO ibrida BIOS/UEFI con `xorriso`.
- [x] **Stadio 3 — Primo ciclo completo su Debian (`produce` / `src/ovary/`)** → vedi [DOCS/STEP3.md](./DOCS/STEP3.md)  
  Pipeline completa da host a ISO ibrida BIOS/UEFI avviabile: preflight `--dry-run`, sanitizzazione utenti (`bleach.go`) + `$6$` SHA-512 in Go puro (`sys/exec.go`), autologin TTY1/GUI, `mkinitramfs` anti-diversione Debian con moduli `virtio`/`overlay`, staging bootloader + `efi.img` FAT, compressione `mksquashfs` e packing `xorriso` sotto protezione Eternit.
- [x] **Stadio 4 — Espansione multi-distro ed ecosistema completo (`krill`, `chef`, `wizard`, `eggs-setup`)** → vedi [DOCS/STEP4.md](./DOCS/STEP4.md)  
  Driver multi-distro (`casper`, `archiso`, `miso`, `alpine`, `dracut`, `openkylin`) e cifratura LUKS2 (`ovary/luks.go`), installer `krill` TUI/unattended con integrazione dinamica Calamares e ripristino SELinux (`src/krill/`), motore ricette YAML `chef` (`src/chef/`), plancia TUI `wizard` (`src/wizard/`), telemetria `census`, server `mcp` e installer statico universale `eggs-setup`.

---

## Licenza

Rilasciato sotto doppia licenza **MIT / GPL-2.0** (vedi [LICENSE](./LICENSE)), come l'intero progetto **penguins-eggs**.
