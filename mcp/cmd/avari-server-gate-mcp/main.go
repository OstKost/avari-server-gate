// Command avari-server-gate-mcp is a standalone MCP gateway for Avari.
// It exposes a small read-only + prepare-create-profile MCP surface and
// forwards all requests to the Control Plane agent API on loopback.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"avari-mcp/internal/buildinfo"
	"avari-mcp/internal/cpclient"
	"avari-mcp/internal/server"
)

var version = buildinfo.Default

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func main() {
	listen := flag.String("listen", envOr("AVARI_MCP_LISTEN", "127.0.0.1:9082"), "HTTP listen address (loopback only by default)")
	cpURL := flag.String("cp-url", envOr("AVARI_MCP_CP_URL", "http://127.0.0.1:8099"), "Control Plane base URL")
	maxBody := flag.Int64("max-body", 256<<10, "maximum MCP request body size in bytes")
	timeoutSec := flag.Int("upstream-timeout", 10, "Control Plane request timeout in seconds")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("avari-server-gate-mcp %s\n", version)
		return
	}
	if *maxBody < 1024 || *maxBody > 1<<20 {
		fmt.Fprintln(os.Stderr, "max-body must be between 1024 and 1048576 bytes")
		os.Exit(2)
	}
	if *timeoutSec < 1 || *timeoutSec > 120 {
		fmt.Fprintln(os.Stderr, "upstream-timeout must be between 1 and 120 seconds")
		os.Exit(2)
	}
	if !strings.HasPrefix(*cpURL, "http://") && !strings.HasPrefix(*cpURL, "https://") {
		fmt.Fprintln(os.Stderr, "cp-url must start with http:// or https://")
		os.Exit(2)
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cp := cpclient.New(*cpURL, time.Duration(*timeoutSec)*time.Second)
	mcp := server.New(server.Options{CP: cp, MaxBody: *maxBody})

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		defer func() {
			status := sw.status
			if status == 0 {
				status = http.StatusOK
			}
			// Never log headers, bodies or query strings: Authorization must not leak.
			logger.Info("request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", status,
				"duration_ms", time.Since(start).Milliseconds(),
				"remote", r.RemoteAddr,
			)
		}()
		mcp.ServeHTTP(sw, r)
	})

	srv := &http.Server{
		Addr:              *listen,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	logger.Info("avari-server-gate-mcp starting", "version", version, "listen", *listen, "cp_url", *cpURL, "max_body", strconv.FormatInt(*maxBody, 10))
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("server failed", "error", err)
		os.Exit(1)
	}
}
