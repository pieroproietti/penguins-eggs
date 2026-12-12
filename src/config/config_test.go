package config

import (
	"path/filepath"
	"testing"
)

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
		t.Fatalf("SaveTo fallita: %v", err)
	}

	got, err := LoadFrom(path, true)
	if err != nil {
		t.Fatalf("LoadFrom fallita: %v", err)
	}

	if got != in {
		t.Errorf("round-trip non identico:\ngot:  %+v\nwant: %+v", got, in)
	}
}
