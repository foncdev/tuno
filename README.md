# tuno

로컬 서버를 외부에서 접근 가능하게 만드는 개인용 터널링 서비스입니다.

## 빠른 시작

### 설치

```bash
# 소스에서 빌드
git clone https://github.com/kairu/tuno.git
cd tuno
make build
```

빌드 후 `bin/` 디렉토리에 실행 파일이 생성됩니다:
- `bin/tunod` - 서버
- `bin/tuno` - 클라이언트

### 기본 사용법

```bash
# 터미널 1: 서버 실행
./bin/tunod -d example.com

# 터미널 2: 로컬 8080 포트를 터널링
./bin/tuno http 8080 --subdomain myapp

# 결과: http://myapp.example.com 으로 접근 가능
```

---

## 서버 (tunod)

### 기본 실행

```bash
# 기본 설정으로 시작
./bin/tunod

# 커스텀 포트와 도메인
./bin/tunod --http-port 80 --tunnel-port 4443 --domain tunnel.example.com
```

### 서버 옵션

| 옵션 | 단축 | 기본값 | 설명 |
|------|------|--------|------|
| `--http-port` | `-p` | 8080 | HTTP 수신 포트 |
| `--https-port` | | 8443 | HTTPS 수신 포트 |
| `--tunnel-port` | `-t` | 4443 | 클라이언트 연결 포트 |
| `--domain` | `-d` | localhost | 베이스 도메인 |
| `--debug` | | false | 디버그 모드 |

### TLS 설정

```bash
# 자체 서명 인증서 (개발용)
./bin/tunod --tls --tls-self-signed

# 수동 인증서
./bin/tunod --tls --tls-cert /path/to/cert.pem --tls-key /path/to/key.pem

# Let's Encrypt 자동 인증서
./bin/tunod --tls --tls-auto --tls-email admin@example.com -d example.com
```

| 옵션 | 설명 |
|------|------|
| `--tls` | TLS 활성화 |
| `--tls-cert` | 인증서 파일 경로 |
| `--tls-key` | 키 파일 경로 |
| `--tls-auto` | Let's Encrypt 자동 발급 |
| `--tls-email` | Let's Encrypt 이메일 |
| `--tls-self-signed` | 자체 서명 인증서 생성 |

### 보안 설정

```bash
# 토큰 인증 활성화
./bin/tunod --tokens "token1,token2,token3"

# Rate limiting
./bin/tunod --rate-limit 100 --rate-burst 200

# IP당 연결 제한
./bin/tunod --max-conns 5
```

| 옵션 | 기본값 | 설명 |
|------|--------|------|
| `--tokens` | | 허용된 토큰 목록 (쉼표 구분) |
| `--rate-limit` | 100 | 초당 요청 제한 (0=비활성화) |
| `--rate-burst` | 200 | 요청 버스트 크기 |
| `--max-conns` | 10 | IP당 최대 연결 수 (0=비활성화) |

### 대시보드

웹 대시보드로 실시간 터널 상태를 모니터링할 수 있습니다.

```bash
# 대시보드 활성화
./bin/tunod --dashboard

# 커스텀 포트
./bin/tunod --dashboard --dashboard-port 9090
```

브라우저에서 `http://localhost:9090` 으로 접속하면 다음 정보를 확인할 수 있습니다:
- 서버 가동 시간
- 활성 HTTP/TCP 터널 수
- 총 요청 수
- 연결된 터널 목록 (서브도메인, 연결 시간 등)

### 요청 로깅

HTTP 요청을 로깅하여 디버깅이나 분석에 활용할 수 있습니다.

```bash
# 메모리 로깅 (대시보드에서 조회 가능)
./bin/tunod --log-requests

# 파일 로깅
./bin/tunod --log-requests --log-file /var/log/tuno/requests.log

# 메모리 보관 개수 설정
./bin/tunod --log-requests --log-max 500

# 대시보드와 함께 사용
./bin/tunod --dashboard --log-requests
```

| 옵션 | 기본값 | 설명 |
|------|--------|------|
| `--log-requests` | false | 요청 로깅 활성화 |
| `--log-file` | | 로그 파일 경로 |
| `--log-max` | 1000 | 메모리 보관 최대 로그 수 |

로그 API 엔드포인트:
- `GET /api/logs` - 최근 요청 로그 조회
- `GET /api/logs?limit=100` - 개수 지정
- `GET /api/logs/stats` - 로그 통계

---

## 클라이언트 (tuno)

### HTTP 터널링

로컬 웹 서버를 외부에 공개합니다.

```bash
# 기본 사용법
./bin/tuno http 8080

# 서브도메인 지정
./bin/tuno http 8080 --subdomain myapp

# 서버 주소 지정
./bin/tuno http 8080 --server tunnel.example.com:4443

# 인증 토큰 사용
./bin/tuno http 8080 --token mysecrettoken
```

| 옵션 | 단축 | 기본값 | 설명 |
|------|------|--------|------|
| `--server` | `-s` | localhost:4443 | 서버 주소 |
| `--subdomain` | `-n` | (자동 생성) | 원하는 서브도메인 |
| `--token` | `-t` | | 인증 토큰 |
| `--insecure` | `-k` | false | TLS 인증서 검증 비활성화 |

### TCP 터널링

HTTP 외의 TCP 서비스(MySQL, PostgreSQL, Redis 등)를 터널링합니다.

```bash
# MySQL 터널링
./bin/tuno tcp localhost:3306 --server tunnel.example.com:4443

# PostgreSQL 터널링 (특정 원격 포트 지정)
./bin/tuno tcp localhost:5432 --server tunnel.example.com:4443 --port 25432

# Redis 터널링
./bin/tuno tcp localhost:6379 --server tunnel.example.com:4443
```

| 옵션 | 단축 | 기본값 | 설명 |
|------|------|--------|------|
| `--server` | `-s` | localhost:4443 | 서버 주소 |
| `--port` | `-p` | (자동 할당) | 원격 포트 (20000-30000) |
| `--token` | `-t` | | 인증 토큰 |
| `--insecure` | `-k` | false | TLS 인증서 검증 비활성화 |

TCP 터널 연결 후 출력되는 원격 주소로 접속할 수 있습니다:
```
TCP 터널이 시작되었습니다!
원격: tunnel.example.com:25432 -> 로컬: localhost:5432
```

### 다중 터널링

여러 서비스를 한 번에 터널링합니다.

```bash
# 형식: type:host:port[:subdomain_or_port]
./bin/tuno multi \
  http:localhost:8080:web \
  http:localhost:3000:api \
  tcp:localhost:3306

# 예시: 웹 서버 + API 서버 + DB
./bin/tuno multi \
  http:localhost:80:www \
  http:localhost:8080:admin \
  tcp:localhost:5432:25432
```

인자 형식:
- HTTP: `http:host:port:subdomain`
- TCP: `tcp:host:port` 또는 `tcp:host:port:remote_port`

---

## 사용 예시

### 예시 1: 로컬 개발 서버 공유

```bash
# 로컬에서 React 앱 실행 중 (포트 3000)
npm start

# 다른 터미널에서 터널링
./bin/tuno http 3000 --subdomain myreactapp --server tunnel.company.com:4443

# 동료에게 URL 공유: http://myreactapp.tunnel.company.com
```

### 예시 2: 웹훅 테스트

```bash
# 로컬 웹훅 수신 서버 (포트 5000)
python webhook_server.py

# 터널링
./bin/tuno http 5000 --subdomain webhook

# GitHub/Slack 등에 웹훅 URL 등록: http://webhook.example.com
```

### 예시 3: 데이터베이스 원격 접속

```bash
# 로컬 PostgreSQL 터널링
./bin/tuno tcp localhost:5432 --server tunnel.example.com:4443 --port 25432

# 원격에서 접속
psql -h tunnel.example.com -p 25432 -U postgres
```

### 예시 4: 마이크로서비스 개발 환경

```bash
# 프론트엔드 + 백엔드 + DB 동시 터널링
./bin/tuno multi \
  http:localhost:3000:frontend \
  http:localhost:8080:backend \
  tcp:localhost:5432

# 결과:
# - http://frontend.example.com -> localhost:3000
# - http://backend.example.com -> localhost:8080
# - tunnel.example.com:20001 -> localhost:5432
```

### 예시 5: 프로덕션 서버 운영

```bash
# 서버: TLS + 인증 + 모니터링
./bin/tunod \
  --http-port 80 \
  --https-port 443 \
  --tunnel-port 4443 \
  --domain tunnel.example.com \
  --tls --tls-auto --tls-email admin@example.com \
  --tokens "user1token,user2token,user3token" \
  --rate-limit 50 \
  --max-conns 5 \
  --dashboard \
  --log-requests --log-file /var/log/tuno/requests.log

# 클라이언트: 토큰 인증
./bin/tuno http 8080 \
  --server tunnel.example.com:4443 \
  --subdomain myapp \
  --token user1token
```

---

## 문제 해결

### 연결이 안 됩니다

1. 서버가 실행 중인지 확인
2. 방화벽에서 터널 포트(기본 4443) 개방 확인
3. `--debug` 옵션으로 상세 로그 확인

### 서브도메인이 이미 사용 중입니다

다른 클라이언트가 해당 서브도메인을 사용 중입니다. 다른 이름을 시도하거나, 기존 연결이 종료될 때까지 기다리세요.

### TLS 인증서 오류

개발 환경에서 자체 서명 인증서 사용 시:
```bash
./bin/tuno http 8080 --insecure
```

### 연결이 자주 끊깁니다

네트워크가 불안정한 경우 클라이언트는 자동으로 재연결을 시도합니다. 서버 로그에서 연결 상태를 확인하세요.

---

## 라이선스

MIT License
