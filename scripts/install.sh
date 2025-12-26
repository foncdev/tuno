#!/bin/bash
# tuno 설치 스크립트

set -e

INSTALL_DIR="/usr/local/bin"
BINARY_NAME="tuno"

# 색상 정의
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m' # No Color

# OS 및 아키텍처 감지
detect_platform() {
    OS=$(uname -s | tr '[:upper:]' '[:lower:]')
    ARCH=$(uname -m)

    case "$OS" in
        darwin)
            OS="darwin"
            ;;
        linux)
            OS="linux"
            ;;
        mingw*|msys*|cygwin*)
            OS="windows"
            ;;
        *)
            echo -e "${RED}지원하지 않는 운영체제: $OS${NC}"
            exit 1
            ;;
    esac

    case "$ARCH" in
        x86_64|amd64)
            ARCH="amd64"
            ;;
        arm64|aarch64)
            ARCH="arm64"
            ;;
        *)
            echo -e "${RED}지원하지 않는 아키텍처: $ARCH${NC}"
            exit 1
            ;;
    esac

    echo "감지된 플랫폼: $OS/$ARCH"
}

# 로컬 빌드 설치 (Go 필요)
install_from_source() {
    echo -e "${YELLOW}소스에서 빌드 중...${NC}"

    if ! command -v go &> /dev/null; then
        echo -e "${RED}Go가 설치되어 있지 않습니다.${NC}"
        echo "https://go.dev/doc/install 에서 Go를 설치하세요."
        exit 1
    fi

    # 스크립트 위치에서 프로젝트 루트 찾기
    SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
    PROJECT_ROOT="$(dirname "$SCRIPT_DIR")"

    cd "$PROJECT_ROOT"

    echo "빌드 중..."
    go build -ldflags "-s -w" -o "$BINARY_NAME" ./cmd/tuno

    echo "설치 중..."
    sudo mv "$BINARY_NAME" "$INSTALL_DIR/$BINARY_NAME"
    sudo chmod +x "$INSTALL_DIR/$BINARY_NAME"

    echo -e "${GREEN}설치 완료!${NC}"
    echo "설치 경로: $INSTALL_DIR/$BINARY_NAME"
}

# 미리 빌드된 바이너리 설치
install_prebuilt() {
    SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
    PROJECT_ROOT="$(dirname "$SCRIPT_DIR")"
    BIN_DIR="$PROJECT_ROOT/bin"

    # 플랫폼별 바이너리 파일 이름
    case "$OS-$ARCH" in
        darwin-arm64)
            BINARY="$BIN_DIR/tuno-darwin-arm64"
            if [ ! -f "$BINARY" ]; then
                BINARY="$BIN_DIR/tuno"
            fi
            ;;
        darwin-amd64)
            BINARY="$BIN_DIR/tuno-darwin-amd64"
            if [ ! -f "$BINARY" ]; then
                BINARY="$BIN_DIR/tuno"
            fi
            ;;
        linux-amd64)
            BINARY="$BIN_DIR/tuno-linux"
            ;;
        *)
            echo -e "${RED}미리 빌드된 바이너리가 없습니다: $OS-$ARCH${NC}"
            echo "소스에서 빌드합니다..."
            install_from_source
            return
            ;;
    esac

    if [ ! -f "$BINARY" ]; then
        echo -e "${YELLOW}빌드된 바이너리가 없습니다. 소스에서 빌드합니다...${NC}"
        install_from_source
        return
    fi

    echo "설치 중: $BINARY"
    sudo cp "$BINARY" "$INSTALL_DIR/$BINARY_NAME"
    sudo chmod +x "$INSTALL_DIR/$BINARY_NAME"

    echo -e "${GREEN}설치 완료!${NC}"
    echo "설치 경로: $INSTALL_DIR/$BINARY_NAME"
}

# 제거
uninstall() {
    echo "tuno 제거 중..."
    if [ -f "$INSTALL_DIR/$BINARY_NAME" ]; then
        sudo rm -f "$INSTALL_DIR/$BINARY_NAME"
        echo -e "${GREEN}제거 완료!${NC}"
    else
        echo -e "${YELLOW}tuno가 설치되어 있지 않습니다.${NC}"
    fi
}

# 사용법 출력
usage() {
    echo "사용법: $0 [옵션]"
    echo ""
    echo "옵션:"
    echo "  install     미리 빌드된 바이너리 설치 (기본)"
    echo "  source      소스에서 빌드하여 설치 (Go 필요)"
    echo "  uninstall   제거"
    echo "  help        도움말"
    echo ""
    echo "예시:"
    echo "  $0              # 기본 설치"
    echo "  $0 install      # 미리 빌드된 바이너리 설치"
    echo "  $0 source       # 소스에서 빌드"
    echo "  $0 uninstall    # 제거"
}

# 메인
main() {
    detect_platform

    case "${1:-install}" in
        install)
            install_prebuilt
            ;;
        source)
            install_from_source
            ;;
        uninstall)
            uninstall
            ;;
        help|-h|--help)
            usage
            ;;
        *)
            echo -e "${RED}알 수 없는 명령: $1${NC}"
            usage
            exit 1
            ;;
    esac
}

main "$@"
