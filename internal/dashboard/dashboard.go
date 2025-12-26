package dashboard

import (
	"embed"
	"encoding/json"
	"html/template"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/kairu/tuno/pkg/logging"
	"go.uber.org/zap"
)

//go:embed templates/*
var templateFS embed.FS

// TunnelInfo 터널 정보
type TunnelInfo struct {
	Type        string    `json:"type"`
	Subdomain   string    `json:"subdomain,omitempty"`
	URL         string    `json:"url"`
	LocalAddr   string    `json:"local_addr,omitempty"`
	RemotePort  int       `json:"remote_port,omitempty"`
	RemoteAddr  string    `json:"remote_addr"`
	ConnectedAt time.Time `json:"connected_at"`
	Duration    string    `json:"duration"`
}

// ServerStats 서버 통계
type ServerStats struct {
	Uptime            string       `json:"uptime"`
	HTTPTunnels       int          `json:"http_tunnels"`
	TCPTunnels        int          `json:"tcp_tunnels"`
	ActiveConnections int64        `json:"active_connections"`
	TotalRequests     int64        `json:"total_requests"`
	Tunnels           []TunnelInfo `json:"tunnels"`
}

// StatsProvider 통계 제공 인터페이스
type StatsProvider interface {
	GetStats() ServerStats
	GetRequestLogs(limit int) []logging.RequestLog
	GetRequestLogStats() *logging.LogStats
}

// Dashboard 웹 대시보드
type Dashboard struct {
	logger        *zap.Logger
	statsProvider StatsProvider
	startTime     time.Time
	mu            sync.RWMutex
	totalRequests int64
}

// New 새 대시보드 생성
func New(logger *zap.Logger, provider StatsProvider) *Dashboard {
	return &Dashboard{
		logger:        logger,
		statsProvider: provider,
		startTime:     time.Now(),
	}
}

// Handler HTTP 핸들러 반환
func (d *Dashboard) Handler() http.Handler {
	mux := http.NewServeMux()

	// 메인 대시보드 페이지
	mux.HandleFunc("/", d.handleIndex)

	// API 엔드포인트
	mux.HandleFunc("/api/stats", d.handleAPIStats)
	mux.HandleFunc("/api/logs", d.handleAPILogs)
	mux.HandleFunc("/api/logs/stats", d.handleAPILogStats)

	return mux
}

// handleIndex 대시보드 메인 페이지
func (d *Dashboard) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" && r.URL.Path != "/dashboard" && r.URL.Path != "/dashboard/" {
		http.NotFound(w, r)
		return
	}

	tmpl, err := template.ParseFS(templateFS, "templates/index.html")
	if err != nil {
		d.logger.Error("템플릿 파싱 실패", zap.Error(err))
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := tmpl.Execute(w, nil); err != nil {
		d.logger.Error("템플릿 렌더링 실패", zap.Error(err))
	}
}

// handleAPIStats 통계 API
func (d *Dashboard) handleAPIStats(w http.ResponseWriter, r *http.Request) {
	stats := d.statsProvider.GetStats()
	stats.Uptime = formatDuration(time.Since(d.startTime))

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(stats)
}

// handleAPILogs 요청 로그 API
func (d *Dashboard) handleAPILogs(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if l := r.URL.Query().Get("limit"); l != "" {
		if parsed, err := strconv.Atoi(l); err == nil && parsed > 0 {
			limit = parsed
		}
	}

	logs := d.statsProvider.GetRequestLogs(limit)

	// 로그를 JSON 형태로 변환
	type logEntry struct {
		ID           string `json:"id"`
		Time         string `json:"time"`
		Subdomain    string `json:"subdomain"`
		Method       string `json:"method"`
		Path         string `json:"path"`
		StatusCode   int    `json:"status_code"`
		ResponseTime string `json:"response_time"`
		RemoteAddr   string `json:"remote_addr"`
	}

	entries := make([]logEntry, 0, len(logs))
	for _, log := range logs {
		entries = append(entries, logEntry{
			ID:           log.ID,
			Time:         log.Timestamp.Format("15:04:05"),
			Subdomain:    log.Subdomain,
			Method:       log.Method,
			Path:         log.Path,
			StatusCode:   log.StatusCode,
			ResponseTime: log.FormattedResponseTime(),
			RemoteAddr:   log.RemoteAddr,
		})
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(entries)
}

// handleAPILogStats 로그 통계 API
func (d *Dashboard) handleAPILogStats(w http.ResponseWriter, r *http.Request) {
	stats := d.statsProvider.GetRequestLogStats()

	w.Header().Set("Content-Type", "application/json")
	if stats == nil {
		json.NewEncoder(w).Encode(map[string]string{"status": "disabled"})
		return
	}
	json.NewEncoder(w).Encode(stats)
}

// IncrementRequests 요청 수 증가
func (d *Dashboard) IncrementRequests() {
	d.mu.Lock()
	d.totalRequests++
	d.mu.Unlock()
}

// GetTotalRequests 총 요청 수 반환
func (d *Dashboard) GetTotalRequests() int64 {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.totalRequests
}

// formatDuration 시간 포맷팅
func formatDuration(d time.Duration) string {
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	minutes := int(d.Minutes()) % 60
	seconds := int(d.Seconds()) % 60

	if days > 0 {
		return formatKoreanDuration(days, hours, minutes, seconds, true)
	}
	if hours > 0 {
		return formatKoreanDuration(0, hours, minutes, seconds, false)
	}
	if minutes > 0 {
		return formatKoreanDuration(0, 0, minutes, seconds, false)
	}
	return formatKoreanDuration(0, 0, 0, seconds, false)
}

func formatKoreanDuration(days, hours, minutes, seconds int, showDays bool) string {
	result := ""
	if showDays && days > 0 {
		result += string(rune('0'+days%10)) + "일 "
		if days >= 10 {
			result = string(rune('0'+days/10)) + result
		}
	}
	if hours > 0 || showDays {
		result += string(rune('0'+hours/10)) + string(rune('0'+hours%10)) + "시간 "
	}
	if minutes > 0 || hours > 0 || showDays {
		result += string(rune('0'+minutes/10)) + string(rune('0'+minutes%10)) + "분 "
	}
	result += string(rune('0'+seconds/10)) + string(rune('0'+seconds%10)) + "초"
	return result
}
