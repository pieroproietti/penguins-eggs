# STEP 2 — Il Guscio Low-Level in Go Puro ed Eternit (`src/sys/` e `src/ovary/`)

> **Filo di Arianna**: questo documento spiega come funziona il motore a basso livello (`mount`, `OverlayFS`, `Eternit` in `src/sys/`, `mksquashfs` e `xorriso` in `src/ovary/`), perché non serve più un binario C separato e quali invarianti di sicurezza proteggono il sistema host da disastri in caso di errore o interruzione.

---

## 1. Perché binari Go statici (`CGO_ENABLED=0`)

Nel branch storico coesistevano due binari (`coa` in Go e `oa` in C) che comunicavano serializzando piani JSON su pipe (`coa ell`). Ispezionando `oa`, è emerso che gli unici task rimasti davvero in C erano lo smontaggio (`eternit.c`) e la manipolazione utenti (`native.c`), mentre `mksquashfs` e `xorriso` venivano già delegati a Go.

In Go su Linux, le syscall del kernel `syscall.Mount` e `syscall.Unmount` (incluso `syscall.MNT_DETACH` e la gestione di `syscall.EBUSY`) invocano **direttamente il kernel Linux** esattamente come `<sys/mount.h>` in C.  
Scegliendo Go puro (`CGO_ENABLED=0`):
- eliminiamo `gcc`, `libc`, `cJSON` e il ping-pong JSON tra due processi;
- otteniamo **binari statici universali** (`eggs`, `chef`, `wizard`, `eggs-setup`), cross-compilabili istantaneamente per `amd64`, `arm64` e `riscv64` e compatibili sia con `glibc` sia con `musl`.

---

## 2. Eternit (`src/sys/mounts.go`) — La rete di sicurezza

Durante una rimasterizzazione, dentro `workDir` (es. `/home/eggs`) vengono agganciati bind-mount vitali dell'host (`/dev`, `/proc`, `/sys`, `/run`, `/usr`, `/var` e, in modalità `clone`/`crypted`, perfino `/home`). Se il processo muore a metà lasciando mount attivi, un successivo `rm -rf` dell'utente o un secondo tentativo di build può causare danni gravissimi.

**Eternit** garantisce la decontaminazione dell'area di lavoro attraverso quattro livelli di difesa (implementati in `src/sys/mounts.go`):

1. **Validazione rigorosa del perimetro (`ValidateWorkDir` e `isUnderWorkDir`)**  
   - Rifiuta percorsi vuoti, relativi o uguali a `"/"`.
   - Controlla il confine esatto di directory (`mp == cleanWorkDir || strings.HasPrefix(mp, cleanWorkDir+"/")`): smontare `/home/eggs` **non toccherà mai** `/home/eggs-backup` né `/home`.
   - Decodifica le sequenze ottali di `/proc/mounts` (`\040` per gli spazi, `\011`, `\134`, ecc.).

2. **Ordinamento Bottom-Up + LIFO (`parseWorkDirMounts`)**  
   - Legge `/proc/mounts` e ordina i mount dal percorso più lungo (più annidato, es. `/home/eggs/.overlay/lowerdir/usr` o `/home/eggs/liveroot/proc`) fino alla radice `/home/eggs/liveroot`.
   - A parità di percorso (es. self-bind multipli sullo stesso mount point), smonta in ordine inverso di apparizione (**LIFO**).

3. **Retry bloccante su `EBUSY` + fallback `MNT_DETACH` (`umountPath`)**  
   - Tenta `syscall.Unmount(path, 0)` bloccante.
   - Se il kernel risponde `EBUSY` (es. un processo figlio sta ancora rilasciando un file descriptor), riprova fino a **10 volte ogni 100ms**.
   - Solo se dopo 1 secondo è ancora bloccato, ripiega su `syscall.Unmount(path, syscall.MNT_DETACH)` (lazy detach) e chiude con `syscall.Sync()`.

4. **Sentinella automatica sui segnali (`StartEternitGuard`) e comandi CLI `cleanup` / `destroy`**  
   - `StartEternitGuard(workDir)` registra un trap su `SIGINT` (Ctrl+C), `SIGTERM` e `SIGHUP` e fornisce `defer guard.Close()` per l'uscita normale, gli errori o i `panic`.
   - Un `sync.Mutex` + `sync.Once` impedisce qualsiasi race condition: se arriva un secondo Ctrl+C mentre Eternit sta già smontando, il segnale attende la fine dello smontaggio prima di chiamare `os.Exit`, evitando troncamenti a metà.
   - Per il recupero manuale da terminale sono sempre disponibili:
     ```bash
     sudo go run ./src/cmd cleanup /home/eggs
     sudo go run ./src/cmd destroy
     ```

---

## 3. Bootstrap isolato di `liveroot` (`src/sys/mounts.go`)

`BootstrapLiveRoot(BootstrapOptions)` costruisce in `<WorkDir>/liveroot` una vista completa e isolata del sistema host senza copiarne i gigabyte:

1. **Paracadute interno**: un `defer` locale invoca subito `EternitDecontaminate` se uno qualsiasi dei passaggi di mount fallisce a metà.
2. **Self-bind + `MS_PRIVATE` su `liveroot`**: fa sì che tool come `pacman` vedano `/` come un vero mount point dentro il chroot (`CheckSpace`), mentre `MS_PRIVATE` impedisce che i mount interni si propaghino all'host.
3. **Copia fisica di `/etc`, `/boot` e link kernel**: copiati fisicamente in Go puro (`CopyTreePreserving`) preservando symlink (anche pendenti/relativi), permessi, sticky/setuid bit e `uid/gid`, così da poter rigenerare liberamente configurazioni live, utenti e initramfs senza sfiorare l'host.
4. **Symlink `usrmerge` e bind-mount di sistema**: per `bin`, `sbin`, `lib`, `lib64`, `opt`, `root`, `srv` ricrea il symlink se sull'host sono link simbolici (layout `usrmerge`), oppure esegue un bind-mount idempotente.
5. **Protezione anti mount-bomb su `/home` (solo `ModeClone` / `ModeCrypted`)**: monta `/home` con `MS_BIND` → `MS_SLAVE` → `MS_REMOUNT|MS_BIND|MS_RDONLY`, evitando ricorsioni infinite quando `WorkDir` stessa si trova sotto `/home/eggs`.
6. **OverlayFS su `/usr` e `/var`**: bind-mount della directory host in `.overlay/lowerdir/<dir>` e mount `overlay` scrivibile su `liveroot/<dir>`, permettendo installazioni/rimozioni/pulizie cache nel chroot a costo zero per l'host.
7. **API del kernel e `/tmp`**: monta `proc`, `sysfs`, bind di `/dev` e `/run`, e prepara `/tmp` con permessi `1777` (più `tmpfs` opzionale).

---

## 4. Compressione e ISO (`src/ovary/squashfs.go` e `src/ovary/xorriso.go`)

- **`src/ovary/squashfs.go`**:
  - Usa blocchi da `1M` (massimo rapporto di compressione supportato da `mksquashfs`), tutti i core disponibili (`runtime.NumCPU()`), e inietta le pseudo-directory vuote `/mnt` e `/media` (`0755 root:root`).
  - Default `zstd` livello `3`.
  - Se viene richiesto `xz`, abilita il filtro eseguibili `-Xbcj x86` **solo su `amd64` e `386`**: su `arm64` o `riscv64` quel filtro non converte nulla ma farebbe comprimere ogni blocco due volte a `mksquashfs`, raddoppiando i tempi di build.
- **`src/ovary/xorriso.go`**:
  - Rileva automaticamente i file effettivamente presenti nella `SourceDir` di staging e seleziona una delle tre modalità di avvio:
    - **Hybrid BIOS + UEFI** (`isolinux.bin` + `isohdpfx.bin` + `efi.img` con `-isohybrid-gpt-basdat`);
    - **Solo BIOS** (`isolinux`);
    - **Pure UEFI** (senza `isolinux`, indispensabile per `arm64`, `riscv64` e sistemi `x86_64` moderni UEFI-only).
  - Invoca `exec.Command("xorriso", args...)` direttamente senza passare da `sh -c`, evitando problemi con spazi o caratteri speciali nei percorsi.

---

## 5. Comandi di verifica rapida

```bash
# Verificare compilazione statica pura e test unitari di sys e ovary
CGO_ENABLED=0 go test -v ./src/sys ./src/ovary
CGO_ENABLED=0 go vet ./...

# Testare il comando CLI di emergenza su una directory temporanea
CGO_ENABLED=0 go run ./src/cmd cleanup /tmp/eggs-test
```
