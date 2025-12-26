package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/kairu/tuno/internal/server"
	"github.com/spf13/cobra"
	"go.uber.org/zap"
)

var (
	httpPort          int
	httpsPort         int
	tunnelPort        int
	dashboardPort     int
	dashboardEnabled  bool
	domain            string
	debug             bool
	tlsEnabled        bool
	tlsCert           string
	tlsKey            string
	tlsAutoCert       bool
	tlsEmail          string
	tlsSelfSigned     bool
	authTokens        string
	rateLimit         float64
	rateBurst         int
	maxConnsPerIP     int
	requestLogEnabled bool
	requestLogFile    string
	requestLogMax     int
	externalHTTPS     bool
	externalPort      int
)

func main() {
	rootCmd := &cobra.Command{
		Use:   "tunod",
		Short: "tunod - tuno 터널링 서버",
		Long: `tunod는 tuno 클라이언트의 연결을 수락하고
외부 HTTP 요청을 해당 클라이언트로 라우팅하는 서버입니다.

사용 예시:
  tunod                                    # 기본 설정으로 시작
  tunod -p 8080 -t 4443 -d example.com    # 커스텀 설정
  tunod --tls --tls-self-signed           # 자체 서명 인증서로 TLS
  tunod --tls --tls-auto --tls-email admin@example.com  # Let's Encrypt`,
		Run: runServer,
	}

	// 기본 설정
	rootCmd.Flags().IntVarP(&httpPort, "http-port", "p", 8080, "HTTP 수신 포트")
	rootCmd.Flags().IntVar(&httpsPort, "https-port", 8443, "HTTPS 수신 포트")
	rootCmd.Flags().IntVarP(&tunnelPort, "tunnel-port", "t", 4443, "터널 연결 포트")
	rootCmd.Flags().StringVarP(&domain, "domain", "d", "localhost", "베이스 도메인")
	rootCmd.Flags().BoolVar(&debug, "debug", false, "디버그 모드")

	// 대시보드 설정
	rootCmd.Flags().BoolVar(&dashboardEnabled, "dashboard", false, "대시보드 활성화")
	rootCmd.Flags().IntVar(&dashboardPort, "dashboard-port", 9090, "대시보드 포트")

	// 요청 로깅 설정
	rootCmd.Flags().BoolVar(&requestLogEnabled, "log-requests", false, "HTTP 요청 로깅 활성화")
	rootCmd.Flags().StringVar(&requestLogFile, "log-file", "", "요청 로그 파일 경로")
	rootCmd.Flags().IntVar(&requestLogMax, "log-max", 1000, "메모리에 보관할 최대 로그 수")

	// TLS 설정
	rootCmd.Flags().BoolVar(&tlsEnabled, "tls", false, "TLS 활성화")
	rootCmd.Flags().StringVar(&tlsCert, "tls-cert", "", "TLS 인증서 파일")
	rootCmd.Flags().StringVar(&tlsKey, "tls-key", "", "TLS 키 파일")
	rootCmd.Flags().BoolVar(&tlsAutoCert, "tls-auto", false, "Let's Encrypt 자동 인증서")
	rootCmd.Flags().StringVar(&tlsEmail, "tls-email", "", "Let's Encrypt 이메일")
	rootCmd.Flags().BoolVar(&tlsSelfSigned, "tls-self-signed", false, "자체 서명 인증서 (개발용)")

	// 보안 설정
	rootCmd.Flags().StringVar(&authTokens, "tokens", "", "허용된 토큰 목록 (쉼표 구분)")
	rootCmd.Flags().Float64Var(&rateLimit, "rate-limit", 100, "초당 요청 제한 (0=비활성화)")
	rootCmd.Flags().IntVar(&rateBurst, "rate-burst", 200, "요청 버스트 크기")
	rootCmd.Flags().IntVar(&maxConnsPerIP, "max-conns", 10, "IP당 최대 연결 수 (0=비활성화)")

	// 외부 URL 설정 (리버스 프록시 뒤에서 사용)
	rootCmd.Flags().BoolVar(&externalHTTPS, "external-https", false, "외부에서 HTTPS 사용")
	rootCmd.Flags().IntVar(&externalPort, "external-port", 0, "외부 포트 (0=기본 포트)")

	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func runServer(cmd *cobra.Command, args []string) {
	// 로거 설정
	var logger *zap.Logger
	var err error
	if debug {
		logger, err = zap.NewDevelopment()
	} else {
		logger, err = zap.NewProduction()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "로거 초기화 실패: %v\n", err)
		os.Exit(1)
	}
	defer logger.Sync()

	// 시작 배너
	fmt.Println("╔════════════════════════════════════╗")
	fmt.Println("║          tuno 터널 서버            ║")
	fmt.Println("╚════════════════════════════════════╝")
	fmt.Printf("  HTTP 포트:   %d\n", httpPort)
	if tlsEnabled {
		fmt.Printf("  HTTPS 포트:  %d\n", httpsPort)
	}
	fmt.Printf("  터널 포트:   %d\n", tunnelPort)
	fmt.Printf("  도메인:      %s\n", domain)
	if tlsEnabled {
		fmt.Printf("  TLS:         활성화\n")
	}
	if dashboardEnabled {
		fmt.Printf("  대시보드:    http://localhost:%d\n", dashboardPort)
	}
	if requestLogEnabled {
		fmt.Printf("  요청 로깅:   활성화\n")
		if requestLogFile != "" {
			fmt.Printf("  로그 파일:   %s\n", requestLogFile)
		}
	}
	if rateLimit > 0 {
		fmt.Printf("  Rate Limit:  %.0f/s\n", rateLimit)
	}
	fmt.Println()
	fmt.Println("Ctrl+C로 종료")
	fmt.Println()

	// 토큰 파싱
	var tokens []string
	if authTokens != "" {
		tokens = strings.Split(authTokens, ",")
		for i := range tokens {
			tokens[i] = strings.TrimSpace(tokens[i])
		}
	}

	// 서버 설정
	config := server.Config{
		HTTPPort:          httpPort,
		HTTPSPort:         httpsPort,
		TunnelPort:        tunnelPort,
		DashboardPort:     dashboardPort,
		DashboardEnabled:  dashboardEnabled,
		Domain:            domain,
		TLSEnabled:        tlsEnabled,
		TLSCertFile:       tlsCert,
		TLSKeyFile:        tlsKey,
		TLSAutoCert:       tlsAutoCert,
		TLSEmail:          tlsEmail,
		TLSSelfSigned:     tlsSelfSigned,
		AuthTokens:        tokens,
		RateLimitRate:     rateLimit,
		RateLimitBurst:    rateBurst,
		MaxConnsPerIP:     maxConnsPerIP,
		ConnectionLimits:  maxConnsPerIP > 0,
		RequestLogEnabled: requestLogEnabled,
		RequestLogFile:    requestLogFile,
		RequestLogMax:     requestLogMax,
		ExternalHTTPS:     externalHTTPS,
		ExternalPort:      externalPort,
	}

	// 서버 생성
	srv := server.New(config, logger)

	// 종료 시그널 처리
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		sig := <-sigCh
		logger.Info("종료 시그널 수신", zap.String("signal", sig.String()))
		fmt.Println("\n종료 중...")
		cancel()
	}()

	// 서버 시작
	if err := srv.StartWithContext(ctx); err != nil {
		logger.Fatal("서버 시작 실패", zap.Error(err))
	}
}
