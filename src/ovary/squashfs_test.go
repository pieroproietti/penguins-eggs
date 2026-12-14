package ovary

import (
	"reflect"
	"slices"
	"testing"
)

func TestBuildSquashfsMountpointsArgs(t *testing.T) {
	if _, err := BuildSquashfsMountpointsArgs("", "/tmp/filesystem.squashfs"); err == nil {
		t.Fatal("expected error for missing emptyDir")
	}
	if _, err := BuildSquashfsMountpointsArgs("/tmp/eggs-mountpoints-123", ""); err == nil {
		t.Fatal("expected error for missing destFile")
	}

	got, err := BuildSquashfsMountpointsArgs("/tmp/eggs-mountpoints-123", "/home/eggs/isodir/live/filesystem.squashfs")
	if err != nil {
		t.Fatalf("BuildSquashfsMountpointsArgs failed: %v", err)
	}

	want := []string{
		"/tmp/eggs-mountpoints-123",
		"/home/eggs/isodir/live/filesystem.squashfs",
		"-no-xattrs",
		"-p", "dev d 0755 root root",
		"-p", "proc d 0555 root root",
		"-p", "run d 0755 root root",
		"-p", "sys d 0555 root root",
		"-p", "tmp d 1777 root root",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("BuildSquashfsMountpointsArgs =\n  %#v\nwant:\n  %#v", got, want)
	}

	for _, forbidden := range []string{"-noappend", "-ef", "-comp"} {
		if slices.Contains(got, forbidden) {
			t.Errorf("second-pass mountpoints args must not contain %q: %v", forbidden, got)
		}
	}
}

func TestBuildSquashfsArgsKeepsOnlyMntAndMediaPseudoDirs(t *testing.T) {
	got, err := BuildSquashfsArgs(SquashfsOptions{
		LiveRoot:     "/home/eggs/liveroot",
		DestFile:     "/home/eggs/isodir/live/filesystem.squashfs",
		Algorithm:    "zstd",
		Level:        3,
		ExcludesFile: "/home/eggs/excludes.list",
	}, 4, "amd64")
	if err != nil {
		t.Fatalf("BuildSquashfsArgs failed: %v", err)
	}

	var pseudoEntries []string
	for i := 0; i < len(got)-1; i++ {
		if got[i] == "-p" {
			pseudoEntries = append(pseudoEntries, got[i+1])
		}
	}

	wantPseudo := []string{
		"mnt d 0755 root root",
		"media d 0755 root root",
	}
	if !reflect.DeepEqual(pseudoEntries, wantPseudo) {
		t.Fatalf("first-pass pseudo entries = %#v, want %#v", pseudoEntries, wantPseudo)
	}
}
