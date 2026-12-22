package chef

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"

	"penguins-eggs/src/sys"
)

// GetChefRoot returns ~/.chef for the "real" user behind this elevated process.
//
// Priority order when running as root:
// 1. CHEF_USER / CHEF_USER_HOME -- forwarded across sudo/doas/pkexec/su via `env`.
// 2. SUDO_USER                  -- set by sudo.
// 3. DOAS_USER                  -- set by OpenDoas.
// 4. PKEXEC_UID                 -- numeric UID set by polkit pkexec.
// 5. logname                    -- kernel audit loginuid (survives `su`).
// 6. firstHumanUser             -- scan /etc/passwd for first UID 1000-59999 with a login shell.
// 7. os.UserHomeDir()           -- process HOME when unprivileged.
func GetChefRoot() (string, error) {
	_, homeDir := resolveRealChefUser()
	if homeDir == "" {
		return "", fmt.Errorf("unable to determine home directory for chef catalog")
	}
	return filepath.Join(homeDir, ".chef"), nil
}

func resolveRealChefUser() (username string, homeDir string) {
	id, ok := sys.ResolveRealUser(sys.RealUserOptions{
		ExtraUserEnvKeys: []string{"CHEF_USER"},
		ExtraHomeEnvKeys: []string{"CHEF_USER_HOME"},
		AllowLogname:     true,
		AllowPasswdScan:  true,
	})
	if ok {
		return id.Username, id.HomeDir
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return "root", home
	}
	return "", ""
}

func resolveRealChefUserWith(
	euid int,
	getenv func(string) string,
	lookupUser func(string) (*user.User, error),
	lookupUID func(string) (*user.User, error),
	lognameFn func() string,
	firstHumanFn func() *user.User,
	userHomeFn func() (string, error),
) (username string, homeDir string) {
	id, ok := sys.ResolveRealUserWith(
		sys.RealUserOptions{
			ExtraUserEnvKeys: []string{"CHEF_USER"},
			ExtraHomeEnvKeys: []string{"CHEF_USER_HOME"},
			AllowLogname:     true,
			AllowPasswdScan:  true,
		},
		euid,
		getenv,
		lookupUser,
		lookupUID,
		user.Current,
		lognameFn,
		firstHumanFn,
		userHomeFn,
	)
	if ok {
		return id.Username, id.HomeDir
	}
	if euid == 0 && userHomeFn != nil {
		if home, err := userHomeFn(); err == nil && home != "" {
			return "root", home
		}
	}
	return "", ""
}

// getGitOrigin extracts the remote origin URL from a directory containing a .git repository.
func getGitOrigin(dir string) string {
	if dir == "" {
		return ""
	}
	gitDir := filepath.Join(dir, ".git")
	if _, err := os.Stat(gitDir); err != nil {
		return ""
	}

	// Try using git command first
	out, err := exec.Command("git", "-c", "safe.directory="+dir, "-C", dir, "config", "--get", "remote.origin.url").Output()
	if err == nil {
		url := strings.TrimSpace(string(out))
		if url != "" {
			return url
		}
	}

	// Fallback to parsing .git/config directly
	configFile := filepath.Join(gitDir, "config")
	data, err := os.ReadFile(configFile)
	if err != nil {
		return ""
	}

	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	inOriginSection := false
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			inOriginSection = strings.EqualFold(line, `[remote "origin"]`)
			continue
		}
		if inOriginSection && strings.HasPrefix(line, "url") {
			parts := strings.SplitN(line, "=", 2)
			if len(parts) == 2 {
				return strings.TrimSpace(parts[1])
			}
		}
	}

	return ""
}

// normalizeGitURL normalizes a Git URL for comparison.
func normalizeGitURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if idx := strings.Index(raw, "#"); idx != -1 {
		raw = raw[:idx]
	}
	raw = strings.TrimSuffix(raw, "/")
	raw = strings.TrimSuffix(raw, ".git")

	for _, scheme := range []string{"https://", "http://", "ssh://", "git://"} {
		if strings.HasPrefix(strings.ToLower(raw), scheme) {
			raw = raw[len(scheme):]
			break
		}
	}
	if strings.HasPrefix(raw, "git@") {
		raw = raw[4:]
		raw = strings.Replace(raw, ":", "/", 1)
	}
	if idx := strings.Index(raw, "@"); idx != -1 {
		raw = raw[idx+1:]
	}
	raw = strings.TrimSuffix(raw, "/")
	return strings.ToLower(raw)
}
