.PHONY: build test lint clean run deps cross-build web-build all

BINARY_NAME=rhcode
BUILD_DIR=./bin
VERSION?=0.1.0
LDFLAGS=-ldflags "-X main.version=$(VERSION)"

# Build for current platform
build:
	go build $(LDFLAGS) -o $(BUILD_DIR)/$(BINARY_NAME) ./cmd/rhcode

# Build with all optimizations
build-release:
	CGO_ENABLED=1 go build $(LDFLAGS) -trimpath -o $(BUILD_DIR)/$(BINARY_NAME) ./cmd/rhcode

# Run tests
test:
	go test ./... -timeout 60s

# Run tests with coverage
test-coverage:
	go test ./... -coverprofile=coverage.out -timeout 60s
	go tool cover -html=coverage.out -o coverage.html

# Lint
lint:
	golangci-lint run

# Clean build artifacts
clean:
	rm -rf $(BUILD_DIR) coverage.out coverage.html

# Run the server
run: build
	$(BUILD_DIR)/$(BINARY_NAME) start

# Download dependencies
deps:
	go mod download
	go mod tidy

# Cross-compile for multiple platforms
cross-build: build-linux-amd64 build-linux-arm64 build-darwin-amd64 build-darwin-arm64

build-linux-amd64:
	GOOS=linux GOARCH=amd64 CGO_ENABLED=1 go build $(LDFLAGS) -trimpath -o $(BUILD_DIR)/rhcode-linux-amd64 ./cmd/rhcode

build-linux-arm64:
	GOOS=linux GOARCH=arm64 CGO_ENABLED=1 go build $(LDFLAGS) -trimpath -o $(BUILD_DIR)/rhcode-linux-arm64 ./cmd/rhcode

build-darwin-amd64:
	GOOS=darwin GOARCH=amd64 CGO_ENABLED=1 go build $(LDFLAGS) -trimpath -o $(BUILD_DIR)/rhcode-darwin-amd64 ./cmd/rhcode

build-darwin-arm64:
	GOOS=darwin GOARCH=arm64 CGO_ENABLED=1 go build $(LDFLAGS) -trimpath -o $(BUILD_DIR)/rhcode-darwin-arm64 ./cmd/rhcode

# Build web frontend and copy output to Go embed directory
web-build:
	cd web && npm install && npm run build
	rm -rf internal/web/dist
	cp -r web/out internal/web/dist

# Build everything (backend + frontend)
all: web-build build-release
