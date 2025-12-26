package tunnel

import (
	"io"
	"net"
	"sync"
)

// Tunnel 터널 인터페이스
type Tunnel interface {
	// Open 터널 연결 열기
	Open() error
	// Close 터널 연결 닫기
	Close() error
	// Forward 데이터 포워딩
	Forward(local, remote io.ReadWriteCloser) error
}

// BasicTunnel 기본 TCP 연결 터널
type BasicTunnel struct {
	ServerAddr string
	LocalAddr  string
	conn       net.Conn
	mu         sync.Mutex
}

// NewBasicTunnel 새 기본 터널 생성
func NewBasicTunnel(serverAddr, localAddr string) *BasicTunnel {
	return &BasicTunnel{
		ServerAddr: serverAddr,
		LocalAddr:  localAddr,
	}
}

// Open 서버에 연결
func (t *BasicTunnel) Open() error {
	conn, err := net.Dial("tcp", t.ServerAddr)
	if err != nil {
		return err
	}
	t.mu.Lock()
	t.conn = conn
	t.mu.Unlock()
	return nil
}

// Close 연결 종료
func (t *BasicTunnel) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.conn != nil {
		return t.conn.Close()
	}
	return nil
}

// Forward 양방향 데이터 포워딩
func (t *BasicTunnel) Forward(local, remote io.ReadWriteCloser) error {
	var wg sync.WaitGroup
	wg.Add(2)

	// remote -> local
	go func() {
		defer wg.Done()
		io.Copy(local, remote)
		local.Close()
	}()

	// local -> remote
	go func() {
		defer wg.Done()
		io.Copy(remote, local)
		remote.Close()
	}()

	wg.Wait()
	return nil
}

// Proxy 로컬 서비스로 프록시
func (t *BasicTunnel) Proxy(remote io.ReadWriteCloser) error {
	local, err := net.Dial("tcp", t.LocalAddr)
	if err != nil {
		return err
	}
	return t.Forward(local, remote)
}
