// Command avari-probe-sensor runs the external probe sensor used by
// Control Plane diagnostics. It listens on loopback by default and is meant
// to be published through nginx only at POST /probe.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"avari-server-gate/internal/buildinfo"
	"avari-server-gate/internal/probesensor"
)

var version = buildinfo.Default

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) > 0 && (args[0] == "version" || args[0] == "--version" || args[0] == "-v") {
		fmt.Printf("avari-probe-sensor %s\n", version)
		return nil
	}
	fs := flag.NewFlagSet("avari-probe-sensor", flag.ContinueOnError)
	listen := fs.String("listen", envOr("AVARI_PROBE_LISTEN", probesensor.DefaultListenAddr), "loopback listen address")
	tokenFile := fs.String("token-file", envOr("AVARI_PROBE_TOKEN_FILE", probesensor.DefaultTokenFile), "path to 0600 Bearer token file")
	targetsFile := fs.String("targets-file", envOr("AVARI_PROBE_TARGETS_FILE", ""), "JSON allowlist of managed IPs and protocol endpoints")
	showVersion := fs.Bool("version", false, "print version and exit")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *showVersion {
		fmt.Printf("avari-probe-sensor %s\n", version)
		return nil
	}
	if strings.TrimSpace(*listen) == "" {
		return errors.New("--listen is empty")
	}
	token, err := probesensor.LoadTokenFile(*tokenFile)
	if err != nil {
		return err
	}
	sensor := probesensor.NewServer(token)
	if *targetsFile != "" {
		sensor.Targets, err = probesensor.LoadAllowedTargets(*targetsFile)
		if err != nil {
			return err
		}
	}
	httpSrv := &http.Server{
		Addr:              *listen,
		Handler:           sensor.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	errCh := make(chan error, 1)
	go func() {
		log.Printf("avari-probe-sensor listening on %s", *listen)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()
	select {
	case <-ctx.Done():
	case err := <-errCh:
		if err != nil {
			return err
		}
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	return nil
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
