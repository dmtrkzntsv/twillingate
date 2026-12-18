BIN := twillingate
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/dmtrkzntsv/twillingate/internal/shared/version.Version=$(VERSION)

.PHONY: build ui test test-api test-rest check vet vuln vuln-go vuln-npm dist ship-dist ship-publish docker run smoke test-install test-compose seed-demo clean

# The dashboards app (web/) builds into internal/reporting/ui, which the
# binary embeds. Only its components.json is committed, so every Go build
# and test run needs this first; it reruns only when a web/ input is newer
# than the last build, and reinstalls only when the lockfile changed.
UI := internal/reporting/ui/index.html
WEB_SRC := $(shell find web/src web/public web/scripts -type f) web/index.html web/package.json web/vite.config.ts $(wildcard web/tsconfig*.json)

ui: $(UI)

$(UI): web/node_modules/.package-lock.json $(WEB_SRC)
	cd web && npm run build

web/node_modules/.package-lock.json: web/package-lock.json
	cd web && npm ci

# Pure Go, no cgo: one static binary that needs no C toolchain to build and
# no particular libc to run.
build: $(UI)
	CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)' -o $(BIN) ./cmd/twillingate

# GOPKGS excludes node_modules: some npm packages ship Go source that
# go list ./... would otherwise treat as part of this module.
GOPKGS = $(shell go list ./... | grep -v '/node_modules/')

# The full suite under the race detector. modernc.org/sqlite is C translated
# to Go, so -race instruments every SQLite memory access and the suite runs
# about ten times slower than without it (~9 min against ~1 on a CI runner).
# CI runs it in release.yml before tagging, not on every pull request push.
test: $(UI)
	go test -race $(GOPKGS)

# The same suite in two halves, which release.yml runs side by side:
# internal/api takes about as long under -race as all the other packages
# together. The rest is everything but it, so a new package is never left out.
RACE_SPLIT = %/internal/api
test-api: $(UI)
	$(if $(filter $(RACE_SPLIT),$(GOPKGS)),,$(error no package matches $(RACE_SPLIT)))
	go test -race $(filter $(RACE_SPLIT),$(GOPKGS))

test-rest: $(UI)
	go test -race $(filter-out $(RACE_SPLIT),$(GOPKGS))

# The packages whose own code runs goroutines and whose tests never open
# SQLite: under -race they take seconds, so check keeps them race-tested on
# every pull request. A package that opens SQLite in its tests belongs in
# `make test` only.
RACE_PKGS = ./internal/pipeline/... ./internal/identity/... ./internal/geo/... ./internal/monitor/...

# vet covers the two release targets' code paths alike: both are 64-bit
# (dist builds linux/amd64 and linux/arm64).
vet:
	go vet $(GOPKGS)

# What pull request CI runs: vet, the coverage gate without -race, and the
# SQLite-free packages with it.
check: vet $(UI)
	./scripts/coverage.sh
	go test -race $(RACE_PKGS)

# Known vulnerabilities, as .github/workflows/vuln.yml checks them:
# govulncheck over the Go code (only what the code can reach, the standard
# library of the running toolchain included), and npm audit over what the
# dashboards app and the SDK ship (scripts/npm-audit.mjs). Both need the
# network. The pinned govulncheck is bumped by hand.
GOVULNCHECK := golang.org/x/vuln/cmd/govulncheck@v1.9.0
vuln: vuln-go vuln-npm

vuln-go:
	go run $(GOVULNCHECK) $(GOPKGS)

vuln-npm:
	node scripts/npm-audit.mjs web sdk

# The release tarballs, one per architecture: binary + deploy/ (installer,
# units, configs). release.yml writes the SHA256SUMS the installer verifies
# over both. The binaries are ship-dist's, so the tarballs and the ship
# release hold the same bytes.
DIST_ARCHES = amd64 arm64
dist: ship-dist
	@set -e; for arch in $(DIST_ARCHES); do \
	stage=dist/stage-$$arch; rm -rf $$stage; mkdir -p $$stage; \
	cp $(SHIP_DIR)/$(BIN)-linux-$$arch $$stage/$(BIN); \
	cp -r deploy $$stage/deploy; \
	cp .env.example LICENSE $$stage/; \
	tar -czf dist/$(BIN)-linux-$$arch.tar.gz -C $$stage .; \
	rm -rf $$stage; \
	echo "packaged dist/$(BIN)-linux-$$arch.tar.gz"; \
	done

# ---- ship (github.com/dmtrkzntsv/ship) ----
# ship-dist stages the flat folder ship publishes: both static binaries,
# cross-compiled from this host (no cgo), and deploy/ship/'s unit template
# and env example, nothing else (ship writes its own SHA256SUMS).
SHIP_DIR := dist/ship
ship-dist: $(UI)
	@set -e; rm -rf $(SHIP_DIR); mkdir -p $(SHIP_DIR); \
	for arch in $(DIST_ARCHES); do \
	CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -ldflags '$(LDFLAGS)' -o $(SHIP_DIR)/$(BIN)-linux-$$arch ./cmd/twillingate; \
	done; \
	cp deploy/ship/$(BIN).service deploy/ship/$(BIN).env.example $(SHIP_DIR)/; \
	echo "staged $(SHIP_DIR)"

# ship-publish uploads $(SHIP_DIR) as it stands (it builds nothing; CI runs
# ship-dist first): `make ship-publish VERSION=v1.2.3 CHANNELS=latest`.
# --version goes only with a VERSION given to make (not the git describe
# default) other than dev, --channels (latest, dev) only when CHANNELS is
# set; one of them is required. Needs the SHIP_R2_* write credentials in the
# environment or ~/.config/ship/config.toml.
SHIP_VERSION = $(if $(filter command line environment environment override,$(origin VERSION)),$(filter-out dev,$(VERSION)))
ship-publish:
	@test -n "$(SHIP_VERSION)$(CHANNELS)" || { echo "ship-publish: give VERSION (not dev) and/or CHANNELS, e.g. make ship-publish VERSION=v1.2.3 CHANNELS=latest" >&2; exit 1; }
	ship publish $(BIN) --path $(SHIP_DIR)$(if $(SHIP_VERSION), --version $(SHIP_VERSION))$(if $(CHANNELS), --channels $(CHANNELS))

docker:
	docker build --target runtime -t twillingate:$(VERSION) .

# ---- local development / testing ----

define LOCAL_ENV
INGEST_ADDR=127.0.0.1:8080
DATABASE_DSN=sqlite://local/twillingate.db
GEO_DSN=none://
LOG_LEVEL=debug
LOG_FORMAT=text
BUFFER_FLUSH_INTERVAL=1s
endef
export LOCAL_ENV

local/.env:
	@mkdir -p local
	@printf '%s\n' "$$LOCAL_ENV" > $@
	@echo "wrote $@"

# The binary reads plain env vars; the launcher loads the env file (same
# division of labour as systemd's EnvironmentFile= in production). Projects
# live in the database; make sure one exists, since names are not unique
# and a blind create would add another each run. Issue a key for it with
# `./twillingate key issue -project-id 1 -label local`.
run: build local/.env
	set -a; . ./local/.env; set +a; \
	./$(BIN) project list | grep -q . || ./$(BIN) project create -name dev; \
	./$(BIN) serve

smoke: build
	./scripts/smoke.sh

test-install: build
	./scripts/test-install.sh

# Builds the image and runs the compose stack end to end. Needs docker, so it
# is not part of `make check`.
test-compose:
	./scripts/test-compose.sh

# Fills local/twillingate.db with 180 days of believable traffic so the dashboards
# have something to plot. Projects come from the database, one profile per
# project name in scripts/seed-demo.py (dev, marketing, docs, app, legacy):
# create them first with `./twillingate project create -name <name>`; whether
# a profile sends ids (and so fills the users, groups and retention pages) is
# its `ids` key in the script. The events go into data/ beside the database as
# closed logs; the first start dumps them to Parquet. Re-running replaces the
# closed logs not yet dumped, so seed into an empty data/ after a start.
seed-demo: local/.env build
	@DATABASE_DSN="sqlite://$(PWD)/local/twillingate.db" ./$(BIN) migrate
	python3 scripts/seed-demo.py local/twillingate.db
	@echo
	@echo "The seeded days are closed logs under local/data/. The first start"
	@echo "('make run') dumps them to Parquet and derives the sessions and"
	@echo "identities, so the dashboards and retention have data once it ends."

clean:
	rm -rf $(BIN) dist local coverage.out
