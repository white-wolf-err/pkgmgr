#!/bin/bash

# ---  AUR Package Manager ---
# Highly responsive, visually rich package browser for AUR

set -e

# -----> COLORS DEFINITION <----- #

CLR_PRIMARY="\e[38;5;147m"

# --- 1. Root Check ---
if [[ $EUID -eq 0 ]]; then
    echo "Error: Don't run this script as root"
    exit 1
fi

# --- 2. Dependencies ---
deps=(fzf bat gum awk sudo yay)
missing=()
for dep in "${deps[@]}"; do
    if ! command -v "$dep" &>/dev/null; then
        missing+=("$dep")
    fi
done

if [[ ${#missing[@]} -gt 0 ]]; then
    echo "Installing missing dependencies: ${missing[*]}..."
    if ! sudo pacman -S --needed --noconfirm "${missing[@]}"; then
        echo "Failed to install dependencies. Exiting."
        exit 1
    fi
fi

# --- 3. Caching & Fetching ---
CACHE_FILE="/tmp/dms_aur_cache_$(id -u).txt"
CACHE_AGE=86400 # 24 hours

export CACHE_FILE

update_cache() {
    yay -Sl | awk -v OFS='\t' '$1 == "aur" {
        repo = $1; pkg = $2; ver = $3

        rc = "\033[38;5;12m" # light blue for aur
        rs = "\033[0m"; pc = "\033[38;5;253m"; vc = "\033[38;5;240m"

        weight = (pkg ~ /-bin$/) ? 1 : (pkg ~ /-git$/) ? 3 : 2

        sortkey = sprintf("%d%05d%s", weight, length(pkg), pkg)
        display = sprintf("%s%-20s%s  %s%-45s%s  %s%s%s", rc, "["repo"]", rs, pc, pkg, rs, vc, ver, rs)

        print sortkey, pkg, display
    }' | sort -t$'\t' -k1,1 | cut -f2- >"${CACHE_FILE}.tmp"
    mv "${CACHE_FILE}.tmp" "$CACHE_FILE"
}
export -f update_cache

# Always update if user is troubleshooting
update_cache

if [[ ! -s "$CACHE_FILE" ]]; then
    gum style --foreground 196 "Error: Package cache is empty or failed to build."
    exit 1
fi

# --- 4. FZF Interface ---
BIND_REFRESH='ctrl-r:reload(bash -c "update_cache"; cat "'$CACHE_FILE'")'

# Run FZF and capture output
selected=$(
    cat "$CACHE_FILE" | fzf \
        --multi \
        --ansi \
        --prompt='󰏗 Search AUR Packages: ' \
        --header='TAB: Select | ENTER: Install | ESC: Cancel | CTRL-R: Refresh | CTRL-/: Toggle Preview' \
        --pointer='▶' \
        --marker='✔' \
        --layout=reverse \
        --border=rounded \
        --info=inline-right \
        --height=100% \
        --delimiter='\t' \
        --nth=1 \
        --with-nth=2 \
        --preview="yay -Si {1} 2>/dev/null | bat --language=yaml --color=always --plain --theme=ansi || echo 'No info available'" \
        --preview-window="right,50%,wrap,border-left,<110(down,50%,wrap,border-top)" \
        --bind="$BIND_REFRESH" \
        --bind='ctrl-/:toggle-preview' \
        --tiebreak=begin,length,index \
        --color='header:italic:blue,pointer:147,marker:47,border:147,prompt:147'
)

if [[ -z "$selected" ]]; then
    clear
    gum style --foreground 240 "No packages selected."
    exit 0
fi

pkg_names=$(echo "$selected" | cut -f1)

# --- 5. Confirmation UI ---
clear # clear the terminal first

echo
echo
echo -e "${CLR_PRIMARY}  █████╗ ██╗   ██╗██████╗                                                          "
echo -e "${CLR_PRIMARY} ██╔══██╗██║   ██║██╔══██╗                                                         "
echo -e "${CLR_PRIMARY} ███████║██║   ██║██████╔╝                                                         "
echo -e "${CLR_PRIMARY} ██╔══██║██║   ██║██╔══██╗                                                         "
echo -e "${CLR_PRIMARY} ██║  ██║╚██████╔╝██║  ██║                                                         "
echo -e "${CLR_PRIMARY} ╚═╝  ╚═╝ ╚═════╝ ╚═╝  ╚═╝                                                         "
echo -e "${CLR_PRIMARY}                                                                                   "
echo -e "${CLR_PRIMARY} ██╗███╗   ██╗███████╗████████╗ █████╗ ██╗     ██╗     ███████╗██████╗             "
echo -e "${CLR_PRIMARY} ██║████╗  ██║██╔════╝╚══██╔══╝██╔══██╗██║     ██║     ██╔════╝██╔══██╗            "
echo -e "${CLR_PRIMARY} ██║██╔██╗ ██║███████╗   ██║   ███████║██║     ██║     █████╗  ██████╔╝            "
echo -e "${CLR_PRIMARY} ██║██║╚██╗██║╚════██║   ██║   ██╔══██║██║     ██║     ██╔══╝  ██╔══██╗            "
echo -e "${CLR_PRIMARY} ██║██║ ╚████║███████║   ██║   ██║  ██║███████╗███████╗███████╗██║  ██║██╗██╗██╗██╗"
echo -e "${CLR_PRIMARY} ╚═╝╚═╝  ╚═══╝╚══════╝   ╚═╝   ╚═╝  ╚═╝╚══════╝╚══════╝╚══════╝╚═╝  ╚═╝╚═╝╚═╝╚═╝╚═╝"
echo
echo

count=$(echo "$pkg_names" | wc -l)
echo -e "\033[38;5;250mYou have selected \033[38;5;47m\033[1m${count}\033[0m\033[38;5;250m package(s):\033[0m"
echo

echo "$pkg_names" | awk '{print "  📦 \033[38;5;147m" $1 "\033[0m"}'
echo

if ! gum confirm "Install these packages?" --affirmative="Install" --negative="Cancel"; then
    echo
    gum style --foreground 240 "Installation cancelled."
    exit 0
fi

# --- 6. Installation ---
echo
gum style --foreground 147 "Executing yay..."
echo

if echo "$pkg_names" | xargs -r yay -S --needed --noconfirm; then
    echo
    gum style --foreground 47 --bold "✓ Installation Complete!"
    if command -v notify-send &>/dev/null; then
        notify-send "TUI AUR installer" "Installation of $count package(s) complete." -i folder-download 2>/dev/null &
        disown
    fi
else
    exit_code=$?
    echo
    if [[ $exit_code -eq 130 ]]; then
        gum style --foreground 240 "Installation cancelled by user."
    else
        gum style --foreground 196 --bold "✗ Installation Failed"
    fi
    exit $exit_code
fi
