.PHONY: fmt-check tidy-check vet test test-race web-test web-build install-test version-check check ci build-amd64 build-arm64 package-amd64 package-arm64

fmt-check:
	@unformatted="$$(gofmt -l .)"; \
	if [ -n "$$unformatted" ]; then \
		echo "Files need gofmt:"; \
		echo "$$unformatted"; \
		exit 1; \
	fi

tidy-check:
	go mod verify
	go mod tidy -diff

vet:
	go vet ./...
	GOOS=linux GOARCH=amd64 go vet ./...
	GOOS=linux GOARCH=arm64 go vet ./...

test:
	go test ./...

test-race:
	CGO_ENABLED=1 go test -race ./...

web-test:
	cd web && npm test

web-build:
	cd web && npm run build

install-test:
	bash deploy/linux/install_test.sh

version-check:
	node scripts/bump-version.mjs --check

check: vet test web-test web-build version-check

ci: fmt-check tidy-check vet test-race web-test web-build install-test version-check

build-amd64: web-build
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o bin/harbordesk.exe ./cmd/harbordesk
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o bin/harbordesk-linux-amd64 ./cmd/harbordesk
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o bin/harbordesk-syshelper-linux-amd64 ./cmd/harbordesk-syshelper

build-arm64: web-build
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o bin/harbordesk-linux-arm64 ./cmd/harbordesk
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o bin/harbordesk-syshelper-linux-arm64 ./cmd/harbordesk-syshelper

package-amd64: build-amd64
	rm -rf bin/pkg-linux-amd64
	mkdir -p bin/pkg-linux-amd64/bin bin/pkg-linux-amd64/deploy
	cp bin/harbordesk-linux-amd64 bin/harbordesk-syshelper-linux-amd64 bin/pkg-linux-amd64/bin/
	cp -R deploy/linux bin/pkg-linux-amd64/deploy/linux
	cd bin/pkg-linux-amd64 && (command -v sha256sum >/dev/null 2>&1 && sha256sum bin/* > SHA256SUMS || shasum -a 256 bin/* > SHA256SUMS)
	tar -czf bin/harbordesk-linux-amd64.tar.gz -C bin/pkg-linux-amd64 bin deploy SHA256SUMS

package-arm64: build-arm64
	rm -rf bin/pkg-linux-arm64
	mkdir -p bin/pkg-linux-arm64/bin bin/pkg-linux-arm64/deploy
	cp bin/harbordesk-linux-arm64 bin/harbordesk-syshelper-linux-arm64 bin/pkg-linux-arm64/bin/
	cp -R deploy/linux bin/pkg-linux-arm64/deploy/linux
	cd bin/pkg-linux-arm64 && (command -v sha256sum >/dev/null 2>&1 && sha256sum bin/* > SHA256SUMS || shasum -a 256 bin/* > SHA256SUMS)
	tar -czf bin/harbordesk-linux-arm64.tar.gz -C bin/pkg-linux-arm64 bin deploy SHA256SUMS
