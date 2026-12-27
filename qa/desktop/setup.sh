#!/usr/bin/env bash
# Install only for the current user. Keep the CLI on the app's MyGo version.
set -euo pipefail
cd "$(dirname "$0")/../.."
base="$HOME/.local/share/auto-photo-qa"
mkdir -p "$HOME/.local/bin" "$base"
go build -mod=readonly -o "$HOME/.local/bin/mygo-automation" \
    github.com/egoist/mygo/plugins/automation/cmd/mygo-automation
"$HOME/.local/bin/mygo-automation" version

/usr/bin/python3 -m venv --system-site-packages "$base/venv"
python="$base/venv/bin/python"
"$python" -c 'import gi; gi.require_version("Atspi", "2.0"); from gi.repository import Atspi'
"$python" -m pip install --disable-pip-version-check 'dogtail==2.1.2'

# GNOME Wayland helper. Extract the distro package privately without installing
# its systemd or D-Bus activation files into the user's desktop session.
if [[ ${XDG_SESSION_TYPE:-} == wayland ]]; then
    "$python" -c 'import dbus'
    if ! "$python" -c 'import ponytail.ponytail' 2>/dev/null; then
        work=$(mktemp -d)
        trap 'rm -rf -- "$work"' EXIT
        (cd "$work" && apt-get download gnome-ponytail-daemon)
        dpkg-deb --extract "$work"/gnome-ponytail-daemon_*.deb "$base/ponytail"
        site=$("$python" -c 'import sysconfig; print(sysconfig.get_path("purelib"))')
        echo "$base/ponytail/usr/lib/python3/dist-packages" > "$site/auto-photo-ponytail.pth"
    fi
    "$python" -c 'import ponytail.ponytail'
fi
