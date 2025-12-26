# tuno 개발 가이드

## 프로젝트 개요

tuno는 ngrok과 유사한 개인용 터널링 서비스입니다. 로컬에서 실행 중인 서버를 외부 인터넷에서 접근 가능하게 만들어줍니다.

### 주요 기능
- HTTP/HTTPS 터널링
- 커스텀 서브도메인 지원
- 멀티플렉싱을 통한 효율적인 연결 관리
- 토큰 기반 인증

## 아키텍처

```
┌─────────────────────────────────────────────────────────────┐
│                         인터넷                               │
└─────────────────────────────────────────────────────────────┘
                              │
                              ▼
┌─────────────────────────────────────────────────────────────┐
│                      tunod (서버)                            │
│  ┌──────────────┐    ┌──────────────┐    ┌──────────────┐   │
│  │ HTTP 리스너  │    │ 라우터       │    │ 터널 매니저  │   │
│  │ :80/:443    │───▶│ 서브도메인    │───▶│ 클라이언트   │   │
│  └──────────────┘    │ 매핑        │    │ 연결 관리    │   │
│                      └──────────────┘    └──────────────┘   │
│                                                │              │
│                                    yamux 세션 │              │
└────────────────────────────────────────────────│──────────────┘
                                                 │
                                                 ▼
┌─────────────────────────────────────────────────────────────┐
│                      tuno (클라이언트)                       │
│  ┌──────────────┐    ┌──────────────┐    ┌──────────────┐   │
│  │ 터널 연결    │───▶│ 프록시       │───▶│ 로컬 서버    │   │
│  │ :4443       │    │              │    │ :8080       │   │
│  └──────────────┘    └──────────────┘    └──────────────┘   │
└─────────────────────────────────────────────────────────────┘
```

### 프로토콜 흐름

1. **연결**: 클라이언트가 서버의 터널 포트(4443)에 TCP 연결
2. **세션 생성**: yamux로 멀티플렉싱 세션 생성
3. **인증**: 토큰 기반 인증 수행
4. **등록**: 서브도메인 등록 요청
5. **프록시**: 서버가 HTTP 요청 수신 시 해당 클라이언트로 전달

## 디렉토리 구조

```
tuno/
├── cmd/
│   ├── tuno/           # 클라이언트 CLI
│   │   └── main.go
│   └── tunod/          # 서버 CLI
│       └── main.go
├── pkg/
│   ├── protocol/       # 통신 프로토콜 정의
│   ├── tunnel/         # 터널 추상화
│   └── mux/            # 멀티플렉서 래퍼 (예정)
├── internal/
│   ├── client/         # 클라이언트 로직
│   └── server/         # 서버 로직
├── configs/            # 설정 파일 예시
├── go.mod
├── Makefile
└── DEVELOPMENT.md
```

## 개발 환경 설정

### 요구사항
- Go 1.21 이상

### Go 설치 (macOS)
```bash
brew install go
```

### 의존성 설치
```bash
make deps
# 또는
go mod download && go mod tidy
```

## 빌드 및 실행

### 빌드
```bash
# 전체 빌드
make build

# 개별 빌드
make build-client  # bin/tuno
make build-server  # bin/tunod

# Linux 크로스 컴파일
make build-linux
```

### 개발 모드 실행
```bash
# 터미널 1: 서버 실행
make run-server

# 터미널 2: 클라이언트 실행
make run-client
```

### 직접 실행
```bash
# 서버
./bin/tunod --http-port 80 --tunnel-port 4443 --domain tunnel.example.com

# HTTP 클라이언트
./bin/tuno http 8080 --server tunnel.example.com:4443 --subdomain myapp

# TCP 클라이언트 (예: MySQL 터널링)
./bin/tuno tcp localhost:3306 --server tunnel.example.com:4443

# TCP 클라이언트 (특정 원격 포트로 터널링)
./bin/tuno tcp localhost:5432 --server tunnel.example.com:4443 --port 25432

# 대시보드 활성화
./bin/tunod --dashboard --dashboard-port 9090
# 브라우저에서 http://localhost:9090 접속

# 요청 로깅 활성화
./bin/tunod --log-requests

# 로그 파일 저장
./bin/tunod --log-requests --log-file /var/log/tuno/requests.log

# 대시보드 + 요청 로깅 함께 사용
./bin/tunod --dashboard --log-requests
# 대시보드에서 /api/logs 로 로그 조회 가능

# 다중 터널 (여러 서비스를 한 번에 터널링)
./bin/tuno multi http:localhost:8080:web http:localhost:3000:api tcp:localhost:3306
# 형식: type:host:port[:subdomain_or_port]
```

## 개발 로드맵

### Phase 1: 기본 기능 (MVP) ✅
- [x] 기본 TCP 터널링
- [x] 클라이언트-서버 프로토콜 구현
- [x] HTTP 프록시
- [x] 서브도메인 라우팅

### Phase 2: 안정성 ✅
- [x] 재연결 로직 (자동 재연결)
- [x] 연결 헬스체크 (ping/pong)
- [x] 에러 핸들링 개선
- [x] 로깅 시스템 (zap)
- [x] Graceful shutdown

### Phase 3: 보안 ✅
- [x] TLS 지원 (수동 인증서, 자체 서명)
- [x] Let's Encrypt 자동 인증서
- [x] 토큰 인증 강화
- [x] Rate limiting
- [x] IP별 연결 제한

### Phase 4: 기능 확장 ✅
- [x] TCP 터널링 (HTTP 외)
- [x] 웹 대시보드
- [x] 요청 로깅
- [x] 여러 포트 동시 터널링

## 핵심 라이브러리

| 라이브러리 | 용도 |
|-----------|------|
| [yamux](https://github.com/hashicorp/yamux) | TCP 멀티플렉싱 |
| [cobra](https://github.com/spf13/cobra) | CLI 프레임워크 |
| [viper](https://github.com/spf13/viper) | 설정 관리 |
| [zap](https://github.com/uber-go/zap) | 구조화된 로깅 |

## 테스트

```bash
# 단위 테스트
make test

# 커버리지
make test-coverage
```

## 코드 스타일

```bash
# 린트 검사
make lint

# 포맷팅
go fmt ./...
```

## 참고 자료

- [ngrok 아키텍처](https://ngrok.com/docs)
- [bore](https://github.com/ekzhang/bore) - Rust로 작성된 유사 도구
- [frp](https://github.com/fatedier/frp) - Go로 작성된 리버스 프록시
- [yamux 프로토콜](https://github.com/hashicorp/yamux/blob/master/spec.md)
