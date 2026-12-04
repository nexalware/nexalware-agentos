PYTHON ?= python3
VENV := .venv
BIN := $(VENV)/$(if $(filter Windows_NT,$(OS)),Scripts,bin)
ENGINE := ../../engine
PKG := src/nexalware_agentos
EXE := $(if $(filter Windows_NT,$(OS)),.exe,)
VERSION := $(shell sed -n 's/^version = "\(.*\)"/\1/p' pyproject.toml)
PLATFORMS := darwin/arm64 darwin/amd64 linux/amd64 linux/arm64 windows/amd64

.DEFAULT_GOAL := help
.PHONY: help venv proto binaries wheel wheels test conformance check clean

help:
	@printf '%s\n' \
	  'make venv       create .venv with the SDK and dev tools' \
	  'make proto      regenerate the protocol code from ../../proto' \
	  'make binaries   build the engine and CLI into the package' \
	  'make wheel      build a wheel for this platform into dist/' \
	  'make wheels     build wheels for every release platform into dist/' \
	  'make test       run the tests against the bundled engine' \
	  'make conformance  run the conformance suite against this SDK' \
	  'make check      ruff, mypy and tests'

venv:
	$(PYTHON) -m venv $(VENV)
	$(BIN)/pip install -q -e '.[dev]' build wheel

proto:
	protoc --proto_path=../../proto --python_out=$(PKG)/_proto --pyi_out=$(PKG)/_proto \
	  nexalware/agentos/v1/engine.proto
	mv $(PKG)/_proto/nexalware/agentos/v1/engine_pb2.py $(PKG)/_proto/nexalware/agentos/v1/engine_pb2.pyi $(PKG)/_proto/
	rm -r $(PKG)/_proto/nexalware

binaries:
	$(MAKE) -C $(ENGINE) build
	mkdir -p $(PKG)/bin
	rm -f $(PKG)/bin/nexalware$(EXE) $(PKG)/bin/nexalware-engine$(EXE)
	cp $(ENGINE)/bin/nexalware$(EXE) $(ENGINE)/bin/nexalware-engine$(EXE) $(PKG)/bin/

wheel: binaries
	rm -rf dist
	$(BIN)/python -m build --wheel -q
	$(BIN)/python -m wheel tags --remove --python-tag py3 --abi-tag none \
	  --platform-tag $$($(BIN)/python scripts/platform_tag.py) dist/*.whl
	@ls dist

wheels:
	mkdir -p dist $(PKG)/bin
	rm -f dist/*.whl
	set -e; for p in $(PLATFORMS); do \
	  os=$${p%/*}; arch=$${p#*/}; \
	  rm -f $(PKG)/bin/nexalware $(PKG)/bin/nexalware-engine $(PKG)/bin/nexalware.exe $(PKG)/bin/nexalware-engine.exe; \
	  (cd $(ENGINE) && CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath \
	    -ldflags '-s -w -X main.version=$(VERSION)' -o $(CURDIR)/$(PKG)/bin/ ./cmd/...); \
	  $(BIN)/python -m build --wheel -q -o dist/$$os-$$arch; \
	  $(BIN)/python -m wheel tags --remove --python-tag py3 --abi-tag none \
	    --platform-tag $$(GOOS=$$os GOARCH=$$arch $(BIN)/python scripts/platform_tag.py) dist/$$os-$$arch/*.whl; \
	  mv dist/$$os-$$arch/*.whl dist/; rmdir dist/$$os-$$arch; \
	done
	@ls -la dist

test: binaries
	$(BIN)/pytest -q

conformance: binaries
	$(PKG)/bin/nexalware$(EXE) agentos conformance -- $(BIN)/python tests/conformance_runner.py

check: binaries
	$(BIN)/ruff check src tests
	$(BIN)/ruff format --check src tests
	$(BIN)/mypy
	$(BIN)/pytest -q
	$(MAKE) conformance

clean:
	rm -rf $(VENV) dist $(PKG)/bin .pytest_cache .mypy_cache .ruff_cache
