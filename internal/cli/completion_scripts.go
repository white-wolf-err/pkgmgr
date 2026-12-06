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

const zshCompletionScript = `#compdef rig

# Dynamic Zsh completion for rig with fzf-tab compatibility and fzf widget support.
_rig() {
  local -a args raw_lines entries
  local line val desc escaped_val

  if (( CURRENT > 1 )); then
    args=("${(@)words[2,CURRENT]}")
  else
    args=("")
  fi

  local bin="rig"
  if (( $+words[1] )) && [[ -n "${words[1]}" ]]; then
    bin="${words[1]}"
  fi

  raw_lines=("${(@f)$(RIG_COMPLETE_SHELL=zsh command "$bin" __complete "${args[@]}" 2>/dev/null)}")
  if (( ${#raw_lines} == 0 )); then
    return 1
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
  _describe -t rig-candidates 'rig' entries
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

  if (( ${#buf_words} == 0 )) || [[ "${buf_words[1]:t}" != "rig" ]]; then
    zle complete-word
    return
  fi

  if (( ${#buf_words} > 1 )); then
    args=("${(@)buf_words[2,-1]}")
  fi
  if (( trailing_space )); then
    args+=("")
  fi

  local query=""
  if (( ! trailing_space && ${#args} > 0 )); then
    query="${args[-1]}"
  fi

  local bin="${buf_words[1]}"
  local -a fzf_opts
  fzf_opts=(
    --multi
    --height=70%
    --layout=reverse
    --border
    --delimiter=$'\t'
    --with-nth=1,2
    --tiebreak=begin,length
    --preview="$bin info {1}"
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

  if (( ! trailing_space && ${#args} > 0 )); then
    LBUFFER="${LBUFFER%${buf_words[-1]}}"
  fi
  LBUFFER+="${(j: :)picked} "
  return 0
}

if [[ -o interactive ]] && (( $+functions[zle] )) && (( $+commands[fzf] )); then
  zle -N _rig_fzf_complete
  bindkey '^X^P' _rig_fzf_complete
fi

if [[ "${funcstack[1]:-}" == "_rig" ]]; then
  _rig "$@"
elif (( $+functions[compdef] )); then
  compdef _rig rig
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
    --preview="$bin info {1}"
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
  _fzf_complete --multi --reverse --delimiter=$'\t' --with-nth=1,2 --preview='rig info {1}' -- "$@" < <(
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

    set -l fzf_opts --multi --height=70% --layout=reverse --border --delimiter=\t --with-nth=1,2 --tiebreak=begin,length --preview="$bin info {1}" --preview-window=right:55%:wrap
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
  | fzf --multi --height=70% --layout=reverse --border --delimiter="\t" --with-nth=1,2 --tiebreak=begin,length --preview="rig info {1}" --preview-window="right:55%:wrap"
  | lines
  | where { |line| ($line | str trim | str length) > 0 }
  | each { |line| ($line | split row "\t" | first) }
}
`
