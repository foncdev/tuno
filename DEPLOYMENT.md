# tuno 배포 가이드

tunod 서버를 배포하고 운영하는 방법입니다. 각 사용자/조직은 자신의 도메인을 설정하여 사용합니다.

## 도메인 설정

각 사용자는 자신만의 도메인을 사용해야 합니다:

| 예시 | 설명 |
|------|------|
| `tunnel.mycompany.com` | 회사 터널 서버 |
| `dev.mydomain.io` | 개인 개발용 |

### DNS 설정

1. **A 레코드**: 도메인 → 서버 IP
2. **와일드카드 A 레코드**: `*.도메인` → 서버 IP

```
# 예시 (가비아, Cloudflare 등)
tunnel.example.com     A    123.456.789.10
*.tunnel.example.com   A    123.456.789.10
```

---

## 서버 배포

### 1. tunod 바이너리 빌드

```bash
# Linux 바이너리 빌드
make build-linux

# 서버로 업로드
scp -P <SSH_PORT> bin/tunod-linux user@<SERVER_IP>:/path/to/deploy/tunod
```

### 2. systemd 서비스 설정

`/etc/systemd/system/tunod.service`:

```ini
[Unit]
Description=Tuno Tunnel Server
After=network.target

[Service]
Type=simple
User=<USER>
Group=<GROUP>
WorkingDirectory=/path/to/deploy
ExecStart=/path/to/deploy/tunod \
  --http-port 8088 \
  --tunnel-port 4443 \
  --domain <YOUR_DOMAIN> \
  --dashboard \
  --dashboard-port 9090 \
  --log-requests \
  --tokens <YOUR_TOKEN>
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
```

변수 설명:
- `<YOUR_DOMAIN>`: 사용할 도메인 (예: tunnel.mycompany.com)
- `<YOUR_TOKEN>`: 인증 토큰 (`openssl rand -hex 32`로 생성)

### 3. 서비스 시작

```bash
sudo systemctl daemon-reload
sudo systemctl enable tunod
sudo systemctl start tunod
```

---

## Traefik 연동 (권장)

Traefik으로 TLS 인증서 자동 발급 및 라우팅을 설정합니다.

### 아키텍처

```
인터넷
    │
    ▼ (443)
┌────────────────────┐
│     Traefik        │  ← TLS 종료 + Let's Encrypt 자동 인증서
├────────────────────┤
│ *.<YOUR_DOMAIN>    │  → HTTP 라우팅 → tunod:8088
│ <YOUR_DOMAIN>      │  → TCP 라우팅 (SNI) → tunod:4443
└────────────────────┘
    │
    ▼
┌────────────────────┐
│      tunod         │
│  - HTTP: 8088      │
│  - Tunnel: 4443    │
│  - Dashboard: 9090 │
└────────────────────┘
```

### Traefik 동적 설정

`/path/to/traefik/dynamic/tunod.yml`:

```yaml
http:
  routers:
    tunod-main-https:
      rule: "Host(`<YOUR_DOMAIN>`)"
      entryPoints:
        - websecure
      service: tunod
      tls:
        certResolver: letsencrypt
      priority: 10

    tunod-https:
      rule: "HostRegexp(`^[a-z0-9-]+\\.<YOUR_DOMAIN_ESCAPED>$`)"
      entryPoints:
        - websecure
      service: tunod
      tls:
        certResolver: letsencrypt
      priority: 1

  services:
    tunod:
      loadBalancer:
        servers:
          - url: "http://172.17.0.1:8088"
        passHostHeader: true

tcp:
  routers:
    tunod-tunnel:
      rule: "HostSNI(`<YOUR_DOMAIN>`)"
      entryPoints:
        - websecure
      service: tunod-tunnel
      tls:
        certResolver: letsencrypt

  services:
    tunod-tunnel:
      loadBalancer:
        servers:
          - address: "172.17.0.1:4443"
```

**주의**: `<YOUR_DOMAIN_ESCAPED>`에서 `.`은 `\\.`으로 이스케이프 필요
- 예: `tunnel.example.com` → `tunnel\\.example\\.com`

---

## 토큰 인증

### 토큰 생성

```bash
openssl rand -hex 32
# 출력 예: a1b2c3d4e5f6789...
```

### 다중 사용자 토큰

```bash
# 여러 토큰을 쉼표로 구분
--tokens "token_user1,token_user2,token_user3"
```

### 토큰 변경

```bash
# 서비스 파일 수정
sudo vi /etc/systemd/system/tunod.service

# 재시작
sudo systemctl daemon-reload
sudo systemctl restart tunod
```

---

## 클라이언트 사용법

### 기본 연결

```bash
./bin/tuno http <LOCAL_PORT> \
  --server <YOUR_DOMAIN>:443 \
  --subdomain <SUBDOMAIN> \
  --tls \
  --token <YOUR_TOKEN>
```

### 예시

```bash
# tunnel.mycompany.com 서버 사용
./bin/tuno http 8080 \
  --server tunnel.mycompany.com:443 \
  --subdomain api \
  --tls \
  --token abc123...

# 결과: https://api.tunnel.mycompany.com → localhost:8080
```

```bash
# dev.mydomain.io 서버 사용
./bin/tuno http 3000 \
  --server dev.mydomain.io:443 \
  --subdomain web \
  --tls \
  --token xyz789...

# 결과: https://web.dev.mydomain.io → localhost:3000
```

---

## 서버 관리

### 상태 확인

```bash
sudo systemctl status tunod
```

### 로그 확인

```bash
# 실시간 로그
sudo journalctl -u tunod -f

# 최근 100줄
sudo journalctl -u tunod -n 100
```

### 재시작

```bash
sudo systemctl restart tunod
```

### 바이너리 업데이트

```bash
# 1. 로컬에서 빌드
make build-linux

# 2. 서버로 업로드
scp -P <SSH_PORT> bin/tunod-linux user@<SERVER_IP>:/path/to/deploy/tunod

# 3. 재시작
ssh -p <SSH_PORT> user@<SERVER_IP> "sudo systemctl restart tunod"
```

---

## 문제 해결

### 인증서 발급 실패

```bash
# Traefik 로그 확인
docker logs traefik 2>&1 | grep -i acme

# acme.json 권한 확인 (600이어야 함)
chmod 600 /path/to/traefik/acme.json
```

### 터널 연결 실패

```bash
# tunod 로그 확인
sudo journalctl -u tunod -n 50

# 포트 확인
netstat -tlnp | grep -E "8088|4443|9090"
```

### 토큰 인증 실패

- 클라이언트와 서버의 토큰이 정확히 일치하는지 확인
- 토큰에 공백이나 개행 문자가 없는지 확인

