SERVICES := travel-flights travel-hotels

# Override to use another toolchain, e.g. make test GO=/snap/bin/go
GO ?= go

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
LDFLAGS := -X main.version=$(VERSION) -X main.commit=$(COMMIT)

.PHONY: build test run-flights run-hotels clean

## build: compile both services into bin/
build:
	@mkdir -p bin
	@for s in $(SERVICES); do \
		echo "==> build $$s"; \
		(cd services/$$s && $(GO) build -ldflags "$(LDFLAGS)" -o ../../bin/$$s .) || exit 1; \
	done

## test: vet and unit-test both services
test:
	@for s in $(SERVICES); do \
		echo "==> test $$s"; \
		(cd services/$$s && $(GO) vet ./... && $(GO) test ./...) || exit 1; \
	done

## run-flights: run travel-flights on :8081 (metrics on the same port)
run-flights: build
	APP_PORT=8081 ./bin/travel-flights

## run-hotels: run travel-hotels on :8082 (metrics on the same port)
run-hotels: build
	APP_PORT=8082 ./bin/travel-hotels

clean:
	rm -rf bin
