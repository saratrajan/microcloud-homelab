SHELL := /bin/bash

GO_MODULES := services/travel-flights services/travel-hotels dora-exporter

# Override to use another toolchain, e.g. make test GO=/snap/bin/go
GO ?= go

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
LDFLAGS := -X main.version=$(VERSION) -X main.commit=$(COMMIT)

.PHONY: build test run-flights run-hotels rocks charms pack push deploy-lab promote-prod clean

## build: compile the services and the DORA exporter into bin/
build:
	@mkdir -p bin
	@for m in $(GO_MODULES); do \
		echo "==> build $$m"; \
		(cd $$m && $(GO) build -ldflags "$(LDFLAGS)" -o $(CURDIR)/bin/$$(basename $$m) .) || exit 1; \
	done

## test: vet and unit-test every Go module
test:
	@for m in $(GO_MODULES); do \
		echo "==> test $$m"; \
		(cd $$m && $(GO) vet ./... && $(GO) test ./...) || exit 1; \
	done

## run-flights: run travel-flights on :8081 (metrics on the same port)
run-flights: build
	APP_PORT=8081 ./bin/travel-flights

## run-hotels: run travel-hotels on :8082 (metrics on the same port)
run-hotels: build
	APP_PORT=8082 ./bin/travel-hotels

## rocks: pack both rocks into dist/
rocks:
	infra/build.sh rocks

## charms: pack both charms into dist/, stamped with the commit sha and time
charms:
	infra/build.sh charms

## pack: rocks and charms from the current commit
pack:
	infra/build.sh all

## push: copy the rocks in dist/ to the local registry, tagged with the commit sha
push:
	@source infra/env.sh && source dist/manifest.env && for s in $$SERVICES; do \
		echo "==> push $$s:$$IMAGE_TAG to $$REGISTRY"; \
		rockcraft.skopeo --insecure-policy copy --dest-tls-verify=false \
			oci-archive:dist/$$s.rock docker://$$REGISTRY/$$s:$$IMAGE_TAG || exit 1; \
	done

## deploy-lab: deploy or refresh what is in dist/ in the travel-lab model
deploy-lab:
	infra/deploy.sh travel-lab

## promote-prod: put the same artifacts in travel-prod, only if travel-lab is active on them
promote-prod:
	infra/deploy.sh travel-prod --after travel-lab

clean:
	rm -rf bin dist
