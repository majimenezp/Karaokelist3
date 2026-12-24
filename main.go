package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/majimenezp/Karaokelist3/internal/applog"
	"github.com/majimenezp/Karaokelist3/internal/catalog"
	"github.com/majimenezp/Karaokelist3/internal/config"
	"github.com/majimenezp/Karaokelist3/internal/indexer"
	"github.com/majimenezp/Karaokelist3/internal/web"
)

// version is set at build time: go build -ldflags "-X main.version=v0.5.0".
var version = "dev"

func wantsVersion(args []string) bool {
	for _, arg := range args {
		if arg == "-version" || arg == "--version" {
			return true
		}
	}
	return false
}

func main() {
	if wantsVersion(os.Args[1:]) {
		fmt.Println("KaraokeList", version)
		return
	}
	configDir, err := os.UserConfigDir()
	if err != nil {
		log.Fatal(err)
	}
	cfg, err := config.Resolve(os.Args[1:], configDir, os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		log.Fatal(err)
	}
	closeLog, err := applog.Setup(cfg.LogFile)
	if err != nil {
		log.Fatal(err)
	}
	defer closeLog()
	if cfg.Library == "" {
		log.Fatal("provide -library, KARAOKE_LIBRARY, or \"library\" in the config file")
	}
	if cfg.AdminToken == "" {
		cfg.AdminToken, err = newToken()
		if err != nil {
			log.Fatal(err)
		}
		fmt.Fprintf(os.Stderr, "Admin token: %s\n", cfg.AdminToken)
	}
	if err := os.MkdirAll(filepath.Dir(cfg.DB), 0o755); err != nil {
		log.Fatal(err)
	}

	repo, err := catalog.Open(cfg.DB)
	if err != nil {
		log.Fatal(err)
	}
	index := indexer.New()
	handler := web.New(repo, index, cfg.Library, cfg.AdminToken, web.WithMaxPendingRequests(cfg.MaxPendingRequests), web.WithListen(cfg.Listen))
	server := &http.Server{
		Addr:              cfg.Listen,
		Handler:           handler,
		ReadTimeout:       15 * time.Second,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	shutdown := make(chan os.Signal, 1)
	signal.Notify(shutdown, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(shutdown)
	serveResult := make(chan error, 1)
	go func() { serveResult <- server.ListenAndServe() }()
	log.Printf("KaraokeList listening on %s; library %s", cfg.Listen, cfg.Library)
	log.Printf("KaraokeList %s", version)
	log.Printf("Web: /catalog | /artists | /genres | /greetings | /admin | /projector | /lyrics")

	var serveErr error
	select {
	case sig := <-shutdown:
		log.Printf("received %s; shutting down", sig)
		_ = shutdownHTTPServer(server, handler, 10*time.Second)
		serveErr = <-serveResult
	case serveErr = <-serveResult:
		if !errors.Is(serveErr, http.ErrServerClosed) {
			log.Printf("HTTP server stopped: %v", serveErr)
			_ = shutdownHTTPServer(server, handler, 10*time.Second)
		}
	}
	if err := handler.Close(); err != nil {
		log.Printf("close web server: %v", err)
	}
	if err := repo.Close(); err != nil {
		log.Printf("close catalog: %v", err)
	}
	if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
		log.Fatal(serveErr)
	}
}

func shutdownHTTPServer(server *http.Server, handler *web.Server, timeout time.Duration) error {
	handler.BeginShutdown()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		log.Printf("HTTP graceful shutdown: %v", err)
		if closeErr := server.Close(); closeErr != nil {
			log.Printf("force close HTTP server: %v", closeErr)
		}
		return err
	}
	return nil
}

func newToken() (string, error) {
	var value [24]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(value[:]), nil
}
