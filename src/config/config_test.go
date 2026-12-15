package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadFromWithCompressionFallback(t *testing.T) {
	missingPath := filepath.Join(t.TempDir(), "nonexistent.yaml")
	gotMissing, err := LoadFromWithCompression(missingPath, false, "xz")
	if err == nil {
		t.Fatal("expected error when custom.yaml does not exist")
	}
	if gotMissing.CompressionAlgo != "xz" {
		t.Fatalf("expected fallback CompressionAlgo=xz when custom.yaml is absent, got %q", gotMissing.CompressionAlgo)
	}

	partialPath := filepath.Join(t.TempDir(), "partial.yaml")
	if err := os.WriteFile(partialPath, []byte("remaster:\n  user: artisan\n"), 0644); err != nil {
		t.Fatal(err)
	}
	gotPartial, err := LoadFromWithCompression(partialPath, false, "xz")
	if err != nil {
		t.Fatalf("LoadFromWithCompression(partial) failed: %v", err)
	}
	if gotPartial.CompressionAlgo != "xz" || gotPartial.User != "artisan" {
		t.Fatalf("expected partial YAML to retain fallback xz and user artisan, got %+v", gotPartial)
	}

	explicitPath := filepath.Join(t.TempDir(), "explicit.yaml")
	if err := os.WriteFile(explicitPath, []byte("remaster:\n  compression:\n    algorithm: gzip\n"), 0644); err != nil {
		t.Fatal(err)
	}
	gotExplicit, err := LoadFromWithCompression(explicitPath, false, "xz")
	if err != nil {
		t.Fatalf("LoadFromWithCompression(explicit) failed: %v", err)
	}
	if gotExplicit.CompressionAlgo != "gzip" {
		t.Fatalf("expected explicit algorithm=gzip to override fallback, got %q", gotExplicit.CompressionAlgo)
	}
}

func TestSaveAndLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "custom.yaml")
	in := Settings{
		WorkDir:          "/srv/eggs",
		TargetDir:        "/mnt/nas",
		User:             "visitor",
		Password:         "secret#123",
		CompressionAlgo:  "xz",
		CompressionLevel: 6,
		ISOPrefix:        "colibri",
		Installer:        "krill",
		RamMode:          false,
		Anonymous:        true,
	}

	if err := SaveTo(path, in); err != nil {
		t.Fatalf("SaveTo failed: %v", err)
	}

	got, err := LoadFrom(path, true)
	if err != nil {
		t.Fatalf("LoadFrom failed: %v", err)
	}

	if got != in {
		t.Errorf("round-trip mismatch:\ngot:  %+v\nwant: %+v", got, in)
	}
}
