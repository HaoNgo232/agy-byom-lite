BINARY         := agy-byom-lite.exe
CONSOLE_BINARY := agy-byom-console.exe
DIST_DIR       := dist
VERSION        ?=

VERSION_FLAG := $(if $(VERSION), -X agy-byom/internal/version.Version=$(VERSION),)

.PHONY: all sync-plugin ui build build-console test clean

all: test build

# Keep the embedded plugin copy (used by release binaries) in sync with plugin/.
sync-plugin:
	rm -rf internal/plugin/dist
	mkdir -p internal/plugin/dist
	cp -r plugin/. internal/plugin/dist/

# Rebuild the Tailwind CSS + daisyUI stylesheet inlined into BYOM Studio.
ui:
	cd tools/studio-ui && npm run build

build: sync-plugin
	go build -trimpath -ldflags="-s -w -H windowsgui$(VERSION_FLAG)" -o $(BINARY) ./cmd/agy-byom

build-console: sync-plugin
	go build -trimpath -ldflags="-s -w$(VERSION_FLAG)" -o $(CONSOLE_BINARY) ./cmd/agy-byom

test: sync-plugin
	go test ./...

clean:
	rm -rf $(BINARY) $(CONSOLE_BINARY) $(DIST_DIR) cmd/agy-byom/rsrc_*.syso
