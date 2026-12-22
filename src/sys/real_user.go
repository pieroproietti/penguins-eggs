package sys

import (
	"bufio"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
)

// RealUserIdentity holds the resolved non-root user identity behind an elevated session.
type RealUserIdentity struct {
	Username string
	HomeDir  string
	UID      int
	GID      int
}

// RealUserOptions configures how ResolveRealUser identifies the underlying human user
// across sudo, doas, pkexec, su/logname, or explicit environment variables.
type RealUserOptions struct {
	ExtraUserEnvKeys []string // Checked before SUDO_USER / DOAS_USER (e.g., CHEF_USER)
	ExtraHomeEnvKeys []string // Optional home override env vars (e.g., CHEF_USER_HOME)
	AllowLogname     bool     // Fall back to `logname` (kernel audit loginuid, survives `su`)
	AllowPasswdScan  bool     // Fall back to first UID 1000..59999 with a login shell in /etc/passwd
}

// ResolveRealUser resolves the real non-root user identity behind the current process
// (checking ExtraUserEnvKeys, SUDO_USER, DOAS_USER, PKEXEC_UID, optional `logname`,
// optional `/etc/passwd` human user scan, or the current unprivileged user).
func ResolveRealUser(opts RealUserOptions) (RealUserIdentity, bool) {
	return ResolveRealUserWith(
		opts,
		os.Geteuid(),
		os.Getenv,
		user.Lookup,
		user.LookupId,
		user.Current,
		func() string {
			if lognameBin, err := ResolveSystemBin("logname"); err == nil {
				if out, runErr := exec.Command(lognameBin).Output(); runErr == nil {
					return strings.TrimSpace(string(out))
				}
			}
			return ""
		},
		FirstHumanUser,
		os.UserHomeDir,
	)
}

// ResolveRealUserWith is the dependency-injected core of ResolveRealUser for deterministic unit testing.
func ResolveRealUserWith(
	opts RealUserOptions,
	euid int,
	getenv func(string) string,
	lookupUser func(string) (*user.User, error),
	lookupUID func(string) (*user.User, error),
	currentUserFn func() (*user.User, error),
	lognameFn func() string,
	firstHumanFn func() *user.User,
	userHomeFn func() (string, error),
) (RealUserIdentity, bool) {
	explicitHome := ""
	for _, hk := range opts.ExtraHomeEnvKeys {
		if h := strings.TrimSpace(getenv(hk)); h != "" && filepath.IsAbs(h) && filepath.Clean(h) != "/root" {
			explicitHome = filepath.Clean(h)
			break
		}
	}

	fromUserObj := func(u *user.User) (RealUserIdentity, bool) {
		if u == nil || u.Username == "root" || u.Uid == "0" {
			return RealUserIdentity{}, false
		}
		uid, uErr := strconv.Atoi(u.Uid)
		gid, gErr := strconv.Atoi(u.Gid)
		if uErr != nil {
			uid = -1
		}
		if gErr != nil {
			gid = -1
		}
		home := u.HomeDir
		if explicitHome != "" {
			home = explicitHome
		}
		if home == "" {
			return RealUserIdentity{}, false
		}
		return RealUserIdentity{
			Username: u.Username,
			HomeDir:  home,
			UID:      uid,
			GID:      gid,
		}, true
	}

	if euid == 0 {
		envKeys := make([]string, 0, len(opts.ExtraUserEnvKeys)+2)
		envKeys = append(envKeys, opts.ExtraUserEnvKeys...)
		envKeys = append(envKeys, "SUDO_USER", "DOAS_USER")

		for _, k := range envKeys {
			cand := strings.TrimSpace(getenv(k))
			if cand == "" || cand == "root" {
				continue
			}
			if u, err := lookupUser(cand); err == nil {
				if id, ok := fromUserObj(u); ok {
					return id, true
				}
			} else if explicitHome != "" {
				return RealUserIdentity{
					Username: cand,
					HomeDir:  explicitHome,
					UID:      -1,
					GID:      -1,
				}, true
			}
		}

		if explicitHome != "" {
			return RealUserIdentity{
				HomeDir: explicitHome,
				UID:     -1,
				GID:     -1,
			}, true
		}

		if pkUID := strings.TrimSpace(getenv("PKEXEC_UID")); pkUID != "" && pkUID != "0" {
			if u, err := lookupUID(pkUID); err == nil {
				if id, ok := fromUserObj(u); ok {
					return id, true
				}
			}
		}

		if opts.AllowLogname && lognameFn != nil {
			if login := strings.TrimSpace(lognameFn()); login != "" && login != "root" {
				if u, err := lookupUser(login); err == nil {
					if id, ok := fromUserObj(u); ok {
						return id, true
					}
				}
			}
		}

		if opts.AllowPasswdScan && firstHumanFn != nil {
			if id, ok := fromUserObj(firstHumanFn()); ok {
				return id, true
			}
		}
		return RealUserIdentity{}, false
	}

	var home string
	if userHomeFn != nil {
		if h, err := userHomeFn(); err == nil && h != "" {
			home = h
		}
	}
	if explicitHome != "" {
		home = explicitHome
	}

	if currentUserFn != nil {
		if cur, err := currentUserFn(); err == nil && cur != nil {
			id, ok := fromUserObj(cur)
			if ok {
				if home != "" {
					id.HomeDir = home
				}
				return id, true
			}
		}
	}
	if home != "" {
		return RealUserIdentity{
			HomeDir: home,
			UID:     euid,
			GID:     os.Getegid(),
		}, true
	}
	if opts.AllowPasswdScan && firstHumanFn != nil {
		if id, ok := fromUserObj(firstHumanFn()); ok {
			return id, true
		}
	}
	return RealUserIdentity{}, false
}

// FirstHumanUser scans /etc/passwd for the first non-system human account
// (UID 1000..59999) with an interactive login shell.
func FirstHumanUser() *user.User {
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
