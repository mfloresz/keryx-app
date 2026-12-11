package config

import (
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"keryx-server/internal/secure"
)

type Config struct {
	Addr      string
	Port      string
	DataDir   string
	StaticDir string

	// OpenCode Go API Key (env fallback)
	OpenCodeGoAPIKey string
	// Chutes API Key (env fallback)
	ChutesAPIKey string
	// OpenRouter API Key (env fallback)
	OpenRouterAPIKey string
	// InferX API Key (env fallback)
	InferXAPIKey string
	// Liquid AI API Key (env fallback)
	LiquidAPIKey string
	// App base URL (for invitation links)
	AppBaseURL string

	// BootstrapSecret is the one-time token a fresh install (zero users)
	// requires for its first, admin registration. Resolution order:
	// -bootstrap-secret / BOOTSTRAP_SECRET > <data-dir>/setup.key > generate
	// and persist. Instances that already have users never consult it.
	BootstrapSecret string

	// Encryption key for storing provider API keys in the DB.
	// If empty, an auto-generated key is persisted at AppEncryptionPath.
	AppEncryptionKey  string
	AppEncryptionPath string

	// Encryptor is initialised after Load() by InitEncryptor.
	Encryptor *secure.Encryptor

	// BaseSystemPrompt is the system prompt used for chat conversations.
	// Defaults to the prompt from prompts.ts.
	// Override via BASE_SYSTEM_PROMPT env var or BASE_SYSTEM_PROMPT_PATH file.
	BaseSystemPrompt string

	// DailyTokenQuota caps tokens per user per day (0 = unlimited).
	DailyTokenQuota int64

	// TitleGenerationSystemPrompt is the system prompt used for generating
	// chat titles. Defaults to the prompt from prompts.ts.
	// Override via TITLE_GENERATION_SYSTEM_PROMPT env var
	// or TITLE_GENERATION_SYSTEM_PROMPT_PATH file.
	TitleGenerationSystemPrompt string
}

func Load() (*Config, error) {
	cfg := &Config{}
	flag.StringVar(&cfg.Addr, "addr", "", "listen address")
	flag.StringVar(&cfg.Port, "port", "", "listen port")
	flag.StringVar(&cfg.DataDir, "data-dir", "", "data directory")
	flag.StringVar(&cfg.StaticDir, "static-dir", "", "dev static dir")
	flag.StringVar(&cfg.AppBaseURL, "app-base-url", "", "public base URL for invitation links (fallback: APP_BASE_URL env)")
	flag.StringVar(&cfg.BootstrapSecret, "bootstrap-secret", "", "setup token required for the first registration on a fresh install (falls back to BOOTSTRAP_SECRET or <data-dir>/setup.key)")
	flag.Parse()

	if cfg.Addr == "" {
		cfg.Addr = strings.TrimSpace(os.Getenv("ADDR"))
	}
	if cfg.Port == "" {
		cfg.Port = strings.TrimSpace(os.Getenv("PORT"))
	}
	if cfg.Addr == "" {
		port := strings.TrimSpace(cfg.Port)
		if port == "" {
			port = ":5176"
		} else if strings.HasPrefix(port, ":") {
			// port already has a leading colon
		} else {
			port = ":" + port
		}
		cfg.Addr = port
	}

	if cfg.DataDir == "" {
		cfg.DataDir = strings.TrimSpace(os.Getenv("DATA_DIR"))
	}
	if cfg.DataDir == "" {
		execPath, err := os.Executable()
		if err != nil {
			return nil, fmt.Errorf("resolve executable path: %w", err)
		}
		cfg.DataDir = filepath.Join(filepath.Dir(execPath), "data")
	}
	absDataDir, err := filepath.Abs(cfg.DataDir)
	if err != nil {
		return nil, fmt.Errorf("resolve data dir: %w", err)
	}
	cfg.DataDir = absDataDir

	if cfg.StaticDir == "" {
		cfg.StaticDir = strings.TrimSpace(os.Getenv("STATIC_DIR"))
	}
	if cfg.StaticDir != "" {
		absStaticDir, err := filepath.Abs(cfg.StaticDir)
		if err != nil {
			return nil, fmt.Errorf("resolve static dir: %w", err)
		}
		cfg.StaticDir = absStaticDir
	}

	cfg.AppEncryptionPath = filepath.Join(cfg.DataDir, "app.key")
	cfg.AppEncryptionKey = strings.TrimSpace(os.Getenv("APP_ENCRYPTION_KEY"))

	cfg.OpenCodeGoAPIKey = strings.TrimSpace(os.Getenv("OPENCODEGO_API_KEY"))
	cfg.ChutesAPIKey = strings.TrimSpace(os.Getenv("CHUTES_API_KEY"))
	cfg.OpenRouterAPIKey = strings.TrimSpace(os.Getenv("OPENROUTER_API_KEY"))
	cfg.InferXAPIKey = strings.TrimSpace(os.Getenv("INFERX_API_KEY"))
	cfg.LiquidAPIKey = strings.TrimSpace(os.Getenv("LIQUID_API_KEY"))
	if cfg.AppBaseURL == "" {
		cfg.AppBaseURL = os.Getenv("APP_BASE_URL")
	}
	cfg.AppBaseURL = strings.TrimSpace(cfg.AppBaseURL)
	if cfg.BootstrapSecret == "" {
		cfg.BootstrapSecret = strings.TrimSpace(os.Getenv("BOOTSTRAP_SECRET"))
	}
	if raw := strings.TrimSpace(os.Getenv("DAILY_TOKEN_QUOTA")); raw != "" {
		if n, perr := strconv.ParseInt(raw, 10, 64); perr == nil && n >= 0 {
			cfg.DailyTokenQuota = n
		} else {
			slog.Warn("invalid DAILY_TOKEN_QUOTA; ignoring it (quota unlimited)", "value", raw)
		}
	}

	// System prompts — env var > file path > default
	cfg.BaseSystemPrompt = loadPrompt("BASE_SYSTEM_PROMPT", defaultBaseSystemPrompt)
	cfg.TitleGenerationSystemPrompt = loadPrompt("TITLE_GENERATION_SYSTEM_PROMPT", defaultTitleGenerationSystemPrompt)

	return cfg, nil
}

// loadPrompt loads a prompt from an environment variable or file.
// Priority: env var > file path env var > default.
func loadPrompt(envName, defaultPrompt string) string {
	if v := strings.TrimSpace(os.Getenv(envName)); v != "" {
		return v
	}
	if path := strings.TrimSpace(os.Getenv(envName + "_PATH")); path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			slog.Warn("failed to read prompt file; using default prompt", "path", path, "error", err)
		} else if len(data) > 0 {
			return string(data)
		}
	}
	return defaultPrompt
}

// InitEncryptor creates the Encryptor from the configured env key or app.key file.
func (cfg *Config) InitEncryptor() error {
	enc, err := secure.NewEncryptorFromConfig(cfg.AppEncryptionKey, cfg.AppEncryptionPath)
	if err != nil {
		return fmt.Errorf("init encryptor: %w", err)
	}
	cfg.Encryptor = enc
	return nil
}
