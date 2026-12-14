package sys

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadOSReleaseFallbackAndParsing(t *testing.T) {
	root := t.TempDir()
	usrLib := filepath.Join(root, "usr", "lib")
	if err := os.MkdirAll(usrLib, 0755); err != nil {
		t.Fatal(err)
	}

	content := `# Comment line
NAME="openSUSE Tumbleweed"
PRETTY_NAME="openSUSE Tumbleweed (20261212)"
ID="opensuse-tumbleweed"
ID_LIKE="opensuse suse"
VERSION_ID="20261212"
HOME_URL="https://www.opensuse.org/"
`
	if err := os.WriteFile(filepath.Join(usrLib, "os-release"), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	rel := ReadOSRelease(root)
	if rel.Empty() {
		t.Fatal("ReadOSRelease should have read the usr/lib/os-release fallback")
	}
	if rel.ID != "opensuse-tumbleweed" {
		t.Fatalf("ID = %q, want opensuse-tumbleweed", rel.ID)
	}
	if got := rel.DisplayName("Linux"); got != "openSUSE Tumbleweed (20261212)" {
		t.Fatalf("DisplayName = %q", got)
	}
	if !rel.HasToken("suse") || !rel.HasToken("OPENSUSE") || rel.HasToken("debian") {
		t.Fatalf("unexpected HasToken for IDLike=%v", rel.IDLike)
	}
	if fam := rel.DistroFamily(); fam != "opensuse" {
		t.Fatalf("DistroFamily = %q, want opensuse", fam)
	}
	if got := rel.CodenameOrVersion(); got != "20261212" {
		t.Fatalf("CodenameOrVersion = %q, want 20261212", got)
	}

	// /etc/os-release takes precedence over /usr/lib/os-release
	etcDir := filepath.Join(root, "etc")
	if err := os.MkdirAll(etcDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(etcDir, "os-release"), []byte("ID=debian\nVERSION_CODENAME=trixie\nNAME='Debian GNU/Linux'\n"), 0644); err != nil {
		t.Fatal(err)
	}

	relEtc := ReadOSRelease(root)
	if relEtc.ID != "debian" || relEtc.CodenameOrVersion() != "trixie" || relEtc.DisplayName("Linux") != "Debian GNU/Linux" {
		t.Fatalf("/etc/os-release precedence failed: %+v", relEtc)
	}
}

func TestParseOSReleaseEscapesAndLikeIDFallback(t *testing.T) {
	rel := ParseOSRelease(strings.NewReader("ID=CustomOS\nLIKE_ID=\"Arch\"\nPRETTY_NAME=\"Custom \\\"OS\\\"\"\n"))
	if rel.ID != "customos" {
		t.Fatalf("ID = %q, want customos", rel.ID)
	}
	if !rel.HasToken("arch") || rel.DistroFamily() != "arch" {
		t.Fatalf("LIKE_ID fallback failed: %+v", rel)
	}
	if rel.PrettyName != `Custom "OS"` {
		t.Fatalf("unescape PRETTY_NAME = %q", rel.PrettyName)
	}
}
