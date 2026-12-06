#!/bin/bash

# --- DMS Flatpak Package Manager ---
# Highly responsive, visually rich package browser for Flatpak

set -e

# -----> COLORS DEFINITION <----- #

CLR_PRIMARY="\e[38;5;147m"

# --- 1. Root Check ---
if [[ $EUID -eq 0 ]]; then
   echo "Error: Don't run this script as root"
   exit 1
fi

# --- 2. Dependencies ---
deps=(fzf bat gum awk flatpak)
missing=()
for dep in "${deps[@]}"; do
    if ! command -v "$dep" &> /dev/null; then
        missing+=("$dep")
    fi
done

if [[ ${#missing[@]} -gt 0 ]]; then
    echo "Installing missing dependencies: ${missing[*]}..."
    if command -v pacman &> /dev/null; then
        sudo pacman -S --needed --noconfirm "${missing[@]}" || exit 1
    else
        echo "Please install missing dependencies first: ${missing[*]}"
        exit 1
    fi
fi

# --- 3. Caching & Fetching ---
CACHE_FILE="/tmp/dms_flatpak_cache_$(id -u).txt"
CACHE_AGE=86400 # 24 hours

export CACHE_FILE

update_cache() {
    flatpak remote-ls --columns=application,name,version 2>/dev/null | awk -F'\t' '{
        appid = $1; name = $2; ver = $3

        nc = "\033[38;5;47m"  # light green for name
        ac = "\033[38;5;245m" # gray for app id
        vc = "\033[38;5;240m" # dark gray for version
        rs = "\033[0m"

        # Tab-separated fields for fzf:
        # 1: length (internal)
        # 2: name (internal)
        # 3: AppID (matching field & extraction)
        # 4: display line
        printf "%d\t%s\t%s\t%s%-35s%s %s%-45s%s %s%s%s\n", length(name), name, appid, nc, name, rs, ac, appid, rs, vc, ver, rs
    }' | sort -t$'\t' -k1,1n -k2,2 | cut -f3- > "${CACHE_FILE}.tmp"
    mv "${CACHE_FILE}.tmp" "$CACHE_FILE"
}
export -f update_cache

needs_update=false
if [[ ! -f "$CACHE_FILE" ]]; then
    needs_update=true
else
    # Check age
    file_age=$(($(date +%s) - $(stat -c %Y "$CACHE_FILE" 2>/dev/null || echo 0)))
    if [[ $file_age -gt $CACHE_AGE ]]; then
        needs_update=true
    fi
fi

if [[ "$needs_update" == true ]]; then
    gum spin --spinner dot --title " Fetching Flatpak database..." -- bash -c 'update_cache'
fi

if [[ ! -s "$CACHE_FILE" ]]; then
    gum style --foreground 196 "Error: Package cache is empty or failed to build. Do you have flatpak remotes configured?"
    exit 1
fi

# --- 4. FZF Interface ---
BIND_REFRESH='ctrl-r:reload(bash -c "update_cache"; cat "'$CACHE_FILE'")'

# Run FZF and capture output
selected=$(cat "$CACHE_FILE" | fzf \
    --multi \
    --ansi \
    --prompt='󰏗 Search Flatpak: ' \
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
    --preview="flatpak remote-info flathub {1} 2>/dev/null | bat --language=yaml --color=always --plain --theme=ansi || echo 'No info available'" \
    --preview-window="right,50%,wrap,border-left,<110(down,50%,wrap,border-top)" \
    --bind="$BIND_REFRESH" \
    --bind='ctrl-/:toggle-preview' \
    --tiebreak=begin,length,index \
    --color='header:italic:green,pointer:47,marker:47,border:47,prompt:47'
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
echo -e "${CLR_PRIMARY} ███████╗██╗      █████╗ ████████╗██████╗  █████╗  ██████╗██╗  ██╗                 "
echo -e "${CLR_PRIMARY} ██╔════╝██║     ██╔══██╗╚══██╔══╝██╔══██╗██╔══██╗██╔════╝██║ ██╔╝                 "
echo -e "${CLR_PRIMARY} █████╗  ██║     ███████║   ██║   ██████╔╝███████║██║     █████╔╝                  "
echo -e "${CLR_PRIMARY} ██╔══╝  ██║     ██╔══██║   ██║   ██╔═══╝ ██╔══██║██║     ██╔═██╗                  "
echo -e "${CLR_PRIMARY} ██║     ███████╗██║  ██║   ██║   ██║     ██║  ██║╚██████╗██║  ██╗                 "
echo -e "${CLR_PRIMARY} ╚═╝     ╚══════╝╚═╝  ╚═╝   ╚═╝   ╚═╝     ╚═╝  ╚═╝ ╚═════╝╚═╝  ╚═╝                 "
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

echo "$pkg_names" | awk '{print "  📦 \033[38;5;47m" $1 "\033[0m"}'
echo

if ! gum confirm "Install these packages?" --affirmative="Install" --negative="Cancel"; then
    echo
    gum style --foreground 240 "Installation cancelled."
    exit 0
fi

# --- 6. Installation ---
echo
gum style --foreground 47 "Executing flatpak install..."
echo

if echo "$pkg_names" | xargs -r flatpak install flathub -y; then
    echo
    gum style --foreground 47 --bold "✓ Installation Complete!"
    if command -v notify-send &> /dev/null; then
        notify-send "TUI Flatpak Installer" "Installation of $count Flatpak(s) complete." -i folder-download 2>/dev/null & disown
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
