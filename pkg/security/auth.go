package security

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"
)

// TokenManager 토큰 관리자
type TokenManager struct {
	secret     []byte
	tokens     map[string]*TokenInfo
	mu         sync.RWMutex
	expiration time.Duration
}

// TokenInfo 토큰 정보
type TokenInfo struct {
	Token     string
	Name      string    // 토큰 이름/설명
	CreatedAt time.Time
	ExpiresAt time.Time
	LastUsed  time.Time
	UseCount  int64
}

// NewTokenManager 새 토큰 관리자 생성
func NewTokenManager(secret string, expiration time.Duration) *TokenManager {
	secretBytes := []byte(secret)
	if len(secretBytes) < 32 {
		// 짧은 시크릿은 SHA256으로 확장
		hash := sha256.Sum256(secretBytes)
		secretBytes = hash[:]
	}

	return &TokenManager{
		secret:     secretBytes,
		tokens:     make(map[string]*TokenInfo),
		expiration: expiration,
	}
}

// GenerateToken 새 토큰 생성
func (tm *TokenManager) GenerateToken(name string) (string, error) {
	// 랜덤 바이트 생성
	randomBytes := make([]byte, 32)
	if _, err := rand.Read(randomBytes); err != nil {
		return "", err
	}

	// HMAC 서명
	h := hmac.New(sha256.New, tm.secret)
	h.Write(randomBytes)
	signature := h.Sum(nil)

	// 토큰 형식: base64(random).base64(signature)
	token := base64.URLEncoding.EncodeToString(randomBytes) + "." +
		base64.URLEncoding.EncodeToString(signature[:16])

	now := time.Now()
	info := &TokenInfo{
		Token:     token,
		Name:      name,
		CreatedAt: now,
		ExpiresAt: now.Add(tm.expiration),
		LastUsed:  now,
	}

	tm.mu.Lock()
	tm.tokens[token] = info
	tm.mu.Unlock()

	return token, nil
}

// ValidateToken 토큰 검증
func (tm *TokenManager) ValidateToken(token string) (*TokenInfo, error) {
	tm.mu.RLock()
	info, exists := tm.tokens[token]
	tm.mu.RUnlock()

	if !exists {
		return nil, fmt.Errorf("invalid token")
	}

	// 만료 확인
	if time.Now().After(info.ExpiresAt) {
		tm.RevokeToken(token)
		return nil, fmt.Errorf("token expired")
	}

	// 사용 기록 업데이트
	tm.mu.Lock()
	info.LastUsed = time.Now()
	info.UseCount++
	tm.mu.Unlock()

	return info, nil
}

// RevokeToken 토큰 폐기
func (tm *TokenManager) RevokeToken(token string) {
	tm.mu.Lock()
	delete(tm.tokens, token)
	tm.mu.Unlock()
}

// AddStaticToken 정적 토큰 추가 (설정 파일에서 로드)
func (tm *TokenManager) AddStaticToken(token, name string) {
	tm.mu.Lock()
	tm.tokens[token] = &TokenInfo{
		Token:     token,
		Name:      name,
		CreatedAt: time.Now(),
		ExpiresAt: time.Now().Add(100 * 365 * 24 * time.Hour), // 100년 (실질적으로 무제한)
		LastUsed:  time.Now(),
	}
	tm.mu.Unlock()
}

// ListTokens 토큰 목록 반환
func (tm *TokenManager) ListTokens() []*TokenInfo {
	tm.mu.RLock()
	defer tm.mu.RUnlock()

	tokens := make([]*TokenInfo, 0, len(tm.tokens))
	for _, info := range tm.tokens {
		tokens = append(tokens, info)
	}
	return tokens
}

// SimpleTokenValidator 간단한 토큰 검증기 (정적 토큰 목록)
type SimpleTokenValidator struct {
	tokens map[string]bool
	mu     sync.RWMutex
}

// NewSimpleTokenValidator 새 간단한 토큰 검증기 생성
func NewSimpleTokenValidator(tokens []string) *SimpleTokenValidator {
	v := &SimpleTokenValidator{
		tokens: make(map[string]bool),
	}
	for _, t := range tokens {
		v.tokens[t] = true
	}
	return v
}

// Validate 토큰 검증
func (v *SimpleTokenValidator) Validate(token string) bool {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.tokens[token]
}

// AddToken 토큰 추가
func (v *SimpleTokenValidator) AddToken(token string) {
	v.mu.Lock()
	v.tokens[token] = true
	v.mu.Unlock()
}

// RemoveToken 토큰 제거
func (v *SimpleTokenValidator) RemoveToken(token string) {
	v.mu.Lock()
	delete(v.tokens, token)
	v.mu.Unlock()
}

// GenerateSecureToken 안전한 토큰 생성 (유틸리티 함수)
func GenerateSecureToken(length int) (string, error) {
	bytes := make([]byte, length)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}

// HashToken 토큰 해시 (저장용)
func HashToken(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}

// ParseBearerToken Authorization 헤더에서 Bearer 토큰 추출
func ParseBearerToken(authHeader string) string {
	if strings.HasPrefix(authHeader, "Bearer ") {
		return strings.TrimPrefix(authHeader, "Bearer ")
	}
	return ""
}
