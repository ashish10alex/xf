#!/bin/sh
# Installs the latest xf release on macOS or Linux:
#
#   curl -fsSL https://raw.githubusercontent.com/ashish10alex/xf/main/scripts/install.sh | sh
#
# XF_VERSION picks a release (e.g. v0.0.1) instead of the latest,
# XF_INSTALL_DIR the folder xf goes in (default ~/.local/bin), and
# XF_NO_MODIFY_PATH=1 skips adding it to your shell profile. The archive
# is checked against the release's checksums.txt before anything is
# installed.
set -eu

repo=ashish10alex/xf
dir=${XF_INSTALL_DIR:-$HOME/.local/bin}
case "$dir" in
/) ;;
*) dir=${dir%/} ;;
esac

case $(uname -s) in
Darwin) os=darwin ;;
Linux) os=linux ;;
*) echo "xf: unsupported OS $(uname -s); on Windows use scripts/install.ps1" >&2; exit 1 ;;
esac
case $(uname -m) in
x86_64 | amd64) arch=amd64 ;;
arm64 | aarch64) arch=arm64 ;;
*) echo "xf: unsupported architecture $(uname -m)" >&2; exit 1 ;;
esac

if [ -n "${XF_VERSION:-}" ]; then
    base=https://github.com/$repo/releases/download/$XF_VERSION
    echo "downloading xf $XF_VERSION ($os/$arch)..."
else
    base=https://github.com/$repo/releases/latest/download
    echo "downloading xf ($os/$arch)..."
fi
archive=xf_${os}_${arch}.tar.gz

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
if [ -t 2 ]; then
    curl -fL --progress-bar -o "$tmp/$archive" "$base/$archive"
else
    curl -fsSL -o "$tmp/$archive" "$base/$archive"
fi
echo "verifying checksum..."
curl -fsSL -o "$tmp/checksums.txt" "$base/checksums.txt"

want=$(awk -v f="$archive" '$2 == f { print $1 }' "$tmp/checksums.txt")
if command -v sha256sum >/dev/null 2>&1; then
    got=$(sha256sum "$tmp/$archive" | awk '{ print $1 }')
else
    got=$(shasum -a 256 "$tmp/$archive" | awk '{ print $1 }')
fi
if [ -z "$want" ] || [ "$want" != "$got" ]; then
    echo "xf: $archive doesn't match checksums.txt; nothing installed" >&2
    exit 1
fi

tar -xzf "$tmp/$archive" -C "$tmp" xf
mkdir -p "$dir"
# Moved into place rather than written over, so a running xf keeps its
# file and macOS doesn't kill the new one for a stale code signature.
mv -f "$tmp/xf" "$dir/xf"
echo "installed $dir/xf"

profile_has_dir() {
    [ -f "$1" ] || return 1
    active=$(grep -v '^[[:space:]]*#' "$1" 2>/dev/null || true)
    case "$active" in
    *"$dir"* | *"$path_expr"*) return 0 ;;
    esac
    case "$dir" in
    "$home"/*)
        case "$active" in
        *"~/${dir#"$home"/}"*) return 0 ;;
        esac
        ;;
    esac
    return 1
}

add_to_path() {
    case ":$PATH:" in
    *":$dir:"*) return 0 ;;
    esac

    if [ -n "${XF_NO_MODIFY_PATH:-}" ] && [ "$XF_NO_MODIFY_PATH" != "0" ]; then
        echo "add $dir to your PATH to run xf"
        return 0
    fi

    home=${HOME%/}
    case "$dir" in
    "$home"/*) path_expr="\$HOME/${dir#"$home"/}" ;;
    "$home") path_expr="\$HOME" ;;
    *) path_expr="$dir" ;;
    esac

    shell_path=${SHELL:-}
    shell_name=${shell_path##*/}
    profile=""
    path_line=""
    reload_cmd="source"
    case "$shell_name" in
    zsh)
        profile="${ZDOTDIR:-$home}/.zshrc"
        path_line="export PATH=\"$path_expr:\$PATH\""
        ;;
    bash)
        if [ "$os" = darwin ]; then
            if [ -f "$home/.bash_profile" ]; then
                profile="$home/.bash_profile"
            elif [ -f "$home/.profile" ]; then
                profile="$home/.profile"
            else
                profile="$home/.bash_profile"
            fi
        else
            profile="$home/.bashrc"
        fi
        path_line="export PATH=\"$path_expr:\$PATH\""
        ;;
    fish)
        profile="${XDG_CONFIG_HOME:-$home/.config}/fish/config.fish"
        path_line="fish_add_path \"$path_expr\""
        ;;
    sh | dash | ash | ksh | "")
        profile="$home/.profile"
        path_line="export PATH=\"$path_expr:\$PATH\""
        reload_cmd="."
        ;;
    esac

    if [ -z "$profile" ]; then
        echo "add $dir to your PATH to run xf"
        return 0
    fi

    case "$profile" in
    "$home"/*) display_profile="~/${profile#"$home"/}" ;;
    *) display_profile="$profile" ;;
    esac

    if profile_has_dir "$profile"; then
        echo "$dir is in $display_profile; restart your shell or run: $reload_cmd $display_profile"
        return 0
    fi

    profile_dir=$(dirname "$profile")
    can_write=0
    if [ -e "$profile" ]; then
        if [ -w "$profile" ]; then
            can_write=1
        fi
    elif [ ! -L "$profile" ] && mkdir -p "$profile_dir" 2>/dev/null && [ -w "$profile_dir" ]; then
        can_write=1
    fi
    if [ "$can_write" = 0 ]; then
        echo "add $dir to your PATH to run xf"
        return 0
    fi

    if [ -s "$profile" ]; then
        printf '\n# xf\n%s\n' "$path_line" >> "$profile"
    else
        printf '# xf\n%s\n' "$path_line" >> "$profile"
    fi
    echo "added $dir to $display_profile"
    echo "restart your shell or run: $reload_cmd $display_profile"
}

add_to_path
# Never a question here: an agent runs this script too, with no one to
# answer it.
echo "next, in your Dataform or dbt project: \"xf web\" opens it in your browser, \"xf doctor\" checks your setup"
echo "to install xf's agent skills for Claude Code, Codex, Antigravity or Cursor, run: xf skills install"
