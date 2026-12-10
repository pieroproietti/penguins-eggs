La mappa completa in 4 strati (dove mettere le mani quando serve)
src/cmd/ (L'interfaccia CLI — 4 file):
È solo lo strato che legge i flag (flag standard) e chiama i motori sottostanti.

main.go: smista detect, produce, sysinstall, version.

detect.go: lancia la diagnostica senza toccare nulla sul disco.

produce.go: raccoglie le opzioni della ISO e chiama remaster.

sysinstall.go: sceglie tra calamares e krill e lancia l'installazione.

src/drivers/ (Gli "occhi" del sistema — sostituisce il vecchio brain):
Qui non ci sono nomi di distro: ci sono solo due interfacce (PackageManager e InitramfsDriver) che guardano quali binari e hook esistono nel filesystem.

detect.go: contiene DetectProfile, che prova i driver in ordine dal più specifico al più generico (es. openkylin -> casper -> live-boot, miso -> archiso -> dracut).

pkg_*.go e initramfs_*.go: un file piccolo per ogni strumento (apt, pacman, dnf, zypper; live-boot, casper, archiso, miso, dracut, openkylin). Se una distro non genera bene l'initrd, il file da aprire è solo quello specifico in src/drivers/.

src/system/ (Gli attrezzi a basso livello):
Tutto ciò che tocca mount, filesystem e immagini disco.

mounts.go: mount/umount e la guardia di sicurezza (eternit) che smonta tutto in caso di errore o Ctrl+C.

squashfs.go / xorriso.go / bootloader.go: crea filesystem.squashfs, prepara grub.cfg + BOOTX64.EFI (via grub-mkstandalone) e impacchetta la ISO ibrida BIOS/UEFI.

excludes.go / users.go: pulizia file temporanei e configurazione utente live.

src/remaster/ e src/sysinstall/ (I due orchestratori):

src/remaster/: mette insieme i pezzi sopra in 7 passaggi sequenziali per produrre la ISO (produce.go + prerequisites.go).

src/sysinstall/: è Krill in Go puro (storage.go per dischi/partizioni, engine.go per estrazione e fstab, finalizer.go per initramfs e bootloader sul disco installato, krill_tui.go per i menu a terminale, calamares.go per generare i config di Calamares).