package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

const DefaultMaxPendingRequests = 5

type Config struct {
	Listen             string `json:"listen"`
	Library            string `json:"library"`
	DB                 string `json:"db"`
	AdminToken         string `json:"admin_token"`
	MaxPendingRequests int    `json:"max_pending_requests"`
	LogFile            string `json:"log_file"`
}

func Defaults(configDir string) Config {
	return Config{
		Listen:             ":8080",
		DB:                 filepath.Join(configDir, "KaraokeList", "catalog.sqlite"),
		MaxPendingRequests: DefaultMaxPendingRequests,
		LogFile:            filepath.Join(configDir, "KaraokeList", "error.log"),
	}
}

// Resolve applies, from lowest to highest priority: defaults, config file,
// environment variables, command-line flags.
func Resolve(args []string, configDir string, stderr io.Writer) (Config, error) {
	cfg := Defaults(configDir)
	flags := flag.NewFlagSet("karaokelist", flag.ContinueOnError)
	flags.SetOutput(stderr)
	path := flags.String("config", "", "JSON config file (default: <user config dir>/KaraokeList/config.json, optional)")
	listen := flags.String("listen", cfg.Listen, "HTTP listen address")
	library := flags.String("library", "", "Root directory containing CDG+MP3 pairs")
	db := flags.String("db", cfg.DB, "SQLite catalog path")
	token := flags.String("admin-token", "", "Admin token; generated if omitted")
	maxPending := flags.Int("max-pending", cfg.MaxPendingRequests, "Max queued songs per user; 0 means unlimited")
	logFile := flags.String("log-file", cfg.LogFile, "Error log file")
	if err := flags.Parse(args); err != nil {
		return Config{}, err
	}
	set := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { set[f.Name] = true })

	explicit := set["config"]
	file := *path
	if !explicit {
		file = filepath.Join(configDir, "KaraokeList", "config.json")
	}
	if err := loadFile(file, !explicit, &cfg); err != nil {
		return Config{}, err
	}

	overrideString(&cfg.Library, os.Getenv("KARAOKE_LIBRARY"))
	overrideString(&cfg.AdminToken, os.Getenv("KARAOKE_ADMIN_TOKEN"))

	if set["listen"] {
		cfg.Listen = *listen
	}
	if set["library"] {
		cfg.Library = *library
	}
	if set["db"] {
		cfg.DB = *db
	}
	if set["admin-token"] {
		cfg.AdminToken = *token
	}
	if set["max-pending"] {
		cfg.MaxPendingRequests = *maxPending
	}
	if set["log-file"] {
		cfg.LogFile = *logFile
	}
	return cfg, cfg.Validate()
}

func (c Config) Validate() error {
	if c.Listen == "" {
		return errors.New("listen address is empty")
	}
	if c.DB == "" {
		return errors.New("db path is empty")
	}
	if c.MaxPendingRequests < 0 {
		return fmt.Errorf("max_pending_requests must be 0 or greater, got %d", c.MaxPendingRequests)
	}
	return nil
}

func loadFile(path string, optional bool, cfg *Config) error {
	data, err := os.ReadFile(path)
	if err != nil {
		if optional && errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read config %s: %w", path, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(cfg); err != nil {
		return fmt.Errorf("parse config %s: %w", path, err)
	}
	return nil
}

func overrideString(dst *string, value string) {
	if value != "" {
		*dst = value
	}
}
