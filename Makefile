GO_BUILD = CGO_ENABLED=0 go build -trimpath -ldflags="-s -w"

.PHONY: build build-dev images test local

build:
	$(GO_BUILD) -o bin/ ./cmd/...

# The dev build can take callers from a file in place of virtax. Never ship it.
build-dev:
	$(GO_BUILD) -tags dev -o bin/akuda-gateway-dev ./cmd/akuda-gateway

images: build
	docker build -q -t akuda-gateway:local -f images/gateway/Dockerfile .
	docker build -q -t akuda-postgres:local -f images/postgres/Dockerfile .

test:
	go vet ./... && go vet -tags dev ./...
	go test -race ./...

# Containers on this machine, with a stand-in for R2. Not final results.
local: images build-dev
	test/local/gateway.sh
	test/local/wal.sh
