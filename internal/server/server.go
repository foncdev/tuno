package server

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/kairu/tuno/internal/dashboard"
	"github.com/kairu/tuno/pkg/logging"
	"github.com/kairu/tuno/pkg/protocol"
	"github.com/kairu/tuno/pkg/security"
	"go.uber.org/zap"
)

// Config 서버 설정
type Config struct {
	HTTPPort      int
	HTTPSPort     int
	TunnelPort    int
	DashboardPort int
	Domain        string

	// TLS 설정
	TLSEnabled    bool
	TLSCertFile   string
	TLSKeyFile    string
	TLSAutoCert   bool
	TLSEmail      string
	TLSSelfSigned bool

	// 보안 설정
	AuthTokens       []string // 허용된 토큰 목록
	RateLimitRate    float64  // 초당 요청 수
	RateLimitBurst   int      // 버스트 크기
	MaxConnsPerIP    int      // IP당 최대 연결 수
	ConnectionLimits bool     // 연결 제한 활성화

	// 대시보드 설정
	DashboardEnabled bool

	// 요청 로깅 설정
	RequestLogEnabled bool
	RequestLogFile    string
	RequestLogMax     int

	// 외부 URL 설정 (리버스 프록시 뒤에서 사용)
	ExternalHTTPS bool // 외부에서 HTTPS 사용 여부
	ExternalPort  int  // 외부 포트 (0이면 기본 포트 사용)
}

// DefaultConfig 기본 설정 반환
func DefaultConfig() Config {
	return Config{
		HTTPPort:       8080,
		HTTPSPort:      8443,
		TunnelPort:     4443,
		Domain:         "localhost",
		RateLimitRate:  100,
		RateLimitBurst: 200,
		MaxConnsPerIP:  10,
	}
}

// Server 터널 서버
type Server struct {
	config         Config
	clients        sync.Map // subdomain -> *TunnelClient
	tcpTunnels     sync.Map // port -> *TCPTunnelClient
	logger         *zap.Logger
	tunnelListener net.Listener
	httpServer     *http.Server
	httpsServer    *http.Server
	dashServer     *http.Server
	activeConns    atomic.Int64
	shutdown       atomic.Bool
	wg             sync.WaitGroup
	startTime      time.Time

	// TCP 터널 포트 범위
	tcpPortStart int
	tcpPortEnd   int
	tcpPortNext  int
	tcpPortMu    sync.Mutex

	// 보안
	tokenValidator *security.SimpleTokenValidator
	rateLimiter    *security.RateLimiter
	connLimiter    *security.ConnectionLimiter
	tlsConfig      *tls.Config

	// 대시보드
	dashboard *dashboard.Dashboard

	// 요청 로깅
	requestLogger *logging.RequestLogger
}

// TunnelClient 연결된 클라이언트
type TunnelClient struct {
	Subdomain   string
	Session     *yamux.Session
	LocalPort   int
	ConnectedAt time.Time
	RemoteAddr  string
	Token       string // 사용된 토큰
}

// TCPTunnelClient TCP 터널 클라이언트
type TCPTunnelClient struct {
	Session     *yamux.Session
	LocalAddr   string
	RemotePort  int
	Listener    net.Listener
	ConnectedAt time.Time
	RemoteAddr  string
	closed      atomic.Bool
	wg          sync.WaitGroup
}

// Stats 서버 통계
type Stats struct {
	ActiveClients     int
	ActiveConnections int64
}

// New 새 서버 생성
func New(config Config, logger *zap.Logger) *Server {
	s := &Server{
		config:       config,
		logger:       logger,
		tcpPortStart: 20000,
		tcpPortEnd:   30000,
		tcpPortNext:  20000,
		startTime:    time.Now(),
	}

	// 토큰 검증기 초기화
	if len(config.AuthTokens) > 0 {
		s.tokenValidator = security.NewSimpleTokenValidator(config.AuthTokens)
	}

	// Rate Limiter 초기화
	if config.RateLimitRate > 0 {
		s.rateLimiter = security.NewRateLimiter(config.RateLimitRate, config.RateLimitBurst)
	}

	// 연결 제한기 초기화
	if config.ConnectionLimits && config.MaxConnsPerIP > 0 {
		s.connLimiter = security.NewConnectionLimiter(config.MaxConnsPerIP)
	}

	// 대시보드 초기화
	if config.DashboardEnabled {
		s.dashboard = dashboard.New(logger, s)
	}

	// 요청 로거 초기화
	if config.RequestLogEnabled {
		maxLogs := config.RequestLogMax
		if maxLogs <= 0 {
			maxLogs = 1000
		}
		s.requestLogger = logging.NewRequestLogger(maxLogs)
		if config.RequestLogFile != "" {
			if err := s.requestLogger.SetLogFile(config.RequestLogFile); err != nil {
				logger.Warn("로그 파일 설정 실패", zap.Error(err))
			}
		}
	}

	return s
}

// Start 서버 시작
func (s *Server) Start() error {
	// TLS 설정
	if s.config.TLSEnabled {
		if err := s.setupTLS(); err != nil {
			return fmt.Errorf("TLS 설정 실패: %w", err)
		}
	}

	// 터널 연결 리스너
	go s.listenTunnel()

	// HTTP 리스너
	if s.config.TLSEnabled {
		go s.listenHTTP() // HTTP -> HTTPS 리다이렉트
		return s.listenHTTPS()
	}

	return s.listenHTTP()
}

// StartWithContext 컨텍스트와 함께 서버 시작
func (s *Server) StartWithContext(ctx context.Context) error {
	// TLS 설정
	if s.config.TLSEnabled {
		if err := s.setupTLS(); err != nil {
			return fmt.Errorf("TLS 설정 실패: %w", err)
		}
	}

	// 터널 연결 리스너
	go s.listenTunnel()

	// 대시보드 서버 시작
	if s.config.DashboardEnabled && s.dashboard != nil {
		go s.listenDashboard()
	}

	// 컨텍스트 취소 모니터링
	go func() {
		<-ctx.Done()
		s.Shutdown()
	}()

	// HTTP 리스너
	if s.config.TLSEnabled {
		go s.listenHTTP() // HTTP -> HTTPS 리다이렉트
		return s.listenHTTPS()
	}

	return s.listenHTTP()
}

// listenDashboard 대시보드 서버 시작
func (s *Server) listenDashboard() error {
	addr := fmt.Sprintf(":%d", s.config.DashboardPort)

	s.dashServer = &http.Server{
		Addr:         addr,
		Handler:      s.dashboard.Handler(),
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
	}

	s.logger.Info("대시보드 서버 시작", zap.String("addr", addr))
	err := s.dashServer.ListenAndServe()
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

// setupTLS TLS 설정
func (s *Server) setupTLS() error {
	tlsCfg := security.TLSConfig{
		CertFile:      s.config.TLSCertFile,
		KeyFile:       s.config.TLSKeyFile,
		AutoCert:      s.config.TLSAutoCert,
		AutoCertEmail: s.config.TLSEmail,
		AutoCertHosts: []string{s.config.Domain, "*." + s.config.Domain},
		SelfSigned:    s.config.TLSSelfSigned,
	}

	config, err := security.NewTLSConfig(tlsCfg)
	if err != nil {
		return err
	}
	s.tlsConfig = config

	s.logger.Info("TLS 활성화됨",
		zap.Bool("autocert", s.config.TLSAutoCert),
		zap.Bool("selfsigned", s.config.TLSSelfSigned))

	return nil
}

// listenTunnel 터널 연결 수신
func (s *Server) listenTunnel() error {
	addr := fmt.Sprintf(":%d", s.config.TunnelPort)

	var listener net.Listener
	var err error

	if s.tlsConfig != nil {
		listener, err = tls.Listen("tcp", addr, s.tlsConfig)
		s.logger.Info("터널 리스너 시작 (TLS)", zap.String("addr", addr))
	} else {
		listener, err = net.Listen("tcp", addr)
		s.logger.Info("터널 리스너 시작", zap.String("addr", addr))
	}

	if err != nil {
		return err
	}
	s.tunnelListener = listener
	defer listener.Close()

	for {
		conn, err := listener.Accept()
		if err != nil {
			if s.shutdown.Load() {
				return nil
			}
			s.logger.Error("연결 수락 실패", zap.Error(err))
			continue
		}

		// 연결 제한 확인
		ip := getConnIP(conn)
		if s.connLimiter != nil && !s.connLimiter.Acquire(ip) {
			s.logger.Warn("연결 제한 초과", zap.String("ip", ip))
			conn.Close()
			continue
		}

		s.wg.Add(1)
		s.activeConns.Add(1)
		go func() {
			defer s.wg.Done()
			defer s.activeConns.Add(-1)
			if s.connLimiter != nil {
				defer s.connLimiter.Release(ip)
			}
			s.handleTunnelConn(conn)
		}()
	}
}

// getConnIP 연결에서 IP 추출
func getConnIP(conn net.Conn) string {
	addr := conn.RemoteAddr().String()
	ip, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return ip
}

// handleTunnelConn 터널 연결 처리
func (s *Server) handleTunnelConn(conn net.Conn) {
	remoteAddr := conn.RemoteAddr().String()
	s.logger.Info("새 터널 연결", zap.String("remote", remoteAddr))

	// yamux 세션 생성 (서버 모드)
	yamuxConfig := yamux.DefaultConfig()
	yamuxConfig.EnableKeepAlive = true
	yamuxConfig.KeepAliveInterval = 10 * time.Second

	session, err := yamux.Server(conn, yamuxConfig)
	if err != nil {
		s.logger.Error("세션 생성 실패", zap.Error(err))
		conn.Close()
		return
	}

	var subdomain string
	var authenticated bool
	defer func() {
		if subdomain != "" {
			s.UnregisterClient(subdomain)
		}
		session.Close()
		s.logger.Info("터널 연결 종료", zap.String("remote", remoteAddr))
	}()

	// 컨트롤 스트림 대기
	for {
		if s.shutdown.Load() {
			return
		}

		stream, err := session.Accept()
		if err != nil {
			if err != io.EOF && !s.shutdown.Load() {
				s.logger.Debug("스트림 수락 종료", zap.Error(err))
			}
			return
		}

		// 메시지 읽기
		msg, err := protocol.ReadMessage(stream)
		if err != nil {
			stream.Close()
			continue
		}

		switch msg.Type {
		case protocol.TypeAuth:
			if s.handleAuth(stream, msg) {
				authenticated = true
			}
		case protocol.TypeRegister:
			if !authenticated && s.tokenValidator != nil {
				// 인증 필요
				s.sendError(stream, "authentication required")
				stream.Close()
				continue
			}
			sub, err := s.handleRegister(stream, msg, session, remoteAddr)
			if err == nil {
				subdomain = sub
			}
		case protocol.TypeTCPRegister:
			if !authenticated && s.tokenValidator != nil {
				s.sendError(stream, "authentication required")
				stream.Close()
				continue
			}
			s.handleTCPRegister(stream, msg, session, remoteAddr)
		case protocol.TypePing:
			s.handlePing(stream, msg)
		default:
			stream.Close()
		}
	}
}

// handlePing 핑 처리
func (s *Server) handlePing(stream net.Conn, msg *protocol.Message) {
	defer stream.Close()

	pongMsg := &protocol.Message{
		Type:    protocol.TypePong,
		Payload: msg.Payload,
	}
	protocol.WriteMessage(stream, pongMsg)
}

// handleAuth 인증 처리
func (s *Server) handleAuth(stream net.Conn, msg *protocol.Message) bool {
	defer stream.Close()

	var req protocol.AuthRequest
	json.Unmarshal(msg.Payload, &req)

	resp := protocol.AuthResponse{Success: true}

	// 토큰 검증
	if s.tokenValidator != nil {
		if !s.tokenValidator.Validate(req.Token) {
			resp.Success = false
			resp.Error = "invalid token"
		}
	} else if req.Token == "" {
		resp.Success = false
		resp.Error = "token required"
	}

	payload, _ := json.Marshal(resp)
	protocol.WriteMessage(stream, &protocol.Message{
		Type:    protocol.TypeAuthResp,
		Payload: payload,
	})

	if resp.Success {
		s.logger.Debug("인증 성공")
	} else {
		s.logger.Warn("인증 실패", zap.String("error", resp.Error))
	}

	return resp.Success
}

// sendError 에러 메시지 전송
func (s *Server) sendError(stream net.Conn, message string) {
	resp := protocol.AuthResponse{
		Success: false,
		Error:   message,
	}
	payload, _ := json.Marshal(resp)
	protocol.WriteMessage(stream, &protocol.Message{
		Type:    protocol.TypeError,
		Payload: payload,
	})
}

// handleRegister 서브도메인 등록 처리
func (s *Server) handleRegister(stream net.Conn, msg *protocol.Message, session *yamux.Session, remoteAddr string) (string, error) {
	defer stream.Close()

	var req protocol.RegisterRequest
	json.Unmarshal(msg.Payload, &req)

	subdomain := req.Subdomain
	if subdomain == "" {
		subdomain = s.generateSubdomain()
	}

	// 서브도메인 유효성 검사
	if !isValidSubdomain(subdomain) {
		resp := protocol.RegisterResponse{
			Success: false,
			Error:   "invalid subdomain format",
		}
		payload, _ := json.Marshal(resp)
		protocol.WriteMessage(stream, &protocol.Message{
			Type:    protocol.TypeRegisterAck,
			Payload: payload,
		})
		return "", fmt.Errorf("invalid subdomain")
	}

	client := &TunnelClient{
		Subdomain:   subdomain,
		Session:     session,
		LocalPort:   req.LocalPort,
		ConnectedAt: time.Now(),
		RemoteAddr:  remoteAddr,
	}

	// 등록 시도
	if _, loaded := s.clients.LoadOrStore(subdomain, client); loaded {
		resp := protocol.RegisterResponse{
			Success: false,
			Error:   "subdomain already in use",
		}
		payload, _ := json.Marshal(resp)
		protocol.WriteMessage(stream, &protocol.Message{
			Type:    protocol.TypeRegisterAck,
			Payload: payload,
		})
		return "", fmt.Errorf("subdomain in use")
	}

	// URL 생성
	var url string
	useHTTPS := s.config.TLSEnabled || s.config.ExternalHTTPS
	externalPort := s.config.ExternalPort

	if useHTTPS {
		if externalPort == 0 || externalPort == 443 {
			url = fmt.Sprintf("https://%s.%s", subdomain, s.config.Domain)
		} else {
			url = fmt.Sprintf("https://%s.%s:%d", subdomain, s.config.Domain, externalPort)
		}
	} else {
		if externalPort == 0 {
			externalPort = s.config.HTTPPort
		}
		if externalPort == 80 {
			url = fmt.Sprintf("http://%s.%s", subdomain, s.config.Domain)
		} else {
			url = fmt.Sprintf("http://%s.%s:%d", subdomain, s.config.Domain, externalPort)
		}
	}

	resp := protocol.RegisterResponse{
		Success:   true,
		URL:       url,
		Subdomain: subdomain,
	}
	payload, _ := json.Marshal(resp)
	protocol.WriteMessage(stream, &protocol.Message{
		Type:    protocol.TypeRegisterAck,
		Payload: payload,
	})

	s.logger.Info("클라이언트 등록",
		zap.String("subdomain", subdomain),
		zap.String("url", url),
		zap.String("remote", remoteAddr))
	return subdomain, nil
}

// handleTCPRegister TCP 터널 등록 처리
func (s *Server) handleTCPRegister(stream net.Conn, msg *protocol.Message, session *yamux.Session, remoteAddr string) {
	defer stream.Close()

	var req protocol.TCPRegisterRequest
	json.Unmarshal(msg.Payload, &req)

	// 포트 할당
	port, err := s.allocateTCPPort(req.RemotePort)
	if err != nil {
		resp := protocol.TCPRegisterResponse{
			Success: false,
			Error:   err.Error(),
		}
		payload, _ := json.Marshal(resp)
		protocol.WriteMessage(stream, &protocol.Message{
			Type:    protocol.TypeRegisterAck,
			Payload: payload,
		})
		return
	}

	// TCP 리스너 시작
	addr := fmt.Sprintf(":%d", port)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		resp := protocol.TCPRegisterResponse{
			Success: false,
			Error:   fmt.Sprintf("포트 리슨 실패: %v", err),
		}
		payload, _ := json.Marshal(resp)
		protocol.WriteMessage(stream, &protocol.Message{
			Type:    protocol.TypeRegisterAck,
			Payload: payload,
		})
		return
	}

	// TCP 터널 클라이언트 생성
	tcpClient := &TCPTunnelClient{
		Session:     session,
		LocalAddr:   req.LocalAddr,
		RemotePort:  port,
		Listener:    listener,
		ConnectedAt: time.Now(),
		RemoteAddr:  remoteAddr,
	}

	s.tcpTunnels.Store(port, tcpClient)

	// 성공 응답
	remoteConnAddr := fmt.Sprintf("%s:%d", s.config.Domain, port)
	resp := protocol.TCPRegisterResponse{
		Success:    true,
		RemotePort: port,
		RemoteAddr: remoteConnAddr,
	}
	payload, _ := json.Marshal(resp)
	protocol.WriteMessage(stream, &protocol.Message{
		Type:    protocol.TypeRegisterAck,
		Payload: payload,
	})

	s.logger.Info("TCP 터널 등록",
		zap.Int("port", port),
		zap.String("local", req.LocalAddr),
		zap.String("remote", remoteAddr))

	// TCP 연결 처리 고루틴
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer listener.Close()
		defer s.tcpTunnels.Delete(port)

		s.handleTCPTunnel(tcpClient)
		s.logger.Info("TCP 터널 종료", zap.Int("port", port))
	}()
}

// allocateTCPPort TCP 포트 할당
func (s *Server) allocateTCPPort(requested int) (int, error) {
	s.tcpPortMu.Lock()
	defer s.tcpPortMu.Unlock()

	// 요청한 포트가 있으면 사용 가능한지 확인
	if requested > 0 {
		if _, exists := s.tcpTunnels.Load(requested); exists {
			return 0, fmt.Errorf("포트 %d 이미 사용 중", requested)
		}
		// 포트 사용 가능 확인
		listener, err := net.Listen("tcp", fmt.Sprintf(":%d", requested))
		if err != nil {
			return 0, fmt.Errorf("포트 %d 사용 불가: %v", requested, err)
		}
		listener.Close()
		return requested, nil
	}

	// 자동 할당
	for i := 0; i < s.tcpPortEnd-s.tcpPortStart; i++ {
		port := s.tcpPortNext
		s.tcpPortNext++
		if s.tcpPortNext >= s.tcpPortEnd {
			s.tcpPortNext = s.tcpPortStart
		}

		if _, exists := s.tcpTunnels.Load(port); exists {
			continue
		}

		// 포트 사용 가능 확인
		listener, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
		if err != nil {
			continue
		}
		listener.Close()
		return port, nil
	}

	return 0, fmt.Errorf("사용 가능한 포트 없음")
}

// handleTCPTunnel TCP 터널 연결 처리
func (s *Server) handleTCPTunnel(client *TCPTunnelClient) {
	for {
		if s.shutdown.Load() || client.closed.Load() {
			return
		}

		conn, err := client.Listener.Accept()
		if err != nil {
			if !s.shutdown.Load() && !client.closed.Load() {
				s.logger.Debug("TCP 연결 수락 실패", zap.Error(err))
			}
			return
		}

		client.wg.Add(1)
		go func() {
			defer client.wg.Done()
			s.proxyTCPConnection(client, conn)
		}()
	}
}

// proxyTCPConnection TCP 연결 프록시
func (s *Server) proxyTCPConnection(client *TCPTunnelClient, clientConn net.Conn) {
	defer clientConn.Close()

	// 세션 상태 확인
	if client.Session.IsClosed() {
		s.logger.Debug("TCP 터널 세션 종료됨")
		return
	}

	// 클라이언트로 새 스트림 열기
	stream, err := client.Session.Open()
	if err != nil {
		s.logger.Error("TCP 스트림 열기 실패", zap.Error(err))
		return
	}
	defer stream.Close()

	s.logger.Debug("TCP 연결 프록시 시작",
		zap.String("client", clientConn.RemoteAddr().String()),
		zap.Int("port", client.RemotePort))

	// 양방향 프록시
	done := make(chan struct{}, 2)

	go func() {
		io.Copy(stream, clientConn)
		done <- struct{}{}
	}()

	go func() {
		io.Copy(clientConn, stream)
		done <- struct{}{}
	}()

	<-done
	s.logger.Debug("TCP 연결 종료",
		zap.String("client", clientConn.RemoteAddr().String()))
}

// closeTCPTunnel TCP 터널 종료
func (s *Server) closeTCPTunnel(port int) {
	if clientI, ok := s.tcpTunnels.Load(port); ok {
		client := clientI.(*TCPTunnelClient)
		client.closed.Store(true)
		client.Listener.Close()
		client.wg.Wait()
		s.tcpTunnels.Delete(port)
	}
}

// isValidSubdomain 서브도메인 유효성 검사
func isValidSubdomain(s string) bool {
	if len(s) < 1 || len(s) > 63 {
		return false
	}
	for _, c := range s {
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
			return false
		}
	}
	return s[0] != '-' && s[len(s)-1] != '-'
}

// generateSubdomain 랜덤 서브도메인 생성
func (s *Server) generateSubdomain() string {
	const chars = "abcdefghijklmnopqrstuvwxyz0123456789"
	r := rand.New(rand.NewSource(time.Now().UnixNano()))
	b := make([]byte, 8)
	for i := range b {
		b[i] = chars[r.Intn(len(chars))]
	}
	return string(b)
}

// listenHTTP HTTP 요청 수신
func (s *Server) listenHTTP() error {
	addr := fmt.Sprintf(":%d", s.config.HTTPPort)

	var handler http.Handler = http.HandlerFunc(s.handleHTTP)

	// HTTPS 리다이렉트 (TLS 활성화 시)
	if s.config.TLSEnabled {
		handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			target := fmt.Sprintf("https://%s", r.Host)
			if s.config.HTTPSPort != 443 {
				host := strings.Split(r.Host, ":")[0]
				target = fmt.Sprintf("https://%s:%d", host, s.config.HTTPSPort)
			}
			target += r.URL.RequestURI()
			http.Redirect(w, r, target, http.StatusMovedPermanently)
		})
	}

	// Rate Limiter 적용
	if s.rateLimiter != nil {
		handler = s.rateLimiter.Middleware(handler)
	}

	s.httpServer = &http.Server{
		Addr:         addr,
		Handler:      handler,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	s.logger.Info("HTTP 리스너 시작", zap.String("addr", addr))
	err := s.httpServer.ListenAndServe()
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

// listenHTTPS HTTPS 요청 수신
func (s *Server) listenHTTPS() error {
	addr := fmt.Sprintf(":%d", s.config.HTTPSPort)

	var handler http.Handler = http.HandlerFunc(s.handleHTTP)

	// Rate Limiter 적용
	if s.rateLimiter != nil {
		handler = s.rateLimiter.Middleware(handler)
	}

	s.httpsServer = &http.Server{
		Addr:         addr,
		Handler:      handler,
		TLSConfig:    s.tlsConfig,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	s.logger.Info("HTTPS 리스너 시작", zap.String("addr", addr))
	err := s.httpsServer.ListenAndServeTLS("", "")
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

// handleHTTP HTTP 요청 라우팅
func (s *Server) handleHTTP(w http.ResponseWriter, r *http.Request) {
	// Host에서 서브도메인 추출
	host := r.Host
	subdomain := s.extractSubdomain(host)

	if subdomain == "" {
		http.Error(w, "tuno: Invalid subdomain", http.StatusBadRequest)
		return
	}

	// 클라이언트 찾기
	clientI, ok := s.clients.Load(subdomain)
	if !ok {
		http.Error(w, "tuno: Tunnel not found", http.StatusNotFound)
		return
	}

	client := clientI.(*TunnelClient)
	s.logger.Debug("요청 라우팅",
		zap.String("subdomain", subdomain),
		zap.String("method", r.Method),
		zap.String("path", r.URL.Path))

	// 클라이언트로 프록시
	if err := s.proxyRequest(client, w, r); err != nil {
		s.logger.Error("프록시 실패",
			zap.String("subdomain", subdomain),
			zap.Error(err))
		http.Error(w, "tuno: Proxy error", http.StatusBadGateway)
	}
}

// proxyRequest 클라이언트로 HTTP 요청 프록시
func (s *Server) proxyRequest(client *TunnelClient, w http.ResponseWriter, r *http.Request) error {
	startTime := time.Now()

	// 세션 상태 확인
	if client.Session.IsClosed() {
		return fmt.Errorf("클라이언트 세션 닫힘")
	}

	// 클라이언트로 새 스트림 열기
	stream, err := client.Session.Open()
	if err != nil {
		return fmt.Errorf("스트림 열기 실패: %w", err)
	}
	defer stream.Close()

	// 타임아웃 설정
	stream.SetDeadline(time.Now().Add(30 * time.Second))

	// HTTP 요청 전송
	if err := r.Write(stream); err != nil {
		return fmt.Errorf("요청 전송 실패: %w", err)
	}

	// HTTP 응답 읽기
	resp, err := http.ReadResponse(bufio.NewReader(stream), r)
	if err != nil {
		return fmt.Errorf("응답 읽기 실패: %w", err)
	}
	defer resp.Body.Close()

	// 응답 헤더 복사
	for k, vv := range resp.Header {
		for _, v := range vv {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)

	// 응답 바디 복사
	bytesSent, _ := io.Copy(w, resp.Body)

	// 요청 로깅
	if s.requestLogger != nil {
		headers := make(map[string]string)
		for k, v := range r.Header {
			if len(v) > 0 {
				headers[k] = v[0]
			}
		}

		s.requestLogger.Log(logging.RequestLog{
			Timestamp:    time.Now(),
			Subdomain:    client.Subdomain,
			Method:       r.Method,
			Path:         r.URL.Path,
			Query:        r.URL.RawQuery,
			Headers:      headers,
			StatusCode:   resp.StatusCode,
			ResponseTime: time.Since(startTime),
			BytesSent:    bytesSent,
			RemoteAddr:   r.RemoteAddr,
			UserAgent:    r.UserAgent(),
		})
	}

	return nil
}

// extractSubdomain Host에서 서브도메인 추출
func (s *Server) extractSubdomain(host string) string {
	// host:port에서 port 제거
	if idx := strings.Index(host, ":"); idx != -1 {
		host = host[:idx]
	}

	// subdomain.domain.com -> subdomain
	suffix := "." + s.config.Domain
	if strings.HasSuffix(host, suffix) {
		return strings.TrimSuffix(host, suffix)
	}

	// 로컬 테스트: subdomain.localhost -> subdomain
	if strings.HasSuffix(host, ".localhost") {
		return strings.TrimSuffix(host, ".localhost")
	}

	return ""
}

// UnregisterClient 클라이언트 등록 해제
func (s *Server) UnregisterClient(subdomain string) {
	s.clients.Delete(subdomain)
	s.logger.Info("클라이언트 등록 해제", zap.String("subdomain", subdomain))
}

// Shutdown 서버 종료
func (s *Server) Shutdown() error {
	s.logger.Info("서버 종료 시작...")
	s.shutdown.Store(true)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// HTTP 서버 종료
	if s.httpServer != nil {
		s.httpServer.Shutdown(ctx)
	}
	if s.httpsServer != nil {
		s.httpsServer.Shutdown(ctx)
	}
	if s.dashServer != nil {
		s.dashServer.Shutdown(ctx)
	}

	// 터널 리스너 종료
	if s.tunnelListener != nil {
		s.tunnelListener.Close()
	}

	// 모든 클라이언트 연결 종료
	s.clients.Range(func(key, value interface{}) bool {
		if client, ok := value.(*TunnelClient); ok {
			client.Session.Close()
		}
		s.clients.Delete(key)
		return true
	})

	// 모든 TCP 터널 종료
	s.tcpTunnels.Range(func(key, value interface{}) bool {
		if client, ok := value.(*TCPTunnelClient); ok {
			client.closed.Store(true)
			client.Listener.Close()
		}
		s.tcpTunnels.Delete(key)
		return true
	})

	// 모든 고루틴 대기
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		s.logger.Info("서버 종료 완료")
	case <-time.After(15 * time.Second):
		s.logger.Warn("서버 종료 타임아웃")
	}

	// 요청 로거 종료
	if s.requestLogger != nil {
		s.requestLogger.Close()
	}

	return nil
}

// GetRequestLogs 요청 로그 반환
func (s *Server) GetRequestLogs(limit int) []logging.RequestLog {
	if s.requestLogger == nil {
		return nil
	}
	return s.requestLogger.GetLogs(limit)
}

// GetRequestLogStats 요청 로그 통계 반환
func (s *Server) GetRequestLogStats() *logging.LogStats {
	if s.requestLogger == nil {
		return nil
	}
	stats := s.requestLogger.GetStats()
	return &stats
}

// Stats 서버 통계 반환
func (s *Server) Stats() Stats {
	clientCount := 0
	s.clients.Range(func(key, value interface{}) bool {
		clientCount++
		return true
	})

	return Stats{
		ActiveClients:     clientCount,
		ActiveConnections: s.activeConns.Load(),
	}
}

// GetStats 대시보드용 상세 통계 반환
func (s *Server) GetStats() dashboard.ServerStats {
	var tunnels []dashboard.TunnelInfo

	// HTTP 터널 수집
	httpCount := 0
	s.clients.Range(func(key, value interface{}) bool {
		httpCount++
		if client, ok := value.(*TunnelClient); ok {
			var url string
			useHTTPS := s.config.TLSEnabled || s.config.ExternalHTTPS
			externalPort := s.config.ExternalPort

			if useHTTPS {
				if externalPort == 0 || externalPort == 443 {
					url = fmt.Sprintf("https://%s.%s", client.Subdomain, s.config.Domain)
				} else {
					url = fmt.Sprintf("https://%s.%s:%d", client.Subdomain, s.config.Domain, externalPort)
				}
			} else {
				if externalPort == 0 {
					externalPort = s.config.HTTPPort
				}
				if externalPort == 80 {
					url = fmt.Sprintf("http://%s.%s", client.Subdomain, s.config.Domain)
				} else {
					url = fmt.Sprintf("http://%s.%s:%d", client.Subdomain, s.config.Domain, externalPort)
				}
			}

			tunnels = append(tunnels, dashboard.TunnelInfo{
				Type:        "http",
				Subdomain:   client.Subdomain,
				URL:         url,
				RemoteAddr:  client.RemoteAddr,
				ConnectedAt: client.ConnectedAt,
				Duration:    formatDuration(time.Since(client.ConnectedAt)),
			})
		}
		return true
	})

	// TCP 터널 수집
	tcpCount := 0
	s.tcpTunnels.Range(func(key, value interface{}) bool {
		tcpCount++
		if client, ok := value.(*TCPTunnelClient); ok {
			tunnels = append(tunnels, dashboard.TunnelInfo{
				Type:        "tcp",
				LocalAddr:   client.LocalAddr,
				RemotePort:  client.RemotePort,
				RemoteAddr:  fmt.Sprintf("%s:%d", s.config.Domain, client.RemotePort),
				ConnectedAt: client.ConnectedAt,
				Duration:    formatDuration(time.Since(client.ConnectedAt)),
			})
		}
		return true
	})

	return dashboard.ServerStats{
		HTTPTunnels:       httpCount,
		TCPTunnels:        tcpCount,
		ActiveConnections: s.activeConns.Load(),
		Tunnels:           tunnels,
	}
}

// formatDuration 시간 포맷팅
func formatDuration(d time.Duration) string {
	hours := int(d.Hours())
	minutes := int(d.Minutes()) % 60
	seconds := int(d.Seconds()) % 60

	if hours > 0 {
		return fmt.Sprintf("%d시간 %d분", hours, minutes)
	}
	if minutes > 0 {
		return fmt.Sprintf("%d분 %d초", minutes, seconds)
	}
	return fmt.Sprintf("%d초", seconds)
}

// ListClients 연결된 클라이언트 목록 반환
func (s *Server) ListClients() []*TunnelClient {
	var clients []*TunnelClient
	s.clients.Range(func(key, value interface{}) bool {
		if client, ok := value.(*TunnelClient); ok {
			clients = append(clients, client)
		}
		return true
	})
	return clients
}
