package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"penguins-eggs/src/chef"
)

func TestChefCLIVersionAndHelp(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := dispatch(nil, strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("dispatch(nil) = %d, atteso 0", code)
	}
	out.Reset()
	if code := dispatch([]string{"version"}, strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("dispatch(version) = %d, atteso 0", code)
	}
	if !strings.Contains(out.String(), "penguins-chef (chef)") {
		t.Fatalf("output version inatteso: %q", out.String())
	}

	for _, sub := range []string{"completion", "list", "show", "cook", "get"} {
		out.Reset()
		errOut.Reset()
		if code := dispatch([]string{"help", sub}, strings.NewReader(""), &out, &errOut); code != 0 {
			t.Fatalf("dispatch(help %s) = %d, atteso 0", sub, code)
		}
	}

	for _, sh := range []string{"", "bash", "zsh", "fish"} {
		out.Reset()
		errOut.Reset()
		args := []string{"completion"}
		if sh != "" {
			args = append(args, sh)
		}
		if code := dispatch(args, strings.NewReader(""), &out, &errOut); code != 0 {
			t.Fatalf("dispatch(%v) = %d, atteso 0 (%s)", args, code, errOut.String())
		}
		if !strings.Contains(out.String(), "chef") {
			t.Fatalf("script completion vuoto o privo di riferimenti a chef per %q", sh)
		}
	}

	tmpRoot := t.TempDir()
	out.Reset()
	errOut.Reset()
	if code := dispatch([]string{"completion", "--install", "--root", tmpRoot}, strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("dispatch(completion --install --root) = %d, atteso 0 (%s)", code, errOut.String())
	}
	for _, rel := range []string{
		"usr/share/bash-completion/completions/chef",
		"usr/share/zsh/vendor-completions/_chef",
		"usr/share/fish/vendor_completions.d/chef.fish",
	} {
		if _, err := os.Stat(filepath.Join(tmpRoot, rel)); err != nil {
			t.Fatalf("file completion non installato (%s): %v", rel, err)
		}
	}

	out.Reset()
	errOut.Reset()
	if code := dispatch([]string{"completion", "csh"}, strings.NewReader(""), &out, &errOut); code != 2 {
		t.Fatalf("dispatch(completion csh) = %d, atteso 2", code)
	}

	out.Reset()
	errOut.Reset()
	if code := dispatch([]string{"unknown-cmd"}, strings.NewReader(""), &out, &errOut); code != 2 {
		t.Fatalf("dispatch(unknown-cmd) = %d, atteso 2", code)
	}
}

func TestChefCLIListShowJSONAndCookRoot(t *testing.T) {
	emptyDir := t.TempDir()
	var out, errOut bytes.Buffer

	// 1. `chef list --json` su dispensa vuota deve restituire `[]` valido (non null)
	if code := dispatch([]string{"list", "--json", "--dir", emptyDir}, strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("chef list --json (vuoto) fallito con %d: %s", code, errOut.String())
	}
	if strings.TrimSpace(out.String()) != "[]" {
		t.Fatalf("chef list --json su dispensa vuota = %q, atteso []", strings.TrimSpace(out.String()))
	}

	// 2. Popola dispensa con una ricetta completa
	pantry := t.TempDir()
	devDir := filepath.Join(pantry, "development")
	if err := os.MkdirAll(devDir, 0755); err != nil {
		t.Fatal(err)
	}
	recipeYAML := `version: 1
name: devel
category: development
description: Go and system build toolchain
variables:
  PROFILE_NAME: "colibri-dev"
packages:
  common: [git, make]
  apt: [build-essential]
files:
  - path: /etc/chef-profile
    mode: "0644"
    content: "profile=${PROFILE_NAME}\n"
services:
  - ssh
`
	if err := os.WriteFile(filepath.Join(devDir, "devel.yaml"), []byte(recipeYAML), 0644); err != nil {
		t.Fatal(err)
	}

	// 3. `chef list --json` con ricetta presente
	out.Reset()
	errOut.Reset()
	if code := dispatch([]string{"list", "--dir", pantry, "--json"}, strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("chef list --json fallito: %d (%s)", code, errOut.String())
	}
	var listJSON []chef.RecipeInfo
	if err := json.Unmarshal(out.Bytes(), &listJSON); err != nil {
		t.Fatalf("JSON non valido da chef list --json: %v\n%s", err, out.String())
	}
	if len(listJSON) != 1 || listJSON[0].ID != "development/devel" || listJSON[0].Category != "development" {
		t.Fatalf("risultato chef list --json inatteso: %+v", listJSON)
	}

	// 3b. `chef list --names` restituisce gli ID puri uno per riga (usato dalle shell completions)
	out.Reset()
	errOut.Reset()
	if code := dispatch([]string{"list", "--names", "--dir", pantry}, strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("chef list --names fallito: %d (%s)", code, errOut.String())
	}
	if strings.TrimSpace(out.String()) != "development/devel" {
		t.Fatalf("chef list --names = %q, atteso %q", strings.TrimSpace(out.String()), "development/devel")
	}

	// 4. `chef show <ricetta> --json` (con flag dopo l'argomento posizionale)
	out.Reset()
	errOut.Reset()
	if code := dispatch([]string{"show", "development/devel", "--json", "--dir", pantry}, strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("chef show --json fallito: %d (%s)", code, errOut.String())
	}
	var showJSON RecipeShowJSON
	if err := json.Unmarshal(out.Bytes(), &showJSON); err != nil {
		t.Fatalf("JSON non valido da chef show --json: %v\n%s", err, out.String())
	}
	if showJSON.Name != "devel" || showJSON.Variables["PROFILE_NAME"] != "colibri-dev" || len(showJSON.Steps) != 4 {
		t.Fatalf("risultato chef show --json inatteso: %+v", showJSON)
	}

	// 5. `chef cook <ricetta> --dry-run --root <target>` e poi esecuzione reale idempotente di una ricetta file-only
	targetRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(targetRoot, "etc"), 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(targetRoot, "etc/os-release"), []byte("ID=debian\n"), 0644)

	fileOnlyRecipe := filepath.Join(pantry, "banner.yaml")
	fileOnlyYAML := `version: 1
name: banner
description: Write chef banner in target root
variables:
  MSG: "default-msg"
files:
  - path: /etc/chef-banner
    mode: "0644"
    content: "${MSG}\n"
`
	if err := os.WriteFile(fileOnlyRecipe, []byte(fileOnlyYAML), 0644); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	errOut.Reset()
	if code := dispatch([]string{"cook", "banner", "--dry-run", "--root", targetRoot, "--dir", pantry}, strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("chef cook --dry-run fallito: %d (%s)", code, errOut.String())
	}
	if _, err := os.Stat(filepath.Join(targetRoot, "etc/chef-banner")); err == nil {
		t.Fatal("dry-run non doveva creare /etc/chef-banner")
	}

	out.Reset()
	errOut.Reset()
	if code := dispatch([]string{"cook", "banner", "--yes", "--root", targetRoot, "--dir", pantry, "--var", "MSG=standalone-chef"}, strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("chef cook --yes --root fallito: %d (%s)", code, errOut.String())
	}
	raw, err := os.ReadFile(filepath.Join(targetRoot, "etc/chef-banner"))
	if err != nil || string(raw) != "standalone-chef\n" {
		t.Fatalf("/etc/chef-banner = %q (err=%v), atteso %q", string(raw), err, "standalone-chef\n")
	}
}
