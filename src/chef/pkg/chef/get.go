package chef

import (
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"

	"penguins-eggs/src/chef/pkg/utils"
)

const (
	// DefaultRepoURL is the monorepo from which chef sparse-checkouts recipes.
	DefaultRepoURL = "https://github.com/pieroproietti/penguins-eggs"
	// RecipesSubdir is the path inside penguins-eggs containing chef recipes.
	RecipesSubdir = "src/chef/recipes"

	legacyRepoURL = "https://github.com/pieroproietti/penguins-chef"
	rootExecPath  = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
)

// IsLegacyOrigin reports whether origin points to the discontinued standalone
// penguins-chef repository (which used distro-family profile keys).
func IsLegacyOrigin(origin string) bool {
	return origin != "" && normalizeGitURL(origin) == normalizeGitURL(legacyRepoURL)
}

// IsLegacyRepo reports whether dir is a git clone of the discontinued
// standalone penguins-chef repository and needs migration to DefaultRepoURL.
func IsLegacyRepo(dir string) bool {
	if dir == "" {
		return false
	}
	return IsLegacyOrigin(getGitOrigin(dir))
}

// ResolveRecipesDir returns the effective recipes directory inside chefRoot
// (~/.chef/src/chef/recipes, ~/.chef/recipes, or ~/.chef), or "" if chefRoot
// is missing or still points to the legacy penguins-chef repository.
func ResolveRecipesDir(chefRoot string) string {
	if chefRoot == "" {
		return ""
	}
	info, err := os.Stat(chefRoot)
	if err != nil || !info.IsDir() {
		return ""
	}
	if IsLegacyRepo(chefRoot) {
		return ""
	}
	for _, rel := range []string{RecipesSubdir, "recipes"} {
		candidate := filepath.Join(chefRoot, filepath.FromSlash(rel))
		if cInfo, cErr := os.Stat(candidate); cErr == nil && cInfo.IsDir() {
			return candidate
		}
	}
	// If it's a git repo that contains src/chef/recipes in HEAD but it isn't
	// checked out on disk yet, treat it as uninitialized so Get can repair it.
	if repoHasPath(chefRoot, "HEAD", RecipesSubdir) {
		return ""
	}
	return chefRoot
}

func Get(repoURL string, branch string) error {
	root, err := GetChefRoot()
	if err != nil {
		return err
	}

	targetURL := strings.TrimSpace(repoURL)
	if targetURL == "" {
		currentOrigin := getGitOrigin(root)
		if currentOrigin != "" && !IsLegacyOrigin(currentOrigin) {
			targetURL = currentOrigin
		} else {
			targetURL = DefaultRepoURL
		}
	}

	if idx := strings.Index(targetURL, "#"); idx != -1 {
		if branch == "" {
			branch = targetURL[idx+1:]
		}
		targetURL = targetURL[:idx]
	}

	if _, err := os.Stat(root); os.IsNotExist(err) {
		return cloneChefRepo(targetURL, branch, root)
	}

	currentOrigin := getGitOrigin(root)
	if currentOrigin != "" && normalizeGitURL(currentOrigin) == normalizeGitURL(targetURL) {
		if err := updateChefRepo(root, currentOrigin, branch); err != nil {
			return err
		}
		fixChefOwnership(root)
		return nil
	}

	if currentOrigin != "" {
		utils.LogNormal("Existing chef repository in %s is from %s, switching to %s...", root, currentOrigin, targetURL)
	} else {
		utils.LogNormal("Existing directory in %s is not a valid chef repository, replacing with %s...", root, targetURL)
	}

	if err := os.RemoveAll(root); err != nil {
		return fmt.Errorf("failed to remove existing chef directory %s: %w", root, err)
	}

	return cloneChefRepo(targetURL, branch, root)
}

func cloneChefRepo(targetURL, branch, root string) error {
	args := []string{"clone", "--depth", "1", "--filter=blob:none", "--no-checkout"}
	if branch != "" {
		utils.LogNormal("Downloading chef recipes from %s (branch: %s)...", targetURL, branch)
		args = append(args, "-b", branch)
	} else {
		utils.LogNormal("Downloading chef recipes from %s...", targetURL)
	}
	args = append(args, targetURL, root)

	if err := runGit(args...); err != nil {
		return err
	}

	if err := configureSparseAndCheckout(root, "HEAD", ""); err != nil {
		_ = os.RemoveAll(root)
		return err
	}

	fixChefOwnership(root)
	return nil
}

func updateChefRepo(root, currentOrigin, branch string) error {
	if branch != "" {
		utils.LogNormal("Chef repository already present in %s (origin: %s). Updating branch %s...", root, currentOrigin, branch)
		if err := runGit("-C", root, "remote", "set-branches", "--add", "origin", branch); err != nil {
			return err
		}
		if err := runGit("-C", root, "fetch", "--depth", "1", "origin", branch); err != nil {
			return err
		}
		remoteRef := "origin/" + branch
		return configureSparseAndCheckout(root, remoteRef, branch)
	}

	utils.LogNormal("Chef repository already present in %s (origin: %s). Updating...", root, currentOrigin)
	if repoHasPath(root, "HEAD", RecipesSubdir) {
		if err := enableRecipesSparseCheckout(root); err != nil {
			return err
		}
	}
	if err := runGit("-C", root, "pull", "--ff-only"); err != nil {
		return runGit("-C", root, "pull")
	}
	return nil
}

func configureSparseAndCheckout(root, ref, checkoutBranch string) error {
	if repoHasPath(root, ref, RecipesSubdir) {
		if err := enableRecipesSparseCheckout(root); err != nil {
			return err
		}
	} else if isSparseCheckoutEnabled(root) {
		_ = runGit("-C", root, "sparse-checkout", "disable")
	}

	if checkoutBranch != "" {
		return runGit("-C", root, "checkout", "-B", checkoutBranch, ref)
	}
	return runGit("-C", root, "checkout")
}

func enableRecipesSparseCheckout(root string) error {
	if err := runGit("-C", root, "sparse-checkout", "init", "--no-cone"); err != nil {
		return err
	}
	return runGit("-C", root, "sparse-checkout", "set", "/"+RecipesSubdir+"/")
}

func isSparseCheckoutEnabled(root string) bool {
	out, err := exec.Command("git", "-c", "safe.directory="+root, "-C", root, "config", "--bool", "--get", "core.sparseCheckout").Output()
	return err == nil && strings.TrimSpace(string(out)) == "true"
}

func repoHasPath(root, ref, relPath string) bool {
	if root == "" || ref == "" || relPath == "" {
		return false
	}
	gitDir := filepath.Join(root, ".git")
	if _, err := os.Stat(gitDir); err != nil {
		return false
	}
	out, err := exec.Command("git", "-c", "safe.directory="+root, "-C", root, "ls-tree", "-d", ref, filepath.ToSlash(relPath)).Output()
	return err == nil && strings.TrimSpace(string(out)) != ""
}

func runGit(args ...string) error {
	if os.Geteuid() == 0 && os.Getenv("PATH") != rootExecPath {
		_ = os.Setenv("PATH", rootExecPath)
	}
	if len(args) >= 2 && args[0] == "-C" && args[1] != "" {
		args = append([]string{"-c", "safe.directory=" + args[1]}, args...)
	}
	cmd := exec.Command("git", args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func fixChefOwnership(root string) {
	if os.Geteuid() != 0 {
		return
	}
	username, _ := resolveRealChefUser()
	if username == "" || username == "root" {
		return
	}
	u, err := user.Lookup(username)
	if err != nil || u.Uid == "" || u.Gid == "" {
		return
	}
	uid, uErr := strconv.Atoi(u.Uid)
	gid, gErr := strconv.Atoi(u.Gid)
	if uErr != nil || gErr != nil || uid <= 0 {
		return
	}
	info, err := os.Lstat(root)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return
	}
	_ = filepath.WalkDir(root, func(path string, _ os.DirEntry, walkErr error) error {
		if walkErr == nil {
			_ = os.Lchown(path, uid, gid)
		}
		return nil
	})
}
