package logging

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"
)

// RequestLog HTTP 요청 로그
type RequestLog struct {
	ID           string            `json:"id"`
	Timestamp    time.Time         `json:"timestamp"`
	Subdomain    string            `json:"subdomain"`
	Method       string            `json:"method"`
	Path         string            `json:"path"`
	Query        string            `json:"query,omitempty"`
	Headers      map[string]string `json:"headers,omitempty"`
	StatusCode   int               `json:"status_code"`
	ResponseTime time.Duration     `json:"response_time"`
	BytesSent    int64             `json:"bytes_sent"`
	RemoteAddr   string            `json:"remote_addr"`
	UserAgent    string            `json:"user_agent,omitempty"`
}

// FormattedTime 포맷된 시간 반환
func (r *RequestLog) FormattedTime() string {
	return r.Timestamp.Format("15:04:05")
}

// FormattedResponseTime 포맷된 응답 시간 반환
func (r *RequestLog) FormattedResponseTime() string {
	if r.ResponseTime < time.Millisecond {
		return fmt.Sprintf("%dμs", r.ResponseTime.Microseconds())
	}
	if r.ResponseTime < time.Second {
		return fmt.Sprintf("%dms", r.ResponseTime.Milliseconds())
	}
	return fmt.Sprintf("%.2fs", r.ResponseTime.Seconds())
}

// RequestLogger 요청 로거
type RequestLogger struct {
	logs     []RequestLog
	maxLogs  int
	mu       sync.RWMutex
	file     *os.File
	filePath string
	counter  int64
}

// NewRequestLogger 새 요청 로거 생성
func NewRequestLogger(maxLogs int) *RequestLogger {
	if maxLogs <= 0 {
		maxLogs = 1000
	}
	return &RequestLogger{
		logs:    make([]RequestLog, 0, maxLogs),
		maxLogs: maxLogs,
	}
}

// SetLogFile 로그 파일 설정
func (l *RequestLogger) SetLogFile(path string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.file != nil {
		l.file.Close()
	}

	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return err
	}

	l.file = file
	l.filePath = path
	return nil
}

// Log 요청 기록
func (l *RequestLogger) Log(log RequestLog) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.counter++
	log.ID = fmt.Sprintf("%d", l.counter)

	// 메모리에 저장 (최대 개수 유지)
	if len(l.logs) >= l.maxLogs {
		l.logs = l.logs[1:]
	}
	l.logs = append(l.logs, log)

	// 파일에 기록
	if l.file != nil {
		data, _ := json.Marshal(log)
		l.file.Write(data)
		l.file.WriteString("\n")
	}
}

// GetLogs 최근 로그 반환
func (l *RequestLogger) GetLogs(limit int) []RequestLog {
	l.mu.RLock()
	defer l.mu.RUnlock()

	if limit <= 0 || limit > len(l.logs) {
		limit = len(l.logs)
	}

	// 최신 로그부터 반환
	result := make([]RequestLog, limit)
	for i := 0; i < limit; i++ {
		result[i] = l.logs[len(l.logs)-1-i]
	}
	return result
}

// GetLogsBySubdomain 서브도메인별 로그 반환
func (l *RequestLogger) GetLogsBySubdomain(subdomain string, limit int) []RequestLog {
	l.mu.RLock()
	defer l.mu.RUnlock()

	var result []RequestLog
	for i := len(l.logs) - 1; i >= 0 && len(result) < limit; i-- {
		if l.logs[i].Subdomain == subdomain {
			result = append(result, l.logs[i])
		}
	}
	return result
}

// GetStats 통계 반환
func (l *RequestLogger) GetStats() LogStats {
	l.mu.RLock()
	defer l.mu.RUnlock()

	stats := LogStats{
		TotalRequests:   len(l.logs),
		StatusCodeCount: make(map[int]int),
		MethodCount:     make(map[string]int),
	}

	var totalTime time.Duration
	for _, log := range l.logs {
		stats.StatusCodeCount[log.StatusCode]++
		stats.MethodCount[log.Method]++
		totalTime += log.ResponseTime
	}

	if len(l.logs) > 0 {
		stats.AvgResponseTime = totalTime / time.Duration(len(l.logs))
	}

	return stats
}

// Clear 로그 초기화
func (l *RequestLogger) Clear() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.logs = make([]RequestLog, 0, l.maxLogs)
}

// Close 로거 종료
func (l *RequestLogger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.file != nil {
		return l.file.Close()
	}
	return nil
}

// LogStats 로그 통계
type LogStats struct {
	TotalRequests   int            `json:"total_requests"`
	AvgResponseTime time.Duration  `json:"avg_response_time"`
	StatusCodeCount map[int]int    `json:"status_code_count"`
	MethodCount     map[string]int `json:"method_count"`
}
