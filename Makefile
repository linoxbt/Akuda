GO_BUILD = CGO_ENABLED=0 go build -trimpath -ldflags="-s -w"

.PHONY: build build-dev verify evidence vuln pictures images test local local-r2 local-failure virtax-phase1 virtax-phase2 virtax-create virtax-drill virtax-client virtax-tls failure bench

build:
	$(GO_BUILD) -o bin/ ./cmd/... ./tools/...

# The dev build can use Docker and a file of callers in place of virtax. Never
# ship it.
build-dev:
	$(GO_BUILD) -tags dev -o bin/akuda-gateway-dev ./cmd/akuda-gateway
	$(GO_BUILD) -tags dev -o bin/akuda-dev ./cmd/akuda

# Builds every program, the release and the dev builds, and runs the unit tests.
# Needs no virtax, bucket or Docker.
verify: build build-dev test

# Checks the recorded outputs and the numbers in README.md, and then that this check
# would notice bad ones. Needs only Python and git.
evidence:
	@python3 scripts/evidence.py
	@python3 scripts/evidence_test.py

# Looks for known vulnerabilities in the code and its modules. Needs the internet.
vuln:
	go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...

# Draws the pictures in docs/ again, from the recorded outputs.
pictures:
	python3 scripts/pictures.py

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

# F1, F4, F5, F6, F7 and F9 on this machine, at the same time, in about 7
# minutes. Rehearsals: the results that count come from virtax. Set
# AKUDA_TEST_R2=1 to use the real bucket.
local-failure: images build-dev
	test/local/failures.sh

# Phase 1 on a virtax server with the real bucket, see the script for what it needs.
virtax-phase1: build
	test/virtax/phase1.sh

# Phase 2 there, in about 2 minutes: a database is destroyed and restored.
virtax-phase2: build
	test/virtax/phase2.sh

# create, the recovery kit and status there, in about 3 minutes.
virtax-create: build
	test/virtax/create.sh

# akuda drill, akuda backup and backups by schedule there, in about 4 minutes.
virtax-drill: build
	test/virtax/drill.sh

# What a client of a database can do there, and what not, in about 2 minutes.
virtax-client: build
	test/virtax/client.sh

# TLS there, with a second server as the client, in about 2 minutes: SERVER=akuda-3.
virtax-tls: build
	test/virtax/tls.sh $(SERVER)

# The failure tests on a virtax server with the real bucket. Those that stop the
# gateway for everyone run alone, at the end.
failure: build
	test/failure/all.sh

# The benchmarks on a virtax server with the real bucket, one after another,
# because each would disturb the others. About 90 minutes. test/bench/port.sh needs a
# second server and is not in here.
bench: build
	test/bench/size.sh 1
	test/bench/size.sh 5
	test/bench/pgbench.sh
	test/bench/fork.sh
	test/bench/storage.sh
