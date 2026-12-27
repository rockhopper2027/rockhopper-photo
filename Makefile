.PHONY: package test

package:
	./packaging/package-linux.sh

test:
	go test -tags sqlite_fts5 ./...

.PHONY: desktop-setup desktop-test desktop-mygo desktop-dogtail desktop-live

desktop-setup:
	bash qa/desktop/setup.sh

desktop-test:
	$(MAKE) desktop-mygo
	$(MAKE) desktop-dogtail

desktop-mygo desktop-dogtail desktop-live:
	@"$(HOME)/.local/share/auto-photo-qa/venv/bin/python" qa/desktop/native.py $(@:desktop-%=%)
