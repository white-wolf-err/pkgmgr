#!/bin/bash

# --- DMS AUR Uninstaller ---
# Highly responsive, visually rich package browser for removing installed packages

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
    if ! command -v "$dep" &> /dev/null; then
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
CACHE_FILE="/tmp/dms_remove_cache_$(id -u).txt"

export CACHE_FILE

update_cache() {
    yay -Qe | awk '{
        pkg = $1; ver = $2

        pc = "\033[38;5;253m"
        vc = "\033[38;5;240m"
        rs = "\033[0m"

        # Tab-separated fields for fzf:
        # 1: length (internal)
        # 2: pkg (internal)
        # 3: pkg name (matching field)
        # 4: display line
        printf "%d\t%s\t%s\t%s%-45s%s  %s%s%s\n", length(pkg), pkg, pkg, pc, pkg, rs, vc, ver, rs
    }' | sort -t$'\t' -k1,1n -k2,2 | cut -f3- > "${CACHE_FILE}.tmp"
    mv "${CACHE_FILE}.tmp" "$CACHE_FILE"
}
export -f update_cache

gum spin --spinner dot --title " Fetching installed packages..." -- bash -c 'update_cache'

if [[ ! -s "$CACHE_FILE" ]]; then
    gum style --foreground 196 "Error: Package list is empty or failed to build."
    exit 1
fi

# --- 4. FZF Interface ---
BIND_REFRESH='ctrl-r:reload(bash -c "update_cache"; cat "'$CACHE_FILE'")'

# Run FZF and capture output
selected=$(cat "$CACHE_FILE" | fzf \
    --multi \
    --ansi \
    --prompt='󰏗 Search Installed Packages: ' \
    --header='TAB: Select | ENTER: Remove | ESC: Cancel | CTRL-R: Refresh | CTRL-/: Toggle Preview' \
    --pointer='▶' \
    --marker='✖' \
    --layout=reverse \
    --border=rounded \
    --info=inline-right \
    --height=100% \
    --delimiter='\t' \
    --nth=1 \
    --with-nth=2 \
    --preview="yay -Qi {1} 2>/dev/null | bat --language=yaml --color=always --plain --theme=ansi || echo 'No info available'" \
    --preview-window="right,50%,wrap,border-left,<110(down,50%,wrap,border-top)" \
    --bind="$BIND_REFRESH" \
    --bind='ctrl-/:toggle-preview' \
    --tiebreak=begin,length,index \
    --color='header:italic:red,pointer:196,marker:196,border:196,prompt:196'
)

if [[ -z "$selected" ]]; then
    clear
    gum style --foreground 240 "No packages selected."
    exit 0
fi

pkg_names=$(echo "$selected" | cut -f1)

# --- 5. Confirmation UI ---
clear

echo
echo
echo -e "${CLR_PRIMARY} ██████╗ ██╗  ██╗ ██████╗                                                 "
echo -e "${CLR_PRIMARY} ██╔══██╗██║ ██╔╝██╔════╝                                                 "
echo -e "${CLR_PRIMARY} ██████╔╝█████╔╝ ██║  ███╗                                                "
echo -e "${CLR_PRIMARY} ██╔═══╝ ██╔═██╗ ██║   ██║                                                "
echo -e "${CLR_PRIMARY} ██║     ██║  ██╗╚██████╔╝                                                "
echo -e "${CLR_PRIMARY} ╚═╝     ╚═╝  ╚═╝ ╚═════╝                                                 "
echo -e "${CLR_PRIMARY}                                                                          "
echo -e "${CLR_PRIMARY} ██████╗ ███████╗███╗   ███╗ ██████╗ ██╗   ██╗███████╗██████╗             "
echo -e "${CLR_PRIMARY} ██╔══██╗██╔════╝████╗ ████║██╔═══██╗██║   ██║██╔════╝██╔══██╗            "
echo -e "${CLR_PRIMARY} ██████╔╝█████╗  ██╔████╔██║██║   ██║██║   ██║█████╗  ██████╔╝            "
echo -e "${CLR_PRIMARY} ██╔══██╗██╔══╝  ██║╚██╔╝██║██║   ██║╚██╗ ██╔╝██╔══╝  ██╔══██╗            "
echo -e "${CLR_PRIMARY} ██║  ██║███████╗██║ ╚═╝ ██║╚██████╔╝ ╚████╔╝ ███████╗██║  ██║██╗██╗██╗██╗"
echo -e "${CLR_PRIMARY} ╚═╝  ╚═╝╚══════╝╚═╝     ╚═╝ ╚═════╝   ╚═══╝  ╚══════╝╚═╝  ╚═╝╚═╝╚═╝╚═╝╚═╝"
echo
echo

count=$(echo "$pkg_names" | wc -l)
echo -e "\033[38;5;250mYou have selected \033[38;5;196m\033[1m${count}\033[0m\033[38;5;250m package(s) to remove:\033[0m"
echo

echo "$pkg_names" | awk '{print "  🗑️ \033[38;5;196m" $1 "\033[0m"}'
echo

if ! gum confirm "Remove these packages?" --affirmative="Remove" --negative="Cancel"; then
    echo
    gum style --foreground 240 "Removal cancelled."
    exit 0
fi

# --- 6. Uninstallation ---
echo
gum style --foreground 196 "Executing pacman -Rns..."
echo

if echo "$pkg_names" | xargs -r sudo pacman -Rns --noconfirm; then
    echo
    gum style --foreground 47 --bold "✓ Removal Complete!"
    if command -v notify-send &> /dev/null; then
        notify-send "TUI Package Remover" "Removal of $count package(s) complete." -i folder-download 2>/dev/null & disown
    fi
else
    exit_code=$?
    echo
    if [[ $exit_code -eq 130 ]]; then
        gum style --foreground 240 "Removal cancelled by user."
    else
        gum style --foreground 196 --bold "✗ Removal Failed"
    fi
    exit $exit_code
fi
