.PHONY: check-eval-cases conversion-eval check-install-claims test-browser browser-editor test-agent test-agent-real test-benchmark build build-wasm test test-race check-density test-conformance test-node test-python test-wasm test-all lint format-check check-go-quality check-ts-quality check-type-escapes check-dry check-file-size check-coverage check-version check-install-surface check-eval-cases check-doc-commands check-adr-index check-doc-links check-site check-scripts standards check-generated check-mcp-browser benchmark

BINARY := bin/stow-s3
GO_TOOLCHAIN = $(shell tr -d '\r\n' < .go-version)
PINNED_GO = GOTOOLCHAIN=go$(GO_TOOLCHAIN) go

# The native binary is the standalone Blood application.
build: blood-app
	mkdir -p bin
	cp bin/stow-blood $(BINARY)

# The Blood storage backend lives in blood/ and is linked through cgo. Its
# generated static library is not committed, so build it before compiling Go
# with the Blood backend.
BLOOD ?= $(HOME)/.blood/bin/blood
blood-build:
	mkdir -p blood/target
	cd blood && $(BLOOD) build stow_cabi --emit staticlib --emit-header target/stow_blood.h -o target/libstow_blood.a
blood-check:
	cd blood && $(BLOOD) check
blood-lint:
	cd blood && $(BLOOD) lint
blood-test:
	cd blood && $(BLOOD) test
blood-build-cdylib:
	mkdir -p blood/target
	cd blood && $(BLOOD) build stow_blood --emit cdylib --emit-header target/stow_blood.h -o target/libstow_blood.$$(if [ "$$(uname)" = Darwin ]; then echo dylib; else echo so; fi)
# The standalone Blood application: an S3-compatible server implemented in Blood.
BLOOD_TARGET ?=
blood-app:
	mkdir -p bin
	cd blood && $(BLOOD) build stow_blood.main --release --opt z --lto full $(if $(BLOOD_TARGET),--target $(BLOOD_TARGET)) -o ../bin/stow-blood
blood-app-plain:
	mkdir -p bin
	cd blood && $(BLOOD) build stow_plain.main --release --opt z --lto full $(if $(BLOOD_TARGET),--target $(BLOOD_TARGET)) -o ../bin/stow-blood-plain
blood-app-dev:
	mkdir -p bin
	cd blood && $(BLOOD) build stow_blood.main --dev -o ../bin/stow-blood
blood-app-smoke: blood-app-dev
	./bin/stow-blood --help
# Preserve literal dollars in overrides, including command-line assignments.
ifdef STOW_BLOOD_APP
override STOW_BLOOD_APP := $(value STOW_BLOOD_APP)
export STOW_BLOOD_APP
endif

# One isolated, hash-checked SDK environment for the entire mixed process suite.
define check_processes
	@binary="$(1)"; \
	proof=$$(python3 -BS -c 'import hashlib, pathlib, sys; p = pathlib.Path(sys.argv[1]).absolute(); print(hashlib.sha256(p.read_bytes()).hexdigest(), p)' "$$binary") || exit 1; \
	envdir=$$(mktemp -d) || exit 1; trap 'rm -rf "$$envdir"' EXIT; \
	uv venv --no-config --no-python-downloads --python 3.12 "$$envdir" && \
	uv pip install --no-config --python "$$envdir/bin/python" --require-hashes --only-binary :all: \
		-r conformance/native/parity-requirements.txt || exit 1; \
	log=$$("$$envdir/bin/python" -EsB conformance/native/lifecycle.py --processes "$$binary") || { printf '%s\n' "$$log"; exit 1; }; \
	printf '%s\n' "$$log"; \
	expiry=; if [ "$${STOW_TEST_READER_EXPIRY:-}" = 1 ]; then expiry=" including expiry"; fi; \
	test -n "$$proof" && test "$$(printf '%s\n' "$$log" | tail -1)" = "Verified parent watches, editor recovery, readers and server safety$${expiry}: $$proof"
endef

.PHONY: test-blood-processes
test-blood-processes:
	$(call check_processes,bin/stow-blood)

# Resolve and exercise the real shell gate even without an application override.
.PHONY: test-live-provider
test test-race test-blood test-conformance: test-live-provider
test-live-provider:
	@proof=$$(python3 -ISB conformance/native/live_provider.py) && \
		printf '%s\n' "$$proof" && test "$$proof" = "PASS live-provider shell cases: 28"

# Runs the Blood checks and tests, the storage contract, the S3 conformance
# corpus and the black-box tests against the standalone Blood application.
test-blood test-conformance test test-race: export STOW_CONTRACT_BINARY := $(CURDIR)/bin/stow-blood
test-blood: blood-check blood-lint blood-test blood-build blood-app-dev blood-app-plain
	$(call check_processes,bin/stow-blood)
	$(PINNED_GO) test ./internal/storage/blood ./internal/storage ./internal/runtime ./internal/embedded ./internal/s3api ./pkg/stow -count=1
	STOW_CONFORMANCE_BACKEND=blood-memory $(PINNED_GO) test ./conformance -count=1
	STOW_CONFORMANCE_BACKEND=blood $(PINNED_GO) test ./conformance -count=1
	STOW_CONFORMANCE_BACKEND=runtime STOW_CONFORMANCE_RUNTIME_BACKEND=blood $(PINNED_GO) test ./conformance -count=1
	STOW_CONFORMANCE_EXTERNAL=blood $(PINNED_GO) test ./conformance -count=1
	STOW_CONFORMANCE_EXTERNAL=blood STOW_BLOOD_APP=$(CURDIR)/bin/stow-blood-plain $(PINNED_GO) test ./conformance -count=1
	STOW_BLOOD_APP=$(CURDIR)/bin/stow-blood $(PINNED_GO) test ./conformance/bloodapp -count=1

# The Blood wasm runtime is the browser and Node embedded backend. Release z
# optimization keeps the committed artifact small, and the build is deterministic
# so check-generated sees a real source change rather than a rebuilt binary.
build-wasm:
	mkdir -p bin
	cd blood && $(BLOOD) build stow_wasm --target wasm32-unknown-unknown --emit cdylib --release --opt z -o ../bin/stow-runtime.wasm

test: blood-build blood-app
	$(if $(STOW_BLOOD_APP),$(call check_processes,$${STOW_BLOOD_APP}))
	$(PINNED_GO) test ./...

test-race: blood-build blood-app
	$(if $(STOW_BLOOD_APP),$(call check_processes,$${STOW_BLOOD_APP}))
	$(PINNED_GO) test -race ./...

test-conformance: build blood-build
	$(call check_processes,bin/stow-blood)
	STOW_CONFORMANCE_EXTERNAL=blood STOW_BLOOD_APP=$(CURDIR)/bin/stow-blood $(PINNED_GO) test ./conformance/... -count=1 -v

# NPM_INSTALL installs everything, then removes exactly the thing that breaks
# the tests: the four bundled carrier binaries.
#
# The obvious fix is --omit=optional everywhere, and it is wrong. The hazard was
# never optional dependencies in general - it is specifically that
# @chester-hill-solutions/stow-s3-{linux,darwin}-{x64,arm64} each carry a
# `stow-s3` binary, and resolveStowBinary checks findBundledBinary() BEFORE the
# monorepo build and STOW_BIN. Meanwhile jscpd resolves its own scanner through
# an optional platform dependency, so omitting optional also breaks check:dry
# with a scanner that cannot run.
#
# So: install in full, then delete the four carrier directories. That is
# surgical, it leaves the lockfile alone, and it states the actual problem.
#
# This was reached three ways in one session - a plain `npm ci`, CI's own
# `npm ci`, and `make check-generated` - and each time the symptom was a suite
# reporting on the PUBLISHED 0.2.0 binary while the developer believed they were
# testing the branch. Three of the four failures looked like real regressions and
# were not. A gate that cannot see the change under test is worse than no gate,
# because it is green.
NPM_INSTALL = cd packages/stow-s3 && npm ci --ignore-scripts \
	&& rm -rf node_modules/@chester-hill-solutions/stow-s3-darwin-arm64 \
	          node_modules/@chester-hill-solutions/stow-s3-darwin-x64 \
	          node_modules/@chester-hill-solutions/stow-s3-linux-arm64 \
	          node_modules/@chester-hill-solutions/stow-s3-linux-x64

test-node: build build-wasm
	$(NPM_INSTALL) && npm test

# The Python client speaks the same ready protocol as the TypeScript one, so its
# tests run against a binary built from this tree. The venv is created outside
# the source tree so nothing here is left behind by a test run.
PYTHON_VENV ?= $(CURDIR)/.cache/venv
test-python: build
	python3 -m venv --without-pip $(PYTHON_VENV)
	$(PYTHON_VENV)/bin/python -c "import pip" 2>/dev/null || curl -sS https://bootstrap.pypa.io/get-pip.py | $(PYTHON_VENV)/bin/python -
	$(PYTHON_VENV)/bin/pip install --quiet --upgrade pip
	$(PYTHON_VENV)/bin/pip install --quiet -e "packages/stow-s3-py[boto3]" pytest
	STOW_BIN=$(CURDIR)/$(BINARY) $(PYTHON_VENV)/bin/python -m pytest packages/stow-s3-py/tests

test-wasm: build-wasm
	$(NPM_INSTALL) && npm run build
	node --test wasm/runtime.test.mjs

# Both suites use the pinned MCP SDK from the browser extension.
.PHONY: mcp-test-deps
mcp-test-deps:
	npm ci --ignore-scripts --prefix extensions/stow

test-agent: build mcp-test-deps
	node --test examples/opencode/*.test.mjs examples/workspace-resources/*.test.mjs

browser-editor: build build-wasm
	$(NPM_INSTALL) && npm run build
	node examples/browser-editor/serve.mjs

test-browser: build build-wasm
	$(NPM_INSTALL) && npm run test:browser

# Provider calls require an explicit caller profile; missing access cannot pass.
test-agent-real: build
	STOW_REQUIRE_REAL_MODEL=1 node --test examples/opencode/real-model.test.mjs

test-benchmark:
	$(NPM_INSTALL)
	npm test --prefix benchmark

test-all: build test test-race test-conformance test-node test-python test-wasm test-agent test-benchmark

lint: blood-build
	$(PINNED_GO) vet ./...

check-generated: build-wasm
	$(NPM_INSTALL)
	node scripts/check-generated.mjs

format-check:
	@test -z "$$(gofmt -l $$(find internal conformance tools pkg -name '*.go' -type f))" || (gofmt -l $$(find internal conformance tools pkg -name '*.go' -type f); exit 1)

check-go-quality:
	node scripts/check-go-quality.mjs

check-state-machines:
	$(NPM_INSTALL)
	node scripts/check-state-machines.mjs

.PHONY: check-state-machines

check-ts-quality:
	$(NPM_INSTALL) && npm run check:standards

check-type-escapes:
	cd packages/stow-s3 && npm run check:type-escapes

check-dry:
	cd packages/stow-s3 && npm run check:dry

check-file-size:
	node scripts/check-file-size.mjs

check-coverage:
	node scripts/check-coverage.mjs

# Measurement, not a gate. A wall-clock threshold on shared CI would be flaky,
# so this is deliberately kept out of `standards`.
benchmark: build build-wasm
	node packages/stow-s3/scripts/benchmark-session.mjs --sessions 30 --payload-bytes 1048576
	node packages/stow-s3/scripts/benchmark-session.mjs --sweep
	node packages/stow-s3/scripts/benchmark-concurrency.mjs --runs 5 --payload-bytes 1048576
	node packages/stow-s3/scripts/benchmark-workspace.mjs --runs 7

.PHONY: benchmark-performance benchmark-performance-smoke benchmark-embedded
PERF_OUT ?= .cache/performance/$(shell date -u +%Y%m%dT%H%M%SZ)
PERF_CONFIG ?= docs/benchmarks/performance-local.json

benchmark-performance: build
	node packages/stow-s3/scripts/benchmark-performance.mjs --config "$(PERF_CONFIG)" --out "$(PERF_OUT)"

benchmark-performance-smoke: build
	node --test scripts/performance.test.mjs packages/stow-s3/scripts/performance/*.test.mjs
	node packages/stow-s3/scripts/benchmark-performance.mjs --smoke --out "$(PERF_OUT)"

benchmark-embedded:
	node scripts/benchmark-embedded.mjs --out "$(PERF_OUT)"

# The committed density baseline, re-measured and compared. Kept out of
# `standards` for the same reason as benchmark: RSS depends on the machine, and a
# required check that fails on a loaded runner is worse than none. What was
# missing before was any comparison at all, so the baseline could drift unnoticed.
check-density: build
	node scripts/check-density.mjs

check-version:
	node scripts/check-version.mjs

# The documented install surface has to match what is actually published. The
# default run is offline and deterministic so it is safe as a required check;
# --online resolves each published target against its registry and belongs in
# the release path, where the network is already a dependency.
check-site-claims:
	node scripts/check-site-claims.mjs

check-install-claims:
	node scripts/check-install-claims.mjs

check-install-surface:
	node scripts/check-install-surface.mjs

# The command surface the documentation is checked against comes from running the
# binary, so this target builds it rather than trusting whatever is in bin/. A
# gate that checked prose against a stale binary would pass on a flag that no
# longer exists and fail on one that does.
check-eval-cases:
	node scripts/check-eval-cases.mjs

conversion-eval:
	node scripts/conversion-eval.mjs $(ARGS)

check-doc-commands:
	node scripts/check-doc-commands.mjs

# The ADR index and the lifecycle that keeps it true. It is a required check because
# the drift it catches is invisible from inside any single ADR: a decision that was
# replaced, described only by the ADR that replaced it.
check-adr-index:
	node scripts/check-adr-index.mjs

check-site:
	npm ci --ignore-scripts --prefix site
	npm run build --prefix site
	npm test --prefix site

check-api-reference:
	$(NPM_INSTALL)
	node scripts/generate-api-reference.mjs --check

.PHONY: check-api-reference

check-doc-links: check-site
	node scripts/check-doc-links.mjs

# The gates under scripts/ are code, and a gate with no test is a gate whose
# rules are never exercised in the modes they claim to handle. check-install-surface
# shipped a rule that only misbehaved once every package was published, and the
# default run never got there because two were still unpublished.
check-scripts:
	node --test scripts/*.test.mjs

check-mcp-browser: build mcp-test-deps
	$(NPM_INSTALL)
	npm run check --prefix extensions/stow
	cd extensions/stow && node ../../packages/stow-s3/node_modules/eslint/bin/eslint.js src/ *.mjs test/ --max-warnings=0
	npm test --prefix extensions/stow
	node extensions/stow/build.mjs --check

standards: format-check lint test-race check-go-quality check-state-machines check-file-size check-coverage check-version check-site-claims check-install-surface check-install-claims check-eval-cases check-doc-commands check-adr-index check-doc-links check-api-reference check-scripts check-ts-quality check-generated check-mcp-browser
