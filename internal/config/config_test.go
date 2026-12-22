package config

import (
	"strings"
	"testing"
	"time"
)

const sample = `
databases:
  reports:
    connection_string: postgres://db/reports
users:
  alice:
    api_key: abcdefghijklmnopqrstuvwxyz123456
    databases: [reports]
`

func TestDecode(t *testing.T) {
	cfg, err := decode(strings.NewReader(sample))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.QueryTimeout != 15*time.Second || cfg.Server.Listen != "127.0.0.1:8080" || cfg.Server.MaxRows != 500 {
		t.Errorf("unexpected defaults: %+v", cfg.Server)
	}
	if cfg.Users["alice"].Databases[0] != "reports" || cfg.Databases["reports"].ConnectionString != "postgres://db/reports" {
		t.Error("did not preserve database configuration")
	}
	cfg, err = decode(strings.NewReader(sample + "server: {query_timeout: 2s, max_rows: 10}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.QueryTimeout != 2*time.Second || cfg.Server.MaxRows != 10 || cfg.Server.MaxConcurrentQueries != 8 {
		t.Errorf("unexpected settings: %+v", cfg.Server)
	}
}

func TestInvalidConfig(t *testing.T) {
	for name, input := range map[string]string{
		"empty":            "",
		"unknown field":    sample + "server: {qery_timeout: 1s}",
		"invalid type":     sample + "server: {max_rows: secret-value}",
		"bad port":         sample + "server: {listen: 'localhost:99999'}",
		"negative timeout": sample + "server: {query_timeout: -1s}",
		"unbounded rows":   sample + "server: {max_rows: 0}",
		"extra document":   sample + "---\n{}",
		"missing key":      strings.Replace(sample, "api_key: abcdefghijklmnopqrstuvwxyz123456", "", 1),
		"short key":        strings.Replace(sample, "abcdefghijklmnopqrstuvwxyz123456", "weak", 1),
		"missing database": strings.Replace(sample, "[reports]", "[unknown]", 1),
		"no grants":        strings.Replace(sample, "[reports]", "[]", 1),
		"duplicate grant":  strings.Replace(sample, "[reports]", "[reports,reports]", 1),
		"empty dsn":        strings.Replace(sample, "postgres://db/reports", "''", 1),
		"duplicate key":    sample + "  bob: {api_key: abcdefghijklmnopqrstuvwxyz123456, databases: [reports]}",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := decode(strings.NewReader(input))
			if err == nil {
				t.Fatal("invalid configuration accepted")
			}
			if strings.Contains(err.Error(), "secret-value") || strings.Contains(err.Error(), "abcdefghijklmnopqrstuvwxyz") {
				t.Error("configuration error disclosed a secret")
			}
		})
	}
}
