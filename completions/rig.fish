# Fish shell completion for rig with tabular descriptions and fzf helper.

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
