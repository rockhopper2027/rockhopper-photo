#!/bin/sh
set -eu

cd "$(dirname "$0")/.."
export LC_ALL=C TZ=UTC
unset TAR_OPTIONS GZIP GOFLAGS

export GOOS=linux GOARCH=amd64 GOAMD64=v1 CGO_ENABLED=1 GOWORK=off
export GOTOOLCHAIN="go$(awk '$1 == "go" { print $2; exit }' go.mod)"
export CC="${CC:-gcc}"
epoch=${SOURCE_DATE_EPOCH:-0}
case $epoch in
    *[!0-9]*) printf '%s\n' 'SOURCE_DATE_EPOCH 必须是非负整数。' >&2; exit 1 ;;
esac

bundle=auto-photo-linux-amd64
mkdir -p dist
temporary=$(mktemp -d dist/.package.XXXXXXXX)
trap 'rm -rf -- "$temporary"' EXIT
trap 'exit 1' HUP INT TERM
stage="$temporary/$bundle"
mkdir -p "$stage/licenses"

go build -mod=readonly -trimpath -buildvcs=false -tags sqlite_fts5 -ldflags='-s -w' -o "$stage/auto-photo" ./cmd/autophoto
install -m 0755 packaging/install.sh packaging/uninstall.sh "$stage/"
install -m 0644 packaging/auto-photo.svg packaging/THIRD-PARTY.md docs/INSTALL.md "$stage/"

{ go version; go version -m "$stage/auto-photo" | sed -n '/^[[:space:]]*dep[[:space:]]/p'; } > "$stage/licenses/versions.txt"
go list -deps -mod=readonly -tags sqlite_fts5 -f '{{if .Module}}{{if not .Module.Main}}{{.Module.Path}}{{"\t"}}{{.Module.Dir}}{{"\t"}}{{.Dir}}{{end}}{{else}}{{if .Standard}}go{{"\t"}}{{context.GOROOT}}{{"\t"}}{{.Dir}}{{end}}{{end}}' ./cmd/autophoto > "$temporary/packages"

tab=$(printf '\t')
while IFS=$tab read -r module base directory; do
    [ -n "$module" ] || continue
    while :; do
        destination="$stage/licenses/$module${directory#"$base"}"
        for notice in "$directory"/LICENSE* "$directory"/LICENCE* "$directory"/NOTICE* "$directory"/COPYING* "$directory"/PATENTS* "$directory"/AUTHORS*; do
            if [ -f "$notice" ] && [ ! -f "$destination/${notice##*/}" ]; then
                mkdir -p "$destination"
                install -m 0644 "$notice" "$destination/"
            fi
        done
        [ "$directory" = "$base" ] && break
        case "$directory" in
            "$base"/*) directory=${directory%/*} ;;
            *) printf '许可路径不在模块目录内：%s\n' "$directory" >&2; exit 1 ;;
        esac
    done
    if ! find "$stage/licenses/$module" -type f -name 'LICEN[CS]E*' -print -quit | grep -q .; then
        printf '缺少上游许可：%s\n' "$module" >&2
        exit 1
    fi
done < "$temporary/packages"

# Normalize modes on the archive independently of the caller's umask.
tar --sort=name --format=gnu --mtime="@$epoch" --owner=0 --group=0 --numeric-owner \
    --mode='u+rwX,go+rX,go-w' -cf "$temporary/$bundle.tar" -C "$temporary" "$bundle"
gzip -n -9 "$temporary/$bundle.tar"
mv -f -- "$temporary/$bundle.tar.gz" "dist/$bundle.tar.gz"
(
    cd dist
    sha256sum "$bundle.tar.gz"
) > "$temporary/$bundle.tar.gz.sha256"
mv -f -- "$temporary/$bundle.tar.gz.sha256" "dist/$bundle.tar.gz.sha256"
printf '发布包：dist/%s.tar.gz（%s 字节）\n' "$bundle" "$(stat -c %s "dist/$bundle.tar.gz")"
