.PHONY: all build build-client build-server build-linux build-windows build-darwin-arm build-darwin-amd build-all install-mac uninstall-mac clean test run-server run-client

# 변수
BINARY_DIR=bin
CLIENT_BINARY=$(BINARY_DIR)/tuno
SERVER_BINARY=$(BINARY_DIR)/tunod
GO=go

# 빌드 플래그
LDFLAGS=-ldflags "-s -w"

all: build

# 전체 빌드
build: build-client build-server

# 클라이언트 빌드
build-client:
	@echo "클라이언트 빌드 중..."
	@mkdir -p $(BINARY_DIR)
	$(GO) build $(LDFLAGS) -o $(CLIENT_BINARY) ./cmd/tuno

# 서버 빌드
build-server:
	@echo "서버 빌드 중..."
	@mkdir -p $(BINARY_DIR)
	$(GO) build $(LDFLAGS) -o $(SERVER_BINARY) ./cmd/tunod

# 크로스 컴파일 (Linux)
build-linux:
	@echo "Linux 빌드 중..."
	@mkdir -p $(BINARY_DIR)
	GOOS=linux GOARCH=amd64 $(GO) build $(LDFLAGS) -o $(CLIENT_BINARY)-linux ./cmd/tuno
	GOOS=linux GOARCH=amd64 $(GO) build $(LDFLAGS) -o $(SERVER_BINARY)-linux ./cmd/tunod

# 크로스 컴파일 (Windows)
build-windows:
	@echo "Windows 빌드 중..."
	@mkdir -p $(BINARY_DIR)
	GOOS=windows GOARCH=amd64 $(GO) build $(LDFLAGS) -o $(CLIENT_BINARY).exe ./cmd/tuno
	GOOS=windows GOARCH=amd64 $(GO) build $(LDFLAGS) -o $(SERVER_BINARY).exe ./cmd/tunod

# 크로스 컴파일 (macOS ARM)
build-darwin-arm:
	@echo "macOS ARM 빌드 중..."
	@mkdir -p $(BINARY_DIR)
	GOOS=darwin GOARCH=arm64 $(GO) build $(LDFLAGS) -o $(CLIENT_BINARY)-darwin-arm64 ./cmd/tuno
	GOOS=darwin GOARCH=arm64 $(GO) build $(LDFLAGS) -o $(SERVER_BINARY)-darwin-arm64 ./cmd/tunod

# 크로스 컴파일 (macOS Intel)
build-darwin-amd:
	@echo "macOS Intel 빌드 중..."
	@mkdir -p $(BINARY_DIR)
	GOOS=darwin GOARCH=amd64 $(GO) build $(LDFLAGS) -o $(CLIENT_BINARY)-darwin-amd64 ./cmd/tuno
	GOOS=darwin GOARCH=amd64 $(GO) build $(LDFLAGS) -o $(SERVER_BINARY)-darwin-amd64 ./cmd/tunod

# 전체 플랫폼 빌드
build-all: build build-linux build-windows build-darwin-arm build-darwin-amd
	@echo "전체 플랫폼 빌드 완료"

# Mac 설치 (로컬)
install-mac:
	@echo "Mac에 tuno 설치 중..."
	@mkdir -p $(BINARY_DIR)
	$(GO) build $(LDFLAGS) -o $(CLIENT_BINARY) ./cmd/tuno
	@sudo cp $(CLIENT_BINARY) /usr/local/bin/tuno
	@echo "설치 완료: /usr/local/bin/tuno"
	@echo "사용법: tuno http <port> --server <server>"

# Mac 제거
uninstall-mac:
	@echo "Mac에서 tuno 제거 중..."
	@sudo rm -f /usr/local/bin/tuno
	@echo "제거 완료"

# 의존성 설치
deps:
	$(GO) mod download
	$(GO) mod tidy

# 테스트
test:
	$(GO) test -v ./...

# 테스트 (커버리지)
test-coverage:
	$(GO) test -v -coverprofile=coverage.out ./...
	$(GO) tool cover -html=coverage.out -o coverage.html

# 린트
lint:
	golangci-lint run

# 정리
clean:
	@echo "정리 중..."
	rm -rf $(BINARY_DIR)
	rm -f coverage.out coverage.html

# 개발 서버 실행
run-server:
	$(GO) run ./cmd/tunod --http-port 8080 --tunnel-port 4443 --domain localhost

# 개발 클라이언트 실행
run-client:
	$(GO) run ./cmd/tuno http 3000 --server localhost:4443
