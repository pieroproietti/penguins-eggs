package cmd

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

const (
	chefBashCompletionSystemPath = "/usr/share/bash-completion/completions/chef"
	chefZshCompletionSystemPath  = "/usr/share/zsh/vendor-completions/_chef"
	chefFishCompletionSystemPath = "/usr/share/fish/vendor_completions.d/chef.fish"
)

func completionCmd() *cobra.Command {
	var installSys bool
	var rootDir string

	cmd := &cobra.Command{
		Use:    "completion [bash|zsh|fish|powershell]",
		Hidden: true,
		Short:  "Generate or install shell autocompletion scripts for chef",
		Long: `Generate shell autocompletion scripts for chef (bash, zsh, fish, powershell),
or install them system-wide under /usr/share/ using --install.`,
		Example: `  # Enable immediately in the current Bash session:
  source <(chef completion bash)

  # Enable immediately in the current Zsh session:
  source <(chef completion zsh)

  # Enable immediately in the current Fish session:
  chef completion fish | source

  # Install completions system-wide for Bash, Zsh, and Fish:
  sudo chef completion --install

  # Install completion system-wide for a single shell:
  sudo chef completion --install bash`,
		Args: cobra.MaximumNArgs(1),
		ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			if len(args) > 0 {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			return []string{
				"bash\tGenerate Bash completion script",
				"zsh\tGenerate Zsh completion script",
				"fish\tGenerate Fish completion script",
				"powershell\tGenerate PowerShell completion script",
			}, cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			shellArg := ""
			if len(args) > 0 {
				shellArg = strings.ToLower(strings.TrimSpace(args[0]))
			}

			if installSys {
				return installChefCompletions(cmd.Root(), shellArg, rootDir, cmd.OutOrStdout())
			}

			if shellArg == "" {
				shellArg = "bash"
			}

			switch shellArg {
			case "bash":
				return cmd.Root().GenBashCompletionV2(cmd.OutOrStdout(), true)
			case "zsh":
				return cmd.Root().GenZshCompletion(cmd.OutOrStdout())
			case "fish":
				return cmd.Root().GenFishCompletion(cmd.OutOrStdout(), true)
			case "powershell":
				return cmd.Root().GenPowerShellCompletionWithDesc(cmd.OutOrStdout())
			default:
				return fmt.Errorf("unsupported shell %q (valid values: bash, zsh, fish, powershell)", shellArg)
			}
		},
	}

	cmd.Flags().BoolVar(&installSys, "install", false, "Install completion scripts system-wide under /usr/share/")
	cmd.Flags().StringVar(&rootDir, "root", "/", "Target root directory when using --install")
	_ = cmd.MarkFlagDirname("root")

	return cmd
}

func installChefCompletions(root *cobra.Command, shell string, rootDir string, out io.Writer) error {
	if rootDir == "" {
		rootDir = "/"
	}
	if rootDir == "/" && os.Geteuid() != 0 {
		return fmt.Errorf("l'installazione globale dei completamenti richiede privilegi di root (usa 'sudo chef completion --install')")
	}

	type target struct {
		name    string
		sysPath string
		gen     func(w io.Writer) error
	}

	bashTarget := target{
		name:    "bash",
		sysPath: chefBashCompletionSystemPath,
		gen:     func(w io.Writer) error { return root.GenBashCompletionV2(w, true) },
	}
	zshTarget := target{
		name:    "zsh",
		sysPath: chefZshCompletionSystemPath,
		gen:     func(w io.Writer) error { return root.GenZshCompletion(w) },
	}
	fishTarget := target{
		name:    "fish",
		sysPath: chefFishCompletionSystemPath,
		gen:     func(w io.Writer) error { return root.GenFishCompletion(w, true) },
	}

	var list []target
	switch shell {
	case "", "all":
		list = []target{bashTarget, zshTarget, fishTarget}
	case "bash":
		list = []target{bashTarget}
	case "zsh":
		list = []target{zshTarget}
	case "fish":
		list = []target{fishTarget}
	default:
		return fmt.Errorf("shell non supportata per --install: %q (valori validi: bash, zsh, fish)", shell)
	}

	for _, item := range list {
		var buf bytes.Buffer
		if err := item.gen(&buf); err != nil {
			return fmt.Errorf("generazione completion %s fallita: %w", item.name, err)
		}
		dest := filepath.Join(rootDir, strings.TrimPrefix(item.sysPath, "/"))
		if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
			return fmt.Errorf("creazione directory %s fallita: %w", filepath.Dir(dest), err)
		}
		if err := os.WriteFile(dest, buf.Bytes(), 0644); err != nil {
			return fmt.Errorf("scrittura %s fallita: %w", dest, err)
		}
		if out != nil {
			fmt.Fprintf(out, "==> Completion %s installata in %s\n", item.name, dest)
		}
	}
	return nil
}
