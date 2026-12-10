package tools

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"penguins-eggs/src/drivers"
)

const (
	eggsRepoBaseURL  = "https://penguins-eggs.net/repos"
	eggsRepoKeyURL   = "https://penguins-eggs.net/repos/KEY.asc"
	eggsRepoKeyOwner = "piero.proietti@gmail.com"
	eggsArchKeyID    = "F6773EA7D2F309BA3E5DE08A45B10F271525403F"

	aptKeyringPath = "/usr/share/keyrings/penguins-repos.gpg"
	aptListPath    = "/etc/apt/sources.list.d/penguins-repos.list"
	aptSourcesPath = "/etc/apt/sources.list.d/penguins-repos.sources"

	pacmanConfPath = "/etc/pacman.conf"
	fedoraRepoPath = "/etc/yum.repos.d/penguins-eggs.repo"
	suseRepoPath   = "/etc/zypp/repos.d/penguins-eggs.repo"
	alpineRepoPath = "/etc/apk/repositories"
)

// ConfigureRepo aggiunge ("add") o rimuove ("rm"/"remove") il repository ufficiale penguins-eggs.net
// per il package manager nativo della distribuzione corrente.
func ConfigureRepo(action string, out io.Writer) error {
	act := strings.ToLower(strings.TrimSpace(action))
	if act != "add" && act != "rm" && act != "remove" {
		return fmt.Errorf("azione non valida %q: usa 'add' oppure 'rm'", action)
	}
	if os.Geteuid() != 0 {
		return fmt.Errorf("tools repo richiede privilegi di root (esegui con sudo)")
	}

	osID := readOSReleaseField("/", "ID")

	if pm, err := drivers.DetectPackageManager("/", drivers.DefaultPackageManagers()); err == nil {
		switch pm.Name() {
		case "apt":
			if act == "add" {
				return addDebianRepo(out)
			}
			return removeDebianRepo(out)

		case "pacman":
			isManjaro := osID == "manjaro"
			if act == "add" {
				return addArchRepo(isManjaro, out)
			}
			return removeArchRepo(isManjaro, out)

		case "dnf":
			isEL := osID != "fedora"
			if act == "add" {
				return addFedoraRepo(isEL, out)
			}
			return removeRpmRepo(false, out)

		case "zypper":
			if act == "add" {
				return addSuseRepo(out)
			}
			return removeRpmRepo(true, out)
		}
	}

	if _, err := os.Stat("/sbin/apk"); err == nil {
		if act == "add" {
			return addAlpineRepo(out)
		}
		return removeAlpineRepo(out)
	}

	return fmt.Errorf("distribuzione %q non supportata da 'eggs tools repo'", osID)
}

func fetchURLBytes(url string) ([]byte, error) {
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d da %s", resp.StatusCode, url)
	}
	return io.ReadAll(resp.Body)
}

func addDebianRepo(out io.Writer) error {
	fmt.Fprintln(out, "==> Configurazione repository penguins-eggs per Debian/Ubuntu...")
	keyRaw, err := fetchURLBytes(eggsRepoKeyURL)
	if err != nil {
		return fmt.Errorf("download chiave GPG fallito: %w", err)
	}

	_ = os.Remove(aptKeyringPath)
	gpgCmd := exec.Command("gpg", "--dearmor", "-o", aptKeyringPath)
	gpgCmd.Stdin = strings.NewReader(string(keyRaw))
	if gpgOut, gErr := gpgCmd.CombinedOutput(); gErr != nil {
		return fmt.Errorf("gpg --dearmor fallito: %w (%s)", gErr, strings.TrimSpace(string(gpgOut)))
	}
	_ = os.Chmod(aptKeyringPath, 0644)

	deb822 := fileExistsRegular("/etc/apt/sources.list.d/debian.sources") ||
		fileExistsRegular("/etc/apt/sources.list.d/ubuntu.sources")
	if deb822 {
		content := fmt.Sprintf("Types: deb\nURIs: %s/deb\nSuites: stable\nComponents: main\nSigned-By: %s\n", eggsRepoBaseURL, aptKeyringPath)
		if err := os.WriteFile(aptSourcesPath, []byte(content), 0644); err != nil {
			return err
		}
	} else {
		content := fmt.Sprintf("deb [signed-by=%s] %s/deb stable main\n", aptKeyringPath, eggsRepoBaseURL)
		if err := os.WriteFile(aptListPath, []byte(content), 0644); err != nil {
			return err
		}
	}

	fmt.Fprintln(out, "==> Repository aggiunto con successo. Esegui 'sudo apt update'.")
	return nil
}

func removeDebianRepo(out io.Writer) error {
	_ = os.Remove(aptKeyringPath)
	_ = os.Remove(aptListPath)
	_ = os.Remove(aptSourcesPath)
	fmt.Fprintln(out, "==> Repository penguins-eggs rimosso. Esegui 'sudo apt update'.")
	return nil
}

func addArchRepo(isManjaro bool, out io.Writer) error {
	distroName := "Arch"
	serverURL := eggsRepoBaseURL + "/arch"
	if isManjaro {
		distroName = "Manjaro"
		serverURL = eggsRepoBaseURL + "/manjaro"
	}
	fmt.Fprintf(out, "==> Configurazione repository penguins-eggs per %s...\n", distroName)

	raw, _ := os.ReadFile(pacmanConfPath)
	if strings.Contains(string(raw), "[penguins-eggs]") {
		fmt.Fprintf(out, "==> Il repository [penguins-eggs] è già presente in %s.\n", pacmanConfPath)
		return nil
	}

	_ = exec.Command("pacman-key", "--recv-key", eggsArchKeyID, "--keyserver", "keyserver.ubuntu.com").Run()
	_ = exec.Command("pacman-key", "--lsign-key", eggsArchKeyID).Run()

	block := fmt.Sprintf("\n# penguins-repos\n[penguins-eggs]\nSigLevel = Optional TrustAll\nServer = %s\n", serverURL)
	f, err := os.OpenFile(pacmanConfPath, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.WriteString(block); err != nil {
		return err
	}

	fmt.Fprintln(out, "==> Repository aggiunto con successo. Esegui 'sudo pacman -Syyu'.")
	return nil
}

func removeArchRepo(isManjaro bool, out io.Writer) error {
	serverURL := eggsRepoBaseURL + "/arch"
	if isManjaro {
		serverURL = eggsRepoBaseURL + "/manjaro"
	}
	raw, err := os.ReadFile(pacmanConfPath)
	if err != nil {
		return err
	}
	text := string(raw)
	for _, blk := range []string{
		fmt.Sprintf("\n# penguins-repos\n[penguins-eggs]\nSigLevel = Optional TrustAll\nServer = %s\n", serverURL),
		fmt.Sprintf("# penguins-repos\n[penguins-eggs]\nSigLevel = Optional TrustAll\nServer = %s\n", serverURL),
	} {
		text = strings.ReplaceAll(text, blk, "")
	}
	if err := os.WriteFile(pacmanConfPath, []byte(strings.TrimSpace(text)+"\n"), 0644); err != nil {
		return err
	}
	fmt.Fprintf(out, "==> Repository rimosso da %s.\n", pacmanConfPath)
	return nil
}

func addFedoraRepo(isEL bool, out io.Writer) error {
	repoURL := "https://penguins-eggs.net/repos/rpm/fedora/42"
	if isEL {
		repoURL = "https://penguins-eggs.net/repos/rpm/el9"
	}
	content := fmt.Sprintf("[penguins-eggs]\nname=penguins-eggs.net repos\nbaseurl=%s\nenabled=1\ngpgcheck=1\ngpgkey=%s\n", repoURL, eggsRepoKeyURL)
	if err := os.WriteFile(fedoraRepoPath, []byte(content), 0644); err != nil {
		return err
	}
	_ = exec.Command("rpm", "--import", eggsRepoKeyURL).Run()
	_ = exec.Command("dnf", "clean", "metadata").Run()
	fmt.Fprintln(out, "==> Repository RPM aggiunto. Esegui 'sudo dnf check-update'.")
	return nil
}

func addSuseRepo(out io.Writer) error {
	content := fmt.Sprintf("[penguins-eggs]\nname=penguins-eggs.net repos\nbaseurl=https://penguins-eggs.net/repos/rpm/opensuse/leap\nenabled=1\ngpgcheck=1\nrepo_gpgcheck=0\ngpgkey=%s\nautorefresh=1\n", eggsRepoKeyURL)
	if err := os.WriteFile(suseRepoPath, []byte(content), 0644); err != nil {
		return err
	}
	_ = exec.Command("rpm", "--import", eggsRepoKeyURL).Run()
	fmt.Fprintln(out, "==> Repository openSUSE aggiunto. Esegui 'sudo zypper refresh'.")
	return nil
}

func removeRpmRepo(isSuse bool, out io.Writer) error {
	target := fedoraRepoPath
	if isSuse {
		target = suseRepoPath
	}
	_ = os.Remove(target)

	if qOut, err := exec.Command("rpm", "-q", "gpg-pubkey", "--qf", "%{name}-%{version}-%{release} %{summary}\n").Output(); err == nil {
		for _, ln := range strings.Split(string(qOut), "\n") {
			if strings.Contains(ln, eggsRepoKeyOwner) {
				fields := strings.Fields(ln)
				if len(fields) > 0 {
					_ = exec.Command("rpm", "-e", fields[0]).Run()
				}
			}
		}
	}
	fmt.Fprintln(out, "==> Repository RPM rimosso.")
	return nil
}

func addAlpineRepo(out io.Writer) error {
	line := eggsRepoBaseURL + "/alpine"
	raw, _ := os.ReadFile(alpineRepoPath)
	if strings.Contains(string(raw), line) {
		fmt.Fprintln(out, "==> Repository Alpine già presente.")
		return nil
	}
	f, err := os.OpenFile(alpineRepoPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString("\n" + line + "\n")
	if err == nil {
		fmt.Fprintln(out, "==> Repository Alpine aggiunto. Esegui 'apk update'.")
	}
	return err
}

func removeAlpineRepo(out io.Writer) error {
	raw, err := os.ReadFile(alpineRepoPath)
	if err != nil {
		return err
	}
	var kept []string
	for _, ln := range strings.Split(string(raw), "\n") {
		if !strings.Contains(ln, eggsRepoBaseURL+"/alpine") {
			kept = append(kept, ln)
		}
	}
	if err := os.WriteFile(alpineRepoPath, []byte(strings.Join(kept, "\n")), 0644); err != nil {
		return err
	}
	fmt.Fprintln(out, "==> Repository Alpine rimosso.")
	return nil
}

func readOSReleaseField(rootDir, key string) string {
	raw, err := os.ReadFile(rootDir + "/etc/os-release")
	if err != nil {
		return ""
	}
	prefix := key + "="
	for _, ln := range strings.Split(string(raw), "\n") {
		ln = strings.TrimSpace(ln)
		if strings.HasPrefix(ln, prefix) {
			return strings.ToLower(strings.Trim(strings.TrimPrefix(ln, prefix), "\"'"))
		}
	}
	return ""
}

func fileExistsRegular(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}
