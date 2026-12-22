package cli

import (
	"errors"
	"flag"
	"io"
	"strings"
)

func printCompletionUsage(w io.Writer) {
	write(w,
		"Usage: diffotter completion (bash|zsh|fish)",
		"",
		"Write a shell completion script for diffotter to stdout.",
		"Exit codes: 0 generated, 2 invalid input.",
	)
}

const bashCompletionScript = `# bash completion for diffotter
_diffotter() {
  local cur prev cmd
  COMPREPLY=()
  cur="${COMP_WORDS[COMP_CWORD]}"
  prev="${COMP_WORDS[COMP_CWORD-1]}"
  cmd="${COMP_WORDS[1]}"

  local commands="init diff review config doctor setup eval pilot webhook worker snapshots installations migrate retention api ui status version completion help"

  if [[ ${COMP_CWORD} -eq 1 ]]; then
    COMPREPLY=( $(compgen -W "${commands}" -- "${cur}") )
    return 0
  fi

  case "${cmd}" in
    review)
      COMPREPLY=( $(compgen -W "--working-tree --staged --base --pr --api-url --workspace --rerun --format --fail-on --config --model --mira --mira-command --mira-timeout --provider-url --fallback-model --fallback-provider-url --allow-private-http --provider-timeout --max-patch-bytes --max-findings --quiet -q --help" -- "${cur}") )
      ;;
    diff)
      COMPREPLY=( $(compgen -W "--staged --base --help" -- "${cur}") )
      ;;
    init)
      COMPREPLY=( $(compgen -W "--output --preset --fail-on --force --help" -- "${cur}") )
      ;;
    config)
      if [[ ${COMP_CWORD} -eq 2 ]]; then
        COMPREPLY=( $(compgen -W "validate help" -- "${cur}") )
      else
        COMPREPLY=( $(compgen -W "--config --format --help" -- "${cur}") )
      fi
      ;;
    doctor)
      COMPREPLY=( $(compgen -W "--online --config --dsn --format --help" -- "${cur}") )
      ;;
    setup)
      COMPREPLY=( $(compgen -W "--format --dsn --github-installation-id --config --interactive --write-config --help" -- "${cur}") )
      ;;
    eval)
      COMPREPLY=( $(compgen -W "--manifest --config --format --engine --build --ledger --export --model --provider-url --fallback-model --fallback-provider-url --allow-private-http --provider-timeout --help" -- "${cur}") )
      ;;
    pilot)
      COMPREPLY=( $(compgen -W "pair compare annotate help" -- "${cur}") )
      ;;
    webhook)
      COMPREPLY=( $(compgen -W "serve --store --dsn --config --auto-migrate --addr --max-bytes --help" -- "${cur}") )
      ;;
    worker)
      COMPREPLY=( $(compgen -W "--store --dsn --config --auto-migrate --watch --poll-interval --policy --max-patch-bytes --model --mira --mira-command --mira-timeout --provider-url --provider-timeout --allow-private-http --fallback-model --fallback-provider-url --publish-enabled --auto-publish-mode --help" -- "${cur}") )
      ;;
    snapshots|installations|migrate)
      COMPREPLY=( $(compgen -W "--dsn --config --format --help" -- "${cur}") )
      ;;
    retention)
      if [[ ${COMP_CWORD} -eq 2 ]]; then
        COMPREPLY=( $(compgen -W "prune export delete-repo help" -- "${cur}") )
      else
        COMPREPLY=( $(compgen -W "--dsn --config --older-than --apply --repo --confirm --format --help" -- "${cur}") )
      fi
      ;;
    api|ui)
      COMPREPLY=( $(compgen -W "serve --dsn --config --auto-migrate --demo --local --staged --base --policy --listen --cors-origin --help" -- "${cur}") )
      ;;
    status)
      COMPREPLY=( $(compgen -W "--dsn --api-url --config --format --help" -- "${cur}") )
      ;;
    completion)
      COMPREPLY=( $(compgen -W "bash zsh fish" -- "${cur}") )
      ;;
    version)
      COMPREPLY=( $(compgen -W "--format --help" -- "${cur}") )
      ;;
  esac
  return 0
}
complete -F _diffotter diffotter
`

const zshCompletionScript = `#compdef diffotter
_diffotter() {
  local -a commands
  commands=(
    'init:Create a starter .diffotter.json policy file'
    'diff:Write a unified diff for local changes'
    'review:Review local changes or a PR via API'
    'config:Validate the local review policy'
    'doctor:Check local Git, policy, DB, and provider setup'
    'setup:Configure or verify a DiffOtter instance'
    'eval:Run an offline evaluation manifest'
    'pilot:Pair, compare, or annotate pilot ledgers'
    'webhook:Run the GitHub webhook ingress endpoint'
    'worker:Process stored GitHub webhook deliveries'
    'snapshots:List stored snapshots with latest run state'
    'installations:List registered GitHub App installations'
    'migrate:Apply embedded Postgres migrations'
    'retention:Prune, export, or delete repository data'
    'api:Serve the HTTP API and Review Desk'
    'ui:Launch the embedded Review Desk web UI'
    'status:Inspect a review run'
    'version:Print version and schema compatibility'
    'completion:Generate shell completion scripts'
    'help:Show command help'
  )

  if (( CURRENT == 2 )); then
    _describe 'command' commands
    return
  fi

  case "$words[2]" in
    completion)
      _values 'shell' bash zsh fish
      ;;
    review)
      _arguments '--working-tree' '--staged' '--base[base ref]:ref:' '--pr[pull request URL or owner/repo#n]:pr:' '--api-url[API URL]:url:' '--workspace[workspace]:ws:' '--rerun' '--format[output format]:format:(text json markdown sarif prompt)' '--fail-on[threshold]:sev:(none info warning error)' '--config[config path]:file:_files' '--model[provider model]:model:' '--mira' '--quiet' '-q' '--help'
      ;;
    retention)
      if (( CURRENT == 3 )); then
        _values 'subcommand' prune export delete-repo
      else
        _arguments '--dsn[Postgres DSN]:dsn:' '--config[config path]:file:_files' '--older-than[duration]:dur:' '--apply' '--repo[owner/repo]:repo:' '--confirm[confirm owner/repo]:repo:' '--format[format]:format:(text json)' '--help'
      fi
      ;;
    *)
      _arguments '--dsn[Postgres DSN]:dsn:' '--config[config path]:file:_files' '--format[format]:format:(text json)' '--help'
      ;;
  esac
}
compdef _diffotter diffotter
`

const fishCompletionScript = `# fish completion for diffotter
set -l commands init diff review config doctor setup eval pilot webhook worker snapshots installations migrate retention api ui status version completion help

complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a init -d "Create a starter .diffotter.json policy file"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a diff -d "Write a unified diff for local changes"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a review -d "Review local changes or a PR via API"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a config -d "Validate the local review policy"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a doctor -d "Check Git, policy, DB, and provider setup"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a setup -d "Configure or verify a DiffOtter instance"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a eval -d "Run an offline evaluation manifest"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a pilot -d "Pair, compare, or annotate pilot ledgers"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a webhook -d "Run the GitHub webhook ingress"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a worker -d "Process stored webhook deliveries"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a snapshots -d "List stored snapshots"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a installations -d "List GitHub App installations"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a migrate -d "Apply embedded Postgres migrations"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a retention -d "Prune, export, or delete repository data"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a api -d "Serve the HTTP API and Review Desk"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a ui -d "Launch the embedded Review Desk web UI"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a status -d "Inspect a review run"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a version -d "Print version info"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a completion -d "Generate shell completion script"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a help -d "Show command help"

complete -c diffotter -f -n "__fish_seen_subcommand_from completion" -a "bash zsh fish"
complete -c diffotter -f -n "__fish_seen_subcommand_from retention" -a "prune export delete-repo"
complete -c diffotter -f -n "__fish_seen_subcommand_from pilot" -a "pair compare annotate"
complete -c diffotter -f -n "__fish_seen_subcommand_from config" -a "validate"
complete -c diffotter -f -n "__fish_seen_subcommand_from webhook" -a "serve"
complete -c diffotter -f -n "__fish_seen_subcommand_from api" -a "serve"
complete -c diffotter -n "__fish_seen_subcommand_from review" -l format -a "text json markdown sarif prompt"
complete -c diffotter -n "__fish_seen_subcommand_from review" -l fail-on -a "none info warning error"
complete -c diffotter -n "__fish_seen_subcommand_from review" -l pr -d "PR URL or owner/repo#number"
complete -c diffotter -n "__fish_seen_subcommand_from review" -l quiet -s q -d "Suppress non-error notices"
`

func runCompletion(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("completion", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printCompletionUsage(stderr) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 1 {
		printCompletionUsage(stderr)
		return 2
	}
	var script string
	switch strings.ToLower(strings.TrimSpace(fs.Arg(0))) {
	case "bash":
		script = bashCompletionScript
	case "zsh":
		script = zshCompletionScript
	case "fish":
		script = fishCompletionScript
	default:
		printf(stderr, "diffotter: unsupported shell %q (want bash, zsh, or fish)\n", fs.Arg(0))
		return 2
	}
	if _, err := io.WriteString(stdout, script); err != nil {
		printf(stderr, "diffotter: write completion: %v\n", err)
		return 1
	}
	return 0
}
