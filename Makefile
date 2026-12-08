.PHONY: build check install uninstall mac-app install-app uninstall-app
export GOTOOLCHAIN=local
export GOPROXY=off
export GOSUMDB=off

build:
	mkdir -p bin
	go build -trimpath -o bin/mavka-maint ./cmd/mavka-maint

check:
	go vet ./...
	go test ./...

install: build
	./scripts/install.sh

uninstall:
	./scripts/uninstall.sh

mac-app:
	./scripts/build-macos.sh

install-app: mac-app
	./scripts/install-macos.sh

uninstall-app:
	./scripts/uninstall-macos.sh
