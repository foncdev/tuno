package tunnel

import (
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"
)

// TCPTunnel TCP 터널
type TCPTunnel struct {
	LocalAddr    string
	RemotePort   int
	listener     net.Listener
	logger       *zap.Logger
	activeConns  atomic.Int64
	closed       atomic.Bool
	streamOpener StreamOpener
	wg           sync.WaitGroup
}

// StreamOpener 스트림을 여는 함수 타입
type StreamOpener func() (net.Conn, error)

// NewTCPTunnel 새 TCP 터널 생성
func NewTCPTunnel(localAddr string, remotePort int, opener StreamOpener, logger *zap.Logger) *TCPTunnel {
	return &TCPTunnel{
		LocalAddr:    localAddr,
		RemotePort:   remotePort,
		streamOpener: opener,
		logger:       logger,
	}
}

// Start 터널 시작 (서버 측에서 호출)
func (t *TCPTunnel) Start(listener net.Listener) error {
	t.listener = listener
	t.logger.Info("TCP 터널 시작",
		zap.Int("port", t.RemotePort),
		zap.String("local", t.LocalAddr))

	for {
		conn, err := listener.Accept()
		if err != nil {
			if t.closed.Load() {
				return nil
			}
			t.logger.Error("연결 수락 실패", zap.Error(err))
			continue
		}

		t.wg.Add(1)
		t.activeConns.Add(1)
		go func() {
			defer t.wg.Done()
			defer t.activeConns.Add(-1)
			t.handleConnection(conn)
		}()
	}
}

// handleConnection 연결 처리
func (t *TCPTunnel) handleConnection(clientConn net.Conn) {
	defer clientConn.Close()

	// 터널 스트림 열기
	stream, err := t.streamOpener()
	if err != nil {
		t.logger.Error("스트림 열기 실패", zap.Error(err))
		return
	}
	defer stream.Close()

	t.logger.Debug("TCP 연결 프록시 시작",
		zap.String("remote", clientConn.RemoteAddr().String()))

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
	t.logger.Debug("TCP 연결 종료",
		zap.String("remote", clientConn.RemoteAddr().String()))
}

// Close 터널 종료
func (t *TCPTunnel) Close() error {
	t.closed.Store(true)
	if t.listener != nil {
		t.listener.Close()
	}

	// 모든 연결 종료 대기
	done := make(chan struct{})
	go func() {
		t.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.logger.Warn("TCP 터널 종료 타임아웃")
	}

	return nil
}

// ActiveConnections 활성 연결 수 반환
func (t *TCPTunnel) ActiveConnections() int64 {
	return t.activeConns.Load()
}

// TCPProxy 클라이언트 측 TCP 프록시
type TCPProxy struct {
	LocalAddr string
	logger    *zap.Logger
}

// NewTCPProxy 새 TCP 프록시 생성
func NewTCPProxy(localAddr string, logger *zap.Logger) *TCPProxy {
	return &TCPProxy{
		LocalAddr: localAddr,
		logger:    logger,
	}
}

// Handle 스트림에서 로컬로 프록시
func (p *TCPProxy) Handle(stream net.Conn) error {
	defer stream.Close()

	// 로컬 서비스에 연결
	local, err := net.DialTimeout("tcp", p.LocalAddr, 5*time.Second)
	if err != nil {
		return fmt.Errorf("로컬 연결 실패: %w", err)
	}
	defer local.Close()

	p.logger.Debug("TCP 프록시 시작", zap.String("local", p.LocalAddr))

	// 양방향 프록시
	done := make(chan struct{}, 2)

	go func() {
		io.Copy(local, stream)
		done <- struct{}{}
	}()

	go func() {
		io.Copy(stream, local)
		done <- struct{}{}
	}()

	<-done
	return nil
}
