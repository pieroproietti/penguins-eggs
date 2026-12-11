package tools

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	BashCompletionSystemPath = "/usr/share/bash-completion/completions/eggs"
	ZshCompletionSystemPath  = "/usr/share/zsh/vendor-completions/_eggs"
	FishCompletionSystemPath = "/usr/share/fish/vendor_completions.d/eggs.fish"
)

// BashCompletionScript restituisce lo script completo di autocompletamento Bash
// per tutti i comandi, sottocomandi, flag, valori enum e percorsi file/directory di eggs.
func BashCompletionScript() string {
	return `# bash completion for penguins-eggs (eggs)
# Load dynamically with: source <(eggs completion bash)

_eggs_complete_dirs() {
    local cur="$1"
    type compopt &>/dev/null && compopt -o dirnames 2>/dev/null
    COMPREPLY=( $(compgen -d -- "${cur}") )
}

_eggs_complete_isos() {
    local cur="$1"
    type compopt &>/dev/null && compopt -o filenames 2>/dev/null
    local IFS=$'\n'
    COMPREPLY=( $(compgen -d -- "${cur}") $(compgen -f -X '!*.[iI][sS][oO]' -- "${cur}") )
}

_eggs_complete_squashfs() {
    local cur="$1"
    type compopt &>/dev/null && compopt -o filenames 2>/dev/null
    local IFS=$'\n'
    COMPREPLY=( $(compgen -d -- "${cur}") $(compgen -f -X '!*.squashfs' -- "${cur}") $(compgen -f -X '!*.sfs' -- "${cur}") )
}

_eggs_complete_blockdevs() {
    local cur="$1"
    local devs=""
    if command -v lsblk &>/dev/null; then
        devs=$(lsblk -dpno NAME 2>/dev/null)
    fi
    if [[ -z "${devs}" ]]; then
        devs=$(compgen -G "/dev/sd?" "/dev/vd?" "/dev/nvme?n?" 2>/dev/null)
    fi
    COMPREPLY=( $(compgen -W "${devs}" -- "${cur}") )
}

_eggs_completions() {
    local cur prev cmd subcmd i word
    COMPREPLY=()
    cur="${COMP_WORDS[COMP_CWORD]}"
    prev="${COMP_WORDS[COMP_CWORD-1]}"

    local top_cmds="adapt cleanup completion config destroy detect export help kill krill mcp prerequisites produce status sysinstall tools version wizard"

    # Individua comando principale (cmd) ed eventuale sottocomando (subcmd)
    cmd=""
    subcmd=""
    for (( i=1; i < COMP_CWORD; i++ )); do
        word="${COMP_WORDS[i]}"
        [[ "${word}" == -* ]] && continue
        if [[ -z "${cmd}" ]]; then
            cmd="${word}"
        elif [[ -z "${subcmd}" ]]; then
            subcmd="${word}"
            break
        fi
    done

    # 1. Nessun comando ancora selezionato: completa i comandi top-level (o flag globali)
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
        --work-dir|--path|--target-dir|-t|--root|--target-root|--dir|-d)
            _eggs_complete_dirs "${cur}"
            return 0
            ;;
        --bin)
            type compopt &>/dev/null && compopt -o filenames 2>/dev/null
            COMPREPLY=( $(compgen -f -- "${cur}") )
            return 0
            ;;
        --output)
            _eggs_complete_isos "${cur}"
            return 0
            ;;
        --squashfs)
            _eggs_complete_squashfs "${cur}"
            return 0
            ;;
        --compression)
            COMPREPLY=( $(compgen -W "zstd xz gzip" -- "${cur}") )
            return 0
            ;;
        --engine)
            COMPREPLY=( $(compgen -W "auto calamares krill" -- "${cur}") )
            return 0
            ;;
        --fstype)
            COMPREPLY=( $(compgen -W "ext4 btrfs xfs f2fs" -- "${cur}") )
            return 0
            ;;
        --swap)
            COMPREPLY=( $(compgen -W "none small suspend file" -- "${cur}") )
            return 0
            ;;
        --device)
            _eggs_complete_blockdevs "${cur}"
            return 0
            ;;
        --user|-u)
            if [[ "${cmd}" == "tools" && "${subcmd}" == "skel" ]]; then
                COMPREPLY=( $(compgen -u -- "${cur}") )
                return 0
            fi
            ;;
    esac

    # 3. Completamento specifico per comando e sottocomando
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

        adapt|version)
            COMPREPLY=( $(compgen -W "--help -h" -- "${cur}") )
            return 0
            ;;

        config)
            COMPREPLY=( $(compgen -W "--show --help -h" -- "${cur}") )
            return 0
            ;;

        cleanup)
            if [[ "${cur}" == -* ]]; then
                COMPREPLY=( $(compgen -W "--work-dir --help -h" -- "${cur}") )
            else
                _eggs_complete_dirs "${cur}"
            fi
            return 0
            ;;

        destroy|kill)
            if [[ "${cur}" == -* ]]; then
                COMPREPLY=( $(compgen -W "--work-dir --path --help -h" -- "${cur}") )
            else
                _eggs_complete_dirs "${cur}"
            fi
            return 0
            ;;

        detect|status)
            if [[ "${cur}" == -* ]]; then
                COMPREPLY=( $(compgen -W "--root --label --help -h" -- "${cur}") )
            else
                _eggs_complete_dirs "${cur}"
            fi
            return 0
            ;;

        prerequisites|deps)
            COMPREPLY=( $(compgen -W "-y --yes --dry-run --root --help -h" -- "${cur}") )
            return 0
            ;;

        produce)
            COMPREPLY=( $(compgen -W "--work-dir --path --target-dir -t --output --prefix --label --compression --clone --crypted --wizard -w --user --password -y --yes --anonymous --dry-run --keep-work --tmpfs --help -h" -- "${cur}") )
            return 0
            ;;

        wizard)
            COMPREPLY=( $(compgen -W "--path --work-dir --anonymous --help -h" -- "${cur}") )
            return 0
            ;;

        sysinstall|install|krill)
            local sys_flags="--engine --unattended -u --device --fstype --swap --hostname --user --password --root-password --autologin --squashfs --no-poweroff --no-countdown --finalize --target-root --anonymous --dry-run --help -h"
            if [[ "${cur}" == -* ]]; then
                COMPREPLY=( $(compgen -W "${sys_flags}" -- "${cur}") )
            elif [[ "${cmd}" != "krill" && -z "${subcmd}" ]]; then
                COMPREPLY=( $(compgen -W "auto calamares krill" -- "${cur}") )
            fi
            return 0
            ;;

        export)
            if [[ -z "${subcmd}" ]]; then
                if [[ "${cur}" == -* ]]; then
                    COMPREPLY=( $(compgen -W "--help -h" -- "${cur}") )
                else
                    COMPREPLY=( $(compgen -W "iso pkg log" -- "${cur}") )
                fi
                return 0
            fi
            case "${subcmd}" in
                iso)
                    COMPREPLY=( $(compgen -W "--clean --host --dest --prefix --help -h" -- "${cur}") )
                    ;;
                pkg)
                    COMPREPLY=( $(compgen -W "--clean --host --dest --bin --help -h" -- "${cur}") )
                    ;;
                log)
                    COMPREPLY=( $(compgen -W "--user -u --ip -i --dir -d --help -h" -- "${cur}") )
                    ;;
            esac
            return 0
            ;;

        mcp)
            if [[ -z "${subcmd}" ]]; then
                if [[ "${cur}" == -* ]]; then
                    COMPREPLY=( $(compgen -W "--help -h" -- "${cur}") )
                else
                    COMPREPLY=( $(compgen -W "start stop status enable disable" -- "${cur}") )
                fi
            else
                COMPREPLY=( $(compgen -W "--help -h" -- "${cur}") )
            fi
            return 0
            ;;

        tools)
            if [[ -z "${subcmd}" ]]; then
                if [[ "${cur}" == -* ]]; then
                    COMPREPLY=( $(compgen -W "--help -h" -- "${cur}") )
                else
                    COMPREPLY=( $(compgen -W "clean grub40 repo skel" -- "${cur}") )
                fi
                return 0
            fi
            case "${subcmd}" in
                clean)
                    COMPREPLY=( $(compgen -W "--verbose -v --help -h" -- "${cur}") )
                    ;;
                grub40)
                    if [[ "${cur}" == -* ]]; then
                        COMPREPLY=( $(compgen -W "--write -w --help -h" -- "${cur}") )
                    else
                        _eggs_complete_isos "${cur}"
                    fi
                    ;;
                repo)
                    if [[ "${cur}" == -* ]]; then
                        COMPREPLY=( $(compgen -W "--help -h" -- "${cur}") )
                    else
                        COMPREPLY=( $(compgen -W "add rm" -- "${cur}") )
                    fi
                    ;;
                skel)
                    COMPREPLY=( $(compgen -W "--user -u --help -h" -- "${cur}") )
                    ;;
            esac
            return 0
            ;;
    esac
}

complete -F _eggs_completions eggs
`
}

// ZshCompletionScript restituisce lo script di completamento Zsh per eggs.
func ZshCompletionScript() string {
	return `#compdef eggs

_eggs() {
    local -a commands
    commands=(
        'adapt:Adapt the video resolution to the Virtual Machine window'
        'cleanup:Safely unmount active mounts under workDir via Eternit'
        'completion:Generate or install shell completion scripts (bash, zsh, fish)'
        'config:View and edit penguins-eggs configuration'
        'destroy:Free the nest and unmount filesystems'
        'detect:Detect distro drivers, boot parameters, network and storage'
        'export:Export artifacts (iso, pkg, log) to a remote Proxmox storage'
        'help:Help about any command'
        'kill:Alias for destroy (penguins-eggs compatibility)'
        'krill:Launch the Krill TUI system installer'
        'mcp:Model Context Protocol (MCP) server management for AI agents'
        'prerequisites:Check and install required host packages'
        'produce:Start a system remastering (ISO production)'
        'sysinstall:Launch the system installer (GUI or TUI)'
        'tools:Useful tools for maintenance and system management'
        'version:Print the version number of eggs'
        'wizard:Interactive wizard to configure and launch system remastering'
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
        config)
            _arguments '--show[Print current configuration]' '--help[Show help]'
            ;;
        cleanup|destroy|kill)
            _arguments '--work-dir[Working directory]:dir:_files -/' '--path[Alias for --work-dir]:dir:_files -/' '*:dir:_files -/'
            ;;
        detect|status)
            _arguments '--root[Root directory]:dir:_files -/' '--label[ISO volume label]:label:' '*:dir:_files -/'
            ;;
        prerequisites|deps)
            _arguments '-y[Assume yes]' '--yes[Assume yes]' '--dry-run[Only list missing packages]' '--root[Root directory]:dir:_files -/'
            ;;
        produce)
            _arguments \
                '--work-dir[Working directory]:dir:_files -/' \
                '--path[Alias for --work-dir]:dir:_files -/' \
                '--target-dir[External target directory]:dir:_files -/' \
                '--output[Output ISO file]:iso:_files -g "*.iso"' \
                '--prefix[ISO filename prefix]:prefix:' \
                '--label[ISO9660 volume label]:label:' \
                '--compression[SquashFS compression]:algo:(zstd xz gzip)' \
                '--clone[Preserve host users and /home]' \
                '--crypted[Preserve host users and /home in a LUKS2-encrypted container]' \
                '--wizard[Launch interactive wizard]' \
                '--user[Live username]:user:' \
                '--password[Live password]:pass:' \
                '-y[Assume yes]' \
                '--anonymous[Opt out of anonymous census telemetry]' \
                '--dry-run[Preflight only]' \
                '--keep-work[Keep isodir]' \
                '--tmpfs[Mount tmpfs on liveroot/tmp]'
            ;;
        sysinstall|install|krill)
            _arguments \
                '1:engine:(auto calamares krill)' \
                '--engine[Installer engine]:engine:(auto calamares krill)' \
                '--unattended[Non-interactive Krill install]' \
                '--device[Target disk]:dev:_files -g "/dev/*"' \
                '--fstype[Root filesystem]:fs:(ext4 btrfs xfs f2fs)' \
                '--swap[Swap mode]:swap:(none small suspend file)' \
                '--hostname[Target hostname]:host:' \
                '--user[Target user]:user:' \
                '--squashfs[Source SquashFS]:sfs:_files' \
                '--no-poweroff[Do not reboot after unattended install]' \
                '--no-countdown[Skip initial countdown]' \
                '--finalize[Finalize installed root]' \
                '--target-root[Target root path]:dir:_files -/' \
                '--anonymous[Opt out of anonymous census telemetry]' \
                '--dry-run[Validate plan without writing]'
            ;;
        export)
            if (( CURRENT == 3 )); then
                _values 'export subcommand' iso pkg log
            else
                case "${words[3]}" in
                    iso) _arguments '--clean[Remove previous matching ISOs]' '--host[Remote SSH host]:host:' '--dest[Remote destination]:dir:' '--prefix[Custom ISO prefix]:prefix:' ;;
                    pkg) _arguments '--clean[Remove previous binaries]' '--host[Remote SSH host]:host:' '--dest[Remote destination]:dir:' '--bin[Local eggs binary]:file:_files' ;;
                    log) _arguments '--user[SSH user]:user:' '--ip[Remote IP]:ip:' '--dir[Remote directory]:dir:' ;;
                esac
            fi
            ;;
        mcp)
            if (( CURRENT == 3 )); then
                _values 'mcp subcommand' start stop status enable disable
            fi
            ;;
        tools)
            if (( CURRENT == 3 )); then
                _values 'tools subcommand' clean grub40 repo skel
            else
                case "${words[3]}" in
                    clean) _arguments '--verbose[Verbose output]' '-v[Verbose output]' ;;
                    grub40) _arguments '--write[Write to /etc/grub.d/40_custom]' '-w[Write to 40_custom]' '*:iso:_files -g "*.iso"' ;;
                    repo) _values 'repo action' add rm ;;
                    skel) _arguments '--user[Source desktop user]:user:_users' '-u[Source desktop user]:user:_users' ;;
                esac
            fi
            ;;
        wizard)
            _arguments '--path[Working directory]:dir:_files -/' '--work-dir[Working directory]:dir:_files -/' '--anonymous[Opt out of anonymous census telemetry]'
            ;;
    esac
}

_eggs "$@"
`
}

// FishCompletionScript restituisce lo script di completamento Fish per eggs.
func FishCompletionScript() string {
	return `# fish completion for penguins-eggs (eggs)
complete -c eggs -f

# Top-level commands
complete -c eggs -n "__fish_use_subcommand" -a "adapt" -d "Adapt VM display resolution"
complete -c eggs -n "__fish_use_subcommand" -a "cleanup" -d "Safely unmount active mounts under workDir"
complete -c eggs -n "__fish_use_subcommand" -a "completion" -d "Generate or install shell completions"
complete -c eggs -n "__fish_use_subcommand" -a "config" -d "View and edit configuration"
complete -c eggs -n "__fish_use_subcommand" -a "destroy" -d "Free the nest and unmount filesystems"
complete -c eggs -n "__fish_use_subcommand" -a "detect" -d "System and live diagnostics"
complete -c eggs -n "__fish_use_subcommand" -a "export" -d "Export artifacts to Proxmox"
complete -c eggs -n "__fish_use_subcommand" -a "help" -d "Show help for any command"
complete -c eggs -n "__fish_use_subcommand" -a "kill" -d "Alias for destroy"
complete -c eggs -n "__fish_use_subcommand" -a "krill" -d "Launch Krill TUI installer"
complete -c eggs -n "__fish_use_subcommand" -a "mcp" -d "MCP server management"
complete -c eggs -n "__fish_use_subcommand" -a "prerequisites" -d "Check required packages"
complete -c eggs -n "__fish_use_subcommand" -a "produce" -d "Start a system remastering"
complete -c eggs -n "__fish_use_subcommand" -a "sysinstall" -d "Launch the system installer"
complete -c eggs -n "__fish_use_subcommand" -a "tools" -d "Maintenance and packaging tools"
complete -c eggs -n "__fish_use_subcommand" -a "version" -d "Print version"
complete -c eggs -n "__fish_use_subcommand" -a "wizard" -d "Interactive remastering wizard"

# Subcommands
complete -c eggs -n "__fish_seen_subcommand_from completion; and not __fish_seen_subcommand_from bash zsh fish" -a "bash zsh fish" -d "Target shell"
complete -c eggs -n "__fish_seen_subcommand_from completion" -l install -d "Install completion scripts system-wide"
complete -c eggs -n "__fish_seen_subcommand_from completion" -l root -r -a "(__fish_complete_directories)" -d "Target root directory for --install"
complete -c eggs -n "__fish_seen_subcommand_from config" -l show -d "Print current configuration"
complete -c eggs -n "__fish_seen_subcommand_from tools; and not __fish_seen_subcommand_from clean grub40 repo skel" -a "clean grub40 repo skel"
complete -c eggs -n "__fish_seen_subcommand_from repo" -a "add rm"
complete -c eggs -n "__fish_seen_subcommand_from export; and not __fish_seen_subcommand_from iso pkg log" -a "iso pkg log"
complete -c eggs -n "__fish_seen_subcommand_from mcp; and not __fish_seen_subcommand_from start stop status enable disable" -a "start stop status enable disable"
complete -c eggs -n "__fish_seen_subcommand_from sysinstall; and not __fish_seen_subcommand_from auto calamares krill" -a "auto calamares krill"

# Produce flags
complete -c eggs -n "__fish_seen_subcommand_from produce" -l compression -xa "zstd xz gzip"
complete -c eggs -n "__fish_seen_subcommand_from produce" -l clone -d "Preserve host users and /home"
complete -c eggs -n "__fish_seen_subcommand_from produce" -l crypted -d "Preserve users and /home in a LUKS2-encrypted container"
complete -c eggs -n "__fish_seen_subcommand_from produce" -l wizard -s w -d "Interactive 3-step wizard"
complete -c eggs -n "__fish_seen_subcommand_from produce" -l dry-run -d "Preflight check only"
complete -c eggs -n "__fish_seen_subcommand_from produce" -l anonymous -d "Opt out of anonymous census telemetry"
complete -c eggs -n "__fish_seen_subcommand_from produce" -s y -l yes -d "Install missing prerequisites automatically"

# Wizard flags
complete -c eggs -n "__fish_seen_subcommand_from wizard" -l anonymous -d "Opt out of anonymous census telemetry"

# Sysinstall / krill flags
complete -c eggs -n "__fish_seen_subcommand_from sysinstall krill" -l engine -xa "auto calamares krill"
complete -c eggs -n "__fish_seen_subcommand_from sysinstall krill" -l fstype -xa "ext4 btrfs xfs f2fs"
complete -c eggs -n "__fish_seen_subcommand_from sysinstall krill" -l swap -xa "none small suspend file"
complete -c eggs -n "__fish_seen_subcommand_from sysinstall krill" -l unattended -s u -d "Non-interactive Krill install"
complete -c eggs -n "__fish_seen_subcommand_from sysinstall krill" -l anonymous -d "Opt out of anonymous census telemetry"
complete -c eggs -n "__fish_seen_subcommand_from sysinstall krill" -l dry-run -d "Validate plan without modifying disks"
`
}

// WriteShellCompletions scrive gli script di completamento (bash, zsh, fish) sotto rootDir
// (es. "/" per l'installazione di sistema o stageDir durante 'eggs tools build').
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

// InstallSystemCompletions installa gli script di autocompletamento nel sistema ("/")
// per bash (e, se richiesto con allShells=true, anche zsh e fish).
func InstallSystemCompletions(shell string, rootDir string, out io.Writer) error {
	if rootDir == "" {
		rootDir = "/"
	}
	if rootDir == "/" && os.Geteuid() != 0 {
		return fmt.Errorf("l'installazione globale dei completamenti richiede privilegi di root (usa 'sudo eggs completion --install')")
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
			fmt.Fprintf(out, "==> Completion %s installata in %s\n", item.name, dest)
		}
	}
	return nil
}
