package census

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDetectDistroFamilies(t *testing.T) {
	cases := []struct {
		name      string
		osRelease string
		wantID    string
		wantLike  string
		wantCode  string
		wantRel   string
	}{
		{
			name:      "debian",
			osRelease: "ID=debian\nVERSION_ID=\"13\"\nVERSION_CODENAME=trixie\n",
			wantID:    "debian",
			wantLike:  "debian",
			wantCode:  "trixie",
			wantRel:   "13",
		},
		{
			name:      "ubuntu",
			osRelease: "ID=ubuntu\nID_LIKE=debian\nVERSION_ID=\"24.04\"\nVERSION_CODENAME=noble\n",
			wantID:    "ubuntu",
			wantLike:  "debian",
			wantCode:  "noble",
			wantRel:   "24.04",
		},
		{
			name:      "openkylin",
			osRelease: "ID=openkylin\nVERSION_ID=\"2.0\"\nVERSION_CODENAME=yangtze\n",
			wantID:    "openkylin",
			wantLike:  "debian",
			wantCode:  "yangtze",
			wantRel:   "2.0",
		},
		{
			name:      "garuda",
			osRelease: "ID=garuda\nID_LIKE=arch\n",
			wantID:    "garuda",
			wantLike:  "arch",
		},
		{
			name:      "manjaro",
			osRelease: "ID=manjaro\nID_LIKE=arch\n",
			wantID:    "manjaro",
			wantLike:  "manjaro",
		},
		{
			name:      "fedora",
			osRelease: "ID=fedora\nVERSION_ID=41\n",
			wantID:    "fedora",
			wantLike:  "fedora",
			wantRel:   "41",
		},
		{
			name:      "opensuse-slowroll",
			osRelease: "ID=\"opensuse-slowroll\"\nID_LIKE=\"opensuse suse\"\n",
			wantID:    "opensuse-slowroll",
			wantLike:  "opensuse",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.MkdirAll(filepath.Join(root, "etc"), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "etc", "os-release"), []byte(tc.osRelease), 0644); err != nil {
				t.Fatal(err)
			}
			got := DetectDistro(root)
			if got.ID != tc.wantID || got.Like != tc.wantLike || got.Codename != tc.wantCode || got.Release != tc.wantRel {
				t.Errorf("DetectDistro(%s) = %+v, want ID=%q Like=%q Codename=%q Release=%q",
					tc.name, got, tc.wantID, tc.wantLike, tc.wantCode, tc.wantRel)
			}
		})
	}
}

func TestParseLiveModeText(t *testing.T) {
	if mode, cry, cl, ok := parseLiveModeText("# header\nmode=clone\n"); !ok || mode != "clone" || cry || !cl {
		t.Errorf("unexpected clone parse: mode=%s cry=%v cl=%v ok=%v", mode, cry, cl, ok)
	}
	if mode, cry, cl, ok := parseLiveModeText("mode=crypted\n"); !ok || mode != "crypted" || !cry || cl {
		t.Errorf("unexpected crypted parse: mode=%s cry=%v cl=%v ok=%v", mode, cry, cl, ok)
	}
	if mode, cry, cl, ok := parseLiveModeText("mode=standard\nlive_user=live\n"); !ok || mode != "standard" || cry || cl {
		t.Errorf("unexpected standard parse: mode=%s cry=%v cl=%v ok=%v", mode, cry, cl, ok)
	}
}

func TestDetectDesktop(t *testing.T) {
	t.Run("from XDG_CURRENT_DESKTOP", func(t *testing.T) {
		t.Setenv("XDG_CURRENT_DESKTOP", "XFCE")
		t.Setenv("DESKTOP_SESSION", "")
		t.Setenv("XDG_SESSION_DESKTOP", "")
		if got := detectDesktop(); got != "xfce" {
			t.Errorf("expected 'xfce', got %q", got)
		}
	})

	t.Run("from compound XDG_CURRENT_DESKTOP", func(t *testing.T) {
		t.Setenv("XDG_CURRENT_DESKTOP", "ubuntu:GNOME")
		t.Setenv("DESKTOP_SESSION", "")
		t.Setenv("XDG_SESSION_DESKTOP", "")
		if got := detectDesktop(); got != "gnome" {
			t.Errorf("expected 'gnome', got %q", got)
		}
	})

	t.Run("ignores lightdm-xsession and picks xfce", func(t *testing.T) {
		t.Setenv("XDG_CURRENT_DESKTOP", "")
		t.Setenv("DESKTOP_SESSION", "lightdm-xsession")
		t.Setenv("XDG_SESSION_DESKTOP", "")

		tmpXsessions := t.TempDir()
		t.Setenv("EGGS_XSESSIONS_PATH", tmpXsessions)
		t.Setenv("EGGS_WAYLAND_SESSIONS_PATH", t.TempDir())

		_ = os.WriteFile(filepath.Join(tmpXsessions, "lightdm-xsession.desktop"), []byte("[Desktop Entry]\nName=Default"), 0644)
		_ = os.WriteFile(filepath.Join(tmpXsessions, "xfce.desktop"), []byte("[Desktop Entry]\nName=Xfce"), 0644)

		if got := detectDesktop(); got != "xfce" {
			t.Errorf("expected 'xfce', got %q", got)
		}
	})

	t.Run("normalizes plasma to kde", func(t *testing.T) {
		t.Setenv("XDG_CURRENT_DESKTOP", "")
		t.Setenv("DESKTOP_SESSION", "")
		t.Setenv("XDG_SESSION_DESKTOP", "")

		tmpXsessions := t.TempDir()
		t.Setenv("EGGS_XSESSIONS_PATH", tmpXsessions)
		t.Setenv("EGGS_WAYLAND_SESSIONS_PATH", t.TempDir())

		_ = os.WriteFile(filepath.Join(tmpXsessions, "plasma.desktop"), []byte("[Desktop Entry]\nName=Plasma"), 0644)

		if got := detectDesktop(); got != "kde" {
			t.Errorf("expected 'kde', got %q", got)
		}
	})

	t.Run("detects sway from wayland-sessions", func(t *testing.T) {
		t.Setenv("XDG_CURRENT_DESKTOP", "")
		t.Setenv("DESKTOP_SESSION", "")
		t.Setenv("XDG_SESSION_DESKTOP", "")

		t.Setenv("EGGS_XSESSIONS_PATH", t.TempDir())
		tmpWayland := t.TempDir()
		t.Setenv("EGGS_WAYLAND_SESSIONS_PATH", tmpWayland)

		_ = os.WriteFile(filepath.Join(tmpWayland, "sway.desktop"), []byte("[Desktop Entry]\nName=Sway"), 0644)

		if got := detectDesktop(); got != "sway" {
			t.Errorf("expected 'sway', got %q", got)
		}
	})

	t.Run("falls back to cli when empty and no bin on PATH", func(t *testing.T) {
		t.Setenv("XDG_CURRENT_DESKTOP", "")
		t.Setenv("DESKTOP_SESSION", "")
		t.Setenv("XDG_SESSION_DESKTOP", "")
		t.Setenv("PATH", t.TempDir())
		t.Setenv("EGGS_XSESSIONS_PATH", t.TempDir())
		t.Setenv("EGGS_WAYLAND_SESSIONS_PATH", t.TempDir())

		if got := detectDesktop(); got != "cli" {
			t.Errorf("expected 'cli', got %q", got)
		}
	})
}

func TestNormalizeDesktop(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"", "cli"},
		{"   ", "cli"},
		{"none", "cli"},
		{"default", "cli"},
		{"lightdm-xsession", "cli"},
		{"cinnamon", "cinnamon"},
		{"X-Cinnamon", "cinnamon"},
		{"cinnamon-wayland", "cinnamon"},
		{"gnome", "gnome"},
		{"GNOME", "gnome"},
		{"gnome-xorg", "gnome"},
		{"ubuntu", "gnome"},
		{"ubuntu:GNOME", "gnome"},
		{"pop", "gnome"},
		{"pop:GNOME", "gnome"},
		{"zorin", "gnome"},
		{"zorin:GNOME", "gnome"},
		{"plasma", "kde"},
		{"kde", "kde"},
		{"plasmawayland", "kde"},
		{"startplasma-x11", "kde"},
		{"xfce", "xfce"},
		{"XFCE", "xfce"},
		{"xfce4", "xfce"},
		{"mate", "mate"},
		{"MATE", "mate"},
		{"lxqt", "lxqt"},
		{"LXQt", "lxqt"},
		{"lxde", "lxde"},
		{"budgie", "budgie"},
		{"Budgie:GNOME", "budgie"},
		{"budgie-desktop", "budgie"},
		{"deepin", "deepin"},
		{"dde", "deepin"},
		{"ukui", "ukui"},
		{"UKUI", "ukui"},
		{"pantheon", "pantheon"},
		{"Pantheon:GNOME", "pantheon"},
		{"enlightenment", "enlightenment"},
		{"cosmic", "cosmic"},
		{"hyprland", "hyprland"},
		{"sway", "sway"},
		{"i3", "i3"},
		{"openbox", "openbox"},
		{"fly", "fly"},
		{"fly-dm", "fly"},
		{"qtile-wayland", "qtile"},
		{"river-wayland", "river"},
		{"dwm-x11", "dwm"},
		{"bspwm-session", "bspwm"},
		{"x-awesome", "awesome"},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := NormalizeDesktop(tt.input)
			if got != tt.expected {
				t.Errorf("NormalizeDesktop(%q) = %q, want %q", tt.input, got, tt.expected)
			}
		})
	}
}

func TestDetectDisplayServer(t *testing.T) {
	isolateDisplayEnv := func(t *testing.T) {
		t.Helper()
		t.Setenv("WAYLAND_DISPLAY", "")
		t.Setenv("XDG_SESSION_TYPE", "")
		t.Setenv("DISPLAY", "")
		t.Setenv("XDG_CURRENT_DESKTOP", "")
		t.Setenv("DESKTOP_SESSION", "")
		t.Setenv("XDG_SESSION_DESKTOP", "")
		t.Setenv("PATH", t.TempDir())
		t.Setenv("EGGS_WAYLAND_SOCKETS_DIR", t.TempDir())
		t.Setenv("EGGS_X11_SOCKETS_DIR", t.TempDir())
		t.Setenv("EGGS_XSESSIONS_PATH", t.TempDir())
		t.Setenv("EGGS_WAYLAND_SESSIONS_PATH", t.TempDir())
	}

	tests := []struct {
		name           string
		waylandDisplay string
		sessionType    string
		display        string
		expected       string
	}{
		{"wayland from WAYLAND_DISPLAY", "wayland-0", "", "", "wayland"},
		{"wayland from XDG_SESSION_TYPE", "", "wayland", "", "wayland"},
		{"wayland takes precedence over DISPLAY (XWayland)", "wayland-1", "wayland", ":0", "wayland"},
		{"x11 from XDG_SESSION_TYPE", "", "x11", "", "x11"},
		{"x11 from DISPLAY", "", "", ":0.0", "x11"},
		{"fallback cli from tty session", "", "tty", "", "cli"},
		{"fallback cli when no display server env set", "", "", "", "cli"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolateDisplayEnv(t)
			t.Setenv("WAYLAND_DISPLAY", tt.waylandDisplay)
			t.Setenv("XDG_SESSION_TYPE", tt.sessionType)
			t.Setenv("DISPLAY", tt.display)

			got := DetectDisplayServer()
			if got != tt.expected {
				t.Errorf("DetectDisplayServer() = %q, want %q", got, tt.expected)
			}
		})
	}

	t.Run("wayland socket under sudo beats XWayland DISPLAY", func(t *testing.T) {
		isolateDisplayEnv(t)
		runUserDir := t.TempDir()
		uidDir := filepath.Join(runUserDir, "1000")
		_ = os.MkdirAll(uidDir, 0755)
		_ = os.WriteFile(filepath.Join(uidDir, "wayland-0"), []byte(""), 0644)
		_ = os.WriteFile(filepath.Join(uidDir, "wayland-0.lock"), []byte(""), 0644)

		t.Setenv("EGGS_WAYLAND_SOCKETS_DIR", runUserDir)
		t.Setenv("DISPLAY", ":0")

		if got := DetectDisplayServer(); got != "wayland" {
			t.Errorf("expected 'wayland' from active socket, got %q", got)
		}
	})

	t.Run("ignores wayland .lock file without active socket", func(t *testing.T) {
		isolateDisplayEnv(t)
		runUserDir := t.TempDir()
		uidDir := filepath.Join(runUserDir, "1000")
		_ = os.MkdirAll(uidDir, 0755)
		_ = os.WriteFile(filepath.Join(uidDir, "wayland-0.lock"), []byte(""), 0644)

		t.Setenv("EGGS_WAYLAND_SOCKETS_DIR", runUserDir)

		if got := DetectDisplayServer(); got != "cli" {
			t.Errorf("expected 'cli' when only .lock exists, got %q", got)
		}
	})

	t.Run("x11 socket under sudo when DISPLAY is stripped", func(t *testing.T) {
		isolateDisplayEnv(t)
		x11Dir := t.TempDir()
		_ = os.WriteFile(filepath.Join(x11Dir, "X0"), []byte(""), 0644)

		t.Setenv("EGGS_X11_SOCKETS_DIR", x11Dir)

		if got := DetectDisplayServer(); got != "x11" {
			t.Errorf("expected 'x11' from active X0 socket, got %q", got)
		}
	})

	t.Run("fallback to x11 from xsessions when desktop is xfce", func(t *testing.T) {
		isolateDisplayEnv(t)
		xsessionsDir := t.TempDir()
		_ = os.WriteFile(filepath.Join(xsessionsDir, "xfce.desktop"), []byte("[Desktop Entry]\nName=Xfce"), 0644)
		t.Setenv("EGGS_XSESSIONS_PATH", xsessionsDir)

		if got := DetectDisplayServer(); got != "x11" {
			t.Errorf("expected 'x11' from xsessions fallback for xfce, got %q", got)
		}
	})

	t.Run("fallback to wayland for native wayland desktop sway", func(t *testing.T) {
		isolateDisplayEnv(t)
		waylandSessionsDir := t.TempDir()
		_ = os.WriteFile(filepath.Join(waylandSessionsDir, "sway.desktop"), []byte("[Desktop Entry]\nName=Sway"), 0644)
		t.Setenv("EGGS_WAYLAND_SESSIONS_PATH", waylandSessionsDir)

		if got := DetectDisplayServer(); got != "wayland" {
			t.Errorf("expected 'wayland' for sway fallback, got %q", got)
		}
	})

	t.Run("fallback to wayland when plasma is in wayland-sessions", func(t *testing.T) {
		isolateDisplayEnv(t)
		waylandSessionsDir := t.TempDir()
		xsessionsDir := t.TempDir()
		_ = os.WriteFile(filepath.Join(waylandSessionsDir, "plasma.desktop"), []byte("[Desktop Entry]\nName=Plasma (Wayland)"), 0644)
		_ = os.WriteFile(filepath.Join(xsessionsDir, "plasma.desktop"), []byte("[Desktop Entry]\nName=Plasma (X11)"), 0644)
		t.Setenv("EGGS_WAYLAND_SESSIONS_PATH", waylandSessionsDir)
		t.Setenv("EGGS_XSESSIONS_PATH", xsessionsDir)

		if got := DetectDisplayServer(); got != "wayland" {
			t.Errorf("expected 'wayland' when wayland-sessions exists for kde, got %q", got)
		}
	})
}
