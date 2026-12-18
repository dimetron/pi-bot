# cgo only for the desktop app (Wails); everything else is pure Go and is
# built and checked with CGO_ENABLED=0 (AGENTS.md §3).
NOCGO_PKGS = $(shell go list -f '{{if .GoFiles}}{{.ImportPath}}{{end}}' ./... | grep -v '/cmd/pibot$$')

APP      := bin/pi-bot.app
ICONSET  := bin/icons.iconset
WAILS    := go run github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
LINUX_ARCHS   := arm64 amd64
WINDOWS_ARCHS := amd64 arm64

.PHONY: test nocgo build app run dmg windows linux dist sync-plan skills clean grokbot-export

# -race needs cgo, so the tests run with it; nocgo proves the rest builds without.
test: nocgo
	CGO_ENABLED=1 go vet ./...
	CGO_ENABLED=1 go test -race ./...

nocgo:
	CGO_ENABLED=0 go build $(NOCGO_PKGS)
	@bad=$$(CGO_ENABLED=1 go list -deps -f '{{if .CgoFiles}}{{.ImportPath}}{{end}}' $(NOCGO_PKGS) | sort -u); \
	  if [ -n "$$bad" ]; then echo "cgo outside cmd/pibot: $$bad"; exit 1; fi

build:
	CGO_ENABLED=0 go build -o bin/pibot-sync ./cmd/pibot-sync
	CGO_ENABLED=0 go build -o bin/pibot-probe ./cmd/pibot-probe
	CGO_ENABLED=0 go build -o bin/grokbot-export ./cmd/grokbot-export
	CGO_ENABLED=1 go build -o bin/pibot ./cmd/pibot

# macOS bundle: notifications need a bundle id; ad-hoc signing gives the
# binary a stable identity for the Local Network permission prompt.
app: build
	rm -rf $(APP) $(ICONSET)
	mkdir -p $(APP)/Contents/MacOS $(APP)/Contents/Resources $(ICONSET)
	cp bin/pibot $(APP)/Contents/MacOS/pibot
	cp build/macos/Info.plist $(APP)/Contents/Info.plist
	for s in 16 32 128 256 512; do \
	  sips -z $$s $$s build/macos/appicon.png --out $(ICONSET)/icon_$${s}x$${s}.png >/dev/null; \
	  sips -z $$((s*2)) $$((s*2)) build/macos/appicon.png --out $(ICONSET)/icon_$${s}x$${s}@2x.png >/dev/null; \
	done
	iconutil -c icns $(ICONSET) -o $(APP)/Contents/Resources/icons.icns
	codesign --force --deep -s - $(APP)

run: app
	open $(APP)

# Disk image for sharing the app: the bundle plus an /Applications link. It is
# ad-hoc signed, not notarized, so Gatekeeper asks on first open (right-click → Open).
DMG := bin/pi-bot.dmg
dmg: app
	rm -rf bin/dmg $(DMG)
	mkdir -p bin/dmg
	cp -R $(APP) bin/dmg/
	ln -s /Applications bin/dmg/Applications
	hdiutil create -volname pi-bot -srcfolder bin/dmg -ov -format UDZO $(DMG) >/dev/null
	rm -rf bin/dmg
	@echo $(DMG)

# Windows: WebView2 through pure Go, so it cross-compiles with cgo off. The
# .syso carries the icon, version info and DPI manifest; windowsgui hides the console.
windows:
	@for a in $(WINDOWS_ARCHS); do \
	  $(WAILS) generate syso -arch $$a -icon build/windows/icon.ico -manifest build/windows/wails.exe.manifest \
	    -info build/windows/info.json -out cmd/pibot/rsrc_windows_$$a.syso >/dev/null && \
	  GOOS=windows GOARCH=$$a CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -H windowsgui" \
	    -o bin/windows-$$a/pi-bot.exe ./cmd/pibot || exit 1; \
	  rm -f cmd/pibot/rsrc_windows_$$a.syso; \
	done

# Linux: GTK4 + WebKitGTK through cgo, built in Docker per arch (amd64 runs
# under emulation on Apple silicon, so it is slow). .dockerignore keeps backup/ out.
linux:
	@for a in $(LINUX_ARCHS); do \
	  docker build --platform linux/$$a -f build/linux/Dockerfile --output bin/linux-$$a . || exit 1; \
	done

dist: app windows linux

sync-plan: build
	bin/pibot-sync

# Agent skills pinned in apm.lock.yaml (AGENTS.md §9). `apm update` bumps them.
skills:
	apm install --frozen

clean:
	rm -rf bin

# Server-side Grok Bot export: every session, every routine with its verbatim
# prompt. Needs the app signed in on this Mac (reads its token from the
# Keychain). Writes to backup/, which is git-ignored.
GROKBOT_DIR ?= backup/grokbot-$(shell date +%Y-%m-%d)
grokbot-export:
	go run ./cmd/grokbot-export -out $(GROKBOT_DIR) -v
