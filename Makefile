BINARY := bakguard
DIST_DIR := dist

.PHONY: build test vet build-all app app-install clean

build:
	CGO_ENABLED=0 go build -o bin/$(BINARY) ./cmd/bakguard

test:
	go test -race ./...

vet:
	go vet ./...

build-all:
	@mkdir -p $(DIST_DIR)
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o $(DIST_DIR)/$(BINARY)-darwin-arm64 ./cmd/bakguard
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o $(DIST_DIR)/$(BINARY)-linux-amd64 ./cmd/bakguard
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o $(DIST_DIR)/$(BINARY)-linux-arm64 ./cmd/bakguard

app:
	cd desktop && wails build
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
