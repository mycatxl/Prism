GO ?= go
NPM ?= npm
GO_RACE_TIMEOUT ?= 30m
WEB_DIR := internal/api/web
# One tag set for every build path (this file, the root Dockerfile and
# .github/workflows/release.yml). The mihomo fallback kernel was evaluated and
# rejected. The with_mihomo build tag and its code
# seam remain in the tree so the decision can be revisited, but the tag is
# deliberately not part of any build. sing-box is the only engine.
TAGS := with_quic with_grpc with_utls with_wireguard with_gvisor with_openvpn with_openconnect http2legacy
BUILD_TAGS ?= $(TAGS)
# The version a build stamps into internal/buildinfo. A caller passes VERSION to
# pin it (the release workflow passes the tag name); left alone it comes from
# git describe for the working tree (the nearest tag or commit identifier).
VERSION ?= $(shell git describe --tags --always 2>/dev/null || echo dev)
GIT_COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_TIME ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

empty :=
space := $(empty) $(empty)
comma := ,

LDFLAGS := -s -w \
  -X prism/internal/buildinfo.Version=$(VERSION) \
  -X prism/internal/buildinfo.GitCommit=$(GIT_COMMIT) \
  -X prism/internal/buildinfo.BuildTime=$(BUILD_TIME) \
  -X prism/internal/buildinfo.Tags=$(subst $(space),$(comma),$(BUILD_TAGS))

.PHONY: build web web-deps backend test test-race test-web test-live test-smoke-fixtures test-slop test-ui capacity lint lint-go protocol-matrix coverage coverage-gate release-version-check verify smoke init start clean

# The Go binary embeds the console bundle (internal/api/webui.go is
# //go:embed all:web/dist), so the frontend has to exist before ./cmd/prism is
# compiled. `backend: web` states that as a real dependency: without it
# `make -j build` may run the two prerequisites of `build` at the same time and
# produce a binary that embeds an empty dist. Serial `make build` and a bare
# `make backend` are correct for the same reason.
#
# `web` is phony, so its bundle cannot be remembered across invocations. The
# install is not phony: a stamp file remembers it, so the dependencies are
# fetched once per lockfile change instead of once per make run. A caller that
# builds twice - CI builds the bundle before `make verify`, whose Go cases serve
# /ui/ from the embedded dist, and runs `make backend` after the checks -
# therefore installs once, and a bare `make build` still installs and builds.
build: backend

# Frontend dependencies, installed once per package.json or package-lock.json
# change. npm ci rewrites node_modules/.package-lock.json itself; the touch
# keeps the stamp newer than the lockfile it was built from, so a later run
# cannot read it as older and install a second time.
WEB_STAMP := $(WEB_DIR)/node_modules/.package-lock.json

$(WEB_STAMP): $(WEB_DIR)/package.json $(WEB_DIR)/package-lock.json
	$(NPM) --prefix $(WEB_DIR) ci
	@touch $@

web-deps: $(WEB_STAMP)

web: web-deps
	$(NPM) --prefix $(WEB_DIR) run build
backend: web
	mkdir -p bin
	CGO_ENABLED=0 $(GO) build -trimpath -tags '$(BUILD_TAGS)' -ldflags '$(LDFLAGS)' -o bin/prism ./cmd/prism

test:
	$(GO) test -tags '$(BUILD_TAGS)' ./cmd/... ./internal/...

test-race:
	$(GO) test -race -timeout '$(GO_RACE_TIMEOUT)' -tags '$(BUILD_TAGS)' ./cmd/... ./internal/...

# Coverage is measured once for the whole tree and then checked against a
# floor, both in total and for the packages the multi-tenant data layer lives
# in. The numbers in COVERAGE_MIN* are the measured baseline minus a few
# points, not a guess: run `make coverage` to print the current figures.
COVERAGE_MIN_TOTAL ?= 70
COVERAGE_MIN_PACKAGE ?= 70
COVERAGE_PROFILE ?= $(CURDIR)/bin/coverage.out

coverage:
	mkdir -p bin
	$(GO) test -tags '$(BUILD_TAGS)' -covermode=atomic -coverprofile='$(COVERAGE_PROFILE)' ./cmd/... ./internal/...
	go tool cover -func='$(COVERAGE_PROFILE)' | tail -1

coverage-gate: coverage
	bash scripts/coverage-gate.sh '$(COVERAGE_PROFILE)' $(COVERAGE_MIN_TOTAL) $(COVERAGE_MIN_PACKAGE)

protocol-matrix:
	$(GO) test -tags '$(BUILD_TAGS)' -run 'TestProtocolMatrix' -count=1 -v ./internal/outbound/...

lint:
	$(GO) vet -tags '$(BUILD_TAGS)' ./cmd/... ./internal/...
	$(NPM) --prefix $(WEB_DIR) run lint

# The stricter Go linter set (.golangci.yml). It is a separate target rather
# than part of `lint` because golangci-lint is not in the base toolchain: CI
# installs it, a workstation has to. It fails closed with an install hint
# instead of skipping, so a green run always means the check ran.
lint-go:
	@command -v golangci-lint >/dev/null 2>&1 || { \
		echo 'golangci-lint is not installed. Install the pinned version:'; \
		echo '  go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.14.0'; \
		echo 'then make sure $$(go env GOPATH)/bin is on PATH.'; \
		exit 1; \
	}
	golangci-lint run --build-tags '$(BUILD_TAGS)' --timeout 10m ./cmd/... ./internal/...

capacity:
	# In-process capacity figures for the platform view, the routing table and the
	# node pool. Honours testing.Short(), so `go test -short` skips these cases and
	# the normal verify target stays fast.
	$(GO) test -tags '$(BUILD_TAGS)' -run 'Capacity' -count=1 -v ./internal/platform/... ./internal/routing/... ./internal/topology/...

release-version-check:
	python3 -B scripts/check-release-version.py

verify: release-version-check lint test test-race protocol-matrix coverage-gate test-web test-live test-smoke-fixtures

# No external network or existing installation: adversarial acceptance-client
# checks. The real-binary integration runs inside the disposable smoke fixture.
test-live:
	python3 -B -m unittest discover -s scripts -p test_live_acceptance.py -v

# Regression tests for the local TLS fixtures embedded in smoke.sh. These
# reproduce interrupted handshakes and ensure each fixture accepts a later client.
test-smoke-fixtures:
	python3 -B -m unittest discover -s scripts -p test_smoke_fixtures.py -v

# End-to-end smoke test: boots the built binary against a throw-away
# environment (temporary state/cache/log directories, a generated admin account
# and tenant AccessKey, a loopback TLS/provider fixture) and exercises health, the UI, API
# auth, the management listener, HTTP and SOCKS5 forwarding, the reverse-proxy
# path, online backup, check-config and restart persistence. This is an offline
# fixture, not independent-egress acceptance. It needs bin/prism, so it runs
# after `make backend`; CI runs it as its own step rather than folding it into
# `verify`, which stays free of build artifacts.
smoke:
	bash scripts/smoke.sh

# Acceptance walk of the commercial surface: boots the built binary against a
# throw-away environment and drives the whole money path over real HTTP - an
# operator creates a priced plan and an invite, a customer registers, opens a
# deposit, a fake TronGrid reports the matching transfer, the scanner credits the
# balance, the balance buys the plan, a replayed purchase is answered without
# charging twice, and auto renew is switched on. 21 checks. It needs bin/prism,
# so it runs after `make backend`; like `smoke`, CI runs it as its own step.
billing:
	bash scripts/billing.sh

# Frontend checks that need no browser: the panel's server modules, the kit's own
# invariants, the design system's contrast gate (which reads the tokens in
# src/styles/design.css and fails on any pair below WCAG AA), and the
# component-kit gate (which reads the .tsx sources directly, because the
# anti-pattern detector does not scan them). Part of
# `verify`, so a regression in the panel, in the kit or in the palette fails CI
# like any Go test would.
test-web:
	$(NPM) --prefix $(WEB_DIR) run test:config
	$(NPM) --prefix $(WEB_DIR) run check:types
	$(NPM) --prefix $(WEB_DIR) run check:contrast
	$(NPM) --prefix $(WEB_DIR) run check:kit
	$(NPM) --prefix $(WEB_DIR) run check:responsive

# The browser-driven checks: boots bin/prism in an isolated environment and
# drives Chromium against the panel it serves
# (internal/api/web/scripts/check-ui-live.mjs). They need Playwright's browser
# binaries, which a fresh checkout does not have, so this is not part of
# `verify`. CI installs them in its own step and runs this target (see
# .github/workflows/ci.yml), so a regression fails there even when a bare local
# `make verify` would not see it. Install them once with:
#   npx --prefix internal/api/web playwright install --with-deps chromium
test-ui:
	$(NPM) --prefix $(WEB_DIR) run test:e2e

# The anti-pattern gate: impeccable's deterministic detector (61 checks for the
# defaults an agent reaches for before a design exists) over the console. It needs
# the external engine, and it scans a built tree when one is present, so it is a
# local/on-demand target rather than part of `verify`. Install once with:
#   npx impeccable install
test-slop:
	$(NPM) --prefix $(WEB_DIR) run check:slop

init:
	./bin/prism init

start:
	./bin/prism

clean:
	rm -rf bin
