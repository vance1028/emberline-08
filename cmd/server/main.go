// Package main is the entry point for the patrol dispatch server.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/hualong/dispatch/internal/dispatch"
	"github.com/hualong/dispatch/internal/httpapi"
	"github.com/hualong/dispatch/internal/store"
	"github.com/hualong/dispatch/internal/worker"
)

func main() {
	configPath := flag.String("config", "config.json", "path to configuration file")
	flag.Parse()

	cfg := loadConfig(*configPath)

	s := store.New()
	svc := dispatch.New(s, cfg)

	mgr := worker.NewManager(svc, log.Default())
	mgr.Start()

	router := httpapi.NewRouter(svc)

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("patrol dispatch server listening on %s", cfg.Addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server error: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	log.Println("shutting down...")
	mgr.Stop()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown error: %v", err)
	}
}

func loadConfig(path string) dispatch.Config {
	cfg := dispatch.DefaultConfig()
	data, err := os.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(data, &cfg); err != nil {
			log.Fatalf("invalid config %s: %v", path, err)
		}
	}
	if err := cfg.ParseDurations(); err != nil {
		log.Fatalf("invalid config durations: %v", err)
	}
	if cfg.Addr == "" {
		cfg.Addr = ":54598"
	}
	return cfg
}
