.PHONY: package test

package:
	./packaging/package-linux.sh

test:
	go test -tags sqlite_fts5 ./...
