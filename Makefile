# golangci-lint is pinned in tools/go.mod, a module of its own so that the
# library's go.mod lists only what the library needs.
LINT := go tool -modfile=tools/go.mod golangci-lint

.PHONY: check fmt lint test

# Everything CI checks.
check:
	go mod tidy -diff
	$(LINT) fmt --diff
	$(LINT) run
	go test -race ./...

fmt:
	$(LINT) fmt

lint:
	$(LINT) run

test:
	go test -race ./...
