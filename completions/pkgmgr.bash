# Bash completion for pkgmgr with optional fzf popup integration.

_pkgmgr_completions() {
  local cur="${COMP_WORDS[COMP_CWORD]}"
  local -a args=()
  local i
  for ((i = 1; i <= COMP_CWORD; i++)); do
    args+=("${COMP_WORDS[i]}")
  done

  local bin="${COMP_WORDS[0]:-pkgmgr}"
  local val desc
  local -a candidates=()

  while IFS=$'\t' read -r val desc; do
    [[ -z "$val" ]] && continue
    candidates+=("$val")
  done < <(PKGMGR_COMPLETE_SHELL=bash command "$bin" __complete "${args[@]}" 2>/dev/null)

  COMPREPLY=()
  if (( ${#candidates[@]} == 0 )); then
    return 0
  fi

  local cur_lower="${cur,,}"
  for val in "${candidates[@]}"; do
    if [[ -z "$cur" || "${val,,}" == "$cur_lower"* ]]; then
      COMPREPLY+=("$val")
    fi
  done
  return 0
}

# Interactive fzf popup picker for bash (Ctrl-X Ctrl-P when fzf is installed).
_pkgmgr_fzf_readline() {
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
  selected="$(PKGMGR_COMPLETE_SHELL=fzf command "$bin" __complete "${args[@]}" 2>/dev/null | fzf "${fzf_opts[@]}" | cut -f1 | tr '\n' ' ')"
  [[ -z "$selected" ]] && return 0

  if (( ! trailing_space && ${#args[@]} > 0 )); then
    local last="${words[-1]}"
    before="${before%"$last"}"
  fi
  READLINE_LINE="${before}${selected}${after}"
  READLINE_POINT=$(( ${#before} + ${#selected} ))
}

# Support fzf's `pkgmgr install **<Tab>` completion convention when fzf bash integration is loaded.
_fzf_complete_pkgmgr() {
  local -a words=("${COMP_WORDS[@]:1:COMP_CWORD}")
  local prefix=""
  if (( ${#words[@]} > 0 )); then
    prefix="${words[-1]}"
    if [[ "$prefix" == *"**" ]]; then
      words[-1]="${prefix%\*\*}"
    fi
  fi
  _fzf_complete --multi --reverse --delimiter=$'\t' --with-nth=1,2 --preview='pkgmgr info {1}' -- "$@" < <(
    PKGMGR_COMPLETE_SHELL=fzf command "${COMP_WORDS[0]:-pkgmgr}" __complete "${words[@]}" 2>/dev/null
  )
}

_fzf_complete_pkgmgr_post() {
  cut -f1
}

complete -F _pkgmgr_completions pkgmgr

if [[ $- == *i* ]] && command -v fzf >/dev/null 2>&1; then
  bind -x '"\C-x\C-p": _pkgmgr_fzf_readline' 2>/dev/null || true
fi
