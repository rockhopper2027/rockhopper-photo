#!/bin/sh
set -eu
directory=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd -P)
exec "$directory/auto-photo-linux-amd64/auto-photo" -data "$directory/Color24-workspace"
