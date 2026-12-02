VERSION ?= dev
PKG := github.com/alekzonder/onebuilder
LDFLAGS := -s -w -X $(PKG)/internal/version.Version=$(VERSION)
MODULES := $(patsubst cmd/onebuilder-%,%,$(wildcard cmd/onebuilder-*))
GOLANGCI_VERSION := v2.15.0
GOLANGCI := $(CURDIR)/bin/golangci-lint

export CGO_ENABLED ?= 0

.PHONY: help build test fmt fmt-check vet lint check clean

help: ## Show this help
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-16s %s\n", $$1, $$2}'

build: ## Build onebuilder and bundled modules into dist/
	go build -ldflags '$(LDFLAGS)' -o dist/onebuilder ./cmd/onebuilder
	@for m in $(MODULES); do \
		echo "go build onebuilder-$$m"; \
		go build -ldflags '$(LDFLAGS)' -o dist/modules/onebuilder-$$m ./cmd/onebuilder-$$m || exit 1; \
	done

test: ## Run tests with the race detector
	CGO_ENABLED=1 go test -race ./...

fmt: ## Format the code
	gofmt -w .

fmt-check: ## Fail if any file is not gofmt-formatted
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "not formatted:"; echo "$$out"; exit 1; fi

vet: ## Run go vet
	go vet ./...

$(GOLANGCI):
	GOBIN=$(CURDIR)/bin CGO_ENABLED=1 go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_VERSION)

lint: $(GOLANGCI) ## Run golangci-lint (includes cyclomatic complexity <= 25)
	$(GOLANGCI) run ./...

check: fmt-check vet lint test ## Run every check; must pass before finishing work

clean: ## Remove build output
	rm -rf dist
