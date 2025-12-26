package main

import (
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/kairu/tuno/internal/client"
	"github.com/kairu/tuno/pkg/protocol"
	"github.com/spf13/cobra"
	"go.uber.org/zap"
)

var (
	serverAddr    string
	subdomain     string
	token         string
	debug         bool
	noReconnect   bool
	reconnectSec  int
	maxReconnects int
	tlsEnabled    bool
	tlsInsecure   bool
	remotePort    int
)

func main() {
	rootCmd := &cobra.Command{
		Use:   "tuno",
		Short: "tuno - 로컬 서버를 외부에 노출하는 터널링 클라이언트",
		Long: `tuno는 로컬에서 실행 중인 서버를 인터넷에서 접근 가능하게 만드는
개인용 터널링 도구입니다.

사용 예시:
  tuno http 8080                          # localhost:8080을 터널링
  tuno http 3000 -d myapp                 # myapp 서브도메인으로 터널링
  tuno http 8080 -s tunnel.example.com:4443  # 원격 서버 사용
  tuno http 8080 --tls                    # TLS로 연결`,
	}

	httpCmd := &cobra.Command{
		Use:   "http [port]",
		Short: "HTTP 터널 생성",
		Args:  cobra.ExactArgs(1),
		Run:   runHTTPTunnel,
	}

	httpCmd.Flags().StringVarP(&serverAddr, "server", "s", "localhost:4443", "터널 서버 주소")
	httpCmd.Flags().StringVarP(&subdomain, "subdomain", "d", "", "사용할 서브도메인 (미지정시 랜덤)")
	httpCmd.Flags().StringVarP(&token, "token", "t", "default-token", "인증 토큰")
	httpCmd.Flags().BoolVar(&debug, "debug", false, "디버그 모드")
	httpCmd.Flags().BoolVar(&noReconnect, "no-reconnect", false, "자동 재연결 비활성화")
	httpCmd.Flags().IntVar(&reconnectSec, "reconnect-delay", 3, "재연결 대기 시간 (초)")
	httpCmd.Flags().IntVar(&maxReconnects, "max-reconnects", 0, "최대 재연결 횟수 (0=무제한)")
	httpCmd.Flags().BoolVar(&tlsEnabled, "tls", false, "TLS 연결 사용")
	httpCmd.Flags().BoolVar(&tlsInsecure, "tls-insecure", false, "TLS 인증서 검증 무시 (개발용)")

	// TCP 터널 명령어
	tcpCmd := &cobra.Command{
		Use:   "tcp [local-addr]",
		Short: "TCP 터널 생성",
		Long: `로컬 TCP 서비스를 원격에서 접근 가능하게 만듭니다.

예시:
  tuno tcp localhost:3306                    # MySQL 터널링
  tuno tcp localhost:5432 --port 25432       # PostgreSQL을 원격 포트 25432로 터널링
  tuno tcp 127.0.0.1:6379                    # Redis 터널링`,
		Args: cobra.ExactArgs(1),
		Run:  runTCPTunnel,
	}

	tcpCmd.Flags().StringVarP(&serverAddr, "server", "s", "localhost:4443", "터널 서버 주소")
	tcpCmd.Flags().StringVarP(&token, "token", "t", "default-token", "인증 토큰")
	tcpCmd.Flags().IntVarP(&remotePort, "port", "p", 0, "원격 포트 (0=자동 할당)")
	tcpCmd.Flags().BoolVar(&debug, "debug", false, "디버그 모드")
	tcpCmd.Flags().BoolVar(&noReconnect, "no-reconnect", false, "자동 재연결 비활성화")
	tcpCmd.Flags().IntVar(&reconnectSec, "reconnect-delay", 3, "재연결 대기 시간 (초)")
	tcpCmd.Flags().IntVar(&maxReconnects, "max-reconnects", 0, "최대 재연결 횟수 (0=무제한)")
	tcpCmd.Flags().BoolVar(&tlsEnabled, "tls", false, "TLS 연결 사용")
	tcpCmd.Flags().BoolVar(&tlsInsecure, "tls-insecure", false, "TLS 인증서 검증 무시 (개발용)")

	// 다중 터널 명령어
	multiCmd := &cobra.Command{
		Use:   "multi [tunnels...]",
		Short: "여러 터널 동시 생성",
		Long: `여러 로컬 서비스를 동시에 터널링합니다.

터널 형식: type:local_addr[:subdomain_or_port]
  - http:localhost:8080:myapp    HTTP 터널 (서브도메인: myapp)
  - http:localhost:3000          HTTP 터널 (랜덤 서브도메인)
  - tcp:localhost:3306           TCP 터널 (자동 포트)
  - tcp:localhost:5432:25432     TCP 터널 (포트 25432)

예시:
  tuno multi http:localhost:8080:web http:localhost:3000:api tcp:localhost:3306`,
		Args: cobra.MinimumNArgs(1),
		Run:  runMultiTunnel,
	}

	multiCmd.Flags().StringVarP(&serverAddr, "server", "s", "localhost:4443", "터널 서버 주소")
	multiCmd.Flags().StringVarP(&token, "token", "t", "default-token", "인증 토큰")
	multiCmd.Flags().BoolVar(&debug, "debug", false, "디버그 모드")
	multiCmd.Flags().BoolVar(&noReconnect, "no-reconnect", false, "자동 재연결 비활성화")
	multiCmd.Flags().IntVar(&reconnectSec, "reconnect-delay", 3, "재연결 대기 시간 (초)")
	multiCmd.Flags().IntVar(&maxReconnects, "max-reconnects", 0, "최대 재연결 횟수 (0=무제한)")
	multiCmd.Flags().BoolVar(&tlsEnabled, "tls", false, "TLS 연결 사용")
	multiCmd.Flags().BoolVar(&tlsInsecure, "tls-insecure", false, "TLS 인증서 검증 무시 (개발용)")

	rootCmd.AddCommand(httpCmd)
	rootCmd.AddCommand(tcpCmd)
	rootCmd.AddCommand(multiCmd)

	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func runHTTPTunnel(cmd *cobra.Command, args []string) {
	port := args[0]
	localAddr := fmt.Sprintf("localhost:%s", port)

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
	fmt.Println("║          tuno 터널 클라이언트       ║")
	fmt.Println("╚════════════════════════════════════╝")
	fmt.Printf("  로컬:   %s\n", localAddr)
	fmt.Printf("  서버:   %s\n", serverAddr)
	if tlsEnabled {
		fmt.Printf("  TLS:    활성화\n")
	}
	if !noReconnect {
		fmt.Printf("  재연결: 활성화 (대기: %ds)\n", reconnectSec)
	}
	fmt.Println()

	// 클라이언트 설정
	config := client.Config{
		ServerAddr:       serverAddr,
		LocalAddr:        localAddr,
		Subdomain:        subdomain,
		Token:            token,
		ReconnectEnabled: !noReconnect,
		ReconnectDelay:   time.Duration(reconnectSec) * time.Second,
		MaxReconnects:    maxReconnects,
		PingInterval:     30 * time.Second,
		PingTimeout:      10 * time.Second,
		TLSEnabled:       tlsEnabled,
		TLSInsecure:      tlsInsecure,
	}

	// 클라이언트 생성
	c := client.New(config, logger)

	// 서버 연결
	fmt.Print("서버 연결 중...")
	if err := c.Connect(); err != nil {
		fmt.Printf(" 실패\n")
		logger.Fatal("연결 실패", zap.Error(err))
	}
	fmt.Printf(" 완료\n")

	// 인증
	fmt.Print("인증 중...")
	if err := c.Authenticate(); err != nil {
		fmt.Printf(" 실패\n")
		logger.Fatal("인증 실패", zap.Error(err))
	}
	fmt.Printf(" 완료\n")

	// 서브도메인 등록
	fmt.Print("터널 등록 중...")
	regResp, err := c.Register()
	if err != nil {
		fmt.Printf(" 실패\n")
		logger.Fatal("등록 실패", zap.Error(err))
	}
	fmt.Printf(" 완료\n")

	fmt.Println()
	fmt.Println("╔════════════════════════════════════════════════════════╗")
	fmt.Printf("║  터널 활성화됨!                                        ║\n")
	fmt.Printf("║  URL: %-48s ║\n", regResp.URL)
	fmt.Println("╚════════════════════════════════════════════════════════╝")
	fmt.Println()
	fmt.Println("Ctrl+C로 종료")
	fmt.Println()

	// 종료 시그널 처리
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	// 프록시 루프 실행
	errCh := make(chan error, 1)
	go func() {
		errCh <- c.Run()
	}()

	select {
	case sig := <-sigCh:
		logger.Info("종료 시그널 수신", zap.String("signal", sig.String()))
		fmt.Println("\n종료 중...")
	case err := <-errCh:
		if err != nil {
			logger.Error("프록시 오류", zap.Error(err))
		}
	}

	c.Close()
	fmt.Println("터널 종료됨")
}

func runTCPTunnel(cmd *cobra.Command, args []string) {
	localAddr := args[0]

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
	fmt.Println("║       tuno TCP 터널 클라이언트      ║")
	fmt.Println("╚════════════════════════════════════╝")
	fmt.Printf("  로컬:   %s\n", localAddr)
	fmt.Printf("  서버:   %s\n", serverAddr)
	if remotePort > 0 {
		fmt.Printf("  원격 포트: %d\n", remotePort)
	} else {
		fmt.Printf("  원격 포트: 자동 할당\n")
	}
	if tlsEnabled {
		fmt.Printf("  TLS:    활성화\n")
	}
	if !noReconnect {
		fmt.Printf("  재연결: 활성화 (대기: %ds)\n", reconnectSec)
	}
	fmt.Println()

	// 클라이언트 설정
	config := client.Config{
		ServerAddr:       serverAddr,
		LocalAddr:        localAddr,
		Token:            token,
		ReconnectEnabled: !noReconnect,
		ReconnectDelay:   time.Duration(reconnectSec) * time.Second,
		MaxReconnects:    maxReconnects,
		PingInterval:     30 * time.Second,
		PingTimeout:      10 * time.Second,
		TLSEnabled:       tlsEnabled,
		TLSInsecure:      tlsInsecure,
		TunnelType:       protocol.TunnelTypeTCP,
		RemotePort:       remotePort,
	}

	// 클라이언트 생성
	c := client.New(config, logger)

	// 서버 연결
	fmt.Print("서버 연결 중...")
	if err := c.Connect(); err != nil {
		fmt.Printf(" 실패\n")
		logger.Fatal("연결 실패", zap.Error(err))
	}
	fmt.Printf(" 완료\n")

	// 인증
	fmt.Print("인증 중...")
	if err := c.Authenticate(); err != nil {
		fmt.Printf(" 실패\n")
		logger.Fatal("인증 실패", zap.Error(err))
	}
	fmt.Printf(" 완료\n")

	// TCP 터널 등록
	fmt.Print("TCP 터널 등록 중...")
	tcpResp, err := c.RegisterTCP()
	if err != nil {
		fmt.Printf(" 실패\n")
		logger.Fatal("등록 실패", zap.Error(err))
	}
	fmt.Printf(" 완료\n")

	fmt.Println()
	fmt.Println("╔════════════════════════════════════════════════════════╗")
	fmt.Printf("║  TCP 터널 활성화됨!                                    ║\n")
	fmt.Printf("║  접속 주소: %-43s ║\n", tcpResp.RemoteAddr)
	fmt.Printf("║  원격 포트: %-43d ║\n", tcpResp.RemotePort)
	fmt.Println("╚════════════════════════════════════════════════════════╝")
	fmt.Println()
	fmt.Println("Ctrl+C로 종료")
	fmt.Println()

	// 종료 시그널 처리
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	// 프록시 루프 실행
	errCh := make(chan error, 1)
	go func() {
		errCh <- c.Run()
	}()

	select {
	case sig := <-sigCh:
		logger.Info("종료 시그널 수신", zap.String("signal", sig.String()))
		fmt.Println("\n종료 중...")
	case err := <-errCh:
		if err != nil {
			logger.Error("프록시 오류", zap.Error(err))
		}
	}

	c.Close()
	fmt.Println("TCP 터널 종료됨")
}

func runMultiTunnel(cmd *cobra.Command, args []string) {
	// 터널 설정 파싱
	var tunnels []client.TunnelConfig
	for _, arg := range args {
		tc, err := parseTunnelArg(arg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "터널 파싱 오류 (%s): %v\n", arg, err)
			os.Exit(1)
		}
		tunnels = append(tunnels, tc)
	}

	if len(tunnels) == 0 {
		fmt.Fprintln(os.Stderr, "터널 설정 없음")
		os.Exit(1)
	}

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
	fmt.Println("║     tuno 다중 터널 클라이언트       ║")
	fmt.Println("╚════════════════════════════════════╝")
	fmt.Printf("  서버:   %s\n", serverAddr)
	fmt.Printf("  터널:   %d개\n", len(tunnels))
	for i, tc := range tunnels {
		if tc.Type == protocol.TunnelTypeHTTP {
			fmt.Printf("    [%d] HTTP %s", i+1, tc.LocalAddr)
			if tc.Subdomain != "" {
				fmt.Printf(" -> %s\n", tc.Subdomain)
			} else {
				fmt.Printf(" (랜덤)\n")
			}
		} else {
			fmt.Printf("    [%d] TCP  %s", i+1, tc.LocalAddr)
			if tc.RemotePort > 0 {
				fmt.Printf(" -> :%d\n", tc.RemotePort)
			} else {
				fmt.Printf(" (자동)\n")
			}
		}
	}
	if tlsEnabled {
		fmt.Printf("  TLS:    활성화\n")
	}
	fmt.Println()

	// 클라이언트 설정
	config := client.Config{
		ServerAddr:       serverAddr,
		Token:            token,
		ReconnectEnabled: !noReconnect,
		ReconnectDelay:   time.Duration(reconnectSec) * time.Second,
		MaxReconnects:    maxReconnects,
		PingInterval:     30 * time.Second,
		PingTimeout:      10 * time.Second,
		TLSEnabled:       tlsEnabled,
		TLSInsecure:      tlsInsecure,
		Tunnels:          tunnels,
	}

	// 클라이언트 생성
	c := client.New(config, logger)

	// 서버 연결
	fmt.Print("서버 연결 중...")
	if err := c.Connect(); err != nil {
		fmt.Printf(" 실패\n")
		logger.Fatal("연결 실패", zap.Error(err))
	}
	fmt.Printf(" 완료\n")

	// 인증
	fmt.Print("인증 중...")
	if err := c.Authenticate(); err != nil {
		fmt.Printf(" 실패\n")
		logger.Fatal("인증 실패", zap.Error(err))
	}
	fmt.Printf(" 완료\n")

	// 다중 터널 등록
	fmt.Print("터널 등록 중...")
	activeTunnels, err := c.RegisterMultiple()
	if err != nil {
		fmt.Printf(" 실패\n")
		logger.Fatal("등록 실패", zap.Error(err))
	}
	fmt.Printf(" 완료 (%d개)\n", len(activeTunnels))

	fmt.Println()
	fmt.Println("╔════════════════════════════════════════════════════════╗")
	fmt.Printf("║  터널 활성화됨! (%d개)                                  ║\n", len(activeTunnels))
	fmt.Println("╠════════════════════════════════════════════════════════╣")
	for _, at := range activeTunnels {
		if at.Config.Type == protocol.TunnelTypeHTTP {
			fmt.Printf("║  HTTP: %-48s ║\n", at.URL)
		} else {
			fmt.Printf("║  TCP:  %-48s ║\n", at.RemoteAddr)
		}
	}
	fmt.Println("╚════════════════════════════════════════════════════════╝")
	fmt.Println()
	fmt.Println("Ctrl+C로 종료")
	fmt.Println()

	// 종료 시그널 처리
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	// 프록시 루프 실행
	errCh := make(chan error, 1)
	go func() {
		errCh <- c.Run()
	}()

	select {
	case sig := <-sigCh:
		logger.Info("종료 시그널 수신", zap.String("signal", sig.String()))
		fmt.Println("\n종료 중...")
	case err := <-errCh:
		if err != nil {
			logger.Error("프록시 오류", zap.Error(err))
		}
	}

	c.Close()
	fmt.Println("다중 터널 종료됨")
}

// parseTunnelArg 터널 인자 파싱
// 형식: type:local_addr[:subdomain_or_port]
func parseTunnelArg(arg string) (client.TunnelConfig, error) {
	parts := strings.Split(arg, ":")
	if len(parts) < 3 {
		return client.TunnelConfig{}, fmt.Errorf("형식: type:host:port[:subdomain_or_port]")
	}

	tunnelType := strings.ToLower(parts[0])
	if tunnelType != "http" && tunnelType != "tcp" {
		return client.TunnelConfig{}, fmt.Errorf("지원하지 않는 터널 타입: %s (http 또는 tcp)", tunnelType)
	}

	localAddr := parts[1] + ":" + parts[2]

	tc := client.TunnelConfig{
		Type:      tunnelType,
		LocalAddr: localAddr,
	}

	// 선택적 서브도메인/포트
	if len(parts) >= 4 {
		if tunnelType == "http" {
			tc.Subdomain = parts[3]
		} else {
			port, err := strconv.Atoi(parts[3])
			if err != nil {
				return client.TunnelConfig{}, fmt.Errorf("잘못된 포트: %s", parts[3])
			}
			tc.RemotePort = port
		}
	}

	return tc, nil
}
