package cmd

import (
	"fmt"
	"os"
	"os/exec"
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
	runRecipePickerFn = tui.Run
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
)

func cookCmd() *cobra.Command {
	var dryRun, pull bool
	var pkgFlag, legacyFamily, initSystem, sysroot string
	var repoURL, branch string

	cmd := &cobra.Command{
		Use:               "cook [recipe.yaml]",
		Short:             "Cook a recipe (automatically downloads recipes to ~/.chef if missing)",
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: completeCookRecipes,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !dryRun && (pkgFlag != "" || legacyFamily != "" || initSystem != "") {
				return fmt.Errorf("--pkg/--family and --init are only allowed with --dry-run")
			}
			if pkgFlag != "" && legacyFamily != "" && provision.NormalizePkgManager(pkgFlag) != provision.NormalizePkgManager(legacyFamily) {
				return fmt.Errorf("conflicting --pkg (%s) and --family (%s) values", pkgFlag, legacyFamily)
			}

			pulled := false
			if pull || repoURL != "" || branch != "" {
				if err := chefGetFn(repoURL, branch); err != nil {
					return err
				}
				pulled = true
			}

			var recipePath string
			if len(args) == 1 {
				resolved, found := resolveRecipePath(args[0])
				if !found && !pulled {
					if recipes, err := findRecipesFn(); err == nil && len(recipes) == 0 {
						if err := chefGetFn(repoURL, branch); err != nil {
							return err
						}
						pulled = true
						resolved, found = resolveRecipePath(args[0])
					}
				}
				if found {
					recipePath = resolved
				} else {
					recipePath = args[0]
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
				if selected == "" {
					return nil
				}
				recipePath = selected
			}

			f, err := os.Open(recipePath)
			if err != nil {
				return err
			}
			defer f.Close()
			recipe, err := provision.Load(f)
			if err != nil {
				return err
			}

			rawOverride := strings.ToLower(strings.TrimSpace(pkgFlag))
			if rawOverride == "" {
				rawOverride = strings.ToLower(strings.TrimSpace(legacyFamily))
			}

			var targetPkg string
			if rawOverride != "" {
				targetPkg = provision.NormalizePkgManager(rawOverride)
			} else {
				detected, err := detectPkgMgrFn()
				if err != nil {
					return err
				}
				targetPkg = detected
			}

			targetInit := initSystem
			if targetInit == "" {
				switch {
				case rawOverride == "devuan":
					targetInit = "sysvinit"
				case dryRun && targetPkg == "apk":
					targetInit = "openrc"
				case dryRun && rawOverride != "":
					targetInit = "systemd"
				default:
					targetInit = detectInit()
				}
			}

			resolved, err := recipe.Resolve()
			if err != nil {
				return err
			}
			recipe = resolved
			if sysroot != "" {
				recipe.Sysroot = "" // The explicit CLI source overrides the recipe default.
			}
			plan, err := provision.Build(recipe, targetPkg, targetInit)
			if err != nil {
				return err
			}
			if sysroot != "" {
				if err := plan.AddSysroot(sysroot); err != nil {
					return err
				}
			}
			if err := plan.Describe(cmd.OutOrStdout()); err != nil {
				return err
			}
			if dryRun {
				return nil
			}
			if os.Geteuid() != 0 {
				return fmt.Errorf("cooking a recipe requires root; inspect it with --dry-run first")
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

	cmd.Flags().BoolVarP(&dryRun, "dry-run", "n", false, "Print the plan without executing commands or writing files")
	cmd.Flags().StringVar(&pkgFlag, "pkg", "", "Preview a package manager: apt, pacman, dnf, zypper or apk (dry-run only)")
	cmd.Flags().StringVar(&legacyFamily, "family", "", "Legacy alias for --pkg (dry-run only)")
	cmd.Flags().StringVar(&initSystem, "init", "", "Preview an init system: systemd, openrc, sysvinit (optional preview override, dry-run only)")
	cmd.Flags().StringVar(&sysroot, "sysroot", "", "Copy the contents of a local sysroot directory to /, preserving archive metadata, ACLs and xattrs")
	cmd.Flags().BoolVarP(&pull, "pull", "p", false, "Clone or pull the chef repository in ~/.chef before cooking")
	cmd.Flags().StringVarP(&repoURL, "url", "u", "", "URL of the chef repository")
	cmd.Flags().StringVarP(&branch, "branch", "b", "", "Branch of the chef repository")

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
	_ = cmd.RegisterFlagCompletionFunc("family", func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return []string{
			"apt\tAPT package manager",
			"pacman\tpacman package manager",
			"dnf\tDNF package manager",
			"zypper\tZypper package manager",
			"apk\tAPK package manager",
			"debian\tLegacy alias for apt",
			"devuan\tLegacy alias for apt (sysvinit)",
			"openkylin\tLegacy alias for apt",
			"archlinux\tLegacy alias for pacman",
			"fedora\tLegacy alias for dnf",
			"opensuse\tLegacy alias for zypper",
			"alpine\tLegacy alias for apk",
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
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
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

	seen := make(map[string]bool)
	var suggestions []string
	for _, r := range recipes {
		key := recipeCompletionKey(r, absRoots)
		if key == "" || seen[key] {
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
	if chefRoot, err := chef.GetChefRoot(); err == nil && chefRoot != "" {
		searchBases = append(searchBases, chefRoot, filepath.Join(chefRoot, "recipes"))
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
