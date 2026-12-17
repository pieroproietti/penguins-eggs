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

// BashCompletionScript returns the complete Bash autocompletion script
// for all eggs commands, subcommands, flags, enum values, and file/directory paths.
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

    local top_cmds="adapt cleanup config destroy export help krill mcp produce sysinstall tools uninstall version"

    # Identify primary command (cmd) and optional subcommand (subcmd)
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

    # 1. No command selected yet: complete top-level commands (or global flags)
    if [[ -z "${cmd}" ]]; then
        if [[ "${cur}" == -* ]]; then
            COMPREPLY=( $(compgen -W "--help -h --version -v" -- "${cur}") )
        else
            COMPREPLY=( $(compgen -W "${top_cmds}" -- "${cur}") )
        fi
        return 0
    fi

    # 2. Complete arguments for flags that take a value
    case "${prev}" in
        --work-dir|--target-dir|-t|--root|--target-root|--dir|-d)
            _eggs_complete_dirs "${cur}"
            return 0
            ;;
        --prefix)
            if [[ "${cmd}" == "uninstall" ]]; then
                _eggs_complete_dirs "${cur}"
                return 0
            fi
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

    # 3. Command- and subcommand-specific completion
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
            COMPREPLY=( $(compgen -W "--show --json --set --help -h" -- "${cur}") )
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

        destroy)
            if [[ "${cur}" == -* ]]; then
                COMPREPLY=( $(compgen -W "--work-dir --help -h" -- "${cur}") )
            else
                _eggs_complete_dirs "${cur}"
            fi
            return 0
            ;;

        detect|status)
            if [[ "${cur}" == -* ]]; then
                COMPREPLY=( $(compgen -W "--root --label --json --help -h" -- "${cur}") )
            else
                _eggs_complete_dirs "${cur}"
            fi
            return 0
            ;;

        produce)
            COMPREPLY=( $(compgen -W "--work-dir --target-dir -t --output --prefix --label --compression --clone --crypted --user --password -y --yes --anonymous --dry-run --keep-work --tmpfs --help -h" -- "${cur}") )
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
                    COMPREPLY=( $(compgen -W "--all -a --clean --host --dest --bin --help -h" -- "${cur}") )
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
                    COMPREPLY=( $(compgen -W "clean grub40 skel" -- "${cur}") )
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
                skel)
                    COMPREPLY=( $(compgen -W "--user -u --help -h" -- "${cur}") )
                    ;;
            esac
            return 0
            ;;

        uninstall)
            COMPREPLY=( $(compgen -W "--purge --prefix --usr-bin --root --help -h" -- "${cur}") )
            return 0
            ;;
    esac
}

complete -F _eggs_completions eggs
`
}

// ZshCompletionScript returns the Zsh completion script for eggs.
func ZshCompletionScript() string {
	return `#compdef eggs

_eggs() {
    local -a commands
    commands=(
        'adapt:Adapt the video resolution to the Virtual Machine window'
        'cleanup:Safely unmount active mounts under workDir via Eternit'
        'config:View and edit penguins-eggs configuration'
        'destroy:Free the nest and unmount filesystems'
        'export:Export artifacts (iso, pkg, log) to a remote Proxmox storage'
        'help:Help about any command'
        'krill:Launch the Krill TUI system installer'
        'mcp:Model Context Protocol (MCP) server management for AI agents'
        'produce:Start a system remastering (ISO production)'
        'sysinstall:Launch the system installer (GUI or TUI)'
        'tools:Useful tools for maintenance and system management'
        'uninstall:Remove eggs, chef, wizard, completions, and ~/.chef cache'
        'version:Print the version number of eggs'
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
            _arguments '--show[Print current configuration]' '--json[Print current configuration as JSON]' '*--set[Set key=value]:pair:' '--help[Show help]'
            ;;
        cleanup|destroy)
            _arguments '--work-dir[Working directory]:dir:_files -/' '*:dir:_files -/'
            ;;
        detect|status)
            _arguments '--root[Root directory]:dir:_files -/' '--label[ISO volume label]:label:' '--json[Output diagnostics as JSON]' '*:dir:_files -/'
            ;;
        produce)
            _arguments \
                '--work-dir[Working directory]:dir:_files -/' \
                '--target-dir[External target directory]:dir:_files -/' \
                '--output[Output ISO file]:iso:_files -g "*.iso"' \
                '--prefix[ISO filename prefix]:prefix:' \
                '--label[ISO9660 volume label]:label:' \
                '--compression[SquashFS compression]:algo:(zstd xz gzip)' \
                '--clone[Preserve host users and /home]' \
                '--crypted[Preserve host users and /home in a LUKS2-encrypted container]' \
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
                    pkg) _arguments '--all[Export packages for all architectures]' '-a[Export packages for all architectures]' '--clean[Remove previous packages]' '--host[Remote SSH host]:host:' '--dest[Remote destination]:dir:' '--bin[Local eggs-setup package or directory]:file:_files' ;;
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
                _values 'tools subcommand' clean grub40 skel
            else
                case "${words[3]}" in
                    clean) _arguments '--verbose[Verbose output]' '-v[Verbose output]' ;;
                    grub40) _arguments '--write[Write to /etc/grub.d/40_custom]' '-w[Write to 40_custom]' '*:iso:_files -g "*.iso"' ;;
                    skel) _arguments '--user[Source desktop user]:user:_users' '-u[Source desktop user]:user:_users' ;;
                esac
            fi
            ;;
        uninstall)
            _arguments \
                '--purge[Also remove /etc/penguins-eggs.d configuration directory]' \
                '--prefix[Target installation directory]:dir:_files -/' \
                '--usr-bin[Target /usr/bin explicitly]' \
                '--root[Target root directory]:dir:_files -/' \
                '--help[Show help]' \
                '-h[Show help]'
            ;;
    esac
}

_eggs "$@"
`
}

// FishCompletionScript returns the Fish completion script for eggs.
func FishCompletionScript() string {
	return `# fish completion for penguins-eggs (eggs)
complete -c eggs -f

# Top-level commands
complete -c eggs -n "__fish_use_subcommand" -a "adapt" -d "Adapt VM display resolution"
complete -c eggs -n "__fish_use_subcommand" -a "cleanup" -d "Safely unmount active mounts under workDir"
complete -c eggs -n "__fish_use_subcommand" -a "config" -d "View and edit configuration"
complete -c eggs -n "__fish_use_subcommand" -a "destroy" -d "Free the nest and unmount filesystems"
complete -c eggs -n "__fish_use_subcommand" -a "export" -d "Export artifacts to Proxmox"
complete -c eggs -n "__fish_use_subcommand" -a "help" -d "Show help for any command"
complete -c eggs -n "__fish_use_subcommand" -a "krill" -d "Launch Krill TUI installer"
complete -c eggs -n "__fish_use_subcommand" -a "mcp" -d "MCP server management"
complete -c eggs -n "__fish_use_subcommand" -a "produce" -d "Start a system remastering"
complete -c eggs -n "__fish_use_subcommand" -a "sysinstall" -d "Launch the system installer"
complete -c eggs -n "__fish_use_subcommand" -a "tools" -d "Useful tools for maintenance and system management"
complete -c eggs -n "__fish_use_subcommand" -a "uninstall" -d "Remove eggs, chef, wizard, completions, and ~/.chef cache"
complete -c eggs -n "__fish_use_subcommand" -a "version" -d "Print version"

# Subcommands
complete -c eggs -n "__fish_seen_subcommand_from completion; and not __fish_seen_subcommand_from bash zsh fish" -a "bash zsh fish" -d "Target shell"
complete -c eggs -n "__fish_seen_subcommand_from completion" -l install -d "Install completion scripts system-wide"
complete -c eggs -n "__fish_seen_subcommand_from completion" -l root -r -a "(__fish_complete_directories)" -d "Target root directory for --install"
complete -c eggs -n "__fish_seen_subcommand_from config" -l show -d "Print current configuration"
complete -c eggs -n "__fish_seen_subcommand_from config" -l json -d "Print current configuration as JSON"
complete -c eggs -n "__fish_seen_subcommand_from config" -l set -r -d "Set key=value non-interactively"
complete -c eggs -n "__fish_seen_subcommand_from detect status" -l json -d "Output diagnostics as JSON"
complete -c eggs -n "__fish_seen_subcommand_from tools; and not __fish_seen_subcommand_from clean grub40 skel" -a "clean grub40 skel"
complete -c eggs -n "__fish_seen_subcommand_from export; and not __fish_seen_subcommand_from iso pkg log" -a "iso pkg log"
complete -c eggs -n "__fish_seen_subcommand_from export; and __fish_seen_subcommand_from pkg" -l all -s a -d "Export eggs-setup packages for all architectures"
complete -c eggs -n "__fish_seen_subcommand_from export; and __fish_seen_subcommand_from iso pkg" -l clean -d "Remove previous artifacts on remote server"
complete -c eggs -n "__fish_seen_subcommand_from export; and __fish_seen_subcommand_from iso pkg" -l host -r -d "Remote SSH user@host"
complete -c eggs -n "__fish_seen_subcommand_from export; and __fish_seen_subcommand_from iso pkg" -l dest -r -d "Remote destination directory"
complete -c eggs -n "__fish_seen_subcommand_from export; and __fish_seen_subcommand_from pkg" -l bin -r -F -d "Local eggs-setup package or directory"
complete -c eggs -n "__fish_seen_subcommand_from mcp; and not __fish_seen_subcommand_from start stop status enable disable" -a "start stop status enable disable"
complete -c eggs -n "__fish_seen_subcommand_from sysinstall; and not __fish_seen_subcommand_from auto calamares krill" -a "auto calamares krill"

# Produce flags
complete -c eggs -n "__fish_seen_subcommand_from produce" -l compression -xa "zstd xz gzip"
complete -c eggs -n "__fish_seen_subcommand_from produce" -l clone -d "Preserve host users and /home"
complete -c eggs -n "__fish_seen_subcommand_from produce" -l crypted -d "Preserve users and /home in a LUKS2-encrypted container"
complete -c eggs -n "__fish_seen_subcommand_from produce" -l dry-run -d "Preflight check only"
complete -c eggs -n "__fish_seen_subcommand_from produce" -l anonymous -d "Opt out of anonymous census telemetry"
complete -c eggs -n "__fish_seen_subcommand_from produce" -s y -l yes -d "Install missing prerequisites automatically"

# Sysinstall / krill flags
complete -c eggs -n "__fish_seen_subcommand_from sysinstall krill" -l engine -xa "auto calamares krill"
complete -c eggs -n "__fish_seen_subcommand_from sysinstall krill" -l fstype -xa "ext4 btrfs xfs f2fs"
complete -c eggs -n "__fish_seen_subcommand_from sysinstall krill" -l swap -xa "none small suspend file"
complete -c eggs -n "__fish_seen_subcommand_from sysinstall krill" -l unattended -s u -d "Non-interactive Krill install"
complete -c eggs -n "__fish_seen_subcommand_from sysinstall krill" -l anonymous -d "Opt out of anonymous census telemetry"
complete -c eggs -n "__fish_seen_subcommand_from sysinstall krill" -l dry-run -d "Validate plan without modifying disks"

# Uninstall flags
complete -c eggs -n "__fish_seen_subcommand_from uninstall" -l purge -d "Also remove /etc/penguins-eggs.d"
complete -c eggs -n "__fish_seen_subcommand_from uninstall" -l prefix -r -a "(__fish_complete_directories)" -d "Target installation directory"
complete -c eggs -n "__fish_seen_subcommand_from uninstall" -l usr-bin -d "Target /usr/bin explicitly"
complete -c eggs -n "__fish_seen_subcommand_from uninstall" -l root -r -a "(__fish_complete_directories)" -d "Target root directory"
`
}

// WriteShellCompletions writes completion scripts (bash, zsh, fish) under rootDir.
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

// InstallSystemCompletions installs shell autocompletion scripts into the system ("/")
// for bash, zsh, and fish (or a specific shell when requested).
func InstallSystemCompletions(shell string, rootDir string, out io.Writer) error {
	if rootDir == "" {
		rootDir = "/"
	}
	if rootDir == "/" && os.Geteuid() != 0 {
		return fmt.Errorf("system-wide completion installation requires root privileges (use 'sudo eggs completion --install')")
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
		return fmt.Errorf("unsupported shell: %q (valid values: bash, zsh, fish)", shell)
	}

	for _, item := range list {
		dest := filepath.Join(rootDir, strings.TrimPrefix(item.sysPath, "/"))
		if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
			return fmt.Errorf("failed to create directory %s: %w", filepath.Dir(dest), err)
		}
		if err := os.WriteFile(dest, []byte(item.content), 0644); err != nil {
			return fmt.Errorf("failed to write %s: %w", dest, err)
		}
		if out != nil {
			fmt.Fprintf(out, "==> Installed %s completion to %s\n", item.name, dest)
		}
	}
	return nil
}
