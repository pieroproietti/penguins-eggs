# penguins-eggs — Branch `devel` (Architettura Modulare)

Questo branch ospita la riscrittura modulare e minimale del motore di **penguins-eggs** (nome interno dell'architettura: *penguins-cells*).

L'obiettivo è ripartire da una base pulita in Go puro (zero dipendenze esterne), lasciando il branch `main` intatto in produzione e usandolo come "cava di pezzi collaudati" (mount/umount, parametri `mksquashfs` e `xorriso`, partizionamento UEFI/BIOS) da trapiantare un mattoncino alla volta solo quando servono.

---

## L'idea centrale: due assi ortogonali

Invece di ramificare il codice per singola distribuzione con lunghe catene di `if/else`, il sistema separa nettamente due responsabilità indipendenti tramite le interfacce definite in `src/drivers/drivers.go`:

1. **`PackageManager`** — Come si gestiscono i pacchetti e si pulisce la cache prima dello squashfs:
   - `apt` (Debian, Devuan, Ubuntu, Linux Mint, openKylin)
   - `pacman` (Arch Linux, Manjaro, CachyOS, Garuda, BigLinux)
   - `dnf` (Fedora, RHEL, Rocky, AlmaLinux)
   - `zypper` (openSUSE Tumbleweed / Leap)

2. **`InitramfsDriver`** — Come si costruisce l'initramfs live e con quali parametri fa il boot (`BootParams`):
   - `openkylin` (`update-initramfs` con hook UKUI/Kylin)
   - `casper` (Ubuntu, Linux Mint)
   - `live-boot` (Debian, Devuan)
   - `miso` (Manjaro)
   - `archiso` (Arch Linux e derivate dirette)
   - `dracut` (Fedora, openSUSE e sistemi `dmsquash-live`)

### Ordine di priorità nel rilevamento

Alcune derivate contengono anche file della distribuzione madre (es. Ubuntu e openKylin hanno `initramfs-tools` come Debian; Manjaro ha `mkinitcpio` come Arch). Per questo `DetectProfile` valuta i driver **dal più specifico al più generico**:

```text
openkylin ──▶ casper ──▶ live-boot
miso      ──▶ archiso
dracut
```

In questo modo basta l'ordine della lista passata a `DetectProfile` per intercettare la variante giusta, senza sporcare i singoli driver con eccezioni incrociate.

---

## Alberatura attuale

```text
.
├── DOCS/
│   ├── STEP1.md                     # Filo di Arianna Stadio 1: i due assi ortogonali e priorità driver
│   └── STEP2.md                     # Filo di Arianna Stadio 2: Go puro, sicurezza Eternit, OverlayFS, ISO
├── go.mod
├── LICENSE
├── README.md
├── testdata/
│   └── roots/                       # 9 profili filesystem simulati (arch, debian, devuan, fedora, garuda, manjaro, openkylin, opensuse, ubuntu)
└── src/
    ├── cmd/
    │   └── main.go                  # Entrypoint CLI (detect profilo e cleanup di emergenza Eternit)
    ├── drivers/
    │   ├── drivers.go               # Interfacce PackageManager, InitramfsDriver e DetectProfile
    │   ├── drivers_test.go          # Test sui 9 profili simulati (inclusi incroci come Garuda = pacman + dracut)
    │   ├── exec.go                  # Helper esecuzione comandi (host o chroot) e copia file in streaming
    │   ├── apt.go                   # Gestore pacchetti APT / dpkg
    │   ├── pacman.go                # Gestore pacchetti Pacman
    │   ├── dnf.go                   # Gestore pacchetti DNF / rpm (Fedora, RHEL, Rocky)
    │   ├── zypper.go                # Gestore pacchetti Zypper / rpm (openSUSE)
    │   ├── initramfs_kylin.go       # Driver live openKylin
    │   ├── initramfs_casper.go      # Driver live Casper (Ubuntu/Mint)
    │   ├── initramfs_liveboot.go    # Driver live-boot (Debian/Devuan)
    │   ├── initramfs_miso.go        # Driver live Miso (Manjaro)
    │   ├── initramfs_archiso.go     # Driver live Archiso (Arch e derivate)
    │   └── initramfs_dracut.go      # Driver live Dracut (Fedora/openSUSE/Garuda)
    └── system/
        ├── eternit.go               # Smontaggio chirurgico bottom-up da /proc/mounts + guardia segnali (SIGINT/SIGTERM/SIGHUP)
        ├── mount.go                 # Bootstrap isolato di liveroot (OverlayFS su /usr e /var, bind-mount privati/slave)
        ├── squashfs.go              # Wrapper mksquashfs (zstd/xz/gzip, calcolo CPU e filtri BCJ per architettura)
        ├── xorriso.go               # Generatore ISO ibrida BIOS/UEFI o pure-UEFI (arm64/riscv64)
        └── system_test.go           # Test unitari Eternit, copia preservata symlink, argomenti squashfs e xorriso
```

---

## Uso rapido

Rilevare il profilo del sistema locale (`/`):

```bash
go run ./src/cmd/main.go
```

Rilevare il profilo di un chroot o di uno dei 9 profili simulati (senza bisogno di permessi speciali per il solo `Detect`):

```bash
go run ./src/cmd/main.go testdata/roots/garuda
go run ./src/cmd/main.go testdata/roots/openkylin
```

Smontare in sicurezza un'area di lavoro rimasta appesa dopo un'interruzione (`Eternit`):

```bash
sudo go run ./src/cmd/main.go cleanup /home/eggs
```

Eseguire la suite di test su tutte le distribuzioni simulate e verificare la pulizia statica:

```bash
go test -v ./...
go vet ./...
```

---

## Roadmap "scatola per scatola"

- [x] **Stadio 1 — Il rilevamento (`Detect`)** → vedi [DOCS/STEP1.md](./DOCS/STEP1.md)  
  Contratti `PackageManager` e `InitramfsDriver`, rilevatori per i 4 gestori pacchetti (`apt`, `pacman`, `dnf`, `zypper`) e i 6 framework initramfs, CLI minimale e test sui 9 profili simulati.
- [x] **Stadio 2 — Il guscio Low-level (Go puro, `CGO_ENABLED=0`)** → vedi [DOCS/STEP2.md](./DOCS/STEP2.md)  
  Primitive a basso livello senza dipendenze C esterne: `Eternit` (smontaggio bottom-up da `/proc/mounts` con retry `EBUSY`, fallback `MNT_DETACH` e guardia automatica su `SIGINT`/`SIGTERM`/`SIGHUP` + `defer`), bootstrap `liveroot` in `OverlayFS`, `mksquashfs` e generazione ISO ibrida BIOS/UEFI con `xorriso`.
- [ ] **Stadio 3 — Primo ciclo completo su Debian (naked)**  
  Collegare Stadio 1 (`apt` + `live-boot`) e Stadio 2 per generare una prima ISO Debian minimale avviabile in VM, senza toccare nessun'altra distro finché il boot non è pulito.
- [ ] **Stadio 4 — Espansione controllata**  
  Attivare e verificare uno alla volta gli altri driver (`casper`, `archiso`, `miso`, `dracut`, `openkylin`) e agganciare infine i livelli superiori (installer `krill`/Calamares e GUI).

---

## Licenza

Rilasciato sotto doppia licenza **MIT / GPL-2.0** (vedi [LICENSE](./LICENSE)), come l'intero progetto **penguins-eggs**.
