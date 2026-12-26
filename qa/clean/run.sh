#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."
fixture=$(mktemp -d)
trap 'rm -rf -- "$fixture"' EXIT
cp --reflink=auto -- "${1:?specify a Sony ARW sample}" "$fixture/photo.ARW"
docker build -t auto-photo-qa:trixie qa/clean
docker run --init --rm --network none --user "$(id -u):$(id -g)" -v "$PWD/dist:/package:ro" -v "$PWD/qa/clean:/qa:ro" -v "$fixture:/photos:ro" auto-photo-qa:trixie xvfb-run -a -s '-screen 0 1440x980x24 -nolisten tcp' sh /qa/verify.sh
