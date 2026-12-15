package cmd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"penguins-eggs/src/chef/pkg/chef"
	"penguins-eggs/src/chef/pkg/provision"
	"penguins-eggs/src/chef/pkg/tui"
	"penguins-eggs/src/detect"
)

var (
	chefGetFn         = chef.Get
	findRecipesFn     = tui.FindRecipes
	runRecipePickerFn = tui.RunMulti
	detectPkgMgrFn    = func() (string, error) {
		mgr, err := detect.DetectPackageManager("/", detect.DefaultPackageManagers())
		if err != nil {
			return "", err
		}
		return mgr.Name(), nil
	}
	isTerminalFn = func(f *os.File) bool {
		if f == nil {
			return false
		}
		stat, err := f.Stat()
		if err != nil {
			return false
		}
		return (stat.Mode() & os.ModeCharDevice) != 0
	}
	geteuidFn     = os.Geteuid
	elevateChefFn = defaultElevateChef
)

func newChefCmd() *cobra.Command {
	var scriptMode, pull, showVersion bool
	var pkgFlag, initSystem, sysroot string
	var repoURL, branch string

	cmd := &cobra.Command{
		Use:   "chef [recipe.yaml]...",
		Short: "penguins-chef: cook and configure your Linux distribution with recipes",
		Long: `penguins-chef is a lightweight tool to manage and apply system configurations,
desktop environments, and recipes to Linux distributions.
Pass one or more recipes (by path, category/name, leaf name, or comma-separated list),
or run without arguments to select multiple recipes interactively in the TUI.
When run as an unprivileged user without --script, chef automatically elevates via sudo/doas.
Use --script (-s) to generate the installation shell script to stdout instead of executing it.
Recipes are automatically downloaded to ~/.chef if missing.`,
		Args:              cobra.ArbitraryArgs,
		SilenceUsage:      true,
		SilenceErrors:     true,
		ValidArgsFunction: completeCookRecipes,
		RunE: func(cmd *cobra.Command, args []string) error {
			if showVersion {
				printVersion(cmd.OutOrStdout())
				return nil
			}
			if !scriptMode && (pkgFlag != "" || initSystem != "") {
				return fmt.Errorf("--pkg and --init are only allowed with --script")
			}

			pulled := false
			if pull || repoURL != "" || branch != "" {
				if err := chefGetFn(repoURL, branch); err != nil {
					return err
				}
				pulled = true
			}

			var recipePaths []string
			rawArgs := expandRecipeArgs(args)
			if len(rawArgs) > 0 {
				for _, arg := range rawArgs {
					resolved, found, err := resolveRecipeArg(arg)
					if err != nil {
						return err
					}
					if !found && !pulled {
						if recipes, err := findRecipesFn(); err == nil && len(recipes) == 0 {
							if err := chefGetFn(repoURL, branch); err != nil {
								return err
							}
							pulled = true
							resolved, found, err = resolveRecipeArg(arg)
							if err != nil {
								return err
							}
						}
					}
					if found {
						recipePaths = append(recipePaths, resolved)
					} else {
						recipePaths = append(recipePaths, arg)
					}
				}
			} else {
				if !isTerminalFn(os.Stdin) || !isTerminalFn(os.Stdout) {
					if pulled {
						return nil
					}
					return fmt.Errorf("recipe argument required in non-interactive mode")
				}
				if !pulled {
					if recipes, err := findRecipesFn(); err == nil && len(recipes) == 0 {
						if err := chefGetFn(repoURL, branch); err != nil {
							return err
						}
						pulled = true
					}
				}
				selected, err := runRecipePickerFn()
				if err != nil {
					return err
				}
				if len(selected) == 0 {
					return nil
				}
				recipePaths = selected
			}

			recipePaths = deduplicateRecipePaths(recipePaths)

			var loadedRecipes []provision.Recipe
			for _, rp := range recipePaths {
				f, err := os.Open(rp)
				if err != nil {
					return err
				}
				r, loadErr := provision.Load(f)
				f.Close()
				if loadErr != nil {
					return loadErr
				}
				loadedRecipes = append(loadedRecipes, r)
			}

			pkgOverride := strings.ToLower(strings.TrimSpace(pkgFlag))

			var targetPkg string
			if pkgOverride != "" {
				targetPkg = pkgOverride
			} else {
				detected, err := detectPkgMgrFn()
				if err != nil {
					return err
				}
				targetPkg = detected
			}

			targetInit := strings.ToLower(strings.TrimSpace(initSystem))
			if targetInit == "" {
				switch {
				case scriptMode && targetPkg == "apk":
					targetInit = "openrc"
				case scriptMode && pkgOverride != "":
					targetInit = "systemd"
				case scriptMode:
					targetInit = detectTargetInitForScript()
				default:
					targetInit = detectInit()
				}
			}

			if sysroot != "" {
				for i := range loadedRecipes {
					loadedRecipes[i].Sysroot = "" // The explicit CLI source overrides recipe defaults.
				}
			}
			plan, err := provision.BuildMany(loadedRecipes, targetPkg, targetInit)
			if err != nil {
				return err
			}
			if sysroot != "" {
				if err := plan.AddSysroot(sysroot); err != nil {
					return err
				}
			}
			if scriptMode {
				return plan.Script(cmd.OutOrStdout())
			}
			if geteuidFn() != 0 {
				return elevateChefFn(cmd, recipePaths, sysroot)
			}

			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "==> Cooking %s (packages: %s, init: %s)\n", plan.Name, targetPkg, targetInit); err != nil {
				return err
			}

			// Check tools before the first repository or filesystem mutation.
			var tools []string
			switch targetPkg {
			case "apt":
				tools = []string{"apt-get", "apt-cache", "dpkg-query"}
			case "pacman":
				tools = []string{"pacman"}
			case "dnf":
				tools = []string{"dnf", "rpm"}
			case "zypper":
				tools = []string{"zypper", "rpm"}
			case "apk":
				tools = []string{"apk"}
			}
			if targetInit == "systemd" {
				tools = append(tools, "systemctl")
			} else if targetInit == "openrc" {
				for _, step := range plan.Steps {
					if step.Service != "" {
						tools = append(tools, "rc-update")
						break
					}
				}
			}
			for _, step := range plan.Steps {
				if step.Sysroot != "" {
					tools = append(tools, "rsync")
					break
				}
			}
			for _, step := range plan.Steps {
				if step.Hostname != "" {
					if targetInit == "systemd" {
						tools = append(tools, "hostnamectl")
					} else {
						tools = append(tools, "hostname")
					}
					break
				}
			}
			for _, tool := range tools {
				if _, err := exec.LookPath(tool); err != nil {
					return err
				}
			}
			return plan.Execute(cmd.Context(), provision.HostRunner{Out: cmd.OutOrStdout(), Err: cmd.ErrOrStderr()}, cmd.OutOrStdout())
		},
	}

	cmd.Flags().BoolVarP(&scriptMode, "script", "s", false, "Generate and print the installation shell script without executing it")
	cmd.Flags().StringVar(&pkgFlag, "pkg", "", "Target package manager: apt, pacman, dnf, zypper or apk (--script only)")
	cmd.Flags().StringVar(&initSystem, "init", "", "Target init system: systemd, openrc, sysvinit (--script only)")
	cmd.Flags().StringVar(&sysroot, "sysroot", "", "Copy the contents of a local sysroot directory to /, preserving archive metadata, ACLs and xattrs")
	cmd.Flags().BoolVarP(&pull, "pull", "p", false, "Clone or pull the chef repository in ~/.chef before cooking")
	cmd.Flags().StringVarP(&repoURL, "url", "u", "", "URL of the chef repository")
	cmd.Flags().StringVarP(&branch, "branch", "b", "", "Branch of the chef repository")
	cmd.Flags().BoolVarP(&showVersion, "version", "v", false, "Print chef version")

	_ = cmd.MarkFlagDirname("sysroot")
	_ = cmd.RegisterFlagCompletionFunc("pkg", func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return []string{
			"apt\tAPT (Debian, Ubuntu, Devuan, Mint, openKylin)",
			"pacman\tpacman (Arch Linux, Manjaro, Garuda, CachyOS)",
			"dnf\tDNF (Fedora, RHEL, Rocky, AlmaLinux)",
			"zypper\tZypper (openSUSE Tumbleweed / Leap)",
			"apk\tAPK (Alpine Linux)",
		}, cobra.ShellCompDirectiveNoFileComp
	})
	_ = cmd.RegisterFlagCompletionFunc("init", func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return []string{
			"systemd\tsystemd service manager",
			"openrc\tOpenRC init system",
			"sysvinit\tSysVinit scripts",
		}, cobra.ShellCompDirectiveNoFileComp
	})

	return cmd
}

func completeCookRecipes(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if strings.HasPrefix(toComplete, "./") || strings.HasPrefix(toComplete, "../") || strings.HasPrefix(toComplete, "/") {
		return []string{"yaml", "yml"}, cobra.ShellCompDirectiveFilterFileExt
	}

	recipes, err := findRecipesFn()
	if err != nil || len(recipes) == 0 {
		return []string{"yaml", "yml"}, cobra.ShellCompDirectiveFilterFileExt
	}

	var absRoots []string
	for _, d := range tui.DefaultRecipeDirs() {
		if abs, err := filepath.Abs(d); err == nil {
			absRoots = append(absRoots, abs)
		}
	}

	usedPaths := make(map[string]bool)
	usedKeys := make(map[string]bool)
	for _, existing := range expandRecipeArgs(args) {
		usedKeys[existing] = true
		if resolved, found, err := resolveRecipeArg(existing); err == nil && found {
			if abs, aErr := filepath.Abs(resolved); aErr == nil {
				usedPaths[filepath.Clean(abs)] = true
			} else {
				usedPaths[filepath.Clean(resolved)] = true
			}
		}
	}

	isUsed := func(r tui.RecipeItem, key string) bool {
		if usedKeys[key] || usedKeys[r.Name] {
			return true
		}
		if r.Path != "" {
			if abs, aErr := filepath.Abs(r.Path); aErr == nil && usedPaths[filepath.Clean(abs)] {
				return true
			}
		}
		return false
	}

	seen := make(map[string]bool)
	var suggestions []string
	for _, r := range recipes {
		key := recipeCompletionKey(r, absRoots)
		if key == "" || seen[key] || isUsed(r, key) {
			continue
		}
		if toComplete != "" && !strings.HasPrefix(key, toComplete) {
			continue
		}
		seen[key] = true
		if r.Desc != "" {
			suggestions = append(suggestions, fmt.Sprintf("%s\t%s", key, r.Desc))
		} else {
			suggestions = append(suggestions, key)
		}
	}

	// Support completing unambiguous short leaf names (e.g. "col<TAB>" -> "colibri").
	if len(suggestions) == 0 && toComplete != "" && !strings.Contains(toComplete, "/") {
		leafCounts := make(map[string]int)
		for _, r := range recipes {
			leafCounts[recipeLeafStem(r)]++
		}
		for _, r := range recipes {
			key := recipeCompletionKey(r, absRoots)
			leaf := recipeLeafStem(r)
			if leaf == "" || leafCounts[leaf] != 1 || seen[leaf] || isUsed(r, key) {
				continue
			}
			if !strings.HasPrefix(leaf, toComplete) {
				continue
			}
			seen[leaf] = true
			if r.Desc != "" {
				suggestions = append(suggestions, fmt.Sprintf("%s\t%s", leaf, r.Desc))
			} else {
				suggestions = append(suggestions, leaf)
			}
		}
	}

	if len(suggestions) == 0 {
		return []string{"yaml", "yml"}, cobra.ShellCompDirectiveFilterFileExt
	}
	return suggestions, cobra.ShellCompDirectiveNoFileComp
}

func recipeCompletionKey(r tui.RecipeItem, absRoots []string) string {
	for _, root := range absRoots {
		rel, err := filepath.Rel(root, r.Path)
		if err != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		slashRel := filepath.ToSlash(rel)
		noExt := strings.TrimSuffix(slashRel, filepath.Ext(slashRel))
		parts := strings.Split(noExt, "/")
		if len(parts) >= 3 && parts[len(parts)-1] == parts[len(parts)-2] {
			return strings.Join(parts[:len(parts)-1], "/")
		}
		return noExt
	}
	if r.RelPath != "" {
		return filepath.ToSlash(r.RelPath)
	}
	return r.Name
}

func expandRecipeArgs(args []string) []string {
	var out []string
	for _, raw := range args {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if strings.Contains(trimmed, ",") {
			if _, err := os.Stat(trimmed); err == nil {
				out = append(out, trimmed)
				continue
			}
			for _, part := range strings.Split(trimmed, ",") {
				p := strings.TrimSpace(part)
				if p != "" {
					out = append(out, p)
				}
			}
			continue
		}
		out = append(out, trimmed)
	}
	return out
}

func deduplicateRecipePaths(paths []string) []string {
	seen := make(map[string]bool, len(paths))
	var out []string
	for _, p := range paths {
		key := filepath.Clean(p)
		if abs, err := filepath.Abs(p); err == nil {
			key = filepath.Clean(abs)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, p)
	}
	return out
}

func recipeLeafStem(r tui.RecipeItem) string {
	if r.Name != "" {
		return r.Name
	}
	base := filepath.Base(r.Path)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func resolveRecipeArg(arg string) (string, bool, error) {
	if resolved, ok := resolveRecipePath(arg); ok {
		return resolved, true, nil
	}
	// If arg is a bare leaf name (e.g. "colibri", "devel", "calamares"), match against catalog leaves.
	slashArg := filepath.ToSlash(strings.TrimSpace(arg))
	if slashArg == "" || strings.Contains(slashArg, "/") {
		return "", false, nil
	}
	stem := slashArg
	ext := strings.ToLower(filepath.Ext(stem))
	if ext == ".yaml" || ext == ".yml" {
		stem = stem[:len(stem)-len(ext)]
	}
	recipes, err := findRecipesFn()
	if err != nil || len(recipes) == 0 {
		return "", false, nil
	}
	var matches []tui.RecipeItem
	for _, r := range recipes {
		fileStem := strings.TrimSuffix(filepath.Base(r.Path), filepath.Ext(r.Path))
		if r.Name == stem || fileStem == stem {
			matches = append(matches, r)
		}
	}
	if len(matches) == 1 {
		return matches[0].Path, true, nil
	}
	if len(matches) > 1 {
		var absRoots []string
		for _, d := range tui.DefaultRecipeDirs() {
			if abs, err := filepath.Abs(d); err == nil {
				absRoots = append(absRoots, abs)
			}
		}
		var keys []string
		for _, m := range matches {
			keys = append(keys, recipeCompletionKey(m, absRoots))
		}
		return "", false, fmt.Errorf("ambiguous recipe %q (matches %s); specify category/name", arg, strings.Join(keys, ", "))
	}
	return "", false, nil
}

func resolveRecipePath(arg string) (string, bool) {
	if arg == "" {
		return "", false
	}
	candidates := []string{arg}
	if filepath.Ext(arg) == "" {
		candidates = append(candidates, arg+".yaml", arg+".yml")
	}

	var searchBases []string
	searchBases = append(searchBases, "")
	if env := os.Getenv("CHEF_RECIPES_DIR"); env != "" {
		searchBases = append(searchBases, env)
	}
	searchBases = append(searchBases, "recipes", "src/chef/recipes")
	if chefRoot, err := chef.GetChefRoot(); err == nil && chefRoot != "" && !chef.IsLegacyRepo(chefRoot) {
		searchBases = append(searchBases,
			filepath.Join(chefRoot, filepath.FromSlash(chef.RecipesSubdir)),
			filepath.Join(chefRoot, "recipes"),
			chefRoot,
		)
	}

	for _, base := range searchBases {
		for _, c := range candidates {
			p := c
			if base != "" {
				p = filepath.Join(base, c)
			}
			if info, err := os.Stat(p); err == nil {
				if !info.IsDir() {
					return p, true
				}
				nested := filepath.Join(p, filepath.Base(p)+".yaml")
				if nInfo, nErr := os.Stat(nested); nErr == nil && !nInfo.IsDir() {
					return nested, true
				}
			}
		}
	}
	return "", false
}

// detectInit checks whether systemd or OpenRC is active on the system,
// falling back to sysvinit for non-systemd/non-OpenRC environments.
func detectInit() string {
	if info, err := os.Stat("/run/systemd/system"); err == nil && info.IsDir() {
		return "systemd"
	}
	if _, err := os.Stat("/run/openrc"); err == nil {
		return "openrc"
	}
	if _, err := os.Stat("/sbin/openrc-run"); err == nil {
		return "openrc"
	}
	return "sysvinit"
}

func detectTargetInitForScript() string {
	detected := detectInit()
	if detected != "sysvinit" {
		return detected
	}
	for _, initPath := range []string{"/sbin/init", "/usr/sbin/init"} {
		if target, err := os.Readlink(initPath); err == nil && strings.Contains(strings.ToLower(target), "systemd") {
			return "systemd"
		}
	}
	return detected
}

func resolveSelfBinary() string {
	if exe, err := os.Executable(); err == nil && exe != "" {
		if resolved, rErr := filepath.EvalSymlinks(exe); rErr == nil && resolved != "" {
			exe = resolved
		}
		if abs, aErr := filepath.Abs(exe); aErr == nil && abs != "" {
			return abs
		}
		return exe
	}
	if lp, err := exec.LookPath("chef"); err == nil && lp != "" {
		return lp
	}
	return "chef"
}

func defaultElevateChef(cmd *cobra.Command, recipePaths []string, sysroot string) error {
	if os.Getenv("CHEF_ELEVATED") == "1" {
		return fmt.Errorf("privilege elevation did not grant root privileges (euid=%d)", geteuidFn())
	}

	selfBin := resolveSelfBinary()
	var childArgs []string
	if sysroot != "" {
		absSysroot := sysroot
		if abs, err := filepath.Abs(sysroot); err == nil {
			absSysroot = abs
		}
		childArgs = append(childArgs, "--sysroot", absSysroot)
	}
	childArgs = append(childArgs, "--")
	for _, rp := range recipePaths {
		absRP := rp
		if abs, err := filepath.Abs(rp); err == nil {
			absRP = abs
		}
		childArgs = append(childArgs, absRP)
	}

	interactive := isTerminalFn(os.Stdin)

	var curUsername, curHome string
	if u, err := user.Current(); err == nil && u != nil && u.Uid != "0" {
		curUsername = u.Username
		curHome = u.HomeDir
	}

	baseEnv := append(os.Environ(), "CHEF_ELEVATED=1")
	if curUsername != "" {
		baseEnv = append(baseEnv, "CHEF_USER="+curUsername)
	}
	if curHome != "" {
		baseEnv = append(baseEnv, "CHEF_USER_HOME="+curHome)
	}

	runElevated := func(bin string, args []string) error {
		ctx := cmd.Context()
		if ctx == nil {
			ctx = context.Background()
		}
		c := exec.CommandContext(ctx, bin, args...)
		c.Stdin = os.Stdin
		c.Stdout = cmd.OutOrStdout()
		c.Stderr = cmd.ErrOrStderr()
		c.Env = baseEnv
		return c.Run()
	}

	if sudoPath, err := exec.LookPath("sudo"); err == nil {
		var sudoArgs []string
		if !interactive {
			sudoArgs = append(sudoArgs, "-n")
		}
		sudoArgs = append(sudoArgs, selfBin)
		sudoArgs = append(sudoArgs, childArgs...)
		return runElevated(sudoPath, sudoArgs)
	}

	if doasPath, err := exec.LookPath("doas"); err == nil {
		var doasArgs []string
		if !interactive {
			doasArgs = append(doasArgs, "-n")
		}
		doasArgs = append(doasArgs, selfBin)
		doasArgs = append(doasArgs, childArgs...)
		return runElevated(doasPath, doasArgs)
	}

	if pkPath, err := exec.LookPath("pkexec"); err == nil {
		pkArgs := []string{"env", "CHEF_ELEVATED=1"}
		if curUsername != "" {
			pkArgs = append(pkArgs, "CHEF_USER="+curUsername)
		}
		if curHome != "" {
			pkArgs = append(pkArgs, "CHEF_USER_HOME="+curHome)
		}
		pkArgs = append(pkArgs, selfBin)
		pkArgs = append(pkArgs, childArgs...)
		return runElevated(pkPath, pkArgs)
	}

	if interactive {
		if suPath, err := exec.LookPath("su"); err == nil {
			suArgs := append([]string{"root", "-c", `exec "$@"`, "sh", selfBin}, childArgs...)
			return runElevated(suPath, suArgs)
		}
	}

	return fmt.Errorf("cooking a recipe requires root privileges (install sudo/doas or run as root)")
}
