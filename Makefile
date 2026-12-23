.PHONY: all build test test-unit test-integration test-e2e test-all clean install

# Build variables
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
BUILD_TIME ?= $(shell date -u +"%Y-%m-%dT%H:%M:%SZ")
LDFLAGS = -ldflags "-s -w -X main.Version=$(VERSION) -X main.BuildTime=$(BUILD_TIME)"

# Default target
all: build

# Build the binary
build:
	CGO_ENABLED=0 go build -trimpath $(LDFLAGS) -o dnstm .

# Install the binary
install: build
	sudo install -m 0755 dnstm /usr/local/bin/dnstm

# Run unit and integration tests (no systemd needed)
test: test-unit test-integration

# Unit tests - fast, no external dependencies
test-unit:
	go test -v ./cmd/... ./internal/...

# Integration tests - config round-trips
test-integration:
	go test -v ./tests/integration/...

# E2E tests - auto-downloads binaries on first run
test-e2e:
	go test -v -timeout 5m ./tests/e2e/...

# Full test suite
test-all: test-unit test-integration test-e2e

# Coverage report
test-coverage:
	go test -coverprofile=coverage.out ./cmd/... ./internal/...
	go tool cover -html=coverage.out -o coverage.html
	@echo "Coverage report generated: coverage.html"

# Download test binaries
test-setup:
	@echo "Downloading test binaries..."
	@mkdir -p tests/.testbin
	@echo "Note: Manual download required - see docs/TESTING.md"

# Clean build artifacts
clean:
	rm -f dnstm
	rm -f coverage.out coverage.html
	rm -rf tests/.testbin tests/.testconfig

# Run linter
lint:
	go vet ./...
	go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...

# Format code
fmt:
	go fmt ./...
	goimports -w .

# Check for issues
check: fmt lint test-unit

# Development helpers
dev-build: build
	@echo "Built dnstm version $(VERSION)"

# Run the application
run: build
	sudo ./dnstm
