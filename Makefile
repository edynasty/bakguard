BINARY := bakguard
DIST_DIR := dist
VERSION := 0.2.0
GIT_COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)
BUILD_TIME := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

# Optional local-only build-time OAuth app credentials (gitignored via .env.*).
# CI / release workflows may also provide BAKGUARD_GDRIVE_CLIENT_ID,
# BAKGUARD_GDRIVE_CLIENT_SECRET, and BAKGUARD_ONEDRIVE_CLIENT_ID via env vars.
-include .env.oauth.local

VERSION_LDFLAGS := -X github.com/edynasty/bakguard/internal/version.Version=$(VERSION) -X github.com/edynasty/bakguard/internal/version.Commit=$(GIT_COMMIT) -X github.com/edynasty/bakguard/internal/version.BuildTime=$(BUILD_TIME)

OAUTH_LDFLAGS :=
ifneq ($(strip $(BAKGUARD_GDRIVE_CLIENT_ID)),)
OAUTH_LDFLAGS += -X github.com/edynasty/bakguard/internal/store/gdrive.DefaultClientID=$(BAKGUARD_GDRIVE_CLIENT_ID)
endif
ifneq ($(strip $(BAKGUARD_GDRIVE_CLIENT_SECRET)),)
OAUTH_LDFLAGS += -X github.com/edynasty/bakguard/internal/store/gdrive.DefaultClientSecret=$(BAKGUARD_GDRIVE_CLIENT_SECRET)
endif
ifneq ($(strip $(BAKGUARD_ONEDRIVE_CLIENT_ID)),)
OAUTH_LDFLAGS += -X github.com/edynasty/bakguard/internal/store/onedrive.DefaultClientID=$(BAKGUARD_ONEDRIVE_CLIENT_ID)
endif

ALL_LDFLAGS := $(strip $(VERSION_LDFLAGS) $(OAUTH_LDFLAGS))
GO_LDFLAGS_ARG := -ldflags "$(ALL_LDFLAGS)"
WAILS_LDFLAGS_ARG := -ldflags "$(ALL_LDFLAGS)"

.PHONY: build install test vet build-all app app-install clean

build:
	CGO_ENABLED=0 go build $(GO_LDFLAGS_ARG) -o bin/$(BINARY) ./cmd/bakguard

install:
	CGO_ENABLED=0 go install $(GO_LDFLAGS_ARG) ./cmd/bakguard

test:
	go test -race ./...

vet:
	go vet ./...

build-all:
	@mkdir -p $(DIST_DIR)
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build $(GO_LDFLAGS_ARG) -o $(DIST_DIR)/$(BINARY)-darwin-arm64 ./cmd/bakguard
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build $(GO_LDFLAGS_ARG) -o $(DIST_DIR)/$(BINARY)-linux-amd64 ./cmd/bakguard
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build $(GO_LDFLAGS_ARG) -o $(DIST_DIR)/$(BINARY)-linux-arm64 ./cmd/bakguard

app:
	cd desktop && wails build $(WAILS_LDFLAGS_ARG)
	@if [ "$$(uname)" = "Darwin" ]; then \
		bash desktop/build/darwin/make_icns.sh desktop/build/appicon.png desktop/build/bin/BakGuard.app/Contents/Resources/iconfile.icns; \
		codesign --force --deep --sign - desktop/build/bin/BakGuard.app; \
	fi

app-install: app
	mkdir -p "$(HOME)/Applications"
	rm -rf "$(HOME)/Applications/BakGuard.app"
	cp -R desktop/build/bin/BakGuard.app "$(HOME)/Applications/BakGuard.app"
	@if [ "$$(uname)" = "Darwin" ]; then \
		touch "$(HOME)/Applications/BakGuard.app"; \
		/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister -f "$(HOME)/Applications/BakGuard.app" || true; \
	fi

clean:
	rm -rf bin $(DIST_DIR) desktop/build/bin
