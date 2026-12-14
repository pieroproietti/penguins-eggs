# STEP 1 — I Due Assi Ortogonali e il Rilevamento (`src/detect/`)

> **Filo di Arianna**: questo documento fotografa decisioni, file e invarianti dello **Stadio 1**, aggiornato ai package attuali (`src/detect/` e `src/sys/`), così da poter uscire dal codice e rientrarci settimane dopo sapendo subito dove mettere le mani.

---

## 1. Il problema che risolviamo

Nel codice storico il supporto multi-distribuzione tendeva a stratificarsi in alberi genealogici rigidi (`famiglia Debian`, `famiglia Arch`, `famiglia RedHat`) pieni di eccezioni (`if distro == "garuda"`, `if distro == "openkylin"`, `if distro == "ubuntu"`).

In realtà, durante una rimasterizzazione Linux entrano in gioco **due meccanismi ortogonali e indipendenti** tra loro (più la dimensione trasversale di SELinux):
1. **Chi gestisce i pacchetti e la cache** (`PackageManager`).
2. **Chi costruisce l'initramfs live e definisce i parametri di boot** (`InitramfsDriver`).

Separando questi assi in interfacce Go minimali basate sulla sola standard library, ogni combinazione (anche trasversale, come **Garuda Linux = `pacman` + `dracut`**) funziona per composizione naturale senza scrivere codice speciale.

---

## 2. I contratti (`src/detect/profile.go`)

Tutte le astrazioni vivono in `src/detect/profile.go`:

- **`PackageManager`** (`Name`, `Detect`, `CleanCache`, `IsInstalled`, `Install`, `Remove`)  
  Opera sempre rispetto a un `rootDir` esplicito (`"/"` per l'host vivo, oppure il percorso di un chroot / `liveroot`).
- **`InitramfsDriver`** (`Name`, `Detect`, `Build`, `BootConfig`)  
  Genera l'immagine initramfs per un kernel specifico e restituisce `BootParams` (`LiveDir`, `KernelArgs`, `SquashFSName`, `InitramfsName`) per il bootloader.
- **`DetectProfile(rootDir, pkgDrivers, initDrivers)`**  
  Interroga in sequenza le due slice, rileva lo stato SELinux (`src/detect/selinux.go`) e compone un `SystemProfile{PkgManager, Initramfs, SELinux}`.

L'esecuzione dei comandi (diretta se `rootDir == "/"` o incapsulata in `chroot <rootDir>` altrimenti) e la copia file in streaming (`CopyFileStreaming` tramite `io.Copy`, per non saturare la RAM su initramfs grandi) sono isolate in `src/sys/exec.go`.

---

## 3. Decisioni architetturali da non rompere

### A. Un file per ogni gestore reale (`dnf` e `zypper` separati, niente `rpm` generico)
Un wrapper unico `rpm` costringerebbe a reintrodurre `switch` interni in ogni metodo e diventerebbe ingestibile appena cambiano i flag (`--no-recommends`) o i nomi dei pacchetti bootloader tra Fedora e openSUSE.  
I gestori implementati sono quindi **cinque file puri senza ramificazioni**:
- `src/detect/pkg_apt.go` (`apt` + `dpkg-query`, con `DEBIAN_FRONTEND=noninteractive`)
- `src/detect/pkg_pacman.go` (`pacman -S --noconfirm --needed`, pulizia diretta di `var/cache/pacman/pkg`)
- `src/detect/pkg_dnf.go` (`dnf` + `rpm -q`)
- `src/detect/pkg_zypper.go` (`zypper --non-interactive` + `rpm -q`)
- `src/detect/pkg_apk.go` (`apk` su Alpine Linux / `musl`)

### B. L'ordine di registrazione in `DefaultInitramfsDrivers()` è significativo
Le distribuzioni derivate spesso conservano sul filesystem anche gli script della distribuzione madre (es. openKylin e Ubuntu hanno `initramfs-tools` come Debian; Manjaro ha `mkinitcpio` come Arch).

Per intercettare sempre il driver giusto senza inserire controlli incrociati ("se sono Debian ma *non* Ubuntu e *non* openKylin..."), `DefaultInitramfsDrivers()` valuta i driver **dal più specifico al più generico**:

1. `OpenKylinDriver` (`src/detect/init_openkylin.go`) — verifica `ID=openkylin` in `/etc/os-release` o `kylin-os-installer`
2. `CasperDriver` (`src/detect/init_casper.go`) — verifica gli script `casper` di Ubuntu/Mint
3. `LiveBootDriver` (`src/detect/init_liveboot.go`) — verifica `live-boot` standard di Debian/Devuan
4. `MisoDriver` (`src/detect/init_miso.go`, motore comune `init_mkinitcpio.go`) — verifica gli hook `miso` di Manjaro
5. `ArchisoDriver` (`src/detect/init_archiso.go`, motore comune `init_mkinitcpio.go`) — verifica gli hook `archiso` di Arch e derivate dirette
6. `AlpineDriver` (`src/detect/init_alpine.go`) — verifica `mkinitfs` di Alpine Linux
7. `DracutDriver` (`src/detect/init_dracut.go`) — verifica `dracut` (`dmsquash-live`) per Fedora, openSUSE, Garuda, EndeavourOS

> **Regola d'oro**: se in futuro aggiungi una derivata specializzata, inseriscila in `DefaultInitramfsDrivers()` **prima** del driver generico della sua famiglia e aggiungi un profilo simulato in `testdata/roots/`.

---

## 4. I 10 profili simulati (`testdata/roots/`)

Per testare il rilevamento in millisecondi senza container né permessi di root, `testdata/roots/` contiene 10 alberature minime realistiche verificate da `src/detect/detect_test.go`:

| Profilo | `PackageManager` | `InitramfsDriver` | Note di verifica |
| :--- | :--- | :--- | :--- |
| `alpine` | `apk` | `alpine` | `apk` + `mkinitfs` (`musl`) |
| `arch` | `pacman` | `archiso` | Hook `usr/lib/initcpio/hooks/archiso` |
| `debian` | `apt` | `live-boot` | Script `initramfs-tools/scripts/live` |
| `devuan` | `apt` | `live-boot` | Come Debian, indipendente da systemd |
| `fedora` | `dnf` | `dracut` | `dnf` + `rpm` + `dracut` (+ SELinux) |
| `garuda` | `pacman` | `dracut` | Incrocio puro tra famiglia Arch e `dracut` |
| `manjaro` | `pacman` | `miso` | Hook `usr/lib/initcpio/hooks/miso` |
| `openkylin` | `apt` | `openkylin` | Contiene anche `scripts/live` per testare la priorità su `live-boot` |
| `opensuse` | `zypper` | `dracut` | `zypper` + `rpm` + `dracut` |
| `ubuntu` | `apt` | `casper` | Script `initramfs-tools/scripts/casper` |

---

## 5. Comandi di verifica rapida

```bash
# Eseguire la suite sui 10 profili simulati
go test -v ./src/detect

# Testare manualmente il rilevamento sull'host corrente o su un profilo simulato
go run ./src/cmd detect
go run ./src/cmd detect testdata/roots/garuda
```
