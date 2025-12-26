package client

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/kairu/tuno/pkg/protocol"
	"github.com/kairu/tuno/pkg/security"
	"go.uber.org/zap"
)

// TunnelConfig 개별 터널 설정
type TunnelConfig struct {
	Type       string // "http" or "tcp"
	LocalAddr  string // 로컬 주소 (예: localhost:8080)
	Subdomain  string // HTTP 터널용 서브도메인
	RemotePort int    // TCP 터널용 원격 포트 (0=자동)
}

// Config 클라이언트 설정
type Config struct {
	ServerAddr       string
	LocalAddr        string
	Subdomain        string
	Token            string
	ReconnectEnabled bool
	ReconnectDelay   time.Duration
	MaxReconnects    int // 0 = 무제한
	PingInterval     time.Duration
	PingTimeout      time.Duration

	// TLS 설정
	TLSEnabled  bool
	TLSInsecure bool // 인증서 검증 무시 (개발용)

	// TCP 터널 설정
	TunnelType string // "http" or "tcp"
	RemotePort int    // TCP 터널용 원격 포트 (0=자동)

	// 다중 터널 설정
	Tunnels []TunnelConfig
}

// DefaultConfig 기본 설정 반환
func DefaultConfig() Config {
	return Config{
		ReconnectEnabled: true,
		ReconnectDelay:   3 * time.Second,
		MaxReconnects:    0,
		PingInterval:     30 * time.Second,
		PingTimeout:      10 * time.Second,
	}
}

// ActiveTunnel 활성 터널 정보
type ActiveTunnel struct {
	Config     TunnelConfig
	URL        string // HTTP 터널용
	RemotePort int    // TCP 터널용
	RemoteAddr string // TCP 터널용
}

// Client 터널 클라이언트
type Client struct {
	config        Config
	conn          net.Conn
	session       *yamux.Session
	logger        *zap.Logger
	mu            sync.RWMutex
	closed        atomic.Bool
	url           string // 등록된 URL (단일 터널용)
	cancelPing    context.CancelFunc
	remotePort    int            // TCP 터널용 원격 포트 (단일 터널용)
	activeTunnels []ActiveTunnel // 다중 터널용
}

// New 새 클라이언트 생성
func New(config Config, logger *zap.Logger) *Client {
	// 기본값 설정
	if config.ReconnectDelay == 0 {
		config.ReconnectDelay = 3 * time.Second
	}
	if config.PingInterval == 0 {
		config.PingInterval = 30 * time.Second
	}
	if config.PingTimeout == 0 {
		config.PingTimeout = 10 * time.Second
	}

	return &Client{
		config: config,
		logger: logger,
	}
}

// Connect 서버 연결
func (c *Client) Connect() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	var conn net.Conn
	var err error

	if c.config.TLSEnabled {
		// TLS 연결
		tlsConfig := security.ClientTLSConfig(c.config.TLSInsecure)
		dialer := &tls.Dialer{
			NetDialer: &net.Dialer{Timeout: 10 * time.Second},
			Config:    tlsConfig,
		}
		conn, err = dialer.Dial("tcp", c.config.ServerAddr)
		if err != nil {
			return fmt.Errorf("TLS 연결 실패: %w", err)
		}
		c.logger.Debug("TLS 연결 성공")
	} else {
		// 일반 TCP 연결
		conn, err = net.DialTimeout("tcp", c.config.ServerAddr, 10*time.Second)
		if err != nil {
			return fmt.Errorf("서버 연결 실패: %w", err)
		}
	}
	c.conn = conn

	// yamux 세션 생성 (클라이언트 모드)
	yamuxConfig := yamux.DefaultConfig()
	yamuxConfig.EnableKeepAlive = true
	yamuxConfig.KeepAliveInterval = 10 * time.Second

	session, err := yamux.Client(conn, yamuxConfig)
	if err != nil {
		conn.Close()
		return fmt.Errorf("세션 생성 실패: %w", err)
	}
	c.session = session

	c.logger.Info("서버 연결됨",
		zap.String("server", c.config.ServerAddr),
		zap.Bool("tls", c.config.TLSEnabled))
	return nil
}

// Authenticate 인증
func (c *Client) Authenticate() error {
	c.mu.RLock()
	session := c.session
	c.mu.RUnlock()

	stream, err := session.Open()
	if err != nil {
		return err
	}
	defer stream.Close()

	// 인증 요청
	authReq := protocol.AuthRequest{Token: c.config.Token}
	payload, _ := json.Marshal(authReq)

	msg := &protocol.Message{
		Type:    protocol.TypeAuth,
		Payload: payload,
	}
	if err := protocol.WriteMessage(stream, msg); err != nil {
		return err
	}

	// 응답 수신
	resp, err := protocol.ReadMessage(stream)
	if err != nil {
		return err
	}

	var authResp protocol.AuthResponse
	if err := json.Unmarshal(resp.Payload, &authResp); err != nil {
		return err
	}

	if !authResp.Success {
		return fmt.Errorf("인증 실패: %s", authResp.Error)
	}

	c.logger.Info("인증 성공")
	return nil
}

// Register 서브도메인 등록
func (c *Client) Register() (*protocol.RegisterResponse, error) {
	c.mu.RLock()
	session := c.session
	c.mu.RUnlock()

	stream, err := session.Open()
	if err != nil {
		return nil, err
	}
	defer stream.Close()

	// 등록 요청
	regReq := protocol.RegisterRequest{
		Subdomain: c.config.Subdomain,
	}
	payload, _ := json.Marshal(regReq)

	msg := &protocol.Message{
		Type:    protocol.TypeRegister,
		Payload: payload,
	}
	if err := protocol.WriteMessage(stream, msg); err != nil {
		return nil, err
	}

	// 응답 수신
	resp, err := protocol.ReadMessage(stream)
	if err != nil {
		return nil, err
	}

	var regResp protocol.RegisterResponse
	if err := json.Unmarshal(resp.Payload, &regResp); err != nil {
		return nil, err
	}

	if !regResp.Success {
		return nil, fmt.Errorf("등록 실패: %s", regResp.Error)
	}

	c.url = regResp.URL
	c.logger.Info("터널 활성화됨", zap.String("url", regResp.URL))
	return &regResp, nil
}

// RegisterTCP TCP 터널 등록
func (c *Client) RegisterTCP() (*protocol.TCPRegisterResponse, error) {
	c.mu.RLock()
	session := c.session
	c.mu.RUnlock()

	stream, err := session.Open()
	if err != nil {
		return nil, err
	}
	defer stream.Close()

	// TCP 등록 요청
	tcpReq := protocol.TCPRegisterRequest{
		LocalAddr:  c.config.LocalAddr,
		RemotePort: c.config.RemotePort,
	}
	payload, _ := json.Marshal(tcpReq)

	msg := &protocol.Message{
		Type:    protocol.TypeTCPRegister,
		Payload: payload,
	}
	if err := protocol.WriteMessage(stream, msg); err != nil {
		return nil, err
	}

	// 응답 수신
	resp, err := protocol.ReadMessage(stream)
	if err != nil {
		return nil, err
	}

	var tcpResp protocol.TCPRegisterResponse
	if err := json.Unmarshal(resp.Payload, &tcpResp); err != nil {
		return nil, err
	}

	if !tcpResp.Success {
		return nil, fmt.Errorf("TCP 등록 실패: %s", tcpResp.Error)
	}

	c.remotePort = tcpResp.RemotePort
	c.url = tcpResp.RemoteAddr
	c.logger.Info("TCP 터널 활성화됨",
		zap.String("addr", tcpResp.RemoteAddr),
		zap.Int("port", tcpResp.RemotePort))
	return &tcpResp, nil
}

// RegisterMultiple 여러 터널 등록
func (c *Client) RegisterMultiple() ([]ActiveTunnel, error) {
	if len(c.config.Tunnels) == 0 {
		return nil, fmt.Errorf("터널 설정 없음")
	}

	var tunnels []ActiveTunnel
	for _, tc := range c.config.Tunnels {
		var tunnel ActiveTunnel
		tunnel.Config = tc

		if tc.Type == protocol.TunnelTypeTCP {
			// TCP 터널 등록
			resp, err := c.registerTCPTunnel(tc)
			if err != nil {
				c.logger.Error("TCP 터널 등록 실패",
					zap.String("local", tc.LocalAddr),
					zap.Error(err))
				continue
			}
			tunnel.RemotePort = resp.RemotePort
			tunnel.RemoteAddr = resp.RemoteAddr
		} else {
			// HTTP 터널 등록
			resp, err := c.registerHTTPTunnel(tc)
			if err != nil {
				c.logger.Error("HTTP 터널 등록 실패",
					zap.String("local", tc.LocalAddr),
					zap.Error(err))
				continue
			}
			tunnel.URL = resp.URL
		}

		tunnels = append(tunnels, tunnel)
	}

	c.mu.Lock()
	c.activeTunnels = tunnels
	c.mu.Unlock()

	return tunnels, nil
}

// registerHTTPTunnel 개별 HTTP 터널 등록
func (c *Client) registerHTTPTunnel(tc TunnelConfig) (*protocol.RegisterResponse, error) {
	c.mu.RLock()
	session := c.session
	c.mu.RUnlock()

	stream, err := session.Open()
	if err != nil {
		return nil, err
	}
	defer stream.Close()

	regReq := protocol.RegisterRequest{
		Subdomain: tc.Subdomain,
	}
	payload, _ := json.Marshal(regReq)

	msg := &protocol.Message{
		Type:    protocol.TypeRegister,
		Payload: payload,
	}
	if err := protocol.WriteMessage(stream, msg); err != nil {
		return nil, err
	}

	resp, err := protocol.ReadMessage(stream)
	if err != nil {
		return nil, err
	}

	var regResp protocol.RegisterResponse
	if err := json.Unmarshal(resp.Payload, &regResp); err != nil {
		return nil, err
	}

	if !regResp.Success {
		return nil, fmt.Errorf("등록 실패: %s", regResp.Error)
	}

	c.logger.Info("HTTP 터널 활성화됨",
		zap.String("local", tc.LocalAddr),
		zap.String("url", regResp.URL))
	return &regResp, nil
}

// registerTCPTunnel 개별 TCP 터널 등록
func (c *Client) registerTCPTunnel(tc TunnelConfig) (*protocol.TCPRegisterResponse, error) {
	c.mu.RLock()
	session := c.session
	c.mu.RUnlock()

	stream, err := session.Open()
	if err != nil {
		return nil, err
	}
	defer stream.Close()

	tcpReq := protocol.TCPRegisterRequest{
		LocalAddr:  tc.LocalAddr,
		RemotePort: tc.RemotePort,
	}
	payload, _ := json.Marshal(tcpReq)

	msg := &protocol.Message{
		Type:    protocol.TypeTCPRegister,
		Payload: payload,
	}
	if err := protocol.WriteMessage(stream, msg); err != nil {
		return nil, err
	}

	resp, err := protocol.ReadMessage(stream)
	if err != nil {
		return nil, err
	}

	var tcpResp protocol.TCPRegisterResponse
	if err := json.Unmarshal(resp.Payload, &tcpResp); err != nil {
		return nil, err
	}

	if !tcpResp.Success {
		return nil, fmt.Errorf("TCP 등록 실패: %s", tcpResp.Error)
	}

	c.logger.Info("TCP 터널 활성화됨",
		zap.String("local", tc.LocalAddr),
		zap.String("addr", tcpResp.RemoteAddr),
		zap.Int("port", tcpResp.RemotePort))
	return &tcpResp, nil
}

// GetActiveTunnels 활성 터널 목록 반환
func (c *Client) GetActiveTunnels() []ActiveTunnel {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.activeTunnels
}

// Run 프록시 루프 실행 (재연결 지원)
func (c *Client) Run() error {
	c.logger.Info("프록시 대기 중...", zap.String("local", c.config.LocalAddr))

	// 핑 고루틴 시작
	ctx, cancel := context.WithCancel(context.Background())
	c.cancelPing = cancel
	go c.pingLoop(ctx)

	reconnectCount := 0

	for {
		err := c.runProxy()

		if c.closed.Load() {
			return nil
		}

		if err != nil {
			c.logger.Warn("프록시 연결 끊김", zap.Error(err))
		}

		if !c.config.ReconnectEnabled {
			return err
		}

		// 재연결 시도
		reconnectCount++
		if c.config.MaxReconnects > 0 && reconnectCount > c.config.MaxReconnects {
			return fmt.Errorf("최대 재연결 횟수 초과 (%d)", c.config.MaxReconnects)
		}

		c.logger.Info("재연결 시도 중...",
			zap.Int("attempt", reconnectCount),
			zap.Duration("delay", c.config.ReconnectDelay))

		time.Sleep(c.config.ReconnectDelay)

		if err := c.reconnect(); err != nil {
			c.logger.Error("재연결 실패", zap.Error(err))
			continue
		}

		c.logger.Info("재연결 성공", zap.String("url", c.url))
		reconnectCount = 0
	}
}

// runProxy 단일 프록시 세션 실행
func (c *Client) runProxy() error {
	c.mu.RLock()
	session := c.session
	c.mu.RUnlock()

	for {
		stream, err := session.Accept()
		if err != nil {
			if c.closed.Load() {
				return nil
			}
			if err == io.EOF || isConnectionClosed(err) {
				return fmt.Errorf("서버 연결 종료")
			}
			return fmt.Errorf("스트림 수락 실패: %w", err)
		}

		// 다중 터널 모드
		if len(c.config.Tunnels) > 0 {
			go c.handleMultiTunnelProxy(stream)
		} else if c.config.TunnelType == protocol.TunnelTypeTCP {
			go c.handleTCPProxy(stream)
		} else {
			go c.handleProxy(stream)
		}
	}
}

// handleMultiTunnelProxy 다중 터널 프록시 처리
func (c *Client) handleMultiTunnelProxy(remote net.Conn) {
	defer remote.Close()

	// HTTP 요청인지 확인하기 위해 첫 바이트 읽기
	buf := make([]byte, 1)
	_, err := remote.Read(buf)
	if err != nil {
		c.logger.Error("데이터 읽기 실패", zap.Error(err))
		return
	}

	// 첫 바이트와 나머지를 합쳐서 처리
	reader := io.MultiReader(bytes.NewReader(buf), remote)

	// HTTP 메서드로 시작하는지 확인
	if isHTTPMethod(buf[0]) {
		// HTTP 요청 처리
		c.handleMultiHTTPProxy(reader, remote)
	} else {
		// TCP 처리 - 기본 로컬 주소 사용
		c.handleMultiTCPProxy(reader, remote)
	}
}

// isHTTPMethod HTTP 메서드 시작 문자인지 확인
func isHTTPMethod(b byte) bool {
	// GET, POST, PUT, DELETE, HEAD, OPTIONS, PATCH, CONNECT, TRACE
	return b == 'G' || b == 'P' || b == 'D' || b == 'H' || b == 'O' || b == 'C' || b == 'T'
}

// handleMultiHTTPProxy 다중 터널 HTTP 프록시
func (c *Client) handleMultiHTTPProxy(reader io.Reader, remote net.Conn) {
	req, err := http.ReadRequest(bufio.NewReader(reader))
	if err != nil {
		c.logger.Error("HTTP 요청 읽기 실패", zap.Error(err))
		return
	}

	// Host에서 서브도메인 추출
	host := req.Host
	subdomain := extractSubdomainFromHost(host)

	// 해당 서브도메인의 터널 찾기
	var targetAddr string
	c.mu.RLock()
	for _, t := range c.activeTunnels {
		if t.Config.Type == protocol.TunnelTypeHTTP {
			// URL에서 서브도메인 추출하여 비교
			if strings.Contains(t.URL, subdomain+".") {
				targetAddr = t.Config.LocalAddr
				break
			}
		}
	}
	c.mu.RUnlock()

	if targetAddr == "" {
		// 기본 로컬 주소 사용
		if len(c.config.Tunnels) > 0 {
			for _, tc := range c.config.Tunnels {
				if tc.Type == protocol.TunnelTypeHTTP {
					targetAddr = tc.LocalAddr
					break
				}
			}
		}
		if targetAddr == "" {
			targetAddr = c.config.LocalAddr
		}
	}

	c.logger.Debug("HTTP 요청 수신",
		zap.String("method", req.Method),
		zap.String("path", req.URL.Path),
		zap.String("target", targetAddr))

	// 로컬 서비스에 연결
	local, err := net.DialTimeout("tcp", targetAddr, 5*time.Second)
	if err != nil {
		c.logger.Error("로컬 연결 실패", zap.Error(err))
		c.sendErrorResponse(remote, http.StatusBadGateway, "Local service unavailable")
		return
	}
	defer local.Close()

	// 요청 전달
	if err := req.Write(local); err != nil {
		c.logger.Error("로컬 요청 전송 실패", zap.Error(err))
		return
	}

	// 응답 읽기 및 전달
	resp, err := http.ReadResponse(bufio.NewReader(local), req)
	if err != nil {
		c.logger.Error("로컬 응답 읽기 실패", zap.Error(err))
		return
	}
	defer resp.Body.Close()

	if err := resp.Write(remote); err != nil {
		c.logger.Error("응답 전송 실패", zap.Error(err))
		return
	}
}

// handleMultiTCPProxy 다중 터널 TCP 프록시
func (c *Client) handleMultiTCPProxy(reader io.Reader, remote net.Conn) {
	// TCP 터널의 첫 번째 로컬 주소 사용
	var targetAddr string
	for _, tc := range c.config.Tunnels {
		if tc.Type == protocol.TunnelTypeTCP {
			targetAddr = tc.LocalAddr
			break
		}
	}
	if targetAddr == "" {
		targetAddr = c.config.LocalAddr
	}

	local, err := net.DialTimeout("tcp", targetAddr, 5*time.Second)
	if err != nil {
		c.logger.Error("로컬 연결 실패", zap.Error(err))
		return
	}
	defer local.Close()

	c.logger.Debug("TCP 프록시 시작", zap.String("local", targetAddr))

	done := make(chan struct{}, 2)

	go func() {
		io.Copy(local, reader)
		done <- struct{}{}
	}()

	go func() {
		io.Copy(remote, local)
		done <- struct{}{}
	}()

	<-done
}

// extractSubdomainFromHost Host에서 서브도메인 추출
func extractSubdomainFromHost(host string) string {
	// host:port에서 port 제거
	if idx := strings.Index(host, ":"); idx != -1 {
		host = host[:idx]
	}

	// 서브도메인 추출 (예: myapp.localhost -> myapp)
	parts := strings.Split(host, ".")
	if len(parts) >= 2 {
		return parts[0]
	}
	return ""
}

// reconnect 재연결
func (c *Client) reconnect() error {
	c.Close()

	if err := c.Connect(); err != nil {
		return err
	}

	if err := c.Authenticate(); err != nil {
		return err
	}

	// 터널 타입에 따라 등록
	if c.config.TunnelType == protocol.TunnelTypeTCP {
		if _, err := c.RegisterTCP(); err != nil {
			return err
		}
	} else {
		if _, err := c.Register(); err != nil {
			return err
		}
	}

	// 핑 재시작
	ctx, cancel := context.WithCancel(context.Background())
	c.cancelPing = cancel
	go c.pingLoop(ctx)

	return nil
}

// pingLoop 주기적 핑 전송
func (c *Client) pingLoop(ctx context.Context) {
	ticker := time.NewTicker(c.config.PingInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := c.ping(); err != nil {
				c.logger.Debug("핑 실패", zap.Error(err))
			}
		}
	}
}

// ping 서버에 핑 전송
func (c *Client) ping() error {
	c.mu.RLock()
	session := c.session
	c.mu.RUnlock()

	if session == nil {
		return fmt.Errorf("세션 없음")
	}

	stream, err := session.OpenStream()
	if err != nil {
		return err
	}
	defer stream.Close()

	stream.SetDeadline(time.Now().Add(c.config.PingTimeout))

	msg := &protocol.Message{
		Type:    protocol.TypePing,
		Payload: []byte(fmt.Sprintf("%d", time.Now().UnixMilli())),
	}
	if err := protocol.WriteMessage(stream, msg); err != nil {
		return err
	}

	resp, err := protocol.ReadMessage(stream)
	if err != nil {
		return err
	}

	if resp.Type != protocol.TypePong {
		return fmt.Errorf("예상치 못한 응답: %d", resp.Type)
	}

	return nil
}

// handleProxy HTTP 프록시 요청 처리
func (c *Client) handleProxy(remote net.Conn) {
	defer remote.Close()

	// HTTP 요청 읽기
	req, err := http.ReadRequest(bufio.NewReader(remote))
	if err != nil {
		c.logger.Error("요청 읽기 실패", zap.Error(err))
		return
	}

	c.logger.Debug("요청 수신",
		zap.String("method", req.Method),
		zap.String("path", req.URL.Path))

	// 로컬 서비스에 연결
	local, err := net.DialTimeout("tcp", c.config.LocalAddr, 5*time.Second)
	if err != nil {
		c.logger.Error("로컬 연결 실패", zap.Error(err))
		c.sendErrorResponse(remote, http.StatusBadGateway, "Local service unavailable")
		return
	}
	defer local.Close()

	// 요청을 로컬 서비스로 전달
	if err := req.Write(local); err != nil {
		c.logger.Error("로컬 요청 전송 실패", zap.Error(err))
		return
	}

	// 로컬 응답 읽기
	resp, err := http.ReadResponse(bufio.NewReader(local), req)
	if err != nil {
		c.logger.Error("로컬 응답 읽기 실패", zap.Error(err))
		return
	}
	defer resp.Body.Close()

	// 응답을 서버로 전달
	if err := resp.Write(remote); err != nil {
		c.logger.Error("응답 전송 실패", zap.Error(err))
		return
	}

	c.logger.Debug("요청 완료",
		zap.String("path", req.URL.Path),
		zap.Int("status", resp.StatusCode))
}

// handleTCPProxy TCP 프록시 요청 처리
func (c *Client) handleTCPProxy(remote net.Conn) {
	defer remote.Close()

	// 로컬 서비스에 연결
	local, err := net.DialTimeout("tcp", c.config.LocalAddr, 5*time.Second)
	if err != nil {
		c.logger.Error("로컬 연결 실패", zap.Error(err))
		return
	}
	defer local.Close()

	c.logger.Debug("TCP 프록시 시작", zap.String("local", c.config.LocalAddr))

	// 양방향 프록시
	done := make(chan struct{}, 2)

	go func() {
		io.Copy(local, remote)
		done <- struct{}{}
	}()

	go func() {
		io.Copy(remote, local)
		done <- struct{}{}
	}()

	<-done
	c.logger.Debug("TCP 프록시 종료")
}

// sendErrorResponse 에러 응답 전송
func (c *Client) sendErrorResponse(w io.Writer, statusCode int, message string) {
	resp := &http.Response{
		StatusCode: statusCode,
		Status:     fmt.Sprintf("%d %s", statusCode, http.StatusText(statusCode)),
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     make(http.Header),
	}
	resp.Header.Set("Content-Type", "text/plain")
	resp.Write(w)
}

// Close 연결 종료
func (c *Client) Close() error {
	c.closed.Store(true)

	if c.cancelPing != nil {
		c.cancelPing()
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.session != nil {
		c.session.Close()
		c.session = nil
	}
	if c.conn != nil {
		c.conn.Close()
		c.conn = nil
	}
	return nil
}

// IsConnected 연결 상태 확인
func (c *Client) IsConnected() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.session != nil && !c.session.IsClosed()
}

// URL 등록된 URL 반환
func (c *Client) URL() string {
	return c.url
}

// isConnectionClosed 연결 종료 에러 확인
func isConnectionClosed(err error) bool {
	if err == nil {
		return false
	}
	errStr := err.Error()
	return errStr == "session shutdown" ||
		errStr == "connection reset by peer" ||
		errStr == "broken pipe" ||
		errStr == "use of closed network connection"
}
