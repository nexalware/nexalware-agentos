VERSION ?= 0.1.0-dev
FUZZ_TIME ?= 20s
LDFLAGS := -s -w -X main.version=$(VERSION)

.DEFAULT_GOAL := help
.PHONY: help build test fuzz check live proto proto-check proto-baseline run

help:
	@printf '%s\n' \
	  'make build           build bin/nexalware-engine and bin/nexalware' \
	  'make test            run all tests with the race detector' \
	  'make fuzz            throw random input at the parts that read outside text (FUZZ_TIME=20s each)' \
  'make check           protocol checks, gofmt, go vet and tests' \
	  'make live            call real providers with the keys in the environment; costs a little' \
	  'make proto           regenerate Go code from ../proto' \
	  'make proto-check     lint the protocol and refuse changes that break SDKs' \
	  'make proto-baseline  record the protocol as released; run only when releasing' \
	  'make run             run the engine with keys from the environment'

build:
	CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)' -o bin/ ./cmd/...

test:
	go test -race ./...

fuzz:
	@set -e; for f in $$(grep -rl '^func Fuzz' --include='*_test.go' internal); do \
	  for t in $$(sed -n 's/^func \(Fuzz[A-Za-z]*\)(.*/\1/p' $$f); do \
	    echo "$$t"; go test ./$$(dirname $$f) -run '^$$' -fuzz "^$$t\$$" -fuzztime $(FUZZ_TIME); \
	  done; \
	done

check: proto-check
	@test -z "$$(gofmt -l .)" || (gofmt -l . && echo 'run gofmt -w .' && exit 1)
	go vet ./...
	go test -race ./...

live:
	go vet -tags live ./...
	go test -tags live -run Live -count=1 -v -timeout 30m . ./internal/modules/models/ ./internal/modules/agents/

proto:
	protoc --proto_path=../proto \
	  --go_out=gen --go_opt=module=github.com/nexalware/nexalware-agentos/engine/gen \
	  --go-grpc_out=gen --go-grpc_opt=module=github.com/nexalware/nexalware-agentos/engine/gen \
	  nexalware/agentos/v1/engine.proto nexalware/agentos/driver/v1/driver.proto

proto-check:
	cd tools && go tool buf lint ../../proto
	cd tools && go tool buf breaking ../../proto --against ../../proto/baseline.binpb

proto-baseline:
	cd tools && go tool buf build ../../proto -o ../../proto/baseline.binpb

run: build
	./bin/nexalware-engine
