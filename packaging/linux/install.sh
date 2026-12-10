#!/bin/sh
# Installs TwinFM for the current user (~/.local) or, with --system, for
# everyone (/usr/local, needs root). Add --uninstall to remove it:
#   ./install.sh [--system] [--uninstall]
set -e
here=$(cd "$(dirname "$0")" && pwd)
prefix="$HOME/.local"
[ "$1" = "--system" ] && { prefix=/usr/local; shift; }
bin="$prefix/bin"
apps="$prefix/share/applications"
icons="$prefix/share/icons/hicolor/512x512/apps"

if [ "$1" = "--uninstall" ]; then
	rm -f "$bin/twinfm" "$apps/twinfm.desktop" "$icons/twinfm.png"
	echo "TwinFM removed from $prefix"
	exit 0
fi

mkdir -p "$bin" "$apps" "$icons"
install -m 755 "$here/twinfm" "$bin/twinfm"
install -m 644 "$here/twinfm.desktop" "$apps/twinfm.desktop"
install -m 644 "$here/twinfm.png" "$icons/twinfm.png"
command -v update-desktop-database >/dev/null && update-desktop-database "$apps" 2>/dev/null || true
command -v gtk-update-icon-cache >/dev/null && gtk-update-icon-cache -q "$prefix/share/icons/hicolor" 2>/dev/null || true
echo "TwinFM installed to $bin/twinfm"
case ":$PATH:" in *":$bin:"*) ;; *) echo "Note: $bin is not in PATH." ;; esac
