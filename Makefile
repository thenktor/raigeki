NAME := raigeki
# Sources that end up in the binary. The SQL migrations are embedded with
# go:embed, so editing one of them has to trigger a rebuild as well.
SRCS := $(shell find . -type f \( -name '*.go' -o -name '*.sql' \) ! -name '*_test.go' | sort)
# The web assets are embedded too (templates/*.html and static/ in web/server.go).
# They are not Go code, so they need their own line; the Go files below web/ are
# already in SRCS.
FILES_WEB := $(shell find web -type f ! -name '*.go' | sort)

BUILDINFO := codeberg.org/unixery/buildinfo
GOVERSIONINFO := $(shell command -v goversioninfo 2>/dev/null)

.DEFAULT_GOAL := debug

# if inside a git working tree, set some vars
ifeq ($(shell git rev-parse --is-inside-work-tree 2>/dev/null),true)
GIT_SHA := $(shell git rev-parse --short HEAD)
GIT_TAG := $(shell git describe --tags 2>/dev/null)
GIT_DIRTY := $(if $(strip $(shell git status --porcelain)),true,false)
else
GIT_SHA := n/a
GIT_DIRTY := n/a
GIT_TAG := n/a
endif
# optional: if empty, set dummy version
ifeq ($(strip $(GIT_TAG)),)
GIT_TAG := v0.0.0
endif
# optional: print warning warning on dirty working tree, append -dirty to commit id
ifeq ($(GIT_DIRTY),true)
$(warning Git working tree is dirty)
GIT_SHA := $(GIT_SHA)-dirty
endif

# Windows VERSIONINFO numeric version, derived from the git tag and commit count.
VERSION_BASE := $(shell echo '$(GIT_TAG)' | sed -nE 's/^v?([0-9]+)\.([0-9]+)\.([0-9]+).*/\1 \2 \3/p')
VERSION_MAJOR := $(or $(word 1,$(VERSION_BASE)),0)
VERSION_MINOR := $(or $(word 2,$(VERSION_BASE)),0)
VERSION_PATCH := $(or $(word 3,$(VERSION_BASE)),0)
VERSION_BUILD := $(shell git rev-list --count HEAD 2>/dev/null || echo 0)
VERSION_STR := $(VERSION_MAJOR).$(VERSION_MINOR).$(VERSION_PATCH).$(VERSION_BUILD)

VERSIONINFO_FLAGS := \
	-ver-major $(VERSION_MAJOR) -ver-minor $(VERSION_MINOR) \
	-ver-patch $(VERSION_PATCH) -ver-build $(VERSION_BUILD) \
	-product-ver-major $(VERSION_MAJOR) -product-ver-minor $(VERSION_MINOR) \
	-product-ver-patch $(VERSION_PATCH) -product-ver-build $(VERSION_BUILD) \
	-file-version "$(VERSION_STR)" -product-version "$(VERSION_STR)"

# The binaries embed GIT_SHA/GIT_TAG via ldflags, but make only compares
# file mtimes, so a commit or tag alone would not trigger a rebuild.
# A state file bridges the gap; all binaries depend on it:
#
#   git-state (phony) -> bin/.git-state -> binaries
#
# git-state is .PHONY, so it is always out-of-date, which makes the
# bin/.git-state recipe run on every build. The recipe only rewrites
# the file when the value actually changed, so the file's mtime only
# changes then. The binaries depend on the real file, not the phony
# target: make compares mtimes, so they are rebuilt only when the file
# was rewritten. (Depending on the phony target directly would rebuild
# on every invocation.)
GIT_STATE := bin/.git-state

ifneq (,$(wildcard ./.env))
	include .env
	export
endif

.PHONY: git-state
git-state:

${GIT_STATE}: git-state
	@mkdir -p bin
	@echo "${GIT_SHA} ${GIT_TAG}" > ${GIT_STATE}.tmp
	@if cmp -s ${GIT_STATE}.tmp ${GIT_STATE} 2>/dev/null; then \
		rm -f ${GIT_STATE}.tmp; \
	else \
		mv ${GIT_STATE}.tmp ${GIT_STATE}; \
	fi

.PHONY: build
build: freebsd linux darwin windows

.PHONY: sign
sign: sign-windows sign-darwin

.PHONY: freebsd linux darwin windows
freebsd: bin/freebsd-amd64/${NAME}
linux: bin/linux-amd64/${NAME}
darwin: bin/darwin-arm64/${NAME}
windows: bin/windows-amd64/${NAME}.exe

.PHONY: sign-darwin sign-windows
sign-darwin:  bin/darwin-arm64/${NAME}-signed
sign-windows: bin/windows-amd64/${NAME}-signed.exe

#
# TESTING
#
.PHONY: debug
debug:
	go run -ldflags "-X '${BUILDINFO}.GitSha=${GIT_SHA}' -X '${BUILDINFO}.GitTag=${GIT_TAG}'" . server

.PHONY: test
test:
	go test ./... -timeout 60s

.PHONY: vet
vet:
	go vet ./...

.PHONY: check
check: vet test
	@echo "vet and tests passed"

#
# BUILDING
#
bin/freebsd-amd64/${NAME}: $(SRCS) $(FILES_WEB) ${GIT_STATE}
	@mkdir -p bin/freebsd-amd64/
	@echo "Building freebsd-amd64..."
	env GOOS=freebsd GOARCH=amd64 go build -trimpath -ldflags "-X '${BUILDINFO}.GitSha=${GIT_SHA}' -X '${BUILDINFO}.GitTag=${GIT_TAG}' -s -w" -o bin/freebsd-amd64/${NAME}

bin/linux-amd64/${NAME}: $(SRCS) $(FILES_WEB) ${GIT_STATE}
	@mkdir -p bin/linux-amd64/
	@echo "Building linux-amd64..."
	env GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-X '${BUILDINFO}.GitSha=${GIT_SHA}' -X '${BUILDINFO}.GitTag=${GIT_TAG}' -s -w" -o bin/linux-amd64/${NAME}

bin/darwin-arm64/${NAME}: $(SRCS) $(FILES_WEB) ${GIT_STATE}
	@mkdir -p bin/darwin-arm64/
	@echo "Building darwin/arm64..."
	env GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "-X '${BUILDINFO}.GitSha=${GIT_SHA}' -X '${BUILDINFO}.GitTag=${GIT_TAG}' -s -w" -o bin/darwin-arm64/${NAME}

bin/windows-amd64/${NAME}.exe: $(SRCS) $(FILES_WEB) ${GIT_STATE} rsrc_windows_amd64.syso
	@mkdir -p bin/windows-amd64/
	@echo "Building windows/amd64..."
	env GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-X '${BUILDINFO}.GitSha=${GIT_SHA}' -X '${BUILDINFO}.GitTag=${GIT_TAG}' -s -w" -o bin/windows-amd64/${NAME}.exe

.PHONY: run-darwin
run-darwin: darwin
	@echo "Running darwin/arm64..."
	@./bin/darwin-arm64/${NAME}

#
# PACKAGING
#
.PHONY: notices
# regenerates the license summary for the bundled dependencies
notices:
	@./make-third-party-notices.sh

RELEASES := freebsd linux darwin windows

.PHONY: tar
tar: $(addprefix tar-,$(RELEASES))

# One target OS: "make tar-linux" builds linux-amd64 and packs it. The aggregate
# "make tar" does all of them; the script and the binary a single target needs
# follow from its name.
.PHONY: $(addprefix tar-,$(RELEASES))
$(addprefix tar-,$(RELEASES)): tar-%: check notices %
	@echo ""
	@./make-$*-tar.sh

#
# SIGNING
#
codesign-cert.pfx:
	@echo "You need a code signing certificate to sign a binary!"
	@exit 1

.PHONY: sign-darwin sign-windows
bin/darwin-arm64/${NAME}-signed: bin/darwin-arm64/${NAME} codesign-cert.pfx
# https://github.com/anchore/quill
	@echo "Signing darwin/arm64..."
	@cp -a bin/darwin-arm64/${NAME} bin/darwin-arm64/${NAME}-signed
	quill sign --p12 codesign-cert.pfx --timestamp-server http://timestamp.digicert.com --identity de.pdnx.${NAME} bin/darwin-arm64/${NAME}-signed || (rm -f bin/darwin-arm64/${NAME}-signed && exit 1)

bin/windows-amd64/${NAME}-signed.exe: bin/windows-amd64/${NAME}.exe codesign-cert.pfx
# https://github.com/mtrojnar/osslsigncode
	@echo "Signing windows/amd64..."
	@rm -f bin/windows-amd64/${NAME}-signed.exe
	osslsigncode sign -pkcs12 codesign-cert.pfx $(if $(CODESIGN_PASS),-pass $(CODESIGN_PASS)) -n "${NAME}" -t http://timestamp.digicert.com -in bin/windows-amd64/${NAME}.exe -out bin/windows-amd64/${NAME}-signed.exe

#
# ICON
#
tmp/icon.ico: images/icon-fullsize.webp
	@mkdir -p tmp/
	magick images/icon-fullsize.webp -gravity center -crop 85%x85% +repage -resize 16x16 -background none -alpha on -write tmp/icon-16px.png null:
	magick images/icon-fullsize.webp -gravity center -crop 85%x85% +repage -resize 32x32 -background none -alpha on -write tmp/icon-32px.png null:
	magick images/icon-fullsize.webp -gravity center -crop 85%x85% +repage -resize 48x48 -background none -alpha on -write tmp/icon-48px.png null:
	magick images/icon-fullsize.webp -gravity center -crop 85%x85% +repage -resize 64x64 -background none -alpha on -write tmp/icon-64px.png null:
	magick images/icon-fullsize.webp -gravity center -crop 90%x90% +repage -resize 128x128 -background none -alpha on -write tmp/icon-128px.png null:
	magick images/icon-fullsize.webp -resize 256x256 -write tmp/icon-256px.png null:
	magick tmp/icon-16px.png tmp/icon-32px.png tmp/icon-48px.png tmp/icon-64px.png tmp/icon-128px.png tmp/icon-256px.png -background none -alpha on tmp/icon.ico

rsrc_windows_amd64.syso: tmp/icon.ico windows_versioninfo.json ${GIT_STATE}
	@if [ -n "$(GOVERSIONINFO)" ] && [ -x "$(GOVERSIONINFO)" ]; then \
		"$(GOVERSIONINFO)" -64 -arm=false -icon tmp/icon.ico -o $@ $(VERSIONINFO_FLAGS) windows_versioninfo.json; \
	elif [ -x "$(HOME)/go/bin/goversioninfo" ]; then \
		"$(HOME)/go/bin/goversioninfo" -64 -arm=false -icon tmp/icon.ico -o $@ $(VERSIONINFO_FLAGS) windows_versioninfo.json; \
	else \
		echo "WARNING: goversioninfo not found in PATH or at $(HOME)/go/bin/goversioninfo"; \
		echo "WARNING: will not create a Windows app icon or version info."; \
		echo "WARNING: install with: go install github.com/josephspurrier/goversioninfo/cmd/goversioninfo@latest"; \
	fi

#
# DOCUMENTATION
#
# The docs site reuses the application favicon, so copy it over before building.
.PHONY: docs
docs:
	@cp web/static/favicon.svg docs-hugo/static/favicon.svg
	cd docs-hugo && hugo

#
# CLEANING
#
.PHONY: clean
clean:
	go clean
	rm -rf bin/
	rm -rf tar/
	rm -rf tmp/
	rm -rf rsrc_windows_amd64.syso

