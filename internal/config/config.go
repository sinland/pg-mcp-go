// Package config loads the server's single YAML configuration.
package config

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config holds the server settings, database aliases and user grants.
type Config struct {
	Server    Server              `yaml:"server"`
	Databases map[string]Database `yaml:"databases"`
	Users     map[string]User     `yaml:"users"`
}

// Server controls the listener and per-database query limits.
type Server struct {
	Listen               string        `yaml:"listen"`
	QueryTimeout         time.Duration `yaml:"query_timeout"`
	MaxRows              int           `yaml:"max_rows"`
	MaxConcurrentQueries int           `yaml:"max_concurrent_queries"`
}

// Database contains the PostgreSQL settings for one alias.
type Database struct {
	ConnectionString string `yaml:"connection_string"`
}

// User associates a bearer key with an explicit list of database aliases.
type User struct {
	APIKey    string   `yaml:"api_key"`
	Databases []string `yaml:"databases"`
}

// Load reads and validates one YAML document, applying defaults to omitted settings.
func Load(path string) (*Config, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open config: %w", err)
	}
	defer func() { _ = file.Close() }()
	return decode(file)
}

func decode(r io.Reader) (*Config, error) {
	cfg := &Config{Server: Server{
		Listen:               "127.0.0.1:8080",
		QueryTimeout:         15 * time.Second,
		MaxRows:              500,
		MaxConcurrentQueries: 8,
	}}
	dec := yaml.NewDecoder(r)
	dec.KnownFields(true)
	// YAML errors may quote the offending line, including credentials.
	if err := dec.Decode(cfg); err != nil {
		return nil, errors.New("invalid YAML configuration: check syntax, types and field names")
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, errors.New("expected exactly one YAML document")
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (cfg *Config) validate() error {
	_, port, err := net.SplitHostPort(cfg.Server.Listen)
	if _, portErr := strconv.ParseUint(port, 10, 16); err != nil || portErr != nil {
		return errors.New("server.listen must be a host:port address")
	}
	if cfg.Server.QueryTimeout < time.Millisecond || cfg.Server.QueryTimeout > time.Hour {
		return errors.New("query_timeout must be between 1ms and 1h")
	}
	if cfg.Server.MaxRows < 1 || cfg.Server.MaxConcurrentQueries < 1 {
		return errors.New("max_rows and max_concurrent_queries must be positive")
	}
	if len(cfg.Databases) == 0 || len(cfg.Users) == 0 {
		return errors.New("at least one database and one user are required")
	}
	for name, db := range cfg.Databases {
		if name == "" || strings.TrimSpace(name) != name || strings.TrimSpace(db.ConnectionString) == "" {
			return errors.New("each database requires a name and a connection_string")
		}
	}
	return cfg.validateUsers()
}

func (cfg *Config) validateUsers() error {
	keys := make(map[string]bool)
	for name, user := range cfg.Users {
		if name == "" || strings.TrimSpace(name) != name {
			return errors.New("each user requires a name")
		}
		if len(user.APIKey) < 32 || strings.IndexFunc(user.APIKey, func(r rune) bool {
			return r < '!' || r > '~'
		}) >= 0 {
			return fmt.Errorf("user %q requires an api_key of at least 32 visible ASCII characters", name)
		}
		if keys[user.APIKey] {
			return errors.New("each user must have a unique api_key")
		}
		keys[user.APIKey] = true
		if len(user.Databases) == 0 {
			return fmt.Errorf("user %q requires a nonempty databases list", name)
		}
		seen := make(map[string]bool)
		for _, alias := range user.Databases {
			if _, ok := cfg.Databases[alias]; !ok || seen[alias] {
				return fmt.Errorf("user %q has an unknown or duplicate database", name)
			}
			seen[alias] = true
		}
	}
	return nil
}
