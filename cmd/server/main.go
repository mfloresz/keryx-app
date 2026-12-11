package main

import (
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"ganigeorgiev.com/pocketbase/pocketbase"
	"keryx-server/internal/api"
	"keryx-server/internal/config"
	"keryx-server/internal/store"
)

var Version = "0.16.0"

func main() {
	showVersion := flag.Bool("version", false, "print version and exit")
	cfg, err := config.Load()
	if err != nil {
		slog.Error("failed to load config", "error", err)
		os.Exit(1)
	}
	if *showVersion {
		fmt.Println(Version)
		os.Exit(0)
	}

	if err := cfg.InitEncryptor(); err != nil {
		slog.Error("failed to init encryptor", "error", err)
		os.Exit(1)
	}

	app := pocketbase.NewWithConfig(pocketbase.Config{
		DefaultDataDir: cfg.DataDir,
		DefaultDev:     cfg.StaticDir != "",
	})
	if err := app.Bootstrap(); err != nil {
		slog.Error("failed to bootstrap pocketbase", "error", err)
		os.Exit(1)
	}

	st := store.New(app, cfg.Encryptor)
	if err := st.EnsureSchema(); err != nil {
		slog.Error("failed to ensure schema", "error", err)
		os.Exit(1)
	}

	// A fresh install's first (admin) registration must present a setup
	// token, so an internet-exposed, not-yet-initialized instance cannot be
	// claimed by the first visitor to find it. Resolution: -bootstrap-secret /
	// BOOTSTRAP_SECRET > <data-dir>/setup.key > generate and persist. The
	// register handler removes the file once the bootstrap completes.
	userCount, err := st.CountUsers()
	if err != nil {
		slog.Error("failed to count users", "error", err)
		os.Exit(1)
	}
	if userCount == 0 {
		setupKeyPath := filepath.Join(cfg.DataDir, "setup.key")
		if cfg.BootstrapSecret == "" {
			if data, readErr := os.ReadFile(setupKeyPath); readErr == nil {
				cfg.BootstrapSecret = strings.TrimSpace(string(data))
			}
		}
		if cfg.BootstrapSecret == "" {
			secret := make([]byte, 32)
			if _, readErr := rand.Read(secret); readErr != nil {
				slog.Error("failed to generate setup token", "error", readErr)
				os.Exit(1)
			}
			cfg.BootstrapSecret = hex.EncodeToString(secret)
			if writeErr := os.WriteFile(setupKeyPath, []byte(cfg.BootstrapSecret), 0o600); writeErr != nil {
				slog.Error("failed to persist setup token", "path", setupKeyPath, "error", writeErr)
				os.Exit(1)
			}
			slog.Info("generated setup token for the first registration; it is also persisted to the setup key file", "token", cfg.BootstrapSecret, "path", setupKeyPath)
		} else {
			slog.Info("fresh install: the first registration must present the setup token")
		}
	}

	server := api.New(st, cfg)
	handler := server.Handler()
	server.StartScheduler()
	server.RecoverTasks()
	server.StartTelegramBots()

	slog.Info("keryx-server listening", "addr", cfg.Addr, "dataDir", cfg.DataDir)
	slog.Warn("serving plain HTTP; terminate TLS at a reverse proxy (Caddy, nginx, cloud LB) before exposing this server", "addr", cfg.Addr)
	if err := http.ListenAndServe(cfg.Addr, handler); err != nil {
		slog.Error("server error", "error", err)
		os.Exit(1)
	}
}
