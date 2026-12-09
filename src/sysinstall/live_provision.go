package sysinstall

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"penguins-eggs/src/system"
)

const trustDesktopScript = `#!/bin/sh
DESKTOP_DIR="$(xdg-user-dir DESKTOP 2>/dev/null || echo "$HOME/Desktop")"
mkdir -p "$DESKTOP_DIR"

LAUNCHER_SRC="/usr/share/applications/install-system.desktop"
LAUNCHER_DEST="$DESKTOP_DIR/install-system.desktop"

if [ -f "$LAUNCHER_SRC" ]; then
    cp -f "$LAUNCHER_SRC" "$LAUNCHER_DEST"
    chmod +x "$LAUNCHER_DEST"
fi

for i in 1 2 3 4 5 6 7 8 9 10; do
    if pgrep -x xfdesktop >/dev/null 2>&1 || pgrep -x nautilus >/dev/null 2>&1 || pgrep -x nemo >/dev/null 2>&1 || pgrep -x caja >/dev/null 2>&1 || pgrep -x plasmashell >/dev/null 2>&1 || pgrep -x pcmanfm >/dev/null 2>&1 || pgrep -x pcmanfm-qt >/dev/null 2>&1; then
        break
    fi
    sleep 1
done

if command -v gio >/dev/null 2>&1 && [ -f "$LAUNCHER_DEST" ]; then
    gio set "$LAUNCHER_DEST" metadata::trusted true 2>/dev/null || gio set "$LAUNCHER_DEST" metadata::trusted yes 2>/dev/null || true
    if command -v sha256sum >/dev/null 2>&1; then
        SUM="$(sha256sum "$LAUNCHER_DEST" | awk '{print $1}')"
        gio set "$LAUNCHER_DEST" metadata::xfce-exe-checksum "$SUM" 2>/dev/null || true
    fi
fi
`

const trustAutostartDesktop = `[Desktop Entry]
Type=Application
Name=Trust penguins-eggs Installer Icon
Exec=/usr/local/bin/trust-desktop
Terminal=false
NoDisplay=true
X-GNOME-Autostart-enabled=true
`

// ProvisionLiveInstaller prepara dentro liveroot tutto il necessario affinché
// `sudo eggs sysinstall` funzioni immediatamente una volta avviata la ISO live:
//  1. scrive /etc/penguins-eggs.d/live.conf (mode + live_user);
//  2. copia il binario `eggs` corrente in /usr/bin/eggs dentro liveroot;
//  3. se è presente un ambiente grafico, installa il launcher Desktop `Install System`.
func ProvisionLiveInstaller(liveRoot string, meta LiveMetadata) error {
	if err := WriteLiveMetadata(liveRoot, meta); err != nil {
		return fmt.Errorf("scrittura metadati live: %w", err)
	}

	// Copia l'eseguibile corrente in /usr/bin/eggs dentro liveroot (ignorando i binari go test)
	if exe, err := os.Executable(); err == nil && !strings.HasSuffix(exe, ".test") {
		if realExe, rErr := filepath.EvalSymlinks(exe); rErr == nil {
			exe = realExe
		}
		destBin := filepath.Join(liveRoot, "usr/bin/eggs")
		if err := os.MkdirAll(filepath.Dir(destBin), 0755); err == nil {
			if err := system.CopyFileStreaming(exe, destBin); err == nil {
				_ = os.Chmod(destBin, 0755)
			}
		}
	}

	if hasDesktopSession(liveRoot) {
		if err := installDesktopLauncher(liveRoot); err != nil {
			return fmt.Errorf("installazione launcher desktop: %w", err)
		}
	}
	return nil
}

func hasDesktopSession(liveRoot string) bool {
	for _, rel := range []string{"usr/share/xsessions", "usr/share/wayland-sessions"} {
		matches, _ := filepath.Glob(filepath.Join(liveRoot, rel, "*.desktop"))
		if len(matches) > 0 {
			return true
		}
	}
	return hasFileInRoot(liveRoot, "usr/bin/calamares")
}

func hasFileInRoot(rootDir, rel string) bool {
	st, err := os.Stat(filepath.Join(rootDir, rel))
	return err == nil && !st.IsDir()
}

func installDesktopLauncher(liveRoot string) error {
	hasCalamares := hasFileInRoot(liveRoot, "usr/bin/calamares") || hasFileInRoot(liveRoot, "usr/local/bin/calamares")

	icon := "system-software-install"
	if hasFileInRoot(liveRoot, "usr/share/pixmaps/penguins-eggs.svg") || hasFileInRoot(liveRoot, "usr/share/pixmaps/penguins-eggs.png") {
		icon = "penguins-eggs"
	}

	terminal := "true"
	execCmd := "sudo /usr/bin/eggs sysinstall"
	if hasCalamares {
		terminal = "false"
		execCmd = `sh -c 'if sudo -n true 2>/dev/null; then exec sudo -E /usr/bin/eggs sysinstall; else exec pkexec env DISPLAY="$DISPLAY" XAUTHORITY="$XAUTHORITY" WAYLAND_DISPLAY="$WAYLAND_DISPLAY" XDG_RUNTIME_DIR="$XDG_RUNTIME_DIR" /usr/bin/eggs sysinstall; fi'`
	}

	desktopContent := fmt.Sprintf(`[Desktop Entry]
Type=Application
Version=1.0
Name=Install System
Name[it]=Installa il Sistema
GenericName=System Installer
GenericName[it]=Installatore di Sistema
Comment=Install this live system to disk
Comment[it]=Installa questo sistema live su disco fisso
Exec=%s
Icon=%s
Terminal=%s
Categories=System;
`, execCmd, icon, terminal)

	appDir := filepath.Join(liveRoot, "usr/share/applications")
	if err := os.MkdirAll(appDir, 0755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(appDir, "install-system.desktop"), []byte(desktopContent), 0755); err != nil {
		return err
	}

	localBin := filepath.Join(liveRoot, "usr/local/bin")
	if err := os.MkdirAll(localBin, 0755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(localBin, "trust-desktop"), []byte(trustDesktopScript), 0755); err != nil {
		return err
	}

	autostartDir := filepath.Join(liveRoot, "etc/xdg/autostart")
	if err := os.MkdirAll(autostartDir, 0755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(autostartDir, "trust-installer.desktop"), []byte(trustAutostartDesktop), 0644)
}
