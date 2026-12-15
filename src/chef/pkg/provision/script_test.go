package provision

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlanScriptAcrossBackendsAndValidPOSIXSyntax(t *testing.T) {
	shPath, shErr := exec.LookPath("sh")

	cases := []struct {
		name     string
		pkgMgr   string
		initSys  string
		wantCmds []string
		forbid   []string
	}{
		{
			name:    "apt-systemd",
			pkgMgr:  "apt",
			initSys: "systemd",
			wantCmds: []string{
				"#!/bin/sh",
				"export DEBIAN_FRONTEND=noninteractive",
				"apt-get update --error-on=any",
				"apt-get install -y -- sudo lightdm xfce4",
				"hostnamectl set-hostname colibri",
				"systemctl enable lightdm.service",
				"systemctl set-default graphical.target",
				"rsync -aAXc --chown=0:0 --chmod=D0755,Fgo-w --no-xattrs --",
			},
			forbid: []string{"apt-cache policy"},
		},
		{
			name:    "pacman-systemd-force-dm",
			pkgMgr:  "pacman",
			initSys: "systemd",
			wantCmds: []string{
				"pacman -Syu --noconfirm",
				"pacman -S --needed --noconfirm -- sudo lightdm xfce4",
				"systemctl enable --force lightdm.service",
				"systemctl set-default graphical.target",
			},
			forbid: []string{"DEBIAN_FRONTEND", "pacman -Si"},
		},
		{
			name:    "dnf-systemd",
			pkgMgr:  "dnf",
			initSys: "systemd",
			wantCmds: []string{
				"dnf --refresh makecache",
				"dnf install -y sudo lightdm xfce4",
				"systemctl enable lightdm.service",
			},
			forbid: []string{"repoquery"},
		},
		{
			name:    "zypper-systemd-force-dm",
			pkgMgr:  "zypper",
			initSys: "systemd",
			wantCmds: []string{
				"zypper --non-interactive --gpg-auto-import-keys refresh",
				"zypper --non-interactive install sudo lightdm xfce4",
				"systemctl enable --force lightdm.service",
			},
			forbid: []string{"--xmlout"},
		},
		{
			name:    "apk-openrc",
			pkgMgr:  "apk",
			initSys: "openrc",
			wantCmds: []string{
				"apk update",
				"apk add -- sudo lightdm xfce4",
				"printf '%s\\n' colibri > /etc/hostname",
				"hostname colibri",
				"rc-update add lightdm default",
			},
			forbid: []string{"systemctl", "hostnamectl", "apk policy"},
		},
		{
			name:    "apt-sysvinit",
			pkgMgr:  "apt",
			initSys: "sysvinit",
			wantCmds: []string{
				"apt-get install -y -- sudo lightdm xfce4",
				"printf '%s\\n' colibri > /etc/hostname",
				"hostname colibri",
			},
			forbid: []string{"systemctl", "rc-update", "hostnamectl"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sysroot := t.TempDir()
			svc := "lightdm.service"
			if tc.pkgMgr == "apk" {
				svc = "lightdm"
			}
			r := Recipe{
				Version:  1,
				Name:     "colibri",
				Hostname: "colibri",
				Sysroot:  sysroot,
				Profiles: map[string]Profile{
					tc.pkgMgr: {
						Packages: []string{"sudo", "lightdm", "xfce4"},
						Files: []File{
							{
								Path:    "/etc/profile.d/chef-test.sh",
								Content: "export EDITOR=nano\nEOF\n",
							},
						},
						Services:      []string{svc},
						DefaultTarget: "graphical.target",
					},
				},
			}

			plan, err := Build(r, tc.pkgMgr, tc.initSys)
			if err != nil {
				t.Fatalf("Build failed: %v", err)
			}

			var buf bytes.Buffer
			if err := plan.Script(&buf); err != nil {
				t.Fatalf("Script failed: %v", err)
			}
			script := buf.String()

			for _, want := range tc.wantCmds {
				if !strings.Contains(script, want) {
					t.Fatalf("expected %q in script:\n%s", want, script)
				}
			}
			for _, bad := range tc.forbid {
				if strings.Contains(script, bad) {
					t.Fatalf("did not expect %q in script:\n%s", bad, script)
				}
			}
			// Because content contained a literal "EOF" line, heredoc must pick CHEF_EOF.
			if !strings.Contains(script, "cat <<'CHEF_EOF' > /etc/profile.d/chef-test.sh") {
				t.Fatalf("expected collision-safe CHEF_EOF heredoc delimiter in:\n%s", script)
			}

			if shErr == nil {
				scriptFile := filepath.Join(t.TempDir(), "install.sh")
				if err := os.WriteFile(scriptFile, []byte(script), 0755); err != nil {
					t.Fatal(err)
				}
				out, err := exec.Command(shPath, "-n", scriptFile).CombinedOutput()
				if err != nil {
					t.Fatalf("sh -n syntax check failed: %v\noutput: %s\nscript:\n%s", err, string(out), script)
				}
			}
		})
	}
}
