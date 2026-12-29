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

  local commands="init diff review config doctor setup eval pilot webhook worker snapshots usage audit installations deliveries principal migrate retention api ui status handoff impact release-notes checks verify tools outbox mcp hook quality version completion help login logout whoami profile server events local repos runs findings notes policy workspace settings providers budget stats stack connect"

  if [[ ${COMP_CWORD} -eq 1 ]]; then
    COMPREPLY=( $(compgen -W "${commands}" -- "${cur}") )
    return 0
  fi

  case "${cmd}" in
    review)
      COMPREPLY=( $(compgen -W "--working-tree --staged --base --pr --api-url --workspace --rerun --format --fail-on --config --sarif-in --model --local-command --local-command-timeout --provider-url --fallback-model --fallback-provider-url --allow-private-http --provider-timeout --support-model --support-url --support-timeout --support-max-findings --support-allow-private-http --max-patch-bytes --max-findings --quiet -q --help" -- "${cur}") )
      ;;
    diff)
      COMPREPLY=( $(compgen -W "--staged --base --help" -- "${cur}") )
      ;;
    init)
      COMPREPLY=( $(compgen -W "--output --preset --profile --fail-on --min-severity --force --help" -- "${cur}") )
      ;;
    config)
      if [[ ${COMP_CWORD} -eq 2 ]]; then
        COMPREPLY=( $(compgen -W "validate suggest explain help" -- "${cur}") )
      else
        COMPREPLY=( $(compgen -W "--config --repo --format --apply --confirm --yes --help" -- "${cur}") )
      fi
      ;;
    doctor)
      COMPREPLY=( $(compgen -W "--online --offline --config --dsn --format --help" -- "${cur}") )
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
      COMPREPLY=( $(compgen -W "--store --dsn --config --auto-migrate --watch --poll-interval --policy --sarif-in --max-patch-bytes --model --local-command --local-command-timeout --provider-url --provider-timeout --provider-route-timeout --allow-private-http --fallback-model --fallback-provider-url --support-model --support-url --support-timeout --support-max-findings --support-allow-private-http --publish-enabled --auto-publish-mode --help" -- "${cur}") )
      ;;
    snapshots|installations|migrate)
      COMPREPLY=( $(compgen -W "--dsn --config --format --help" -- "${cur}") )
      ;;
    usage)
      COMPREPLY=( $(compgen -W "--dsn --config --workspace --from --to --format --help" -- "${cur}") )
      ;;
    audit)
      if [[ ${COMP_CWORD} -eq 2 ]]; then
        COMPREPLY=( $(compgen -W "list export help" -- "${cur}") )
      else
        COMPREPLY=( $(compgen -W "--dsn --config --workspace --principal --action --outcome --target-type --target-id --from --to --before --limit --format --help" -- "${cur}") )
      fi
      ;;
    deliveries)
      if [[ ${COMP_CWORD} -eq 2 ]]; then
        COMPREPLY=( $(compgen -W "retry help" -- "${cur}") )
      else
        COMPREPLY=( $(compgen -W "--dsn --config --help" -- "${cur}") )
      fi
      ;;
    principal)
      if [[ ${COMP_CWORD} -eq 2 ]]; then
        COMPREPLY=( $(compgen -W "create grant list revoke link unlink help" -- "${cur}") )
      else
        COMPREPLY=( $(compgen -W "--dsn --config --workspace --repo --capability --format --oidc-issuer --oidc-subject --help" -- "${cur}") )
      fi
      ;;
    retention)
      if [[ ${COMP_CWORD} -eq 2 ]]; then
        COMPREPLY=( $(compgen -W "prune set show export delete-repo help" -- "${cur}") )
      else
        COMPREPLY=( $(compgen -W "--dsn --config --older-than --apply --workspace --days --repo --confirm --format --help" -- "${cur}") )
      fi
      ;;
    api|ui)
      COMPREPLY=( $(compgen -W "serve --dsn --config --auto-migrate --demo --local --state-file --state-file-quarantine --staged --base --policy --listen --cors-origin --log-format --help" -- "${cur}") )
      ;;
    status)
      COMPREPLY=( $(compgen -W "--dsn --api-url --config --format --help" -- "${cur}") )
      ;;
    handoff)
      if [[ ${COMP_CWORD} -eq 2 ]]; then
        COMPREPLY=( $(compgen -W "export verify help" -- "${cur}") )
      else
        COMPREPLY=( $(compgen -W "--run --dsn --config --output --format --head --repo --help" -- "${cur}") )
      fi
      ;;
    impact)
      COMPREPLY=( $(compgen -W "--base --head --repo --format --help" -- "${cur}") )
      ;;
    release-notes)
      COMPREPLY=( $(compgen -W "--from --to --repo --dsn --config --format --help" -- "${cur}") )
      ;;
    checks)
      if [[ ${COMP_CWORD} -eq 2 ]]; then
        COMPREPLY=( $(compgen -W "rerun ignore help" -- "${cur}") )
      else
        COMPREPLY=( $(compgen -W "--run --check --reason --policy --dsn --config --format --help" -- "${cur}") )
      fi
      ;;
    verify)
      if [[ ${COMP_CWORD} -eq 2 ]]; then
        COMPREPLY=( $(compgen -W "suggest run help" -- "${cur}") )
      else
        COMPREPLY=( $(compgen -W "--scenario --config --repo --format --output --allow-network --expect-head --base --snapshot --dsn --help" -- "${cur}") )
      fi
      ;;
    tools)
      if [[ ${COMP_CWORD} -eq 2 ]]; then
        COMPREPLY=( $(compgen -W "parcelot help" -- "${cur}") )
      elif [[ ${COMP_CWORD} -eq 3 ]]; then
        COMPREPLY=( $(compgen -W "fetch help" -- "${cur}") )
      else
        COMPREPLY=( $(compgen -W "--project --file --format --output --config --help" -- "${cur}") )
      fi
      ;;
    outbox)
      if [[ ${COMP_CWORD} -eq 2 ]]; then
        COMPREPLY=( $(compgen -W "list drain retry help" -- "${cur}") )
      else
        COMPREPLY=( $(compgen -W "--dsn --config --format --limit --help" -- "${cur}") )
      fi
      ;;
    mcp)
      if [[ ${COMP_CWORD} -eq 2 ]]; then
        COMPREPLY=( $(compgen -W "serve help" -- "${cur}") )
      else
        COMPREPLY=( $(compgen -W "--dsn --demo --local --state-file --state-file-quarantine --staged --base --policy --config --workspace --allow-write-proposals --help" -- "${cur}") )
      fi
      ;;
    hook)
      if [[ ${COMP_CWORD} -eq 2 ]]; then
        COMPREPLY=( $(compgen -W "install uninstall status help" -- "${cur}") )
      else
        COMPREPLY=( $(compgen -W "--repo --hook --fail-on --force --help" -- "${cur}") )
      fi
      ;;
    quality)
      if [[ ${COMP_CWORD} -eq 2 ]]; then
        COMPREPLY=( $(compgen -W "report help" -- "${cur}") )
      else
        COMPREPLY=( $(compgen -W "--format --output --gate --corpus --measure-latency --help" -- "${cur}") )
      fi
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
    'config:Validate, explain, or suggest the local review policy'
    'doctor:Check local Git, policy, DB, and provider setup'
    'setup:Configure or verify a DiffOtter instance'
    'eval:Run an offline evaluation manifest'
    'pilot:Pair, compare, or annotate pilot ledgers'
    'webhook:Run the GitHub webhook ingress endpoint'
    'worker:Process stored GitHub webhook deliveries'
    'snapshots:List stored snapshots with latest run state'
    'usage:Export recorded run usage and cost by repository, provider and day'
    'audit:List or export append-only operational audit events'
    'installations:List registered GitHub App installations'
    'login:Store and verify a server profile'
    'logout:Clear the stored token for a profile'
    'whoami:Show the authenticated identity'
    'profile:List, show, select or remove server profiles'
    'server:Call server health, readyz, meta, sovereignty or metrics'
    'events:Watch workspace events'
    'local:Refresh a local checkout or review its diff on the server'
    'repos:List, inspect, export, set or delete repository data'
    'runs:Inspect, export, ask, watch, rerun checks or publish a run'
    'findings:Show, inspect audits or triage one finding'
    'notes:Update an inline review note'
    'policy:Analyzers, policy validation, suggestions and learnings'
    'workspace:Digest, posture, usage, queue, views and retention'
    'settings:Review Settings Studio show, set, delete or preview'
    'connect:Manage scoped agent tokens and last-connected agents'
    'deliveries:Retry a dead stored delivery'
    'principal:Manage team principals and memberships'
    'migrate:Apply embedded Postgres migrations'
    'retention:Prune, export, or delete repository data'
    'api:Serve the HTTP API and Review Desk'
    'ui:Launch the embedded Review Desk web UI'
    'status:Inspect a review run'
    'handoff:Export or verify a supervised handoff bundle'
    'impact:Report change impact between two local Git refs'
    'release-notes:Write deterministic release notes between two tags'
    'checks:Rerun merge risk and pre-merge checks, or ignore a check'
    'verify:Run opt-in local verification scenarios'
    'tools:Opt-in tool bridges (parcelot fetch)'
    'outbox:List, drain or retry the signed outbound webhook outbox'
    'mcp:Run the opt-in local stdio MCP review server'
    'hook:Manage idempotent offline Git hooks'
    'quality:Run the offline synthetic review-quality calibration report'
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
    config)
      if (( CURRENT == 3 )); then
        _values 'subcommand' validate suggest explain
      else
        _arguments '--config[config path]:file:_files' '--repo[repository path]:dir:_files' '--format[format]:format:(text json)' '--apply' '--confirm' '--yes' '--help'
      fi
      ;;
    review)
      _arguments '--working-tree' '--staged' '--base[base ref]:ref:' '--pr[pull request URL or owner/repo#n]:pr:' '--api-url[API URL]:url:' '--workspace[workspace]:ws:' '--rerun' '--format[output format]:format:(text json markdown sarif prompt)' '--fail-on[threshold]:sev:(none info warning error)' '--config[config path]:file:_files' '--sarif-in[external SARIF 2.1.0 file]:file:_files' '--model[provider model]:model:' '--local-command[local review command]:cmd:' '--local-command-timeout[local command timeout]:duration:' '--support-model[advisory support model]:model:' '--support-url[Decisions-compatible support endpoint]:url:' '--support-timeout[support timeout]:duration:' '--support-max-findings[max findings checked by support model]:count:' '--support-allow-private-http' '--quiet' '-q' '--help'
      ;;
    worker)
      _arguments '--store[delivery store dir]:dir:_files' '--dsn[Postgres DSN]:dsn:' '--config[config path]:file:_files' '--auto-migrate' '--watch' '--poll-interval[poll interval]:duration:' '--policy[policy file]:file:_files' '--sarif-in[external SARIF 2.1.0 file]:file:_files' '--max-patch-bytes[max patch bytes]:bytes:' '--model[provider model]:model:' '--local-command[local review command]:cmd:' '--local-command-timeout[local command timeout]:duration:' '--provider-url[provider endpoint]:url:' '--provider-timeout[provider timeout]:duration:' '--provider-route-timeout[per-route attempt timeout]:duration:' '--allow-private-http' '--fallback-model[fallback model list]:models:' '--fallback-provider-url[fallback provider endpoint]:url:' '--support-model[advisory support model]:model:' '--support-url[Decisions-compatible support endpoint]:url:' '--support-timeout[support timeout]:duration:' '--support-max-findings[max findings checked by support model]:count:' '--support-allow-private-http' '--publish-enabled' '--auto-publish-mode[auto publish mode]:mode:' '--help'
      ;;
    audit)
      if (( CURRENT == 3 )); then
        _values 'subcommand' list export
      else
        _arguments '--dsn[Postgres DSN]:dsn:' '--config[config path]:file:_files' '--workspace[workspace id]:ws:' '--principal[principal id]:principal:' '--action[audit action]:action:' '--outcome[outcome]:outcome:(allow deny success failure)' '--target-type[target type]:type:' '--target-id[target id]:id:' '--from[range start (RFC3339 or YYYY-MM-DD)]:date:' '--to[range end (RFC3339 or YYYY-MM-DD)]:date:' '--before[page cursor]:cursor:' '--limit[page limit]:limit:' '--format[format]:format:(text json)' '--help'
      fi
      ;;
    retention)
      if (( CURRENT == 3 )); then
        _values 'subcommand' prune set show export delete-repo
      else
        _arguments '--dsn[Postgres DSN]:dsn:' '--config[config path]:file:_files' '--older-than[duration]:dur:' '--apply' '--workspace[workspace id or name]:ws:' '--days[retention days or off]:days:' '--repo[owner/repo]:repo:' '--confirm[confirm owner/repo]:repo:' '--format[format]:format:(text json)' '--help'
      fi
      ;;
    deliveries)
      if (( CURRENT == 3 )); then
        _values 'subcommand' retry
      else
        _arguments '--dsn[Postgres DSN]:dsn:' '--config[config path]:file:_files' '--help'
      fi
      ;;
    principal)
      if (( CURRENT == 3 )); then
        _values 'subcommand' create grant list revoke link unlink
      else
        _arguments '--dsn[Postgres DSN]:dsn:' '--config[config path]:file:_files' '--workspace[workspace id or name]:ws:' '--repo[owner/repo]:repo:' '--capability[read|review|operate]:cap:' '--format[format]:format:(text json)' '--oidc-issuer[OIDC issuer URL]:issuer:' '--oidc-subject[OIDC subject]:subject:' '--help'
      fi
      ;;
    usage)
      _arguments '--dsn[Postgres DSN]:dsn:' '--config[config path]:file:_files' '--workspace[workspace id or name]:ws:' '--from[range start (RFC3339 or YYYY-MM-DD)]:date:' '--to[range end (RFC3339 or YYYY-MM-DD)]:date:' '--format[format]:format:(json csv)' '--help'
      ;;
    handoff)
      if (( CURRENT == 3 )); then
        _values 'subcommand' export verify
      else
        _arguments '--run[run id]:run:' '--dsn[Postgres DSN]:dsn:' '--config[config path]:file:_files' '--output[output path]:file:_files' '--head[expected head SHA]:sha:' '--repo[local checkout path]:dir:_files' '--format[format]:format:(text json)' '--help'
      fi
      ;;
    impact)
      _arguments '--base[base ref]:ref:' '--head[head ref]:ref:' '--repo[local checkout path]:dir:_files' '--format[format]:format:(text json)' '--help'
      ;;
    release-notes)
      _arguments '--from[from tag]:tag:' '--to[to tag]:tag:' '--repo[local checkout path]:dir:_files' '--dsn[Postgres DSN]:dsn:' '--config[config path]:file:_files' '--format[format]:format:(text markdown json)' '--help'
      ;;
    checks)
      if (( CURRENT == 3 )); then
        _values 'checks subcommand' rerun ignore
      else
        _arguments '--run[run id]:run:' '--check[check id]:check:' '--reason[ignore reason]:reason:' '--policy[policy file]:file:_files' '--dsn[Postgres DSN]:dsn:' '--config[config path]:file:_files' '--format[format]:format:(text json)' '--help'
      fi
      ;;
    verify)
      if (( CURRENT == 3 )); then
        _values 'verify subcommand' suggest run
      else
        _arguments '--scenario[scenario id]:id:' '--config[config path]:file:_files' '--repo[local checkout path]:dir:_files' '--format[format]:format:(text json)' '--output[output path]:file:_files' '--allow-network' '--expect-head[expected head SHA]:sha:' '--base[base ref]:ref:' '--snapshot[snapshot id]:id:' '--dsn[Postgres DSN]:dsn:' '--help'
      fi
      ;;
    tools)
      if (( CURRENT == 3 )); then
        _values 'tools subcommand' parcelot
      elif (( CURRENT == 4 )); then
        _values 'parcelot subcommand' fetch
      else
        _arguments '--project[parcelot project id]:id:' '--file[export file path]:file:_files' '--format[format]:format:(sarif json)' '--output[output path]:file:_files' '--config[config path]:file:_files' '--help'
      fi
      ;;
    outbox)
      if (( CURRENT == 3 )); then
        _values 'outbox subcommand' list drain retry
      else
        _arguments '--dsn[Postgres DSN]:dsn:' '--config[config path]:file:_files' '--format[format]:format:(text json)' '--limit[item limit]:limit:' '--help'
      fi
      ;;
    mcp)
      if (( CURRENT == 3 )); then
        _values 'mcp subcommand' serve
      else
        _arguments '--dsn[Postgres DSN]:dsn:' '--demo[Use synthetic demo data]' '--local[Capture local checkout]' '--state-file[load local review state JSON]:file:_files' '--state-file-quarantine[quarantine corrupt state as .bak]' '--staged' '--base[base ref]:ref:' '--policy[policy file]:file:_files' '--config[config path]:file:_files' '--workspace[workspace id or name]:ws:' '--allow-write-proposals[Enable proposal tool (default off)]' '--help'
      fi
      ;;
    hook)
      if (( CURRENT == 3 )); then
        _values 'hook subcommand' install uninstall status
      else
        _arguments '--repo[Git checkout path]:dir:_files' '--hook[hook name]:hook:(pre-commit pre-push)' '--fail-on[exit 1 threshold]:severity:(none info warning error)' '--force[append to a foreign hook]' '--help'
      fi
      ;;
    quality)
      if (( CURRENT == 3 )); then
        _values 'quality subcommand' report
      else
        _arguments '--format[output format]:format:(text json)' '--output[output path]:file:_files' '--gate[exit 1 on gate failure]' '--corpus[custom corpus directory]:dir:_files' '--measure-latency[attach wall-clock measurements]' '--help'
      fi
      ;;
    api|ui)
      _arguments '1: :(serve)' '--dsn[Postgres DSN]:dsn:' '--config[config path]:file:_files' '--auto-migrate' '--demo' '--local' '--state-file[persist local review state JSON]:file:_files' '--state-file-quarantine[quarantine corrupt state as .bak]' '--staged' '--base[base ref]:ref:' '--policy[policy file]:file:_files' '--listen[listen address]:addr:' '--cors-origin[CORS origin]:origin:' '--log-format[log format]:format:(text json)' '--help'
      ;;
    *)
      _arguments '--dsn[Postgres DSN]:dsn:' '--config[config path]:file:_files' '--format[format]:format:(text json)' '--help'
      ;;
  esac
}
compdef _diffotter diffotter
`

const fishCompletionScript = `# fish completion for diffotter
set -l commands init diff review config doctor setup eval pilot webhook worker snapshots usage audit installations deliveries principal migrate retention api ui status handoff impact release-notes checks verify tools outbox mcp hook quality version completion help login logout whoami profile server events local repos runs findings notes policy workspace settings connect

complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a init -d "Create a starter .diffotter.json policy file"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a diff -d "Write a unified diff for local changes"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a review -d "Review local changes or a PR via API"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a config -d "Validate, explain, or suggest the local review policy"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a doctor -d "Check Git, policy, DB, and provider setup"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a setup -d "Configure or verify a DiffOtter instance"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a eval -d "Run an offline evaluation manifest"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a pilot -d "Pair, compare, or annotate pilot ledgers"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a webhook -d "Run the GitHub webhook ingress"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a worker -d "Process stored webhook deliveries"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a snapshots -d "List stored snapshots"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a usage -d "Export recorded run usage and cost"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a audit -d "List or export audit events"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a installations -d "List GitHub App installations"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a deliveries -d "Retry a dead stored delivery"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a principal -d "Manage team principals and memberships"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a migrate -d "Apply embedded Postgres migrations"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a retention -d "Prune, export, or delete repository data"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a api -d "Serve the HTTP API and Review Desk"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a ui -d "Launch the embedded Review Desk web UI"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a status -d "Inspect a review run"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a handoff -d "Export or verify a supervised handoff bundle"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a impact -d "Report change impact between two local Git refs"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a release-notes -d "Write deterministic release notes between two tags"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a checks -d "Rerun merge risk and pre-merge checks, or ignore a check"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a verify -d "Run opt-in local verification scenarios"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a tools -d "Opt-in tool bridges (parcelot fetch)"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a outbox -d "List, drain or retry the signed outbound webhook outbox"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a mcp -d "Run the opt-in local stdio MCP review server"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a hook -d "Manage idempotent offline Git hooks"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a quality -d "Run the offline synthetic review-quality calibration report"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a version -d "Print version info"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a completion -d "Generate shell completion script"
complete -c diffotter -f -n "not __fish_seen_subcommand_from $commands" -a help -d "Show command help"

complete -c diffotter -f -n "__fish_seen_subcommand_from completion" -a "bash zsh fish"
complete -c diffotter -f -n "__fish_seen_subcommand_from retention" -a "prune set show export delete-repo"
complete -c diffotter -f -n "__fish_seen_subcommand_from audit" -a "list export"
complete -c diffotter -n "__fish_seen_subcommand_from audit" -l dsn -d "Postgres DSN"
complete -c diffotter -n "__fish_seen_subcommand_from audit" -l config -d "Config file"
complete -c diffotter -n "__fish_seen_subcommand_from audit" -l workspace -d "Workspace id"
complete -c diffotter -n "__fish_seen_subcommand_from audit" -l principal -d "Principal id"
complete -c diffotter -n "__fish_seen_subcommand_from audit" -l action -d "Audit action"
complete -c diffotter -n "__fish_seen_subcommand_from audit" -l outcome -a "allow deny success failure"
complete -c diffotter -n "__fish_seen_subcommand_from audit" -l target-type -d "Target type"
complete -c diffotter -n "__fish_seen_subcommand_from audit" -l target-id -d "Target id"
complete -c diffotter -n "__fish_seen_subcommand_from audit" -l from -d "Range start"
complete -c diffotter -n "__fish_seen_subcommand_from audit" -l to -d "Range end"
complete -c diffotter -n "__fish_seen_subcommand_from audit" -l before -d "Page cursor"
complete -c diffotter -n "__fish_seen_subcommand_from audit" -l limit -d "Page limit"
complete -c diffotter -n "__fish_seen_subcommand_from audit" -l format -a "text json"
complete -c diffotter -f -n "__fish_seen_subcommand_from deliveries" -a "retry"
complete -c diffotter -f -n "__fish_seen_subcommand_from principal" -a "create grant list revoke link unlink"
complete -c diffotter -f -n "__fish_seen_subcommand_from handoff" -a "export verify"
complete -c diffotter -n "__fish_seen_subcommand_from impact" -l base -d "Base ref"
complete -c diffotter -n "__fish_seen_subcommand_from impact" -l head -d "Head ref"
complete -c diffotter -n "__fish_seen_subcommand_from impact" -l repo -d "Local checkout path"
complete -c diffotter -n "__fish_seen_subcommand_from impact" -l format -a "text json"
complete -c diffotter -n "__fish_seen_subcommand_from release-notes" -l from -d "From tag"
complete -c diffotter -n "__fish_seen_subcommand_from release-notes" -l to -d "To tag"
complete -c diffotter -n "__fish_seen_subcommand_from release-notes" -l repo -d "Local checkout path"
complete -c diffotter -n "__fish_seen_subcommand_from release-notes" -l dsn -d "Postgres DSN"
complete -c diffotter -n "__fish_seen_subcommand_from release-notes" -l config -d "Config file"
complete -c diffotter -n "__fish_seen_subcommand_from release-notes" -l format -a "text markdown json"
complete -c diffotter -f -n "__fish_seen_subcommand_from checks" -a "rerun ignore"
complete -c diffotter -n "__fish_seen_subcommand_from checks" -l run -d "Run id"
complete -c diffotter -n "__fish_seen_subcommand_from checks" -l check -d "Check id"
complete -c diffotter -n "__fish_seen_subcommand_from checks" -l reason -d "Ignore reason"
complete -c diffotter -n "__fish_seen_subcommand_from checks" -l policy -d "Policy file"
complete -c diffotter -n "__fish_seen_subcommand_from checks" -l dsn -d "Postgres DSN"
complete -c diffotter -n "__fish_seen_subcommand_from checks" -l config -d "Config file"
complete -c diffotter -n "__fish_seen_subcommand_from checks" -l format -a "text json"
complete -c diffotter -f -n "__fish_seen_subcommand_from verify" -a "suggest run"
complete -c diffotter -f -n "__fish_seen_subcommand_from tools" -a "parcelot"
complete -c diffotter -f -n "__fish_seen_subcommand_from tools; and __fish_seen_subcommand_from parcelot" -a "fetch"
complete -c diffotter -n "__fish_seen_subcommand_from tools" -l project -d "Parcelot project id"
complete -c diffotter -n "__fish_seen_subcommand_from tools" -l file -d "Parcelot export file"
complete -c diffotter -n "__fish_seen_subcommand_from tools" -l output -d "Output path"
complete -c diffotter -f -n "__fish_seen_subcommand_from outbox" -a "list drain retry"
complete -c diffotter -n "__fish_seen_subcommand_from outbox" -l dsn -d "Postgres DSN"
complete -c diffotter -n "__fish_seen_subcommand_from outbox" -l config -d "Config file"
complete -c diffotter -n "__fish_seen_subcommand_from outbox" -l format -a "text json"
complete -c diffotter -n "__fish_seen_subcommand_from outbox" -l limit -d "Item limit"
complete -c diffotter -f -n "__fish_seen_subcommand_from mcp" -a "serve"
complete -c diffotter -n "__fish_seen_subcommand_from mcp" -l dsn -d "Postgres DSN"
complete -c diffotter -n "__fish_seen_subcommand_from mcp" -l demo -d "Use synthetic demo data"
complete -c diffotter -n "__fish_seen_subcommand_from mcp" -l local -d "Capture current local Git checkout"
complete -c diffotter -n "__fish_seen_subcommand_from mcp" -l state-file -d "Load local review state JSON file"
complete -c diffotter -n "__fish_seen_subcommand_from mcp" -l state-file-quarantine -d "Quarantine a corrupt state file as .bak"
complete -c diffotter -n "__fish_seen_subcommand_from mcp" -l staged -d "Capture staged index changes"
complete -c diffotter -n "__fish_seen_subcommand_from mcp" -l base -d "Base ref"
complete -c diffotter -n "__fish_seen_subcommand_from mcp" -l policy -d "Policy file"
complete -c diffotter -n "__fish_seen_subcommand_from mcp" -l config -d "Config file"
complete -c diffotter -n "__fish_seen_subcommand_from mcp" -l workspace -d "Workspace id or name"
complete -c diffotter -n "__fish_seen_subcommand_from mcp" -l allow-write-proposals -d "Enable proposal tool (default off)"
complete -c diffotter -f -n "__fish_seen_subcommand_from hook" -a "install uninstall status"
complete -c diffotter -n "__fish_seen_subcommand_from hook" -l repo -d "Git checkout path"
complete -c diffotter -n "__fish_seen_subcommand_from hook" -l hook -a "pre-commit pre-push" -d "Hook name"
complete -c diffotter -n "__fish_seen_subcommand_from hook" -l fail-on -a "none info warning error" -d "Exit 1 threshold"
complete -c diffotter -n "__fish_seen_subcommand_from hook" -l force -d "Append to a foreign hook"
complete -c diffotter -f -n "__fish_seen_subcommand_from quality" -a "report"
complete -c diffotter -n "__fish_seen_subcommand_from quality" -l format -a "text json"
complete -c diffotter -n "__fish_seen_subcommand_from quality" -l output -d "Output path"
complete -c diffotter -n "__fish_seen_subcommand_from quality" -l gate -d "Exit 1 on gate failure"
complete -c diffotter -n "__fish_seen_subcommand_from quality" -l corpus -d "Custom corpus directory"
complete -c diffotter -n "__fish_seen_subcommand_from quality" -l measure-latency -d "Attach wall-clock measurements"
complete -c diffotter -n "__fish_seen_subcommand_from verify" -l scenario -d "Scenario id"
complete -c diffotter -n "__fish_seen_subcommand_from verify" -l config -d "Config file"
complete -c diffotter -n "__fish_seen_subcommand_from verify" -l repo -d "Local checkout path"
complete -c diffotter -n "__fish_seen_subcommand_from verify" -l format -a "text json"
complete -c diffotter -n "__fish_seen_subcommand_from verify" -l output -d "Output path"
complete -c diffotter -n "__fish_seen_subcommand_from verify" -l allow-network -d "Allow network scenarios"
complete -c diffotter -n "__fish_seen_subcommand_from verify" -l expect-head -d "Expected head SHA"
complete -c diffotter -n "__fish_seen_subcommand_from verify" -l base -d "Base ref"
complete -c diffotter -n "__fish_seen_subcommand_from verify" -l snapshot -d "Snapshot id"
complete -c diffotter -n "__fish_seen_subcommand_from verify" -l dsn -d "Postgres DSN"
complete -c diffotter -n "__fish_seen_subcommand_from deliveries" -l dsn -d "Postgres DSN"
complete -c diffotter -n "__fish_seen_subcommand_from deliveries" -l config -d "Config file"
complete -c diffotter -n "__fish_seen_subcommand_from usage" -l dsn -d "Postgres DSN"
complete -c diffotter -n "__fish_seen_subcommand_from usage" -l config -d "Config file"
complete -c diffotter -n "__fish_seen_subcommand_from usage" -l workspace -d "Workspace id or name"
complete -c diffotter -n "__fish_seen_subcommand_from usage" -l from -d "Range start (RFC3339 or YYYY-MM-DD)"
complete -c diffotter -n "__fish_seen_subcommand_from usage" -l to -d "Range end (RFC3339 or YYYY-MM-DD)"
complete -c diffotter -n "__fish_seen_subcommand_from usage" -l format -a "json csv"
complete -c diffotter -f -n "__fish_seen_subcommand_from pilot" -a "pair compare annotate"
complete -c diffotter -f -n "__fish_seen_subcommand_from config" -a "validate suggest explain"
complete -c diffotter -n "__fish_seen_subcommand_from config" -l repo -d "Repository path"
complete -c diffotter -n "__fish_seen_subcommand_from config" -l format -a "text json"
complete -c diffotter -n "__fish_seen_subcommand_from config" -l apply -d "Apply suggestions (requires --confirm)"
complete -c diffotter -n "__fish_seen_subcommand_from config" -l confirm -d "Confirm applying suggestions"
complete -c diffotter -n "__fish_seen_subcommand_from config" -l yes -d "Confirm applying suggestions"
complete -c diffotter -f -n "__fish_seen_subcommand_from webhook" -a "serve"
complete -c diffotter -f -n "__fish_seen_subcommand_from api" -a "serve"
complete -c diffotter -n "__fish_seen_subcommand_from api ui" -l state-file -d "Persist local review state to JSON file"
complete -c diffotter -n "__fish_seen_subcommand_from api ui" -l state-file-quarantine -d "Quarantine a corrupt state file as .bak"
complete -c diffotter -n "__fish_seen_subcommand_from api ui" -l local -d "Capture current local Git checkout"
complete -c diffotter -n "__fish_seen_subcommand_from review" -l format -a "text json markdown sarif prompt"
complete -c diffotter -n "__fish_seen_subcommand_from review" -l fail-on -a "none info warning error"
complete -c diffotter -n "__fish_seen_subcommand_from review" -l pr -d "PR URL or owner/repo#number"
complete -c diffotter -n "__fish_seen_subcommand_from review" -l sarif-in -d "External SARIF 2.1.0 file"
complete -c diffotter -n "__fish_seen_subcommand_from review" -l local-command -d "Local review command"
complete -c diffotter -n "__fish_seen_subcommand_from review" -l local-command-timeout -d "Local command timeout"
complete -c diffotter -n "__fish_seen_subcommand_from review" -l quiet -s q -d "Suppress non-error notices"
complete -c diffotter -n "__fish_seen_subcommand_from worker" -l sarif-in -d "External SARIF 2.1.0 file"
complete -c diffotter -n "__fish_seen_subcommand_from worker" -l local-command -d "Local review command"
complete -c diffotter -n "__fish_seen_subcommand_from worker" -l local-command-timeout -d "Local command timeout"
complete -c diffotter -n "__fish_seen_subcommand_from review worker" -l support-model -d "Advisory support model (jev or model name)"
complete -c diffotter -n "__fish_seen_subcommand_from review worker" -l support-url -d "Decisions-compatible support endpoint"
complete -c diffotter -n "__fish_seen_subcommand_from review worker" -l support-timeout -d "Support model timeout"
complete -c diffotter -n "__fish_seen_subcommand_from review worker" -l support-max-findings -d "Max findings checked by support model"
complete -c diffotter -n "__fish_seen_subcommand_from review worker" -l support-allow-private-http -d "Allow plain HTTP support endpoint on private LAN IPs"
complete -c diffotter -n "__fish_seen_subcommand_from mcp" -l allow-write -d "Enable write tools on a trusted stdio server"
complete -c diffotter -n "__fish_seen_subcommand_from login whoami profile connect repos runs findings policy workspace settings server events local" -l profile -d "Server profile"
complete -c diffotter -n "__fish_seen_subcommand_from login whoami profile connect repos runs findings policy workspace settings server events local" -l server -d "Server URL override"
complete -c diffotter -n "__fish_seen_subcommand_from login whoami profile connect repos runs findings policy workspace settings server events local" -l json -d "JSON output"
complete -c diffotter -n "__fish_seen_subcommand_from connect repos policy workspace settings runs" -l yes -d "Confirm destructive action"
complete -c diffotter -n "__fish_seen_subcommand_from connect repos policy workspace settings runs" -l dry-run -d "Preview without applying"
complete -c diffotter -f -n "__fish_seen_subcommand_from mcp" -a "serve install"
complete -c diffotter -f -n "__fish_seen_subcommand_from server" -a "health readyz meta sovereignty metrics"
complete -c diffotter -f -n "__fish_seen_subcommand_from repos" -a "list show posture pulls pull set export delete-data"
complete -c diffotter -f -n "__fish_seen_subcommand_from runs" -a "list show findings export ask publish-intents publish-preview publish recreate rerun-checks ignore-check watch"
complete -c diffotter -f -n "__fish_seen_subcommand_from findings" -a "show audits triage"
complete -c diffotter -f -n "__fish_seen_subcommand_from policy" -a "analyzers validate explain suggestions apply-suggestions learnings"
complete -c diffotter -f -n "__fish_seen_subcommand_from workspace" -a "digest posture usage queue queue-views retention"
complete -c diffotter -f -n "__fish_seen_subcommand_from settings" -a "studio"
complete -c diffotter -f -n "__fish_seen_subcommand_from connect" -a "list create revoke"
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
