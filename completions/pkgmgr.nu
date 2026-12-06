# Nushell completion module and fzf helper for pkgmgr.

export def "nu-complete pkgmgr" [context: string] {
  let trailing_space = ($context | str ends-with " ")
  let parts = ($context | split row " " | where { |it| ($it | str length) > 0 })
  let bin = if ($parts | length) > 0 { $parts | first } else { "pkgmgr" }
  let rest = if ($parts | length) > 1 { $parts | skip 1 } else { [] }
  let args = if $trailing_space { $rest | append "" } else { $rest }
  let raw = (with-env { PKGMGR_COMPLETE_SHELL: "nushell" } { ^$bin __complete ...$args } | complete)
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
  ...args: string@"nu-complete pkgmgr"
]

extern "pkgmgr" [
  ...args: string@"nu-complete pkgmgr"
]

export def "pkgmgr-fzf" [
  ...args: string@"nu-complete pkgmgr"
] {
  let raw = (with-env { PKGMGR_COMPLETE_SHELL: "fzf" } { ^pkgmgr __complete ...$args } | complete)
  if $raw.exit_code != 0 {
    return []
  }
  $raw.stdout
  | fzf --multi --height=70% --layout=reverse --border --delimiter="\t" --with-nth=1,2 --tiebreak=begin,length --preview="pkgmgr info {1}" --preview-window="right:55%:wrap"
  | lines
  | where { |line| ($line | str trim | str length) > 0 }
  | each { |line| ($line | split row "\t" | first) }
}
