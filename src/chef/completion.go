package chef

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	BashCompletionSystemPath = "/usr/share/bash-completion/completions/chef"
	ZshCompletionSystemPath  = "/usr/share/zsh/vendor-completions/_chef"
	FishCompletionSystemPath = "/usr/share/fish/vendor_completions.d/chef.fish"
)

// BashCompletionScript restituisce lo script completo di autocompletamento Bash
// per tutti i comandi, flag, shell di completion e ricette YAML di chef.
func BashCompletionScript() string {
	return `# bash completion for penguins-chef (chef)
# Load dynamically with: source <(chef completion bash)

_chef_complete_dirs() {
    local cur="$1"
    type compopt &>/dev/null && compopt -o dirnames 2>/dev/null
    COMPREPLY=( $(compgen -d -- "${cur}") )
}

_chef_complete_recipes() {
    local cur="$1"
    local i word chef_bin="" recipes=""
    local -a dir_args=()

    for (( i=1; i < COMP_CWORD; i++ )); do
        word="${COMP_WORDS[i]}"
        case "${word}" in
            --dir|-dir)
                if (( i + 1 < COMP_CWORD )); then
                    dir_args+=( "--dir" "${COMP_WORDS[i+1]}" )
                    (( i++ ))
                fi
                ;;
            --dir=*|-dir=*)
                dir_args+=( "--dir" "${word#*=}" )
                ;;
        esac
    done

    if [[ -n "${COMP_WORDS[0]}" ]] && command -v "${COMP_WORDS[0]}" &>/dev/null; then
        chef_bin="${COMP_WORDS[0]}"
    elif command -v chef &>/dev/null; then
        chef_bin="chef"
    fi

    if [[ -n "${chef_bin}" ]]; then
        recipes=$("${chef_bin}" list --names "${dir_args[@]}" 2>/dev/null)
    fi

    type compopt &>/dev/null && compopt -o filenames 2>/dev/null
    local IFS=$'\n'
    COMPREPLY=(
        $(compgen -W "${recipes}" -- "${cur}")
        $(compgen -d -- "${cur}")
        $(compgen -f -X '!*.[yY][aA][mM][lL]' -- "${cur}")
        $(compgen -f -X '!*.[yY][mM][lL]' -- "${cur}")
    )
}

_chef_completions() {
    local cur prev cmd i word
    COMPREPLY=()
    cur="${COMP_WORDS[COMP_CWORD]}"
    prev="${COMP_WORDS[COMP_CWORD-1]}"

    local top_cmds="completion cook get help list show version"

    # Individua il comando principale saltando eventuali flag con valore
    cmd=""
    for (( i=1; i < COMP_CWORD; i++ )); do
        word="${COMP_WORDS[i]}"
        case "${word}" in
            --dir|--root|--var|--repo|--dest|-dir|-root|-var|-repo|-dest)
                (( i++ ))
                continue
                ;;
            -*)
                continue
                ;;
        esac
        if [[ -z "${cmd}" ]]; then
            cmd="${word}"
            break
        fi
    done

    # 1. Nessun comando ancora selezionato: completa i comandi top-level o i flag globali
    if [[ -z "${cmd}" ]]; then
        if [[ "${cur}" == -* ]]; then
            COMPREPLY=( $(compgen -W "--help -h --version -v" -- "${cur}") )
        else
            COMPREPLY=( $(compgen -W "${top_cmds}" -- "${cur}") )
        fi
        return 0
    fi

    # 2. Completamento argomenti dei flag che richiedono un valore
    case "${prev}" in
        --dir|-dir|--root|-root|--dest|-dest)
            _chef_complete_dirs "${cur}"
            return 0
            ;;
        --var|-var|--repo|-repo)
            return 0
            ;;
    esac

    # 3. Completamento specifico per comando
    case "${cmd}" in
        help)
            COMPREPLY=( $(compgen -W "${top_cmds}" -- "${cur}") )
            return 0
            ;;

        completion)
            local has_shell=""
            for (( i=1; i < COMP_CWORD; i++ )); do
                case "${COMP_WORDS[i]}" in
                    bash|zsh|fish) has_shell=1 ;;
                esac
            done
            if [[ "${cur}" == -* ]]; then
                COMPREPLY=( $(compgen -W "--install --root --help -h" -- "${cur}") )
            elif [[ -z "${has_shell}" ]]; then
                COMPREPLY=( $(compgen -W "bash zsh fish" -- "${cur}") )
            else
                COMPREPLY=( $(compgen -W "--install --root --help -h" -- "${cur}") )
            fi
            return 0
            ;;

        list|ls)
            if [[ "${cur}" == -* ]]; then
                COMPREPLY=( $(compgen -W "--json --names --dir --help -h" -- "${cur}") )
            else
                _chef_complete_dirs "${cur}"
            fi
            return 0
            ;;

        show|info|inspect)
            if [[ "${cur}" == -* ]]; then
                COMPREPLY=( $(compgen -W "--json --dir --help -h" -- "${cur}") )
            else
                _chef_complete_recipes "${cur}"
            fi
            return 0
            ;;

        cook|apply)
            if [[ "${cur}" == -* ]]; then
                COMPREPLY=( $(compgen -W "--dry-run --yes -y --root --dir --var --help -h" -- "${cur}") )
            else
                _chef_complete_recipes "${cur}"
            fi
            return 0
            ;;

        get|pull|sync)
            COMPREPLY=( $(compgen -W "--repo --dest --help -h" -- "${cur}") )
            return 0
            ;;

        version)
            COMPREPLY=( $(compgen -W "--help -h" -- "${cur}") )
            return 0
            ;;
    esac
}

complete -F _chef_completions chef
`
}

// ZshCompletionScript restituisce lo script di completamento Zsh per chef.
func ZshCompletionScript() string {
	return `#compdef chef

_chef_recipes() {
    local -a recipes
    if (( $+commands[chef] )); then
        recipes=( ${(f)"$(chef list --names 2>/dev/null)"} )
    fi
    if (( ${#recipes[@]} > 0 )); then
        _describe 'recipe' recipes
    fi
    _files -g "*.(yaml|yml)"
}

_chef() {
    local -a commands
    commands=(
        'completion:Generate or install shell completion scripts (bash, zsh, fish)'
        'cook:Execute a recipe sequentially and idempotently on / or inside --root'
        'get:Fetch or update recipes from a remote Git repository'
        'help:Help about any command'
        'list:List available recipes (supports --json and --names)'
        'show:Show description, variables, and steps of a recipe (supports --json)'
        'version:Print the version number of chef'
    )

    if (( CURRENT == 2 )); then
        _describe 'command' commands
        return
    fi

    case "${words[2]}" in
        completion)
            _arguments \
                '--install[Install completion files system-wide under /usr/share/]' \
                '--root[Target root directory for --install]:dir:_files -/' \
                '--help[Show help]' \
                '-h[Show help]' \
                '1:shell:(bash zsh fish)'
            ;;
        help)
            _values 'command' completion cook get help list show version
            ;;
        list|ls)
            _arguments \
                '--json[Output available recipes as a structured JSON array]' \
                '--names[Output only recipe IDs, one per line]' \
                '*--dir[Directory of recipes to scan]:dir:_files -/' \
                '--help[Show help]' \
                '-h[Show help]' \
                '*:dir:_files -/'
            ;;
        show|info|inspect)
            _arguments \
                '--json[Output recipe metadata, variables, and steps as JSON]' \
                '*--dir[Extra directory to search for recipes]:dir:_files -/' \
                '--help[Show help]' \
                '-h[Show help]' \
                '1:recipe:_chef_recipes'
            ;;
        cook|apply)
            _arguments \
                '--dry-run[Simulate recipe execution without modifying the system]' \
                '--yes[Execute non-interactively without confirmation prompt]' \
                '-y[Alias for --yes]' \
                '--root[Target root filesystem or chroot/liveroot path]:dir:_files -/' \
                '*--dir[Extra directory to search for recipes]:dir:_files -/' \
                '*--var[Override recipe variable (KEY=VALUE)]:var:' \
                '--help[Show help]' \
                '-h[Show help]' \
                '*:recipe:_chef_recipes'
            ;;
        get|pull|sync)
            _arguments \
                '--repo[Remote Git repository URL]:url:' \
                '--dest[Destination directory]:dir:_files -/' \
                '--help[Show help]' \
                '-h[Show help]'
            ;;
        version)
            _arguments '--help[Show help]' '-h[Show help]'
            ;;
    esac
}

_chef "$@"
`
}

// FishCompletionScript restituisce lo script di completamento Fish per chef.
func FishCompletionScript() string {
	return `# fish completion for penguins-chef (chef)
complete -c chef -f

function __chef_list_recipes
    if command -sq chef
        chef list --names 2>/dev/null
    end
end

# Top-level commands
complete -c chef -n "__fish_use_subcommand" -a "completion" -d "Generate or install shell completions"
complete -c chef -n "__fish_use_subcommand" -a "cook" -d "Execute a YAML recipe idempotently"
complete -c chef -n "__fish_use_subcommand" -a "get" -d "Fetch or update recipes from Git"
complete -c chef -n "__fish_use_subcommand" -a "help" -d "Show help for any command"
complete -c chef -n "__fish_use_subcommand" -a "list" -d "List available recipes"
complete -c chef -n "__fish_use_subcommand" -a "show" -d "Inspect recipe metadata, variables, and steps"
complete -c chef -n "__fish_use_subcommand" -a "version" -d "Print version"

# completion subcommand (completion for completions)
complete -c chef -n "__fish_seen_subcommand_from completion; and not __fish_seen_subcommand_from bash zsh fish" -a "bash zsh fish" -d "Target shell"
complete -c chef -n "__fish_seen_subcommand_from completion" -l install -d "Install completion scripts system-wide"
complete -c chef -n "__fish_seen_subcommand_from completion" -l root -r -a "(__fish_complete_directories)" -d "Target root directory for --install"

# help subcommand
complete -c chef -n "__fish_seen_subcommand_from help" -a "completion cook get help list show version"

# list / ls flags
complete -c chef -n "__fish_seen_subcommand_from list ls" -l json -d "Output available recipes as JSON"
complete -c chef -n "__fish_seen_subcommand_from list ls" -l names -d "Output only recipe IDs, one per line"
complete -c chef -n "__fish_seen_subcommand_from list ls" -l dir -r -a "(__fish_complete_directories)" -d "Directory of recipes to scan"

# show / info / inspect flags & recipes
complete -c chef -n "__fish_seen_subcommand_from show info inspect" -a "(__chef_list_recipes)" -d "Recipe"
complete -c chef -n "__fish_seen_subcommand_from show info inspect" -F
complete -c chef -n "__fish_seen_subcommand_from show info inspect" -l json -d "Output recipe metadata and steps as JSON"
complete -c chef -n "__fish_seen_subcommand_from show info inspect" -l dir -r -a "(__fish_complete_directories)" -d "Extra directory to search for recipes"

# cook / apply flags & recipes
complete -c chef -n "__fish_seen_subcommand_from cook apply" -a "(__chef_list_recipes)" -d "Recipe"
complete -c chef -n "__fish_seen_subcommand_from cook apply" -F
complete -c chef -n "__fish_seen_subcommand_from cook apply" -l dry-run -d "Simulate recipe execution without modifying the system"
complete -c chef -n "__fish_seen_subcommand_from cook apply" -s y -l yes -d "Execute non-interactively without confirmation"
complete -c chef -n "__fish_seen_subcommand_from cook apply" -l root -r -a "(__fish_complete_directories)" -d "Target root filesystem or chroot"
complete -c chef -n "__fish_seen_subcommand_from cook apply" -l dir -r -a "(__fish_complete_directories)" -d "Extra directory to search for recipes"
complete -c chef -n "__fish_seen_subcommand_from cook apply" -l var -r -d "Override recipe variable (KEY=VALUE)"

# get / pull / sync flags
complete -c chef -n "__fish_seen_subcommand_from get pull sync" -l repo -r -d "Remote Git repository URL"
complete -c chef -n "__fish_seen_subcommand_from get pull sync" -l dest -r -a "(__fish_complete_directories)" -d "Destination directory"
`
}

// WriteShellCompletions scrive gli script di completamento (bash, zsh, fish) di chef sotto rootDir.
func WriteShellCompletions(rootDir string) error {
	targets := []struct {
		relPath string
		content string
	}{
		{strings.TrimPrefix(BashCompletionSystemPath, "/"), BashCompletionScript()},
		{strings.TrimPrefix(ZshCompletionSystemPath, "/"), ZshCompletionScript()},
		{strings.TrimPrefix(FishCompletionSystemPath, "/"), FishCompletionScript()},
	}
	for _, t := range targets {
		full := filepath.Join(rootDir, t.relPath)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(full, []byte(t.content), 0644); err != nil {
			return err
		}
	}
	return nil
}

// InstallSystemCompletions installa gli script di autocompletamento di chef sotto rootDir (default "/").
func InstallSystemCompletions(shell string, rootDir string, out io.Writer) error {
	if rootDir == "" {
		rootDir = "/"
	}
	if rootDir == "/" && os.Geteuid() != 0 {
		return fmt.Errorf("l'installazione globale dei completamenti richiede privilegi di root (usa 'sudo chef completion --install')")
	}

	type target struct {
		name    string
		sysPath string
		content string
	}

	var list []target
	switch shell {
	case "", "all":
		list = []target{
			{"bash", BashCompletionSystemPath, BashCompletionScript()},
			{"zsh", ZshCompletionSystemPath, ZshCompletionScript()},
			{"fish", FishCompletionSystemPath, FishCompletionScript()},
		}
	case "bash":
		list = []target{{"bash", BashCompletionSystemPath, BashCompletionScript()}}
	case "zsh":
		list = []target{{"zsh", ZshCompletionSystemPath, ZshCompletionScript()}}
	case "fish":
		list = []target{{"fish", FishCompletionSystemPath, FishCompletionScript()}}
	default:
		return fmt.Errorf("shell non supportata: %q (valori validi: bash, zsh, fish)", shell)
	}

	for _, item := range list {
		dest := filepath.Join(rootDir, strings.TrimPrefix(item.sysPath, "/"))
		if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
			return fmt.Errorf("creazione directory %s fallita: %w", filepath.Dir(dest), err)
		}
		if err := os.WriteFile(dest, []byte(item.content), 0644); err != nil {
			return fmt.Errorf("scrittura %s fallita: %w", dest, err)
		}
		if out != nil {
			fmt.Fprintf(out, "==> Completion chef (%s) installata in %s\n", item.name, dest)
		}
	}
	return nil
}
