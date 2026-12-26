#!/bin/sh
# Optional online acceptance. Build the isolated QA image with run.sh first.
set -eu
cd "$(dirname "$0")/../.."
sample=$(realpath "${1:?specify CC0 a7m3.ARW}")
printf '%s  %s\n' 250784580ea527442c09004417bb0eead484f2bf3ee8f9121a776ac65bb50d0f "$sample" | sha256sum -c -
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
go test -c -o "$work/check" ./internal/adapters/rawtherapee
docker run --rm --user "$(id -u):$(id -g)" -v "$work/check:/qa:ro" -v "$sample:/sample.ARW:ro" \
 -e AUTOPHOTO_TEST_INSTALL=1 -e AUTOPHOTO_TEST_ARW=/sample.ARW -e AUTOPHOTO_TEST_WIDTH=6000 -e AUTOPHOTO_TEST_HEIGHT=4000 \
 auto-photo-qa:trixie /qa -test.run '^TestRealARW$' -test.v
