#!/bin/sh
set -eu
umask 022

source_directory=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd -P)
data=${XDG_DATA_HOME:-"$HOME/.local/share"}
case $data in
    /*) ;;
    *) printf '%s\n' 'XDG_DATA_HOME 必须是绝对路径。' >&2; exit 1 ;;
esac
case $data in
    *"$(printf '\r')"*|*"$(printf '\t')"*|*'
'*) printf '%s\n' 'XDG_DATA_HOME 不能含回车、制表符或换行符。' >&2; exit 1 ;;
esac
if [ "$(uname -s)" != Linux ] || [ "$(uname -m)" != x86_64 ]; then
    printf '%s\n' '此发布包适用于 Linux x86_64。' >&2
    exit 1
fi
if [ ! -x "$source_directory/auto-photo" ]; then
    printf '%s\n' '请从解压后的发布包运行安装器。' >&2
    exit 1
fi

mkdir -p -- "$data"
data=$(CDPATH='' cd -- "$data" && pwd -P)
app="$data/auto-photo-app"
desktop="$data/applications/auto-photo.desktop"
icon="$data/icons/hicolor/scalable/apps/auto-photo.svg"
exec 9<"$data"
flock -x 9

if [ -e "$app" ] || [ -L "$app" ]; then
    if [ -L "$app" ] || [ ! -d "$app" ] ||
        [ -L "$app/.auto-photo-install" ] || [ ! -f "$app/.auto-photo-install" ] ||
        [ "$(cat -- "$app/.auto-photo-install")" != 'auto-photo-user-install-v1' ]; then
        printf '已有同名目录：%s\n' "$app" >&2
        exit 1
    fi
else
    mkdir -m 0755 -- "$app"
    printf '%s\n' 'auto-photo-user-install-v1' > "$app/.auto-photo-install"
fi
for entry in "$desktop" "$icon"; do
    expected="$app/current/${entry##*/}"
    if [ -e "$entry" ] || [ -L "$entry" ]; then
        if [ ! -L "$entry" ] || [ "$(readlink -- "$entry")" != "$expected" ]; then
            printf '已有同名桌面文件：%s\n' "$entry" >&2
            exit 1
        fi
    fi
done

mkdir -p -- "${desktop%/*}" "${icon%/*}"
staging=$(mktemp -d "$app/.release.XXXXXXXX")
pointer="$app/.current.${staging##*.}"
desktop_created=false
icon_created=false
committed=false
cleanup() {
    rm -f -- "$pointer"
    if [ "$committed" = false ]; then
        if [ "$desktop_created" = true ]; then rm -f -- "$desktop"; fi
        if [ "$icon_created" = true ]; then rm -f -- "$icon"; fi
        rm -rf -- "$staging"
    fi
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

chmod 0755 -- "$staging"
install -m 0755 -- "$source_directory/auto-photo" "$source_directory/uninstall.sh" "$staging/"
install -m 0644 -- "$source_directory/auto-photo.svg" "$source_directory/INSTALL.md" "$source_directory/THIRD-PARTY.md" "$staging/"
cp -R -- "$source_directory/licenses" "$staging/"
# Desktop Entry string decoding and Exec argument decoding both use escapes.
program=$(printf '%s' "$app/current/auto-photo" | sed 's/\\/\\\\\\\\/g; s/["$`]/\\\\&/g; s/%/%%/g')
cat > "$staging/auto-photo.desktop" <<DESKTOP
[Desktop Entry]
Type=Application
Name=Auto Photo
Comment=Photo library and RAW development
Comment[zh_CN]=照片图库与 RAW 显影
Exec=/usr/bin/env "$program"
Icon=auto-photo
Terminal=false
Categories=Graphics;Photography;
StartupNotify=false
DESKTOP
if [ ! -L "$desktop" ]; then
    ln -sT -- "$app/current/auto-photo.desktop" "$desktop"
    desktop_created=true
fi
if [ ! -L "$icon" ]; then
    ln -sT -- "$app/current/auto-photo.svg" "$icon"
    icon_created=true
fi
previous=$(readlink -- "$app/current" || :)
ln -sT -- "${staging##*/}" "$pointer"
mv -fT -- "$pointer" "$app/current"
committed=true
case $previous in
    .release.[A-Za-z0-9][A-Za-z0-9][A-Za-z0-9][A-Za-z0-9][A-Za-z0-9][A-Za-z0-9][A-Za-z0-9][A-Za-z0-9])
        rm -rf -- "$app/$previous" ;;
esac

printf '已安装 Auto Photo。请从应用菜单打开，或运行：\n%s\n' "$app/current/auto-photo"
