# STEP 4 — Espansione Multi-Distro, Installer Krill/Calamares ed Ecosistema Statico

> **Filo di Arianna**: questo documento fotografa decisioni, file e invarianti dello **Stadio 4**, in cui il nucleo validato su Debian (`STEP1`–`STEP3`) si estende a tutte le principali famiglie Linux (inclusa `musl`/Alpine e sistemi SELinux), integra la cifratura LUKS2, unifica l'installazione su disco (`src/krill/`) e si articola in quattro eseguibili statici indipendenti (`eggs`, `chef`, `wizard` e `eggs-setup`).

---

## 1. Driver Multi-Distro e Cifratura LUKS2 (`src/detect/` e `src/ovary/luks.go`)

Oltre a `apt` + `live-boot`, tutti i driver previsti dallo Stadio 1 sono attivi per la generazione reale dell'initramfs live e dei parametri bootloader:

### A. Isolamento non distruttivo per `archiso` e `miso` (`src/detect/init_mkinitcpio.go`)
Sulle derivate Arch e Manjaro, i drop-in moderni in `/{etc,usr/lib}/mkinitcpio.conf.d/*.conf` possono sovrascrivere `HOOKS` forzando `autodetect` o `fsck` e rompendo il boot live.  
`buildMkinitcpioLive` risolve il problema senza sporcare il sistema che finirà nello SquashFS:
1. oscura temporaneamente i drop-in `*.conf` (`stashMkinitcpioDropins`) ripristinandoli sempre in `defer`;
2. genera una configurazione dedicata `/etc/mkinitcpio-eggs.conf` lasciando **intatto `/etc/mkinitcpio.conf`**, così sul sistema installato su disco `mkinitcpio -P` continuerà a funzionare con la configurazione nativa dell'utente;
3. costruisce `/boot/eggs-initrd.img` nel chroot e lo esporta in streaming nella directory di staging ISO.

### B. Coesistenza `dracut` vs `initramfs-tools` (`src/detect/init_dracut.go`)
Su Fedora, RHEL/Rocky/Alma, openSUSE e Garuda, `DracutDriver` genera l'initramfs con il modulo `dmsquash-live`. Poiché su alcune installazioni Debian/Ubuntu il binario `dracut` può essere presente come dipendenza passiva accanto a `initramfs-tools`, `PrefersInitramfsTools` garantisce che la famiglia Debian continui a preferire `openkylin` / `casper` / `live-boot` finché `initramfs-tools` è attivo.

### C. Alpine Linux (`musl`) e paracadute live `OA-SIDECAR` (`src/detect/init_alpine.go` e `pkg_apk.go`)
Alpine non dispone di `live-boot` o `dracut`: `AlpineDriver` utilizza `mkinitfs` e inietta in Go puro lo snippet di early-boot **`OA-SIDECAR`**, che carica dinamicamente i modalias hardware e i moduli `virtio`/`usb`/`isofs`/`squashfs`/`overlay`, individua il supporto live tramite `LABEL` (`alpinelivelabel=...`), monta `tmpfs` + `OverlayFS` (con supporto opzionale `toram`) ed esegue lo switch verso `/sysroot`.

### D. Cifratura live LUKS2 / BELL (`src/ovary/luks.go`, `--crypted`)
In modalità `--crypted` (`ModeCrypted`), `ovary` racchiude il filesystem live in un contenitore **LUKS2** (`aes-xts-plain64` a 512 bit, KDF `argon2id`, `sector-size 512` per garantire piena compatibilità con i loop device di boot live) senza mai scrivere la passphrase in chiaro su disco. Il prompt interattivo dei profili crittografici vive in `src/cmd/luks_prompt.go`.

---

## 2. L'Installer `krill`, Calamares Dinamico e SELinux "Kamikaze" (`src/krill/`)

L'installazione della live su disco fisso (invocabile con `eggs sysinstall`, `eggs install` o `eggs krill`) converge su un unico package `src/krill/`:

1. **Allestimento automatico della Live (`src/krill/live_provision.go` e `live.go`)**  
   Durante `eggs produce`, `ovary` inietta dentro `liveroot` l'eseguibile statico `eggs`, i metadati della sessione (`live.conf`) e il launcher desktop `Install System`, così qualsiasi ISO prodotta è immediatamente installabile senza pacchetti aggiuntivi.
2. **Motore `krill` TUI e Unattended (`src/krill/krill.go`, `disks.go`, `tui.go`)**  
   Gestisce rilevamento dischi, partizionamento GPT/MBR (`erase` su intero disco o `replace` su partizione esistente con preservazione opzionale di `/home`), filesystem (`ext4`, `btrfs`, `xfs`, `f2fs`), swap, rete, localizzazione, creazione utenti e interfaccia interattiva Bubble Tea (o esecuzione non presidiata).
3. **Finalizzatore unico *Detect-first* (`src/krill/finalizer.go`)**  
   Sia `krill` (chiamata Go diretta) sia **Calamares** (tramite l'hook `eggs sysinstall --finalize`) delegano la chiusura dell'installazione a `Finalize`:
   - risolve automaticamente il mount point del target (`ResolveTargetRoot`, inclusi `/tmp/calamares-root-*` e `$ROOT`);
   - riesegue `detect` direttamente sul disco installato (`TargetProfile`);
   - rimuove gli artefatti live (utente `live`, autologin temporanei, launcher installer, configurazioni live);
   - rigenera `fstab`, initramfs nativo dell'host target e bootloader BIOS/UEFI (`x86_64`, `arm64`, `riscv64`, incluso Secure Boot/shim dove presente).
4. **Generatore dinamico per Calamares 3.2/3.3 (`src/krill/calamares.go`)**  
   Se nella live è installato il binario `calamares`, `SetupCalamaresConfig` genera a runtime l'intera configurazione e il branding in `/etc/penguins-eggs.d/installer.d` (inclusi gli asset grafici PNG generati via `image/png` della standard library), adattando i moduli a BIOS/UEFI, `systemd`/SysVinit e modalità `standard`/`clone`.
5. **Ripristino SELinux "Kamikaze" in due fasi (`src/krill/selinux_kamikaze.go` e `src/detect/selinux.go`)**  
   Sulle distribuzioni con SELinux attivo (Fedora, RHEL, Rocky, AlmaLinux), la ISO live si avvia con `selinux=0` (`ApplySELinuxBootParams`) per consentire l'`OverlayFS` live, il che lascia i file estratti su disco privi di contesti xattr aggiornati. Al termine dell'installazione `armSELinuxKamikaze` innesca un ripristino automatico trasparente:
   - **Fase 1 (primo boot su disco)**: crea `/.autorelabel`, rimuove `selinux=0`, imposta temporaneamente `enforcing=0` e `GRUB_TIMEOUT=1` in `/etc/default/grub` così la policy SELinux viene caricata e rietichetta l'intero filesystem senza blocchi;
   - **Fase 2 (servizio one-shot `krill-selinux-cleanup.service`)**: completato il relabeling, lo script `krill-selinux-cleanup.sh` ripristina `GRUB_CMDLINE_LINUX` e `GRUB_TIMEOUT` originali, rigenera `grub.cfg`, auto-elimina servizio e script ("Kamikaze") e riavvia il sistema in modalità **enforcing** pulita.

---

## 3. L'Ecosistema in 4 Binari Statici e i Servizi Integrati

Per mantenere confini architetturali netti e prevenire import circolari, la suite è suddivisa in quattro eseguibili statici (`CGO_ENABLED=0`) con grafi di dipendenza interna rigorosamente aciclici:

```text
- eggs:       sys/config → detect/census/tools → krill → ovary → mcp → cmd
- chef:       sys → chef/pkg/... → chef/cmd → cmd/chef
- wizard:     wizard → cmd/wizard (os/exec verso eggs, zero dipendenze interne)
- eggs-setup: cmd/eggs-setup (go:embed di eggs, chef, wizard e shell completion)
```

| Binario | Entrypoint | Package principali | Ruolo e confini di dipendenza |
| :--- | :--- | :--- | :--- |
| **`eggs`** | `src/cmd/` | `sys`, `config`, `detect`, `census`, `tools`, `krill`, `ovary`, `mcp` | Motore core di rimasterizzazione ISO live, installer `krill`/Calamares, `export`, `tools` e server `mcp`. |
| **`chef`** | `src/cmd/chef/` | `src/chef/{cmd,pkg,recipes}`, `src/sys` | Provisioning dichiarativo tramite ricette YAML (`~/.chef` o catalogo integrato, overlay `sysroot`, picker TUI). Dipende **solo** da `src/sys`, zero accoppiamento con `ovary`/`krill`. |
| **`wizard`** | `src/cmd/wizard/` | `src/wizard/` | Plancia TUI Bubble Tea a **zero dipendenze interne**: invoca `eggs` nel `PATH` via `os/exec` gestendo anteprima comando, elevazione `sudo`/`pkexec` e streaming dei log. |
| **`eggs-setup`** | `src/cmd/eggs-setup/` | `src/cmd/eggs-setup/` | Installer universale auto-contenuto (`go:embed` di `eggs`, `chef`, `wizard`): installazione atomica in `/usr/local/bin` (o `--usr-bin`), shell completion (`bash`, `zsh`, `fish`) e `--uninstall`. |

Completano `eggs` due sottosistemi trasversali:
- **`src/census/`**: telemetria anonima (`remaster` e `sysinstall`) con calcolo deterministico UUID v5, tracciamento genealogico `parent_id` tra ISO rimasterizzata e sistemi installati, timeout HTTP stretto non bloccante e opt-out totale con `--anonymous`.
- **`src/mcp/`**: server JSON-RPC **Model Context Protocol** integrato (`eggs mcp`) per consentire ad agenti e assistenti AI di ispezionare il profilo del sistema e orchestrare build/diagnostica in modo strutturato.

---

## 4. Comandi di verifica rapida

```bash
# 1. Eseguire l'intera suite di test su tutti i package (detect, sys, ovary, krill, chef, wizard, census, mcp)
CGO_ENABLED=0 go test -v ./...
CGO_ENABLED=0 go vet ./...

# 2. Compilare i 3 binari statici (eggs, chef, wizard) e l'installer universale auto-contenuto eggs-setup
make
make setup

# 3. Verificare in dry-run i tre strumenti principali senza privilegi di root
./eggs produce --dry-run
./chef cook --dry-run base
./wizard --version
```
