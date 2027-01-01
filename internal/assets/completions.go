package assets

import (
	"fmt"
	"strings"
)

const bashCompletion = `# bash completion for cloudvault
_cloudvault_completions() {
    local cur prev words cword
    cur="${COMP_WORDS[COMP_CWORD]}"
    prev="${COMP_WORDS[COMP_CWORD-1]}"

    local cmds="status start stop restart reload doctor logs tailscale webapp update config service completion install serve version help"
    if [[ ${COMP_CWORD} -eq 1 ]]; then
        COMPREPLY=( $(compgen -W "${cmds} --dashboard --server --tray --install --no-install --debug --logs --version --help" -- "${cur}") )
        return
    fi

    case "${COMP_WORDS[1]}" in
        status|doctor|version)
            COMPREPLY=( $(compgen -W "--json --help" -- "${cur}") )
            ;;
        start)
            COMPREPLY=( $(compgen -W "--user --system --help" -- "${cur}") )
            ;;
        logs)
            COMPREPLY=( $(compgen -W "-n --level --category -f --follow --json --help" -- "${cur}") )
            ;;
        tailscale)
            if [[ ${COMP_CWORD} -eq 2 ]]; then
                COMPREPLY=( $(compgen -W "status url enable disable https" -- "${cur}") )
            elif [[ "${COMP_WORDS[2]}" == "https" ]]; then
                COMPREPLY=( $(compgen -W "on off" -- "${cur}") )
            elif [[ "${COMP_WORDS[2]}" == "status" ]]; then
                COMPREPLY=( $(compgen -W "--json" -- "${cur}") )
            fi
            ;;
        webapp)
            COMPREPLY=( $(compgen -W "install remove" -- "${cur}") )
            ;;
        update)
            COMPREPLY=( $(compgen -W "--check --yes --help" -- "${cur}") )
            ;;
        config)
            if [[ ${COMP_CWORD} -eq 2 ]]; then
                COMPREPLY=( $(compgen -W "path show get set" -- "${cur}") )
            elif [[ "${COMP_WORDS[2]}" == "show" ]]; then
                COMPREPLY=( $(compgen -W "--json" -- "${cur}") )
            elif [[ "${COMP_WORDS[2]}" == "get" || "${COMP_WORDS[2]}" == "set" ]] && [[ ${COMP_CWORD} -eq 3 ]]; then
                COMPREPLY=( $(compgen -W "listen_addr storage_dir trash_dir trash_ttl_days storage_limit_mb disk_reserve_mb debug ignore_os_junk webapp_enabled update_check hardware_accel upload_workers upload_workers_mode rescan_minutes tailscale_enabled tailscale_https tailscale_hostname" -- "${cur}") )
            fi
            ;;
        service)
            if [[ ${COMP_CWORD} -eq 2 ]]; then
                COMPREPLY=( $(compgen -W "install uninstall boot unit" -- "${cur}") )
            elif [[ "${COMP_WORDS[2]}" == "install" || "${COMP_WORDS[2]}" == "unit" ]]; then
                COMPREPLY=( $(compgen -W "--user --system" -- "${cur}") )
            elif [[ "${COMP_WORDS[2]}" == "boot" ]]; then
                COMPREPLY=( $(compgen -W "on off" -- "${cur}") )
            fi
            ;;
        completion)
            COMPREPLY=( $(compgen -W "bash zsh fish" -- "${cur}") )
            ;;
        install)
            COMPREPLY=( $(compgen -W "--user --system --no-prompt --help" -- "${cur}") )
            ;;
        serve)
            COMPREPLY=( $(compgen -W "--addr --dir --trash-dir --password --storage-limit --disk-reserve --webapp --ignore-os-junk --debug --no-install" -- "${cur}") )
            ;;
        help)
            COMPREPLY=( $(compgen -W "${cmds}" -- "${cur}") )
            ;;
    esac
}
complete -F _cloudvault_completions cloudvault
`

const zshCompletion = `#compdef cloudvault

_cloudvault() {
    local -a commands
    commands=(
        'status:Show service, storage, and Tailscale status'
        'start:Start the CloudVault service'
        'stop:Stop the CloudVault service'
        'restart:Restart the CloudVault service'
        'reload:Live-reload configuration via SIGHUP'
        'doctor:Run health and diagnostic checks'
        'logs:Show recent application logs'
        'tailscale:Inspect or manage embedded Tailscale'
        'webapp:Install or remove the web app'
        'update:Check for updates and install them'
        'config:Inspect or update configuration'
        'service:Manage the systemd service unit'
        'completion:Print shell completion script'
        'install:Install binary, man page, desktop entry, and completions'
        'serve:Start CloudVault in headless server mode'
        'version:Show version and build metadata'
        'help:Show usage help'
    )

    _arguments -C \
        '1:command:->cmd' \
        '*::arg:->args'

    case "$state" in
        cmd)
            _describe -t commands 'cloudvault command' commands
            ;;
        args)
            case "$words[1]" in
                status|doctor|version)
                    _arguments '--json[Output as JSON]' '--help[Show help]'
                    ;;
                start)
                    _arguments '--user[Use rootless systemd user service]' '--system[Use system systemd service]'
                    ;;
                logs)
                    _arguments '-n[Max log entries]:limit:' '--level[Min level]:level:(debug info warn error)' '--category[Category filter]:cat:' '-f[Follow logs]' '--follow[Follow logs]' '--json[Output as JSON]'
                    ;;
                tailscale)
                    _values 'tailscale subcommand' status url enable disable https
                    ;;
                webapp)
                    _values 'webapp subcommand' install remove
                    ;;
                update)
                    _arguments '--check[Only check for an update]' '--yes[Install without confirmation]'
                    ;;
                config)
                    _values 'config subcommand' path show get set
                    ;;
                service)
                    _values 'service subcommand' install uninstall boot unit
                    ;;
                completion)
                    _values 'shell' bash zsh fish
                    ;;
                install)
                    _arguments '--user[Install for current user]' '--system[Install system-wide]' '--no-prompt[Skip interactive prompt]'
                    ;;
            esac
            ;;
    esac
}

_cloudvault "$@"
`

const fishCompletion = `# fish completion for cloudvault
set -l cmds status start stop restart reload doctor logs tailscale webapp update config service completion install serve version help

complete -c cloudvault -f
complete -c cloudvault -n "not __fish_seen_subcommand_from $cmds" -a status -d "Show service, storage, and Tailscale status"
complete -c cloudvault -n "not __fish_seen_subcommand_from $cmds" -a start -d "Start the CloudVault service"
complete -c cloudvault -n "not __fish_seen_subcommand_from $cmds" -a stop -d "Stop the CloudVault service"
complete -c cloudvault -n "not __fish_seen_subcommand_from $cmds" -a restart -d "Restart the CloudVault service"
complete -c cloudvault -n "not __fish_seen_subcommand_from $cmds" -a reload -d "Live-reload configuration via SIGHUP"
complete -c cloudvault -n "not __fish_seen_subcommand_from $cmds" -a doctor -d "Run health and diagnostic checks"
complete -c cloudvault -n "not __fish_seen_subcommand_from $cmds" -a logs -d "Show recent application logs"
complete -c cloudvault -n "not __fish_seen_subcommand_from $cmds" -a tailscale -d "Inspect or manage embedded Tailscale"
complete -c cloudvault -n "not __fish_seen_subcommand_from $cmds" -a webapp -d "Install or remove the web app"
complete -c cloudvault -n "not __fish_seen_subcommand_from $cmds" -a update -d "Check for updates and install them"
complete -c cloudvault -n "not __fish_seen_subcommand_from $cmds" -a config -d "Inspect or update configuration"
complete -c cloudvault -n "not __fish_seen_subcommand_from $cmds" -a service -d "Manage the systemd service unit"
complete -c cloudvault -n "not __fish_seen_subcommand_from $cmds" -a completion -d "Print shell completion script"
complete -c cloudvault -n "not __fish_seen_subcommand_from $cmds" -a install -d "Install binary, man page, desktop entry, and completions"
complete -c cloudvault -n "not __fish_seen_subcommand_from $cmds" -a serve -d "Start CloudVault in headless server mode"
complete -c cloudvault -n "not __fish_seen_subcommand_from $cmds" -a version -d "Show version and build metadata"
complete -c cloudvault -n "not __fish_seen_subcommand_from $cmds" -a help -d "Show usage help"

complete -c cloudvault -n "__fish_seen_subcommand_from status doctor version" -l json -d "Output JSON"
complete -c cloudvault -n "__fish_seen_subcommand_from update" -l check -d "Only check for an update"
complete -c cloudvault -n "__fish_seen_subcommand_from update" -l yes -d "Install without confirmation"
complete -c cloudvault -n "__fish_seen_subcommand_from start install" -l user -d "User scope (no sudo)"
complete -c cloudvault -n "__fish_seen_subcommand_from start install" -l system -d "System scope"
complete -c cloudvault -n "__fish_seen_subcommand_from completion" -a "bash zsh fish"
complete -c cloudvault -n "__fish_seen_subcommand_from tailscale" -a "status url enable disable https"
complete -c cloudvault -n "__fish_seen_subcommand_from webapp" -a "install remove"
complete -c cloudvault -n "__fish_seen_subcommand_from config" -a "path show get set"
complete -c cloudvault -n "__fish_seen_subcommand_from service" -a "install uninstall boot unit"
`

// Completion returns the completion script for bash, zsh, or fish.
func Completion(shell string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(shell)) {
	case "bash":
		return bashCompletion, nil
	case "zsh":
		return zshCompletion, nil
	case "fish":
		return fishCompletion, nil
	default:
		return "", fmt.Errorf("unsupported shell %q (supported: bash, zsh, fish)", shell)
	}
}

// SupportedShells lists the shells Completion supports.
func SupportedShells() []string {
	return []string{"bash", "zsh", "fish"}
}
