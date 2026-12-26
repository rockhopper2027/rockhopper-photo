#!/bin/sh
set -eu

data=${XDG_DATA_HOME:-"$HOME/.local/share"}
case $data in
    /*) ;;
    *) printf '%s\n' 'XDG_DATA_HOME 必须是绝对路径。' >&2; exit 1 ;;
esac
if [ ! -d "$data" ]; then
    printf '%s\n' '尚未安装 Auto Photo。'
    exit 0
fi
data=$(CDPATH='' cd -- "$data" && pwd -P)
app="$data/auto-photo-app"
desktop="$data/applications/auto-photo.desktop"
icon="$data/icons/hicolor/scalable/apps/auto-photo.svg"
exec 9<"$data"
flock -x 9

if [ ! -e "$app" ] && [ ! -L "$app" ]; then
    printf '%s\n' '尚未安装 Auto Photo。'
    exit 0
fi
if [ -L "$app" ] || [ ! -d "$app" ] ||
    [ -L "$app/.auto-photo-install" ] || [ ! -f "$app/.auto-photo-install" ] ||
    [ "$(cat -- "$app/.auto-photo-install")" != 'auto-photo-user-install-v1' ]; then
    printf '无法确认是 Auto Photo 安装目录：%s\n' "$app" >&2
    exit 1
fi

for entry in "$desktop" "$icon"; do
    if [ -L "$entry" ] && [ "$(readlink -- "$entry")" = "$app/current/${entry##*/}" ]; then
        rm -f -- "$entry"
    fi
done
rm -rf -- "$app"
printf '已卸载 Auto Photo。图库和照片仍保存在原处。\n'
