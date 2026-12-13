package main

import (
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "exporter.conf")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadConfigDefaults(t *testing.T) {
	t.Setenv("INSTANCE_NAME", "")
	cfg, err := loadConfig(nil, filepath.Join(t.TempDir(), "missing"), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	host, _ := os.Hostname()
	want := Config{Port: 9417, Interval: 15 * time.Second, LogLevel: LevelInfo, BindAddress: "0.0.0.0", InstanceName: host}
	if cfg != want {
		t.Errorf("got %+v, want %+v", cfg, want)
	}
}

func TestShippedConfigFile(t *testing.T) {
	if _, err := loadConfig(nil, configFileName, io.Discard); err != nil {
		t.Fatal(err)
	}
}

func TestLoadConfigPrecedence(t *testing.T) {
	t.Setenv("INSTANCE_NAME", "from-env")
	defaults := writeConfig(t, "PORT=1000\nINTERVAL=20\nLOG_LEVEL=\"WARN\"\n")
	custom := writeConfig(t, "PORT=2000\nINTERVAL=30\n")

	// Flags win regardless of their position relative to --config.
	cfg, err := loadConfig([]string{"--port", "3000", "--config", custom}, defaults, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	want := Config{Port: 3000, Interval: 30 * time.Second, LogLevel: LevelWarn, BindAddress: "0.0.0.0", InstanceName: "from-env"}
	if cfg != want {
		t.Errorf("got %+v, want %+v", cfg, want)
	}
}

func TestLoadConfigErrors(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	for _, args := range [][]string{
		{"--port", "0"},
		{"--port", "http"},
		{"--include-stopped", "maybe"},
		{"--interval", "0"},
		{"--interval", "NaN"},
		{"--interval", "+Inf"},
		{"--unknown"},
		{"stray"},
		{"--config", missing},
		{"--config", ""},
		{"--config", writeConfig(t, "not an assignment\n")},
	} {
		if _, err := loadConfig(args, missing, io.Discard); err == nil {
			t.Errorf("%q: expected an error", args)
		}
	}
	if _, err := loadConfig([]string{"--help"}, missing, io.Discard); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("--help: got %v", err)
	}
}

func TestParseValue(t *testing.T) {
	valid := map[string]string{
		``:                  "",
		`plain`:             "plain",
		`9417 # comment`:    "9417",
		`a#b`:               "a#b",
		`"two words"`:       "two words",
		`"say \"hi\"" # c`:  `say "hi"`,
		`'$literal' # note`: "$literal",
		`""`:                "",
	}
	for raw, want := range valid {
		got, err := parseValue(raw)
		if err != nil || got != want {
			t.Errorf("parseValue(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{`"open`, `'open`, `$HOME`, `"$(hostname)"`, `a b`, `"a"b`, `"a"#b`} {
		if got, err := parseValue(raw); err == nil {
			t.Errorf("parseValue(%q) = %q, expected an error", raw, got)
		}
	}
}
