package security

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/crypto/acme/autocert"
)

// TLSConfig TLS 설정
type TLSConfig struct {
	// 수동 인증서 설정
	CertFile string
	KeyFile  string

	// Let's Encrypt 자동 인증서
	AutoCert      bool
	AutoCertEmail string
	AutoCertHosts []string
	AutoCertCache string // 인증서 캐시 디렉토리

	// 자체 서명 인증서 (개발용)
	SelfSigned bool
}

// NewTLSConfig TLS 설정 생성
func NewTLSConfig(cfg TLSConfig) (*tls.Config, error) {
	if cfg.AutoCert {
		return newAutoCertConfig(cfg)
	}

	if cfg.SelfSigned {
		return newSelfSignedConfig(cfg)
	}

	if cfg.CertFile != "" && cfg.KeyFile != "" {
		return newManualCertConfig(cfg)
	}

	return nil, fmt.Errorf("TLS 설정이 지정되지 않음")
}

// newAutoCertConfig Let's Encrypt 자동 인증서 설정
func newAutoCertConfig(cfg TLSConfig) (*tls.Config, error) {
	cacheDir := cfg.AutoCertCache
	if cacheDir == "" {
		cacheDir = filepath.Join(os.TempDir(), "tuno-certs")
	}

	if err := os.MkdirAll(cacheDir, 0700); err != nil {
		return nil, fmt.Errorf("인증서 캐시 디렉토리 생성 실패: %w", err)
	}

	manager := &autocert.Manager{
		Prompt:     autocert.AcceptTOS,
		HostPolicy: autocert.HostWhitelist(cfg.AutoCertHosts...),
		Cache:      autocert.DirCache(cacheDir),
		Email:      cfg.AutoCertEmail,
	}

	return manager.TLSConfig(), nil
}

// newManualCertConfig 수동 인증서 설정
func newManualCertConfig(cfg TLSConfig) (*tls.Config, error) {
	cert, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("인증서 로드 실패: %w", err)
	}

	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	}, nil
}

// newSelfSignedConfig 자체 서명 인증서 설정 (개발용)
func newSelfSignedConfig(cfg TLSConfig) (*tls.Config, error) {
	cert, err := generateSelfSignedCert()
	if err != nil {
		return nil, fmt.Errorf("자체 서명 인증서 생성 실패: %w", err)
	}

	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	}, nil
}

// generateSelfSignedCert 자체 서명 인증서 생성
func generateSelfSignedCert() (tls.Certificate, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}

	serialNumber, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return tls.Certificate{}, err
	}

	template := x509.Certificate{
		SerialNumber: serialNumber,
		Subject: pkix.Name{
			Organization: []string{"tuno"},
			CommonName:   "localhost",
		},
		NotBefore:             time.Now(),
		NotAfter:              time.Now().Add(365 * 24 * time.Hour), // 1년
		KeyUsage:              x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{"localhost", "*.localhost"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
	}

	certDER, err := x509.CreateCertificate(rand.Reader, &template, &template, &priv.PublicKey, priv)
	if err != nil {
		return tls.Certificate{}, err
	}

	privDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return tls.Certificate{}, err
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: privDER})

	return tls.X509KeyPair(certPEM, keyPEM)
}

// ClientTLSConfig 클라이언트 TLS 설정
func ClientTLSConfig(insecure bool) *tls.Config {
	return &tls.Config{
		InsecureSkipVerify: insecure,
		MinVersion:         tls.VersionTLS12,
	}
}
