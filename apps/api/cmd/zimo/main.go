package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"zimo/internal/api"
	"zimo/internal/core"
)

const (
	defaultListenAddress = "127.0.0.1:8765"
	defaultModelsDir     = "models"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "zimo:", err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		return runHealthcheck(os.Args[2:])
	}
	gin.SetMode(gin.ReleaseMode)
	listenAddress := flag.String("listen", envOrDefault("ZIMO_LISTEN", defaultListenAddress),
		"HTTP listen address")
	modelsDir := flag.String("models", envOrDefault("ZIMO_MODELS_DIR", defaultModelsDir),
		"directory for model files")
	flag.Parse()
	if flag.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", flag.Args())
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	engine, err := core.New(core.Config{
		ModelsDir:        *modelsDir,
		AllowedLanguages: configuredLanguages(os.Getenv("ZIMO_LANGUAGES")),
	})
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", *listenAddress)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", *listenAddress, err)
	}
	webRoot := envOrDefault("ZIMO_WEB_DIR", "web")
	router := api.NewHandler(engine, logger, webRoot)
	httpServer := &http.Server{
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}
	serveErrors := make(chan error, 1)
	go func() {
		serveErrors <- httpServer.Serve(listener)
	}()
	logger.Info("zimo REST API started",
		"listen", listener.Addr().String(),
		"models", engine.ModelsDir(),
		"web", webRoot,
		"api", "http://"+listener.Addr().String()+"/api/v1",
	)

	signalContext, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	select {
	case err := <-serveErrors:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-signalContext.Done():
		logger.Info("shutting down zimo")
		shutdownContext, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return httpServer.Shutdown(shutdownContext)
	}
}

func envOrDefault(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func configuredLanguages(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	var languages []string
	for _, language := range strings.Split(value, ",") {
		if language = strings.TrimSpace(language); language != "" {
			languages = append(languages, language)
		}
	}
	return languages
}
