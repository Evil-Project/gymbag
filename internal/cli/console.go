package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"gymbag/internal/config"
	"gymbag/internal/mcserver"
)

var consoleHTTPClientFactory = func(timeout time.Duration) *http.Client {
	// Never forward the admin token or replay a command to a redirect target.
	return &http.Client{
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func runConsoleCmd(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gymbag console", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		cfgPath   string
		adminAddr string
		tokenFile string
		cmdLine   string
		tail      int
		noStream  bool
	)
	fs.StringVar(&cfgPath, "c", "", "Path to config file (used to look up admin_addr)")
	fs.StringVar(&cfgPath, "config", "", "Path to config file (used to look up admin_addr)")
	fs.StringVar(&adminAddr, "admin", "", "Admin API listen address or URL (defaults to config admin_addr or 127.0.0.1:2019)")
	fs.StringVar(&tokenFile, "token-file", "", "File holding the Admin API token (defaults to GYMBAG_ADMIN_TOKEN, config admin_token, or <cert_dir>/admin_token)")
	fs.StringVar(&cmdLine, "cmd", "", "Send a single console command to the managed Minecraft server and exit")
	fs.IntVar(&tail, "tail", 200, "Number of buffered console lines to display on attach")
	fs.BoolVar(&noStream, "no-stream", false, "Print buffered console output and exit without live streaming")

	if err := parseInterspersedFlags(fs, args); err != nil {
		if err == flag.ErrHelp {
			printConsoleUsage(stdout)
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 && strings.TrimSpace(cmdLine) == "" {
		cmdLine = strings.Join(fs.Args(), " ")
	}
	if tail < 0 {
		_, _ = fmt.Fprintln(stderr, "ERROR gymbag console: --tail must be >= 0")
		return 2
	}

	baseURL, err := resolveConsoleAdminBaseURL(adminAddr, cfgPath)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "ERROR gymbag console: %v\n", err)
		return 1
	}
	token, err := resolveConsoleAdminToken(tokenFile, cfgPath)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "ERROR gymbag console: %v\n", err)
		return 1
	}
	adminCtx := adminClientContext{baseURL: baseURL, token: token}

	if strings.TrimSpace(cmdLine) != "" {
		client := consoleHTTPClientFactory(10 * time.Second)
		action, err := sendConsoleCommandHTTP(context.Background(), client, adminCtx, cmdLine)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "ERROR gymbag console: %v\n", err)
			return 1
		}
		if action == "started" {
			_, _ = fmt.Fprintln(stdout, "Requested Minecraft server start.")
		} else {
			_, _ = fmt.Fprintf(stdout, "Sent command: %s\n", strings.TrimSpace(cmdLine))
		}
		return 0
	}

	if noStream {
		client := consoleHTTPClientFactory(10 * time.Second)
		lines, err := fetchConsoleSnapshotHTTP(context.Background(), client, adminCtx, tail)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "ERROR gymbag console: %v\n", err)
			return 1
		}
		for _, ln := range lines {
			_, _ = fmt.Fprintln(stdout, ln.Line)
		}
		return 0
	}

	return streamInteractiveConsole(adminCtx, tail, stdin, stdout, stderr)
}

// adminClientContext addresses the Admin API: its base URL and the bearer token sent with every request.
type adminClientContext struct {
	baseURL string
	token   string
}

func (a adminClientContext) newRequest(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, a.baseURL+path, body)
	if err != nil {
		return nil, err
	}
	if a.token != "" {
		req.Header.Set("Authorization", "Bearer "+a.token)
	}
	return req, nil
}

// resolveConsoleAdminToken finds the Admin API token: --token-file, then GYMBAG_ADMIN_TOKEN, then the config's
// admin_token, then the token file Gymbag generates in <cert_dir>/admin_token. An empty result is not an error; the
// Admin API then answers 401 with a hint.
func resolveConsoleAdminToken(tokenFile, cfgPath string) (string, error) {
	if path := strings.TrimSpace(tokenFile); path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("failed to read --token-file: %w", err)
		}
		return strings.TrimSpace(string(raw)), nil
	}
	if tok := strings.TrimSpace(os.Getenv("GYMBAG_ADMIN_TOKEN")); tok != "" {
		return tok, nil
	}
	certDir := strings.TrimSpace(os.Getenv("GYMBAG_CERT_DIR"))
	resolvedCfg := strings.TrimSpace(cfgPath)
	if resolvedCfg == "" {
		resolvedCfg = resolveWatchedPath("")
	}
	if resolvedCfg != "" {
		if cfg, err := config.LoadWithEnv(config.LoadOptions{ConfigPath: resolvedCfg}, os.Getenv); err == nil {
			if cfg.AdminToken != "" {
				return cfg.AdminToken, nil
			}
			if cfg.TLS.CertDir != "" {
				certDir = cfg.TLS.CertDir
			}
		}
	}
	if certDir == "" {
		certDir = config.DefaultTLSConfig().CertDir
	}
	if raw, err := os.ReadFile(filepath.Join(certDir, "admin_token")); err == nil {
		return strings.TrimSpace(string(raw)), nil
	}
	return "", nil
}

func resolveConsoleAdminBaseURL(adminFlag, cfgPath string) (string, error) {
	raw := strings.TrimSpace(adminFlag)
	if strings.EqualFold(raw, "off") || strings.EqualFold(raw, "none") {
		return "", fmt.Errorf("admin API is required to attach to Minecraft console")
	}
	if raw == "" {
		resolvedCfg := strings.TrimSpace(cfgPath)
		if resolvedCfg == "" {
			resolvedCfg = resolveWatchedPath("")
		}
		if resolvedCfg != "" {
			cfg, err := config.LoadWithEnv(config.LoadOptions{ConfigPath: resolvedCfg}, os.Getenv)
			if err != nil {
				return "", err
			}
			raw = strings.TrimSpace(cfg.AdminAddr)
		}
	}
	if raw == "" {
		raw = "127.0.0.1:2019"
	}
	if strings.HasPrefix(raw, ":") {
		raw = "127.0.0.1" + raw
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	return strings.TrimRight(raw, "/"), nil
}

func decodeAdminAPIError(body []byte, statusCode int) string {
	if statusCode == http.StatusUnauthorized {
		return "the Admin API rejected the token; set GYMBAG_ADMIN_TOKEN or pass --token-file <cert_dir>/admin_token (HTTP 401)"
	}
	var parsed struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &parsed) == nil && parsed.Error.Message != "" {
		if parsed.Error.Code != "" {
			return fmt.Sprintf("%s (%s)", parsed.Error.Message, parsed.Error.Code)
		}
		return parsed.Error.Message
	}
	msg := strings.TrimSpace(string(body))
	if msg != "" {
		return msg
	}
	return fmt.Sprintf("HTTP %d", statusCode)
}

func fetchConsoleSnapshotHTTP(ctx context.Context, client *http.Client, admin adminClientContext, limit int) ([]mcserver.ConsoleLine, error) {
	req, err := admin.newRequest(ctx, http.MethodGet, fmt.Sprintf("/api/v1/minecraft/console?limit=%d", limit), nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to Admin API at %s (ensure Gymbag is running with admin_addr enabled): %w", admin.baseURL, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%s", decodeAdminAPIError(raw, resp.StatusCode))
	}

	var payload struct {
		Lines []mcserver.ConsoleLine `json:"lines"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("invalid console response: %w", err)
	}
	return payload.Lines, nil
}

func sendConsoleCommandHTTP(ctx context.Context, client *http.Client, admin adminClientContext, cmd string) (string, error) {
	bodyBytes, err := json.Marshal(map[string]string{"command": cmd})
	if err != nil {
		return "", err
	}
	req, err := admin.newRequest(ctx, http.MethodPost, "/api/v1/minecraft/console", bytes.NewReader(bodyBytes))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed to connect to Admin API at %s: %w", admin.baseURL, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("%s", decodeAdminAPIError(raw, resp.StatusCode))
	}
	var ack struct {
		Action string `json:"action"`
	}
	_ = json.Unmarshal(raw, &ack)
	return ack.Action, nil
}

func streamInteractiveConsole(admin adminClientContext, tail int, stdin io.Reader, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	baseURL := admin.baseURL

	streamClient := consoleHTTPClientFactory(0)
	req, err := admin.newRequest(ctx, http.MethodGet, fmt.Sprintf("/api/v1/minecraft/console?stream=1&limit=%d", tail), nil)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "ERROR gymbag console: %v\n", err)
		return 1
	}
	req.Header.Set("Accept", "text/event-stream")

	resp, err := streamClient.Do(req)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "ERROR gymbag console: failed to connect to Admin API at %s (ensure Gymbag is running with admin_addr enabled): %v\n", baseURL, err)
		return 1
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_, _ = fmt.Fprintf(stderr, "ERROR gymbag console: %s\n", decodeAdminAPIError(raw, resp.StatusCode))
		return 1
	}

	var ioMu sync.Mutex
	writeOut := func(s string) {
		ioMu.Lock()
		_, _ = fmt.Fprintln(stdout, s)
		ioMu.Unlock()
	}
	writeErr := func(format string, args ...any) {
		ioMu.Lock()
		_, _ = fmt.Fprintf(stderr, format, args...)
		ioMu.Unlock()
	}

	writeErr("Attached to Gymbag Minecraft console (%s). Type commands directly, or '.exit' / Ctrl+C to detach.\n", baseURL)

	streamErrCh := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		buf := make([]byte, 0, 64*1024)
		sc.Buffer(buf, 1024*1024)
		for sc.Scan() {
			line := sc.Text()
			if dataPayload, ok := strings.CutPrefix(line, "data:"); ok {
				dataPayload = strings.TrimSpace(dataPayload)
				if dataPayload == "" {
					continue
				}
				var entry mcserver.ConsoleLine
				if json.Unmarshal([]byte(dataPayload), &entry) == nil {
					writeOut(entry.Line)
				} else {
					writeOut(dataPayload)
				}
			}
		}
		streamErrCh <- sc.Err()
	}()

	if stdin != nil {
		go func() {
			cmdClient := consoleHTTPClientFactory(10 * time.Second)
			sc := bufio.NewScanner(stdin)
			buf := make([]byte, 0, 16*1024)
			sc.Buffer(buf, 256*1024)
			for sc.Scan() {
				if ctx.Err() != nil {
					return
				}
				line := strings.TrimSpace(sc.Text())
				if line == "" {
					continue
				}
				if strings.EqualFold(line, ".exit") || strings.EqualFold(line, ".quit") {
					stop()
					return
				}
				action, err := sendConsoleCommandHTTP(ctx, cmdClient, admin, line)
				if err != nil {
					if ctx.Err() != nil {
						return
					}
					writeErr("ERROR gymbag console: %v\n", err)
					continue
				}
				if action == "started" {
					writeErr("[gymbag] requested Minecraft server start\n")
				}
			}
		}()
	}

	select {
	case <-ctx.Done():
		_ = resp.Body.Close()
		<-streamErrCh
		return 0
	case scanErr := <-streamErrCh:
		if scanErr != nil && ctx.Err() == nil {
			writeErr("ERROR gymbag console: stream closed: %v\n", scanErr)
			return 1
		}
		return 0
	}
}

func printConsoleUsage(w io.Writer) {
	_, _ = fmt.Fprintf(w, `Usage:
  gymbag console [flags] [command...]

Examples:
  gymbag console                                  # Attach interactively via Admin API (config or 127.0.0.1:2019)
  gymbag console -c gymbag.json                   # Use admin_addr from gymbag.json
  gymbag console --admin 127.0.0.1:2019 --cmd "say Hello from Gymbag"
  gymbag console --no-stream --tail 100           # Print last 100 buffered console lines and exit
  sudo gymbag console --token-file /var/lib/gymbag/certs/admin_token   # Packaged service

Flags:
  -c, --config <path>   Path to config file (used to look up admin_addr)
      --admin <addr>    Admin API address or URL (defaults to config admin_addr or 127.0.0.1:2019)
      --token-file <f>  Admin API token file (defaults to GYMBAG_ADMIN_TOKEN, config admin_token, or <cert_dir>/admin_token)
      --cmd <command>   Send a single Minecraft console command and exit
      --tail <n>        Number of buffered console lines to show on attach (default 200)
      --no-stream       Print buffered console lines and exit without live streaming
`)
}
