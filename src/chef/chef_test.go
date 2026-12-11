package chef

import (
	"bytes"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type fakePackageManager struct {
	name      string
	installed map[string]bool
	installs  [][]string
	removes   [][]string
}

func newFakePM(name string, preinstalled ...string) *fakePackageManager {
	m := &fakePackageManager{
		name:      name,
		installed: make(map[string]bool),
	}
	for _, p := range preinstalled {
		m.installed[p] = true
	}
	return m
}

func (f *fakePackageManager) Name() string               { return f.name }
func (f *fakePackageManager) Detect(rootDir string) bool { return true }
func (f *fakePackageManager) CleanCache(rootDir string) error {
	return nil
}
func (f *fakePackageManager) IsInstalled(rootDir, pkg string) bool {
	return f.installed[pkg]
}
func (f *fakePackageManager) Install(rootDir string, pkgs ...string) error {
	cp := append([]string(nil), pkgs...)
	f.installs = append(f.installs, cp)
	for _, p := range pkgs {
		f.installed[p] = true
	}
	return nil
}
func (f *fakePackageManager) Remove(rootDir string, pkgs ...string) error {
	cp := append([]string(nil), pkgs...)
	f.removes = append(f.removes, cp)
	for _, p := range pkgs {
		delete(f.installed, p)
	}
	return nil
}

type fakeCommandRunner struct {
	calls          [][]string
	enabledUnits   map[string]bool
	unlessExitZero map[string]bool
}

func newFakeRunner() *fakeCommandRunner {
	return &fakeCommandRunner{
		enabledUnits:   make(map[string]bool),
		unlessExitZero: make(map[string]bool),
	}
}

func (r *fakeCommandRunner) Run(rootDir string, name string, args ...string) error {
	full := append([]string{name}, args...)
	r.calls = append(r.calls, full)

	if name == "systemctl" && len(args) >= 2 {
		switch args[0] {
		case "is-enabled":
			unit := args[len(args)-1]
			if r.enabledUnits[unit] {
				return nil
			}
			return os.ErrNotExist
		case "enable":
			r.enabledUnits[args[len(args)-1]] = true
			return nil
		case "disable":
			delete(r.enabledUnits, args[len(args)-1])
			return nil
		}
	}

	if name == "/bin/sh" && len(args) == 2 && args[0] == "-c" {
		if r.unlessExitZero[args[1]] {
			return nil
		}
		return os.ErrNotExist
	}
	return nil
}

func TestParseRecipeCompleteYAML(t *testing.T) {
	yamlContent := `---
version: 1
name: "audio-workstation"
description: "Low-latency pro audio workstation"
category: "multimedia"
author: "artisan"
tags: [audio, daw, jack]

variables:
  RT_PRIO: "99"
  APP_USER: "musician"

packages:
  - curl
  - git

debian:
  packages:
    - pipewire-jack
    - qjackctl
  remove:
    - pulseaudio

archlinux:
  packages:
    - pipewire-jack
    - ardour

fedora:
  packages:
    - pipewire-jack-audio-connection-kit

opensuse:
  packages:
    - pipewire-libjack-0_3

alpine:
  packages:
    - pipewire-jack

configuration:
  - file: /etc/security/limits.d/99-audio.conf
    mode: "0644"
    content: |
      # Chef's realtime tuning (preserve apostrophe and tab:	ok)
      @audio - rtprio ${RT_PRIO}
      @audio - memlock unlimited

      @audio - nice -20

  - path: /etc/sysctl.d/99-swappiness.conf
    content: |-
      vm.swappiness = {{SWAPPINESS}}

users:
  - name: "${APP_USER}"
    password: "evolution"
    groups: [audio, video, sudo]
    shell: /bin/bash

commands:
  - echo "Configuring audio profile..."
  - name: "Generate marker"
    run: "touch /etc/audio-ready"
    creates: /etc/audio-ready

services:
  - name: lightdm
    action: enable
  - bluetooth

post_install:
  - "ldconfig"
...`

	rec, err := ParseRecipe([]byte(yamlContent), "/etc/penguins-eggs.d/recipes/multimedia/audio.yaml")
	if err != nil {
		t.Fatalf("ParseRecipe fallita: %v", err)
	}

	if rec.Version != 1 || rec.Name != "audio-workstation" || rec.Category != "multimedia" {
		t.Fatalf("metadati inattesi: %+v", rec)
	}
	if len(rec.Tags) != 3 || rec.Tags[0] != "audio" {
		t.Fatalf("tags inattesi: %v", rec.Tags)
	}
	if rec.Variables["RT_PRIO"] != "99" || rec.Variables["APP_USER"] != "musician" {
		t.Fatalf("variabili inattese: %v", rec.Variables)
	}

	debInstall := rec.Packages.ResolveInstall("ubuntu", "debian", "apt")
	wantDeb := []string{"curl", "git", "pipewire-jack", "qjackctl"}
	if strings.Join(debInstall, ",") != strings.Join(wantDeb, ",") {
		t.Fatalf("ResolveInstall(ubuntu/debian) = %v, atteso %v", debInstall, wantDeb)
	}
	debRemove := rec.Packages.ResolveRemove("debian", "", "apt")
	if len(debRemove) != 1 || debRemove[0] != "pulseaudio" {
		t.Fatalf("ResolveRemove(debian) = %v, atteso [pulseaudio]", debRemove)
	}

	archInstall := rec.Packages.ResolveInstall("garuda", "arch", "pacman")
	wantArch := []string{"curl", "git", "pipewire-jack", "ardour"}
	if strings.Join(archInstall, ",") != strings.Join(wantArch, ",") {
		t.Fatalf("ResolveInstall(garuda/arch) = %v, atteso %v", archInstall, wantArch)
	}

	if len(rec.Files) != 2 {
		t.Fatalf("len(Files) = %d, atteso 2", len(rec.Files))
	}
	if !strings.Contains(rec.Files[0].Content, "Chef's realtime tuning (preserve apostrophe and tab:\tok)\n@audio - rtprio ${RT_PRIO}\n@audio - memlock unlimited\n\n@audio - nice -20\n") {
		t.Fatalf("block scalar '|' non preservato correttamente:\n%q", rec.Files[0].Content)
	}
	if rec.Files[1].Content != "vm.swappiness = {{SWAPPINESS}}" {
		t.Fatalf("block scalar '|-' inatteso: %q", rec.Files[1].Content)
	}

	if len(rec.Users) != 1 || rec.Users[0].Name != "${APP_USER}" || len(rec.Users[0].Groups) != 3 {
		t.Fatalf("users inatteso: %+v", rec.Users)
	}
	if len(rec.Commands) != 2 || rec.Commands[1].Creates != "/etc/audio-ready" {
		t.Fatalf("commands inattesi: %+v", rec.Commands)
	}
	if len(rec.Services) != 2 || rec.Services[0].Action != ServiceEnable || rec.Services[1].Name != "bluetooth" {
		t.Fatalf("services inattesi: %+v", rec.Services)
	}
	if len(rec.PostInstall) != 1 || rec.PostInstall[0].Run != "ldconfig" {
		t.Fatalf("post_install inatteso: %+v", rec.PostInstall)
	}
}

func TestRecipeValidationRejectsInvalidConfigs(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{
			name: "unsupported version",
			yaml: "version: 2\nname: bad\n",
		},
		{
			name: "missing name without sourcePath",
			yaml: "version: 1\ndescription: orphan\n",
		},
		{
			name: "relative target file path",
			yaml: "version: 1\nname: bad\nfiles:\n  - path: etc/hosts\n    content: x\n",
		},
		{
			name: "path traversal in file path",
			yaml: "version: 1\nname: bad\nfiles:\n  - path: /etc/../../shadow\n    content: x\n",
		},
		{
			name: "both content and source",
			yaml: "version: 1\nname: bad\nfiles:\n  - path: /etc/motd\n    content: a\n    source: b\n",
		},
		{
			name: "invalid octal mode",
			yaml: "version: 1\nname: bad\nfiles:\n  - path: /etc/motd\n    mode: '9999'\n    content: a\n",
		},
		{
			name: "invalid posix username",
			yaml: "version: 1\nname: bad\nusers:\n  - name: 'Root User!'\n",
		},
		{
			name: "invalid service action",
			yaml: "version: 1\nname: bad\nservices:\n  - name: sshd\n    action: explode\n",
		},
		{
			name: "tab indentation",
			yaml: "version: 1\nname: bad\npackages:\n\t- vim\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseRecipe([]byte(tc.yaml), ""); err == nil {
				t.Fatalf("atteso errore di validazione per %s, ma ParseRecipe ha avuto successo", tc.name)
			}
		})
	}
}

func TestLoaderIncludesBundleSysrootListAndCycleDetection(t *testing.T) {
	pantry := t.TempDir()

	// Base recipe dm/lightdm.yaml
	dmDir := filepath.Join(pantry, "dm")
	if err := os.MkdirAll(dmDir, 0755); err != nil {
		t.Fatal(err)
	}
	lightdmYAML := `version: 1
name: lightdm
category: dm
description: LightDM Display Manager
variables:
  SESSION: xfce
  GREETER: slick-greeter
packages:
  common: [lightdm]
  apt: [lightdm-gtk-greeter]
  pacman: [lightdm-gtk-greeter]
services:
  - lightdm
`
	if err := os.WriteFile(filepath.Join(dmDir, "lightdm.yaml"), []byte(lightdmYAML), 0644); err != nil {
		t.Fatal(err)
	}

	// Costume bundle costumes/colibri/colibri.yaml + costumes/colibri/sysroot/
	colibriDir := filepath.Join(pantry, "costumes", "colibri")
	sysrootSkel := filepath.Join(colibriDir, "sysroot", "etc", "skel", ".config")
	if err := os.MkdirAll(sysrootSkel, 0755); err != nil {
		t.Fatal(err)
	}
	// Questo file .yaml dentro sysroot NON deve apparire in ListRecipes!
	if err := os.WriteFile(filepath.Join(sysrootSkel, "xfce.yaml"), []byte("theme: colibri\n"), 0644); err != nil {
		t.Fatal(err)
	}

	colibriYAML := `version: 1
name: colibri
description: Colibri XFCE Developer Desktop
include:
  - dm/lightdm
variables:
  GREETER: lightdm-gtk-greeter
packages:
  - xfce4
  - xfce4-terminal
`
	if err := os.WriteFile(filepath.Join(colibriDir, "colibri.yaml"), []byte(colibriYAML), 0644); err != nil {
		t.Fatal(err)
	}

	list, err := ListRecipes(pantry)
	if err != nil {
		t.Fatalf("ListRecipes fallita: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("ListRecipes = %d ricette (%+v), attese esattamente 2 (sysroot ignorato)", len(list), list)
	}
	if list[0].ID != "costumes/colibri" || list[1].ID != "dm/lightdm" {
		t.Fatalf("ID ricette inattesi: %+v", list)
	}

	loaded, err := LoadRecipe("costumes/colibri", pantry)
	if err != nil {
		t.Fatalf("LoadRecipe(costumes/colibri) fallita: %v", err)
	}
	if loaded.Variables["SESSION"] != "xfce" || loaded.Variables["GREETER"] != "lightdm-gtk-greeter" {
		t.Fatalf("merge variabili include errato: %v", loaded.Variables)
	}
	gotPkgs := loaded.Packages.ResolveInstall("debian", "", "apt")
	wantPkgs := []string{"lightdm", "xfce4", "xfce4-terminal", "lightdm-gtk-greeter"}
	if strings.Join(gotPkgs, ",") != strings.Join(wantPkgs, ",") {
		t.Fatalf("pacchetti ereditati = %v, atteso %v", gotPkgs, wantPkgs)
	}
	overlays := loaded.OverlayDirs()
	if len(overlays) != 1 || overlays[0] != filepath.Join(colibriDir, "sysroot") {
		t.Fatalf("auto-rilevamento sysroot bundle fallito: %v", overlays)
	}

	// Verifica rilevamento cicli negli include
	cycDir := filepath.Join(pantry, "cycle")
	_ = os.MkdirAll(cycDir, 0755)
	_ = os.WriteFile(filepath.Join(cycDir, "a.yaml"), []byte("version: 1\nname: a\ninclude: [cycle/b]\n"), 0644)
	_ = os.WriteFile(filepath.Join(cycDir, "b.yaml"), []byte("version: 1\nname: b\ninclude: [cycle/a]\n"), 0644)
	if _, err := LoadRecipe("cycle/a", pantry); err == nil || !strings.Contains(err.Error(), "circolare") {
		t.Fatalf("atteso errore di dipendenza circolare, ottenuto: %v", err)
	}
}

func TestLoadFromLocalGitRepository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git non disponibile nel PATH")
	}

	srcRepo := filepath.Join(t.TempDir(), "remote-chef.git")
	recipesDir := filepath.Join(srcRepo, "recipes", "dev")
	if err := os.MkdirAll(recipesDir, 0755); err != nil {
		t.Fatal(err)
	}
	recipeBody := "version: 1\nname: devel\ndescription: Developer tools\npackages:\n  - git\n  - make\n"
	if err := os.WriteFile(filepath.Join(recipesDir, "devel.yaml"), []byte(recipeBody), 0644); err != nil {
		t.Fatal(err)
	}

	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = srcRepo
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v fallito: %v\n%s", args, err, string(out))
		}
	}
	runGit("init")
	runGit("add", ".")
	runGit("commit", "-m", "initial recipes")

	// 1. Caricamento diretto tramite git+file://...#dev/devel
	gitRef := "git+file://" + srcRepo + "#dev/devel"
	rec, err := LoadRecipe(gitRef)
	if err != nil {
		t.Fatalf("LoadRecipe(%s) fallita: %v", gitRef, err)
	}
	if rec.Name != "devel" || len(rec.Packages.Install) != 2 {
		t.Fatalf("ricetta da git inattesa: %+v", rec)
	}

	// 2. SyncRemoteRecipes in dispensa locale
	destPantry := filepath.Join(t.TempDir(), "pantry")
	var out bytes.Buffer
	if err := SyncRemoteRecipes("file://"+srcRepo, destPantry, &out); err != nil {
		t.Fatalf("SyncRemoteRecipes fallita: %v", err)
	}
	synced, err := LoadRecipe("dev/devel", destPantry)
	if err != nil || synced.Name != "devel" {
		t.Fatalf("ricetta sincronizzata non trovata in %s: %v", destPantry, err)
	}
}

func TestDryRunAcrossSimulatedDistros(t *testing.T) {
	yamlContent := `version: 1
name: cross-distro-desktop
description: Cross-distro desktop recipe
packages:
  common: [htop]
  apt: [xfce4-goodies]
  pacman: [xfce4-goodies]
  dnf: [xfce4-session]
  zypper: [patterns-xfce-xfce]
  apk: [xfce4]
files:
  - path: /etc/motd
    content: "Welcome to ${DISTRO} (${PKG_MANAGER})\n"
services:
  - lightdm
commands:
  - echo "hello ${DISTRO}"
`
	rec, err := ParseRecipe([]byte(yamlContent), "")
	if err != nil {
		t.Fatal(err)
	}

	// Prepara anche una root Alpine simulata per testare tutti e 5 i PackageManager (apt, pacman, dnf, zypper, apk)
	alpineRoot := t.TempDir()
	_ = os.MkdirAll(filepath.Join(alpineRoot, "sbin"), 0755)
	_ = os.MkdirAll(filepath.Join(alpineRoot, "etc"), 0755)
	_ = os.WriteFile(filepath.Join(alpineRoot, "sbin", "apk"), []byte("#!/bin/sh\n"), 0755)
	_ = os.WriteFile(filepath.Join(alpineRoot, "etc", "os-release"), []byte("ID=alpine\n"), 0644)

	targets := []struct {
		root   string
		wantPM string
	}{
		{filepath.Join("..", "..", "testdata", "roots", "debian"), "apt"},
		{filepath.Join("..", "..", "testdata", "roots", "arch"), "pacman"},
		{filepath.Join("..", "..", "testdata", "roots", "fedora"), "dnf"},
		{filepath.Join("..", "..", "testdata", "roots", "opensuse"), "zypper"},
		{alpineRoot, "apk"},
	}

	for _, tc := range targets {
		if _, err := os.Stat(tc.root); err != nil {
			t.Skipf("directory simulata non presente: %s", tc.root)
		}
		var buf bytes.Buffer
		eng := NewEngine(EngineOptions{
			RootDir: tc.root,
			DryRun:  true,
			Out:     &buf,
		})
		rep, err := eng.Cook(rec)
		if err != nil {
			t.Fatalf("dry-run su %s fallito: %v", tc.root, err)
		}
		if rep.PkgManager != tc.wantPM {
			t.Fatalf("su %s rilevato PM=%q, atteso %q", tc.root, rep.PkgManager, tc.wantPM)
		}
		for _, s := range rep.Steps {
			if s.Status != StepDryRun {
				t.Fatalf("step %+v non in stato dry-run", s)
			}
		}
		// Verifica che nessun file sia stato scritto realmente in dry-run
		if _, err := os.Stat(filepath.Join(tc.root, "etc", "motd")); err == nil {
			t.Fatalf("dry-run ha scritto /etc/motd in %s!", tc.root)
		}
	}
}

func TestEngineIdempotentSequentialExecution(t *testing.T) {
	rootDir := t.TempDir()

	// Prepara struttura minima del chroot target (/etc/os-release, /etc/skel, /usr/bin/systemctl)
	for _, d := range []string{"etc/skel", "usr/bin"} {
		if err := os.MkdirAll(filepath.Join(rootDir, d), 0755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(rootDir, "etc/os-release"), []byte("ID=debian\n"), 0644)
	_ = os.WriteFile(filepath.Join(rootDir, "etc/skel/.bashrc"), []byte("# skel bashrc\n"), 0644)
	_ = os.WriteFile(filepath.Join(rootDir, "etc/passwd"), []byte("root:x:0:0:root:/root:/bin/sh\n"), 0644)
	_ = os.WriteFile(filepath.Join(rootDir, "etc/group"), []byte("root:x:0:\nsudo:x:27:\n"), 0644)
	_ = os.WriteFile(filepath.Join(rootDir, "etc/shadow"), []byte("root:*:19750:0:99999:7:::\n"), 0640)
	_ = os.WriteFile(filepath.Join(rootDir, "usr/bin/systemctl"), []byte("#!/bin/sh\n"), 0755)
	_ = os.WriteFile(filepath.Join(rootDir, "etc/profile"), []byte("# base profile\n"), 0644)

	// Prepara directory ricetta con sysroot/ e asset sorgente
	recipeDir := t.TempDir()
	overlayTheme := filepath.Join(recipeDir, "sysroot", "usr", "share", "themes", "colibri")
	if err := os.MkdirAll(overlayTheme, 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(overlayTheme, "index.theme"), []byte("[Desktop Entry]\nName=Colibri\n"), 0644)
	_ = os.WriteFile(filepath.Join(recipeDir, "banner.txt"), []byte("Penguins Chef Ready\n"), 0644)

	recipeYAML := `version: 1
name: colibri-full
description: Full idempotent test
sysroot: sysroot
variables:
  GREETING: "Ciao Colibri"
packages:
  install: [git, tmux]
  remove: [bloat-pkg, absent-pkg]
users:
  - name: artisan
    password: secretpassword
    groups: [sudo, audio]
files:
  - path: /etc/issue.net
    source: banner.txt
    mode: "0644"
  - path: /etc/motd
    mode: "0644"
    content: "${GREETING} on ${DISTRO}\n"
  - path: /etc/profile
    append: true
    content: "export EDITOR=vim\n"
commands:
  - name: setup-flag
    run: "echo configured"
    unless: "test -f /etc/already-done"
services:
  - name: lightdm
    action: enable
post_install:
  - name: post-hook
    run: "ldconfig"
    creates: /etc/issue.net
`
	recipePath := filepath.Join(recipeDir, "colibri-full.yaml")
	if err := os.WriteFile(recipePath, []byte(recipeYAML), 0644); err != nil {
		t.Fatal(err)
	}

	rec, err := LoadRecipe(recipePath)
	if err != nil {
		t.Fatalf("LoadRecipe fallita: %v", err)
	}

	pm := newFakePM("apt", "git", "bloat-pkg")
	runner := newFakeRunner()
	var out1 bytes.Buffer

	eng1 := NewEngine(EngineOptions{
		RootDir:    rootDir,
		AssumeYes:  true,
		Variables:  map[string]string{"GREETING": "Benvenuto Colibri"},
		PkgManager: pm,
		Runner:     runner,
		Out:        &out1,
	})

	rep1, err := eng1.Cook(rec)
	if err != nil {
		t.Fatalf("prima esecuzione Cook fallita: %v\nOutput:\n%s", err, out1.String())
	}

	// Verifica pacchetti: rimosso solo bloat-pkg, installato solo tmux (git era già presente)
	if len(pm.removes) != 1 || strings.Join(pm.removes[0], ",") != "bloat-pkg" {
		t.Fatalf("rimozioni pacchetti inattese: %v", pm.removes)
	}
	if len(pm.installs) != 1 || strings.Join(pm.installs[0], ",") != "tmux" {
		t.Fatalf("installazioni pacchetti inattese: %v", pm.installs)
	}

	// Verifica utente, hash $6$ SHA-512, home da /etc/skel e gruppi
	shadowRaw, _ := os.ReadFile(filepath.Join(rootDir, "etc/shadow"))
	if !strings.Contains(string(shadowRaw), "artisan:$6$") {
		t.Fatalf("hash shadow $6$ mancante per artisan:\n%s", string(shadowRaw))
	}
	groupRaw, _ := os.ReadFile(filepath.Join(rootDir, "etc/group"))
	if !strings.Contains(string(groupRaw), "sudo:x:27:artisan") || !strings.Contains(string(groupRaw), "audio:x:") {
		t.Fatalf("gruppi supplementari non aggiornati:\n%s", string(groupRaw))
	}
	if ! fileExistsForTest(filepath.Join(rootDir, "home/artisan/.bashrc")) {
		t.Fatalf("/home/artisan/.bashrc non copiato da /etc/skel")
	}

	// Verifica sysroot e files (incluso override variabile CLI e append)
	if !fileExistsForTest(filepath.Join(rootDir, "usr/share/themes/colibri/index.theme")) {
		t.Fatalf("file da sysroot non copiato")
	}
	motdRaw, _ := os.ReadFile(filepath.Join(rootDir, "etc/motd"))
	if string(motdRaw) != "Benvenuto Colibri on debian\n" {
		t.Fatalf("/etc/motd = %q", string(motdRaw))
	}
	profRaw, _ := os.ReadFile(filepath.Join(rootDir, "etc/profile"))
	if string(profRaw) != "# base profile\nexport EDITOR=vim\n" {
		t.Fatalf("/etc/profile = %q", string(profRaw))
	}
	// post-hook aveva `creates: /etc/issue.net` (creato dallo step file precedente!) -> già skipped al primo giro
	lastStep := rep1.Steps[len(rep1.Steps)-1]
	if lastStep.Kind != "post_install" || lastStep.Status != StepSkipped {
		t.Fatalf("post_install con creates esistente doveva essere skipped, ottenuto: %+v", lastStep)
	}

	// Simula che la guardia 'unless' del comando sia ora soddisfatta al secondo giro
	runner.unlessExitZero["test -f /etc/already-done"] = true

	var out2 bytes.Buffer
	eng2 := NewEngine(EngineOptions{
		RootDir:    rootDir,
		AssumeYes:  true,
		Variables:  map[string]string{"GREETING": "Benvenuto Colibri"},
		PkgManager: pm,
		Runner:     runner,
		Out:        &out2,
	})
	rep2, err := eng2.Cook(rec)
	if err != nil {
		t.Fatalf("seconda esecuzione Cook fallita: %v", err)
	}
	for _, step := range rep2.Steps {
		if step.Status != StepSkipped {
			t.Fatalf("idempotenza violata al secondo giro: lo step %+v non è stato saltato!", step)
		}
	}
}

func TestEngineInteractiveConfirmation(t *testing.T) {
	rootDir := t.TempDir()
	rec, err := ParseRecipe([]byte("version: 1\nname: prompt-test\nfiles:\n  - path: /etc/ok\n    content: ok\n"), "")
	if err != nil {
		t.Fatal(err)
	}

	// 1. Risposta "n" -> annullato
	var outDeny bytes.Buffer
	engDeny := NewEngine(EngineOptions{
		RootDir:       rootDir,
		PromptConfirm: true,
		In:            strings.NewReader("n\n"),
		Out:           &outDeny,
		Runner:        newFakeRunner(),
	})
	if _, err := engDeny.Cook(rec); err == nil {
		t.Fatal("atteso annullamento con risposta 'n'")
	}

	// 2. Risposta "s" -> eseguito
	var outAllow bytes.Buffer
	engAllow := NewEngine(EngineOptions{
		RootDir:       rootDir,
		PromptConfirm: true,
		In:            strings.NewReader("s\n"),
		Out:           &outAllow,
		Runner:        newFakeRunner(),
	})
	if _, err := engAllow.Cook(rec); err != nil {
		t.Fatalf("esecuzione con risposta 's' fallita: %v", err)
	}
	if !fileExistsForTest(filepath.Join(rootDir, "etc/ok")) {
		t.Fatal("file /etc/ok non creato dopo conferma 's'")
	}
}

func TestLoadRecipeFromHTTPServer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("loopback socket non disponibile nel sandbox: %v", err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/yaml")
		_, _ = w.Write([]byte("version: 1\nname: remote-http\ndescription: Loaded over HTTP\npackages:\n  - curl\n"))
	}))
	srv.Listener = ln
	srv.Start()
	defer srv.Close()

	rec, err := LoadRecipe(srv.URL + "/remote-http.yaml")
	if err != nil {
		t.Fatalf("LoadRecipe(HTTP) fallita: %v", err)
	}
	if rec.Name != "remote-http" || len(rec.Packages.Install) != 1 || rec.Packages.Install[0] != "curl" {
		t.Fatalf("ricetta HTTP inattesa: %+v", rec)
	}
}

func fileExistsForTest(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func TestChefBashCompletionScriptExecution(t *testing.T) {
	bashBin, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash non presente nel PATH")
	}

	tmpDir := t.TempDir()
	scriptPath := filepath.Join(tmpDir, "chef.bash")
	if err := os.WriteFile(scriptPath, []byte(BashCompletionScript()), 0644); err != nil {
		t.Fatal(err)
	}

	// Crea uno stub eseguibile `chef` per testare il completamento dinamico `chef list --names`
	fakeChef := filepath.Join(tmpDir, "chef")
	stubScript := "#!/bin/sh\nif [ \"$1\" = \"list\" ] && [ \"$2\" = \"--names\" ]; then\n  printf 'costumes/colibri\\ndevelopment/devel\\n'\nfi\n"
	if err := os.WriteFile(fakeChef, []byte(stubScript), 0755); err != nil {
		t.Fatal(err)
	}

	localYAML := filepath.Join(tmpDir, "custom-recipe.yaml")
	if err := os.WriteFile(localYAML, []byte("version: 1\nname: custom\n"), 0644); err != nil {
		t.Fatal(err)
	}

	runComplete := func(words ...string) string {
		t.Helper()
		var quoted []string
		for _, w := range words {
			quoted = append(quoted, "'"+strings.ReplaceAll(w, "'", "'\\''")+"'")
		}
		cword := len(words) - 1
		snippet := "shopt -u extglob; source '" + scriptPath + "'; " +
			"COMP_WORDS=(" + strings.Join(quoted, " ") + "); " +
			"COMP_CWORD=" + itoaChefTest(cword) + "; " +
			"_chef_completions; printf '%s\\n' \"${COMPREPLY[@]}\""
		cmd := exec.Command(bashBin, "--noprofile", "--norc", "-c", snippet)
		cmd.Env = append(os.Environ(), "PATH="+tmpDir+":"+os.Getenv("PATH"))
		out, runErr := cmd.CombinedOutput()
		if runErr != nil {
			t.Fatalf("esecuzione bash completion chef fallita su %v: %v\n%s", words, runErr, string(out))
		}
		return string(out)
	}

	// 1. Comandi top-level
	topOut := runComplete("chef", "")
	for _, must := range []string{"completion", "cook", "get", "help", "list", "show", "version"} {
		if !strings.Contains(topOut, must) {
			t.Errorf("top-level chef completion manca di %q, got:\n%s", must, topOut)
		}
	}

	// 2. Completion per le completion (`chef completion ...`)
	compShells := runComplete("chef", "completion", "")
	for _, sh := range []string{"bash", "zsh", "fish"} {
		if !strings.Contains(compShells, sh) {
			t.Errorf("chef completion non propone %q, got:\n%s", sh, compShells)
		}
	}
	compFlags := runComplete("chef", "completion", "--")
	for _, fl := range []string{"--install", "--root", "--help"} {
		if !strings.Contains(compFlags, fl) {
			t.Errorf("chef completion -- non propone %q, got:\n%s", fl, compFlags)
		}
	}
	compAfterInstall := runComplete("chef", "completion", "--install", "--root", "/tmp", "")
	for _, sh := range []string{"bash", "zsh", "fish"} {
		if !strings.Contains(compAfterInstall, sh) {
			t.Errorf("chef completion --install --root /tmp non propone %q, got:\n%s", sh, compAfterInstall)
		}
	}
	compAfterShell := runComplete("chef", "completion", "bash", "")
	if !strings.Contains(compAfterShell, "--install") || strings.Contains(compAfterShell, "zsh") {
		t.Errorf("chef completion bash '' dovrebbe proporre i flag e non altre shell, got:\n%s", compAfterShell)
	}

	// 3. Flag e ricette dinamiche / file .yaml su cook e show
	cookFlags := runComplete("chef", "cook", "--")
	for _, fl := range []string{"--dry-run", "--yes", "--root", "--dir", "--var"} {
		if !strings.Contains(cookFlags, fl) {
			t.Errorf("chef cook -- manca di %q, got:\n%s", fl, cookFlags)
		}
	}
	if got := runComplete("chef", "cook", "costumes/"); !strings.Contains(got, "costumes/colibri") {
		t.Errorf("chef cook non completa dinamicamente costumes/colibri: %q", got)
	}
	if got := runComplete("chef", "show", filepath.Join(tmpDir, "custom-")); !strings.Contains(got, localYAML) {
		t.Errorf("chef show non completa il file YAML locale %s: %q", localYAML, got)
	}
}

func TestWriteAndInstallChefCompletions(t *testing.T) {
	rootDir := t.TempDir()
	var out bytes.Buffer
	if err := InstallSystemCompletions("", rootDir, &out); err != nil {
		t.Fatalf("InstallSystemCompletions fallita: %v", err)
	}
	for _, rel := range []string{
		"usr/share/bash-completion/completions/chef",
		"usr/share/zsh/vendor-completions/_chef",
		"usr/share/fish/vendor_completions.d/chef.fish",
	} {
		if !fileExistsForTest(filepath.Join(rootDir, rel)) {
			t.Errorf("file completion mancante: %s", rel)
		}
	}

	if err := InstallSystemCompletions("powershell", rootDir, &out); err == nil {
		t.Fatal("atteso errore per shell non supportata")
	}
}

func itoaChefTest(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}
