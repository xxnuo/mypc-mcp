package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xxnuo/mypc-mcp/internal/server"
)

var version = "0.1.2"

func main() {
	log.SetOutput(os.Stderr)

	var (
		cwdFlag                = flag.String("cwd", "", "Optional default base directory for relative paths (when omitted, relative paths require a workspace ID)")
		workspaceFileFlag      = flag.String("workspace-file", "", "Path to persistent workspace registry JSON (default: user config dir/mypc-mcp/workspaces.json)")
		toolsFlag              = flag.String("tools", strings.Join(server.AllTools, ","), "Comma-separated tools to enable")
		shellFlag              = flag.String("shell", "builtin", "Shell backend: builtin (pure Go bash) or native (OS shell)")
		httpAddr               = flag.String("http", "", "Listen address for Streamable HTTP mode, e.g. 127.0.0.1:8080 (default: stdio)")
		tokenFlag              = flag.String("token", "", "Optional Bearer token required in --http mode")
		confirmDestructiveFlag = flag.Bool("confirm-destructive", false, "Mark write and bash with destructiveHint=true so MCP clients prompt before executing them")
		showVersion            = flag.Bool("version", false, "Print version and exit")
	)
	flag.Parse()

	if *showVersion {
		fmt.Fprintln(os.Stdout, version)
		return
	}

	enabledTools, err := server.ParseToolsFlag(*toolsFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(2)
	}

	shellMode := strings.ToLower(strings.TrimSpace(*shellFlag))
	if shellMode != "builtin" && shellMode != "native" {
		fmt.Fprintf(os.Stderr, "Error: invalid --shell %q (expected builtin or native)\n", *shellFlag)
		os.Exit(2)
	}

	srv, err := server.New(server.Options{
		Version:            version,
		BaseDir:            *cwdFlag,
		ShellMode:          shellMode,
		EnabledTools:       enabledTools,
		WorkspaceFile:      *workspaceFileFlag,
		ConfirmDestructive: *confirmDestructiveFlag,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error initializing server: %v\n", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if strings.TrimSpace(*httpAddr) == "" {
		if err := srv.Run(ctx, &mcp.StdioTransport{}); err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, io.EOF) {
			fmt.Fprintf(os.Stderr, "Server error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		return srv
	}, nil)

	mux := http.NewServeMux()
	mux.Handle("/mcp", withBearerAuth(*tokenFlag, handler))

	httpSrv := &http.Server{
		Addr:              *httpAddr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
	}()

	fmt.Fprintf(os.Stderr, "mypc-mcp %s listening on http://%s/mcp\n", version, *httpAddr)
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(os.Stderr, "HTTP server error: %v\n", err)
		os.Exit(1)
	}
}

func withBearerAuth(token string, next http.Handler) http.Handler {
	if token == "" {
		return next
	}
	expected := "Bearer " + token
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if subtle.ConstantTimeCompare([]byte(auth), []byte(expected)) != 1 {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
