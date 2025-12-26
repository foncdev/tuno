package protocol

import (
	"encoding/binary"
	"io"
)

// 메시지 타입 정의
const (
	TypeAuth        uint8 = 1  // 인증 요청
	TypeAuthResp    uint8 = 2  // 인증 응답
	TypeRegister    uint8 = 3  // 서브도메인 등록 (HTTP)
	TypeRegisterAck uint8 = 4  // 등록 확인
	TypeProxy       uint8 = 5  // 프록시 요청
	TypeProxyResp   uint8 = 6  // 프록시 응답
	TypePing        uint8 = 7  // 핑
	TypePong        uint8 = 8  // 퐁
	TypeError       uint8 = 9  // 에러
	TypeTCPRegister uint8 = 10 // TCP 터널 등록
	TypeTCPData     uint8 = 11 // TCP 데이터 전송
)

// 터널 타입 정의
const (
	TunnelTypeHTTP = "http"
	TunnelTypeTCP  = "tcp"
)

// Message 기본 메시지 구조
type Message struct {
	Type    uint8
	Length  uint32
	Payload []byte
}

// AuthRequest 인증 요청
type AuthRequest struct {
	Token string `json:"token"`
}

// AuthResponse 인증 응답
type AuthResponse struct {
	Success bool   `json:"success"`
	Error   string `json:"error,omitempty"`
}

// RegisterRequest 서브도메인 등록 요청
type RegisterRequest struct {
	Subdomain string `json:"subdomain"`
	LocalPort int    `json:"local_port"`
}

// RegisterResponse 등록 응답
type RegisterResponse struct {
	Success   bool   `json:"success"`
	URL       string `json:"url,omitempty"`
	Subdomain string `json:"subdomain,omitempty"`
	Error     string `json:"error,omitempty"`
}

// TCPRegisterRequest TCP 터널 등록 요청
type TCPRegisterRequest struct {
	LocalAddr  string `json:"local_addr"`  // 로컬 서비스 주소 (예: localhost:3306)
	RemotePort int    `json:"remote_port"` // 원하는 원격 포트 (0이면 자동 할당)
}

// TCPRegisterResponse TCP 터널 등록 응답
type TCPRegisterResponse struct {
	Success    bool   `json:"success"`
	RemotePort int    `json:"remote_port,omitempty"` // 할당된 원격 포트
	RemoteAddr string `json:"remote_addr,omitempty"` // 접속 주소
	Error      string `json:"error,omitempty"`
}

// WriteMessage 메시지 전송
func WriteMessage(w io.Writer, msg *Message) error {
	// Type (1 byte) + Length (4 bytes) + Payload
	header := make([]byte, 5)
	header[0] = msg.Type
	binary.BigEndian.PutUint32(header[1:], uint32(len(msg.Payload)))

	if _, err := w.Write(header); err != nil {
		return err
	}
	if len(msg.Payload) > 0 {
		if _, err := w.Write(msg.Payload); err != nil {
			return err
		}
	}
	return nil
}

// ReadMessage 메시지 수신
func ReadMessage(r io.Reader) (*Message, error) {
	header := make([]byte, 5)
	if _, err := io.ReadFull(r, header); err != nil {
		return nil, err
	}

	msg := &Message{
		Type:   header[0],
		Length: binary.BigEndian.Uint32(header[1:]),
	}

	if msg.Length > 0 {
		msg.Payload = make([]byte, msg.Length)
		if _, err := io.ReadFull(r, msg.Payload); err != nil {
			return nil, err
		}
	}

	return msg, nil
}
