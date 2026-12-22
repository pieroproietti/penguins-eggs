package chef

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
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
	return resolveRealChefUserWith(
		os.Geteuid(),
		os.Getenv,
		user.Lookup,
		user.LookupId,
		func() string {
			if out, err := exec.Command("logname").Output(); err == nil {
				return strings.TrimSpace(string(out))
			}
			return ""
		},
		firstHumanUser,
		os.UserHomeDir,
	)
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
	if euid == 0 {
		if chefUser := strings.TrimSpace(getenv("CHEF_USER")); chefUser != "" && chefUser != "root" {
			if u, err := lookupUser(chefUser); err == nil && u != nil && u.HomeDir != "" {
				return u.Username, u.HomeDir
			}
			if explicitHome := strings.TrimSpace(getenv("CHEF_USER_HOME")); explicitHome != "" && filepath.IsAbs(explicitHome) && filepath.Clean(explicitHome) != "/root" {
				return chefUser, filepath.Clean(explicitHome)
			}
		} else if explicitHome := strings.TrimSpace(getenv("CHEF_USER_HOME")); explicitHome != "" && filepath.IsAbs(explicitHome) && filepath.Clean(explicitHome) != "/root" {
			return "", filepath.Clean(explicitHome)
		}

		for _, envKey := range []string{"SUDO_USER", "DOAS_USER"} {
			if cand := strings.TrimSpace(getenv(envKey)); cand != "" && cand != "root" {
				if u, err := lookupUser(cand); err == nil && u != nil && u.HomeDir != "" {
					return u.Username, u.HomeDir
				}
			}
		}

		if pkUID := strings.TrimSpace(getenv("PKEXEC_UID")); pkUID != "" && pkUID != "0" {
			if u, err := lookupUID(pkUID); err == nil && u != nil && u.Username != "root" && u.HomeDir != "" {
				return u.Username, u.HomeDir
			}
		}

		if login := strings.TrimSpace(lognameFn()); login != "" && login != "root" {
			if u, err := lookupUser(login); err == nil && u != nil && u.HomeDir != "" {
				return u.Username, u.HomeDir
			}
		}

		if u := firstHumanFn(); u != nil && u.HomeDir != "" {
			return u.Username, u.HomeDir
		}
	}

	if home, err := userHomeFn(); err == nil && home != "" {
		if cur, uErr := user.Current(); uErr == nil && cur != nil {
			username = cur.Username
		}
		return username, home
	}
	if u := firstHumanFn(); u != nil && u.HomeDir != "" {
		return u.Username, u.HomeDir
	}
	return "", ""
}

// firstHumanUser scans /etc/passwd for the first real (non-system) user:
// UID between 1000 and 59999 with a valid login shell.
func firstHumanUser() *user.User {
	f, err := os.Open("/etc/passwd")
	if err != nil {
		return nil
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Split(scanner.Text(), ":")
		if len(fields) < 7 {
			continue
		}
		uid, err := strconv.Atoi(fields[2])
		if err != nil || uid < 1000 || uid >= 60000 {
			continue
		}
		shell := fields[6]
		if strings.HasSuffix(shell, "nologin") || strings.HasSuffix(shell, "/false") {
			continue
		}
		if u, err := user.Lookup(fields[0]); err == nil {
			return u
		}
	}
	return nil
}

// GetChefOrigin returns the remote origin URL of ~/.chef/.git if available.
func GetChefOrigin() string {
	root, err := GetChefRoot()
	if err == nil {
		if origin := getGitOrigin(root); origin != "" {
			return origin
		}
	}
	// Fallback to local directory if developing inside a chef repo
	return getGitOrigin(".")
}

// GetChefBranch returns the active git branch of ~/.chef/.git if available.
func GetChefBranch() string {
	root, err := GetChefRoot()
	if err == nil {
		if branch := getGitBranch(root); branch != "" {
			return branch
		}
	}
	return getGitBranch(".")
}

// getGitBranch extracts current branch name from a directory containing a .git repository.
func getGitBranch(dir string) string {
	if dir == "" {
		return ""
	}
	gitDir := filepath.Join(dir, ".git")
	if _, err := os.Stat(gitDir); err != nil {
		return ""
	}

	out, err := exec.Command("git", "-c", "safe.directory="+dir, "-C", dir, "rev-parse", "--abbrev-ref", "HEAD").Output()
	if err == nil {
		branch := strings.TrimSpace(string(out))
		if branch != "" && branch != "HEAD" {
			return branch
		}
	}

	// Fallback to parsing .git/HEAD
	headFile := filepath.Join(gitDir, "HEAD")
	data, err := os.ReadFile(headFile)
	if err == nil {
		content := strings.TrimSpace(string(data))
		if strings.HasPrefix(content, "ref: refs/heads/") {
			return strings.TrimPrefix(content, "ref: refs/heads/")
		}
	}

	return ""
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
