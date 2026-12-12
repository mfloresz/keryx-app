// Command server is the Keryx server entry point: it bootstraps
// PocketBase, ensures the schema, resolves the first-run setup token
// and serves the HTTP API (with graceful shutdown on SIGINT/SIGTERM).
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase"
	"keryx-server/internal/api"
	"keryx-server/internal/config"
	"keryx-server/internal/store"
)

// Version is the server version string (overridden at build time via -ldflags).
var Version = "0.16.0"

func main() {
	showVersion := flag.Bool("version", false, "print version and exit")
	cfg, err := config.Load()
	if err != nil {
		slog.Error("failed to load config", "err", err)
		os.Exit(1)
	}
	if *showVersion {
		fmt.Println(Version)
		os.Exit(0)
	}

	if err := cfg.InitEncryptor(); err != nil {
		slog.Error("failed to init encryptor", "err", err)
		os.Exit(1)
	}

	app := pocketbase.NewWithConfig(pocketbase.Config{
		DefaultDataDir: cfg.DataDir,
		DefaultDev:     cfg.StaticDir != "",
	})
	if err := app.Bootstrap(); err != nil {
		slog.Error("failed to bootstrap pocketbase", "err", err)
		os.Exit(1)
	}

	st := store.New(app, cfg.Encryptor)
	if err := st.EnsureSchema(); err != nil {
		slog.Error("failed to ensure schema", "err", err)
		os.Exit(1)
	}

	// A fresh install's first (admin) registration must present a setup
	// token, so an internet-exposed, not-yet-initialized instance cannot be
	// claimed by the first visitor to find it. Resolution: -bootstrap-secret /
	// BOOTSTRAP_SECRET > <data-dir>/setup.key > generate and persist. The
	// register handler removes the file once the bootstrap completes.
	userCount, err := st.CountUsers()
	if err != nil {
		slog.Error("failed to count users", "err", err)
		os.Exit(1)
	}
	if userCount == 0 {
		setupKeyPath := filepath.Join(cfg.DataDir, "setup.key")
		if cfg.BootstrapSecret == "" {
			data, readErr := os.ReadFile(setupKeyPath)
			switch {
			case readErr == nil:
				cfg.BootstrapSecret = strings.TrimSpace(string(data))
			case !errors.Is(readErr, fs.ErrNotExist):
				// Never overwrite an existing setup key on a transient
				// read error: the first registration depends on it.
				slog.Error("failed to read setup token", "path", setupKeyPath, "err", readErr)
				os.Exit(1)
			}
		}
		if cfg.BootstrapSecret == "" {
			secret := make([]byte, 32)
			if _, readErr := rand.Read(secret); readErr != nil {
				slog.Error("failed to generate setup token", "err", readErr)
				os.Exit(1)
			}
			generated := hex.EncodeToString(secret)
			cfg.BootstrapSecret = generated
			// O_EXCL so a concurrent first boot cannot truncate the key
			// file created by the winning process. An EMPTY existing file
			// is the leftover of a crash between create and write (no
			// token was ever usable from it): remove it and retry instead
			// of exiting forever.
			persisted := false
			for attempt := 0; attempt < 3 && !persisted; attempt++ {
				f, writeErr := os.OpenFile(setupKeyPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
				if errors.Is(writeErr, fs.ErrExist) {
					data, readErr := os.ReadFile(setupKeyPath)
					trimmed := strings.TrimSpace(string(data))
					switch {
					case readErr == nil && trimmed != "":
						cfg.BootstrapSecret = trimmed
						persisted = true
					case readErr == nil:
						if rmErr := os.Remove(setupKeyPath); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
							slog.Error("failed to remove empty setup token file", "path", setupKeyPath, "err", rmErr)
							os.Exit(1)
						}
					default:
						slog.Error("setup token file exists but is unreadable", "path", setupKeyPath, "err", readErr)
						os.Exit(1)
					}
					continue
				}
				if writeErr != nil {
					slog.Error("failed to persist setup token", "path", setupKeyPath, "err", writeErr)
					os.Exit(1)
				}
				if _, writeErr := f.WriteString(generated); writeErr != nil {
					f.Close()
					slog.Error("failed to persist setup token", "path", setupKeyPath, "err", writeErr)
					os.Exit(1)
				}
				if writeErr := f.Sync(); writeErr != nil {
					f.Close()
					slog.Error("failed to persist setup token", "path", setupKeyPath, "err", writeErr)
					os.Exit(1)
				}
				if writeErr := f.Close(); writeErr != nil {
					slog.Error("failed to persist setup token", "path", setupKeyPath, "err", writeErr)
					os.Exit(1)
				}
				persisted = true
			}
			if !persisted {
				slog.Error("failed to persist setup token", "path", setupKeyPath, "err", "could not claim setup token file")
				os.Exit(1)
			}
			// The token itself is never logged: it lives in the setup key
			// file (0600) for the operator to read.
			if cfg.BootstrapSecret == generated {
				slog.Info("generated setup token for the first registration; it is persisted to the setup key file", "path", setupKeyPath)
			}
		} else {
			slog.Info("fresh install: the first registration must present the setup token")
		}
	}

	server := api.New(st, cfg)
	handler := server.Handler()
	server.StartScheduler()
	server.RecoverTasks()
	server.StartTelegramBots()

	slog.Info("keryx-server listening", "addr", cfg.Addr, "data_dir", cfg.DataDir)
	slog.Warn("serving plain HTTP; terminate TLS at a reverse proxy (Caddy, nginx, cloud LB) before exposing this server", "addr", cfg.Addr)
	// ReadHeaderTimeout bounds Slowloris-style header trickling.
	// WriteTimeout is intentionally unset: chat streams are long-lived
	// SSE responses and a write deadline would kill them mid-run.
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			slog.Error("graceful shutdown failed", "err", err)
		}
	}()
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("server error", "err", err)
		os.Exit(1)
	}
}
