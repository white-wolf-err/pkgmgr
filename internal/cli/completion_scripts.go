package cli

// CompletionScript returns the embedded shell completion script for shell
// ("zsh", "fish", "bash", or "nushell" / "nu"), matching the files under completions/.
func CompletionScript(shell string) (string, bool) {
	norm, ok := normalizeShellName(shell)
	if !ok {
		return "", false
	}
	switch norm {
	case "zsh":
		return zshCompletionScript, true
	case "bash":
		return bashCompletionScript, true
	case "fish":
		return fishCompletionScript, true
	case "nushell":
		return nushellCompletionScript, true
	default:
		return "", false
	}
}

const zshCompletionScript = `#compdef rig aur install remove

# Dynamic Zsh completion for rig with fzf-tab native grouping and Ctrl-X Ctrl-P picker.
_rig_pkg_context() {
  local tok expect_val=0 subcmd="" src_label=""
  local cur="${args[-1]:-}"
  [[ "$cur" == -* ]] && { reply=("" "" 0); return; }

  local i n=${#args}
  for (( i = 1; i < n; i++ )); do
    tok="${args[i]}"
    if (( expect_val )); then
      (( expect_val == 2 )) && src_label="$tok"
      expect_val=0
      continue
    fi
    case "$tok" in
      --source) expect_val=2 ;;
      --tab|--variant|--search|--config) expect_val=1 ;;
      --source=*) src_label="${tok#--source=}" ;;
      --aur|--flatpak|--snap|--pacman|--apt|--dnf|--zypper|--apk|--installer|--native)
        src_label="${tok#--}"
        ;;
      -*) ;;
      *)
        if [[ -z "$subcmd" ]]; then
          subcmd="${tok:l}"
        fi
        ;;
    esac
  done

  if (( expect_val )); then
    case "${args[$((n-1))]:-}" in
      --source) reply=("rig-sources" "sources" 0) ;;
      --tab)     reply=("rig-tabs" "tabs" 0) ;;
      --variant) reply=("rig-layouts" "layouts" 0) ;;
      *)         reply=("rig-values" "values" 0) ;;
    esac
    return
  fi

  case "$subcmd" in
    "")
      reply=("rig-commands" "commands" 0)
      ;;
    install|i|add|info|show|search|find|pick)
      if [[ -n "$src_label" ]]; then
        reply=("rig-packages" "packages ($src_label)" 1)
      else
        reply=("rig-packages" "packages" 1)
      fi
      ;;
    remove|rm|uninstall|del|reinstall)
      if [[ -n "$src_label" ]]; then
        reply=("rig-installed" "installed ($src_label)" 1)
      else
        reply=("rig-installed" "installed packages" 1)
      fi
      ;;
    completion)
      reply=("rig-shells" "shells" 0)
      ;;
    repos)
      reply=("rig-actions" "actions" 0)
      ;;
    *)
      reply=("rig-options" "options" 0)
      ;;
  esac
}

_rig_build_complete_args() {
  emulate -L zsh
  local bin_name="${1:t}"
  shift
  local -a w=("$@")
  reply=()
  case "$bin_name" in
    install)
      reply=("install" "--installer")
      (( ${#w} >= 2 )) && reply+=("${(@)w[2,-1]}") || reply+=("")
      ;;
    aur)
      reply=("install" "--aur")
      (( ${#w} >= 2 )) && reply+=("${(@)w[2,-1]}") || reply+=("")
      ;;
    remove)
      reply=("remove")
      (( ${#w} >= 2 )) && reply+=("${(@)w[2,-1]}") || reply+=("")
      ;;
    *)
      if (( ${#w} >= 2 )); then
        reply=("${(@)w[2,-1]}")
      else
        reply=("")
      fi
      ;;
  esac
}

_rig() {
  emulate -L zsh
  setopt localoptions no_aliases

  local -a args raw_lines vals entries expl reply
  local line val desc escaped_val
  local bin="rig"
  (( $+words[1] )) && [[ -n "${words[1]}" ]] && [[ "${words[1]:t}" == "rig" ]] && bin="${words[1]}"

  _rig_build_complete_args "${words[1]:-rig}" "${(@)words[1,CURRENT]}"
  args=("${reply[@]}")

  local shell_mode="zsh"
  (( $+_ftb_compcap )) && shell_mode="fzf-tab"

  _rig_pkg_context
  local grp_tag="${reply[1]:-rig-candidates}"
  local grp_label="${reply[2]:-rig}"
  local is_pkg="${reply[3]:-0}"

  if [[ "$shell_mode" != "fzf-tab" ]] && (( is_pkg )); then
    shell_mode="zsh"
  fi

  raw_lines=("${(@f)$(RIG_COMPLETE_SHELL="$shell_mode" command "$bin" __complete "${args[@]}" 2>/dev/null)}")
  if (( ${#raw_lines} == 0 )); then
    return 1
  fi

  # Fast vectorized completion path under fzf-tab for package catalogs (up to 50k items):
  # preserves package names cleanly for fzf-preview without quadratic Zsh string loops.
  if (( $+_ftb_compcap && is_pkg )); then
    vals=("${(@)raw_lines%%$'\t'*}")
    vals=("${(@)vals:#}")
    (( ${#vals} == 0 )) && return 1
    _description "$grp_tag" expl "$grp_label"
    compadd "${expl[@]}" -Q -U -a vals
    return 0
  fi

  for line in "${raw_lines[@]}"; do
    [[ -z "$line" ]] && continue
    if [[ "$line" == *$'\t'* ]]; then
      val="${line%%$'\t'*}"
      desc="${line#*$'\t'}"
      escaped_val="${val//:/\\:}"
      entries+=("${escaped_val}:${desc}")
    else
      escaped_val="${line//:/\\:}"
      entries+=("${escaped_val}")
    fi
  done

  if (( ${#entries} == 0 )); then
    return 1
  fi

  # _describe produces fzf-tab compatible candidate + description metadata
  # and falls back cleanly when fzf-tab or a TTY is unavailable.
  _describe -t "$grp_tag" "$grp_label" entries
}

# Interactive fzf package selection widget (Ctrl-X Ctrl-P when fzf is installed).
_rig_fzf_complete() {
  emulate -L zsh
  setopt localoptions no_aliases

  if ! (( $+commands[fzf] )); then
    zle complete-word
    return
  fi

  local -a buf_words args selected
  local trailing_space=0
  [[ "$LBUFFER" == *[[:space:]] ]] && trailing_space=1
  buf_words=(${(z)LBUFFER})

  local cmd_tail="${buf_words[1]:t}"
  if (( ${#buf_words} == 0 )) || [[ "$cmd_tail" != (rig|install|aur|remove) ]]; then
    zle complete-word
    return
  fi

  local bin="rig"
  [[ "$cmd_tail" == "rig" ]] && bin="${buf_words[1]}"

  local -a prefix_args=()
  case "$cmd_tail" in
    install) prefix_args=("install" "--installer") ;;
    aur)     prefix_args=("install" "--aur") ;;
    remove)  prefix_args=("remove") ;;
  esac
  args=("${prefix_args[@]}")
  if (( ${#buf_words} > 1 )); then
    args+=("${(@)buf_words[2,-1]}")
  fi
  if (( trailing_space )); then
    args+=("")
  fi

  local query=""
  if (( ! trailing_space && ${#buf_words} > 1 )); then
    query="${args[-1]}"
  fi

  local -a fzf_opts
  fzf_opts=(
    --multi
    --height=70%
    --layout=reverse
    --border
    --delimiter=$'\t'
    --with-nth=1,2
    --tiebreak=begin,length
    --preview="CLICOLOR_FORCE=1 $bin info {1}"
    --preview-window=right:55%:wrap
  )
  [[ -n "${NO_COLOR:-}" ]] && fzf_opts+=(--color=bw)
  [[ -n "$query" ]] && fzf_opts+=(--query="$query")

  selected=("${(@f)$(RIG_COMPLETE_SHELL=fzf command "$bin" __complete "${args[@]}" 2>/dev/null | fzf "${fzf_opts[@]}")}")
  zle reset-prompt

  if (( ${#selected} == 0 )); then
    return 0
  fi

  local -a picked
  local item
  for item in "${selected[@]}"; do
    [[ -z "$item" ]] && continue
    picked+=("${item%%$'\t'*}")
  done
  if (( ${#picked} == 0 )); then
    return 0
  fi

  if (( ! trailing_space && ${#buf_words} > 1 )); then
    LBUFFER="${LBUFFER%${buf_words[-1]}}"
  fi
  LBUFFER+="${(j: :)picked} "
  return 0
}

if [[ -o interactive ]] && (( $+functions[zle] )) && (( $+commands[fzf] )); then
  zle -N _rig_fzf_complete
  bindkey '^X^P' _rig_fzf_complete
fi

if (( $+builtins[zstyle] )) || zmodload -e zsh/zutil 2>/dev/null; then
  local _ftb_rig_prev
  if ! zstyle -g _ftb_rig_prev ':fzf-tab:complete:rig:*' fzf-preview 2>/dev/null; then
    zstyle ':fzf-tab:complete:(rig|install|aur|remove):*' fzf-preview \
      'case "$group" in
         *commands*|*options*|*flags*|*actions*|*backups*|*shells*|*layouts*|*tabs*|*sources*|*values*)
           echo "${desc:-$word}" ;;
         *)
           local -a _rf=()
           case "${words[1]:t}" in
             aur) _rf+=(--aur) ;;
             install) _rf+=(--installer) ;;
             remove) _rf+=(--installed) ;;
           esac
           local _expect=0 _t
           for _t in "${words[@]}"; do
             if (( _expect )); then _rf+=(--source "$_t"); _expect=0; continue; fi
             case "$_t" in
               --source) _expect=1 ;;
               --aur|--flatpak|--snap|--pacman|--apt|--dnf|--zypper|--apk|--installer|--native) _rf+=("$_t") ;;
               --source=*) _rf+=("$_t") ;;
               remove|rm|uninstall|del|reinstall) _rf+=(--installed) ;;
             esac
           done
           CLICOLOR_FORCE=1 rig info "${_rf[@]}" -- "$word" 2>/dev/null || echo "$word" ;;
       esac'
  fi
  unset _ftb_rig_prev
fi

if [[ "${funcstack[1]:-}" == "_rig" ]]; then
  _rig "$@"
elif (( $+functions[compdef] )); then
  compdef _rig rig aur install remove
fi
`

const bashCompletionScript = `# Bash completion for rig with optional fzf popup integration.

_rig_completions() {
  local cur="${COMP_WORDS[COMP_CWORD]}"
  local -a args=()
  local i
  for ((i = 1; i <= COMP_CWORD; i++)); do
    args+=("${COMP_WORDS[i]}")
  done

  local bin="${COMP_WORDS[0]:-rig}"
  local val desc
  local -a candidates=()

  while IFS=$'\t' read -r val desc; do
    [[ -z "$val" ]] && continue
    candidates+=("$val")
  done < <(RIG_COMPLETE_SHELL=bash command "$bin" __complete "${args[@]}" 2>/dev/null)

  COMPREPLY=("${candidates[@]}")
  return 0
}

# Interactive fzf popup picker for bash (Ctrl-X Ctrl-P when fzf is installed).
_rig_fzf_readline() {
  command -v fzf >/dev/null 2>&1 || return 0
  local before="${READLINE_LINE:0:$READLINE_POINT}"
  local after="${READLINE_LINE:$READLINE_POINT}"

  local -a words=()
  read -r -a words <<< "$before"
  (( ${#words[@]} == 0 )) && return 0

  local trailing_space=0
  [[ "$before" =~ [[:space:]]$ ]] && trailing_space=1

  local -a args=("${words[@]:1}")
  local query=""
  if (( trailing_space )); then
    args+=("")
  elif (( ${#args[@]} > 0 )); then
    query="${args[-1]}"
  fi

  local bin="${words[0]}"
  local -a fzf_opts=(
    --multi
    --height=70%
    --layout=reverse
    --border
    --delimiter=$'\t'
    --with-nth=1,2
    --tiebreak=begin,length
    --preview="CLICOLOR_FORCE=1 $bin info {1}"
    --preview-window=right:55%:wrap
  )
  [[ -n "${NO_COLOR:-}" ]] && fzf_opts+=(--color=bw)
  [[ -n "$query" ]] && fzf_opts+=(--query="$query")

  local selected
  selected="$(RIG_COMPLETE_SHELL=fzf command "$bin" __complete "${args[@]}" 2>/dev/null | fzf "${fzf_opts[@]}" | cut -f1 | tr '\n' ' ')"
  [[ -z "$selected" ]] && return 0

  if (( ! trailing_space && ${#args[@]} > 0 )); then
    local last="${words[-1]}"
    before="${before%"$last"}"
  fi
  READLINE_LINE="${before}${selected}${after}"
  READLINE_POINT=$(( ${#before} + ${#selected} ))
}

# Support fzf's ` + "`" + `rig install **<Tab>` + "`" + ` completion convention when fzf bash integration is loaded.
_fzf_complete_rig() {
  local -a words=("${COMP_WORDS[@]:1:COMP_CWORD}")
  local prefix=""
  if (( ${#words[@]} > 0 )); then
    prefix="${words[-1]}"
    if [[ "$prefix" == *"**" ]]; then
      words[-1]="${prefix%\*\*}"
    fi
  fi
  _fzf_complete --multi --reverse --delimiter=$'\t' --with-nth=1,2 --preview='CLICOLOR_FORCE=1 rig info {1}' -- "$@" < <(
    RIG_COMPLETE_SHELL=fzf command "${COMP_WORDS[0]:-rig}" __complete "${words[@]}" 2>/dev/null
  )
}

_fzf_complete_rig_post() {
  cut -f1
}

complete -F _rig_completions rig

if [[ $- == *i* ]] && command -v fzf >/dev/null 2>&1; then
  bind -x '"\C-x\C-p": _rig_fzf_readline' 2>/dev/null || true
fi
`

const fishCompletionScript = `# Fish shell completion for rig with tabular descriptions and fzf helper.

function __rig_complete
    set -l tokens (commandline -opc)
    set -l cur (commandline -ct)
    set -l bin rig
    if test (count $tokens) -ge 1 -a -n "$tokens[1]"
        set bin $tokens[1]
    end
    set -l args
    if test (count $tokens) -ge 2
        set args $tokens[2..-1]
    end
    set -a args "$cur"
    set -lx RIG_COMPLETE_SHELL fish
    command $bin __complete $args 2>/dev/null
end

function __rig_fzf_complete
    if not command -q fzf
        commandline -f complete
        return
    end
    set -l tokens (commandline -opc)
    set -l cur (commandline -ct)
    set -l bin rig
    if test (count $tokens) -ge 1 -a -n "$tokens[1]"
        set bin $tokens[1]
    end
    set -l base (string replace -r '.*/' '' -- "$bin")
    if test "$base" != "rig"
        commandline -f complete
        return
    end
    set -l args
    if test (count $tokens) -ge 2
        set args $tokens[2..-1]
    end
    set -a args "$cur"

    set -l fzf_opts --multi --height=70% --layout=reverse --border --delimiter=\t --with-nth=1,2 --tiebreak=begin,length --preview="CLICOLOR_FORCE=1 $bin info {1}" --preview-window=right:55%:wrap
    if set -q NO_COLOR; and test -n "$NO_COLOR"
        set -a fzf_opts --color=bw
    end
    if test -n "$cur"
        set -a fzf_opts --query="$cur"
    end

    set -l chosen (begin; set -lx RIG_COMPLETE_SHELL fzf; command $bin __complete $args 2>/dev/null; end | fzf $fzf_opts | string split -f1 \t)
    commandline -f repaint
    if test (count $chosen) -gt 0
        if test -n "$cur"
            commandline -t -- (string join ' ' $chosen)" "
        else
            commandline -i -- (string join ' ' $chosen)" "
        end
    end
end

complete -c rig -e
complete -c rig -f -k -a '(__rig_complete)'

if status is-interactive; and command -q fzf
    bind \cx\cp __rig_fzf_complete
end
`

const nushellCompletionScript = `# Nushell completion module and fzf helper for rig.

export def "nu-complete rig" [context: string] {
  let trailing_space = ($context | str ends-with " ")
  let parts = ($context | split row " " | where { |it| ($it | str length) > 0 })
  let bin = if ($parts | length) > 0 { $parts | first } else { "rig" }
  let rest = if ($parts | length) > 1 { $parts | skip 1 } else { [] }
  let args = if $trailing_space { $rest | append "" } else { $rest }
  let raw = (with-env { RIG_COMPLETE_SHELL: "nushell" } { ^$bin __complete ...$args } | complete)
  if $raw.exit_code != 0 {
    return []
  }
  $raw.stdout
  | lines
  | where { |line| ($line | str trim | str length) > 0 }
  | each { |line|
      let cols = ($line | split row "\t")
      let val = ($cols | first)
      let desc = if ($cols | length) > 1 { ($cols | skip 1 | str join " ") } else { "" }
      { value: $val, description: $desc }
    }
}

export extern main [
  ...args: string@"nu-complete rig"
]

extern "rig" [
  ...args: string@"nu-complete rig"
]

export def "rig-fzf" [
  ...args: string@"nu-complete rig"
] {
  let raw = (with-env { RIG_COMPLETE_SHELL: "fzf" } { ^rig __complete ...$args } | complete)
  if $raw.exit_code != 0 {
    return []
  }
  $raw.stdout
  | fzf --multi --height=70% --layout=reverse --border --delimiter="\t" --with-nth=1,2 --tiebreak=begin,length --preview="CLICOLOR_FORCE=1 rig info {1}" --preview-window="right:55%:wrap"
  | lines
  | where { |line| ($line | str trim | str length) > 0 }
  | each { |line| ($line | split row "\t" | first) }
}
`
