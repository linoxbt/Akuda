GO_BUILD = CGO_ENABLED=0 go build -trimpath -ldflags="-s -w"

.PHONY: build build-dev images test local local-r2

build:
	$(GO_BUILD) -o bin/ ./cmd/... ./tools/...

# The dev build can use Docker and a file of callers in place of virtax. Never
# ship it.
build-dev:
	$(GO_BUILD) -tags dev -o bin/akuda-gateway-dev ./cmd/akuda-gateway
	$(GO_BUILD) -tags dev -o bin/akuda-dev ./cmd/akuda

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
	test/local/backup.sh
	test/local/restore.sh
	test/local/measure.sh

# The same against the real bucket in R2_ENDPOINT, R2_BUCKET, R2_KEY_ID and
# R2_SECRET. Callers are still identified by a file and not by virtax.
local-r2: images build-dev
	AKUDA_TEST_R2=1 test/local/gateway.sh
	AKUDA_TEST_R2=1 test/local/wal.sh
	AKUDA_TEST_R2=1 test/local/backup.sh
	AKUDA_TEST_R2=1 test/local/restore.sh
	AKUDA_TEST_R2=1 test/local/measure.sh
