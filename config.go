package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"time"
)

const configFileName = "docker-stats-exporter.conf"

// Config holds the effective exporter settings.
type Config struct {
	Port         int
	Interval     time.Duration
	LogLevel     Level
	BindAddress  string
	InstanceName string
	TestServer   bool

	IncludeStopped bool
}

// options maps command line flags to configuration file keys.
var options = []struct {
	flag, key, usage string
}{
	{"port", "PORT", "Port to expose metrics on (default: 9417)"},
	{"interval", "INTERVAL", "Collection interval in seconds (default: 15)"},
	{"log-level", "LOG_LEVEL", "Log level: DEBUG, INFO, WARN, ERROR (default: INFO)"},
	{"bind-address", "BIND_ADDRESS", "Address to bind to (default: 0.0.0.0)"},
	{"instance-name", "INSTANCE_NAME", "Instance name for metrics labels (default: hostname)"},
	{"include-stopped", "INCLUDE_STOPPED", "Also report stopped containers: true or false (default: false)"},
}

// loadConfig resolves the settings. In increasing order of precedence the
// sources are: built-in defaults, the INSTANCE_NAME environment variable, the
// default configuration file (if present), the --config file and command line
// flags. It returns flag.ErrHelp after printing the usage text to out.
func loadConfig(args []string, defaultFile string, out io.Writer) (Config, error) {
	var cfg Config

	flags := flag.NewFlagSet("docker-stats-exporter", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	for _, o := range options {
		flags.String(o.flag, "", o.usage)
	}
	configFile := flags.String("config", "", "Configuration file path")
	flags.BoolVar(&cfg.TestServer, "test-server", false, "Test HTTP server without Docker (for debugging)")

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printUsage(out)
		}
		return cfg, err
	}
	if flags.NArg() > 0 {
		return cfg, fmt.Errorf("unknown option: %s", flags.Arg(0))
	}
	set := map[string]string{}
	flags.Visit(func(f *flag.Flag) { set[f.Name] = f.Value.String() })

	values := map[string]string{
		"PORT":          "9417",
		"INTERVAL":      "15",
		"LOG_LEVEL":     "INFO",
		"BIND_ADDRESS":  "0.0.0.0",
		"INSTANCE_NAME": os.Getenv("INSTANCE_NAME"),

		"INCLUDE_STOPPED": "false",
	}

	if err := readConfigFile(defaultFile, values); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return cfg, err
	}
	if _, ok := set["config"]; ok {
		if err := readConfigFile(*configFile, values); err != nil {
			return cfg, err
		}
	}
	for _, o := range options {
		if v, ok := set[o.flag]; ok {
			values[o.key] = v
		}
	}

	port, err := strconv.Atoi(values["PORT"])
	if err != nil || port < 1 || port > 65535 {
		return cfg, fmt.Errorf("invalid port %q", values["PORT"])
	}
	cfg.Port = port

	seconds, err := strconv.ParseFloat(values["INTERVAL"], 64)
	// The bounds also reject NaN, infinity and durations that would overflow.
	if err != nil || !(seconds >= 0.001 && seconds <= 1e9) {
		return cfg, fmt.Errorf("invalid interval %q", values["INTERVAL"])
	}
	cfg.Interval = time.Duration(seconds * float64(time.Second))

	if cfg.IncludeStopped, err = strconv.ParseBool(values["INCLUDE_STOPPED"]); err != nil {
		return cfg, fmt.Errorf("invalid include-stopped value %q", values["INCLUDE_STOPPED"])
	}

	cfg.LogLevel = parseLevel(values["LOG_LEVEL"])
	cfg.BindAddress = values["BIND_ADDRESS"]
	cfg.InstanceName = values["INSTANCE_NAME"]
	if cfg.InstanceName == "" {
		if cfg.InstanceName, err = os.Hostname(); err != nil {
			return cfg, fmt.Errorf("determine hostname: %w", err)
		}
	}
	return cfg, nil
}

func printUsage(out io.Writer) {
	fmt.Fprintln(out, "Usage: docker-stats-exporter [OPTIONS]")
	fmt.Fprintln(out, "Options:")
	for _, o := range options {
		fmt.Fprintf(out, "  --%-22s %s\n", o.flag+" VALUE", o.usage)
	}
	fmt.Fprintf(out, "  --%-22s %s\n", "config FILE", "Configuration file path")
	fmt.Fprintf(out, "  --%-22s %s\n", "test-server", "Test HTTP server without Docker (for debugging)")
	fmt.Fprintf(out, "  --%-22s %s\n", "help", "Show this help message")
}

// readConfigFile merges the KEY=VALUE assignments of a file into values.
func readConfigFile(path string, values map[string]string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("config file: %w", err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for line := 1; scanner.Scan(); line++ {
		text := strings.TrimSpace(scanner.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		text = strings.TrimPrefix(text, "export ")
		key, raw, found := strings.Cut(text, "=")
		key = strings.TrimSpace(key)
		if !found || key == "" || strings.ContainsAny(key, " \t") {
			return fmt.Errorf("config file %s:%d: expected KEY=VALUE", path, line)
		}
		value, err := parseValue(raw)
		if err != nil {
			return fmt.Errorf("config file %s:%d: %w", path, line, err)
		}
		values[key] = value
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("config file %s: %w", path, err)
	}
	return nil
}

// parseValue handles the literal subset of shell syntax: unquoted, single
// quoted and double quoted values, optionally followed by a comment. Anything
// that would need a shell to evaluate is rejected rather than taken literally.
func parseValue(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}

	var value strings.Builder
	var rest string
	switch quote := raw[0]; quote {
	case '\'':
		inner, after, found := strings.Cut(raw[1:], "'")
		if !found {
			return "", errors.New("unterminated quote")
		}
		value.WriteString(inner)
		rest = after
	case '"':
		closed := false
		for i := 1; i < len(raw) && !closed; i++ {
			switch c := raw[i]; c {
			case '"':
				closed, rest = true, raw[i+1:]
			case '$', '`':
				return "", errors.New("shell expansion is not supported")
			case '\\':
				if i+1 < len(raw) && strings.IndexByte("\"\\$`", raw[i+1]) >= 0 {
					i++
				}
				value.WriteByte(raw[i])
			default:
				value.WriteByte(c)
			}
		}
		if !closed {
			return "", errors.New("unterminated quote")
		}
	default:
		end := strings.IndexAny(raw, " \t")
		if end < 0 {
			end = len(raw)
		}
		if strings.ContainsAny(raw[:end], "$`\"'\\;") {
			return "", errors.New("shell syntax is not supported in unquoted values")
		}
		value.WriteString(raw[:end])
		rest = raw[end:]
	}

	trimmed := strings.TrimSpace(rest)
	separated := rest != "" && (rest[0] == ' ' || rest[0] == '\t')
	if trimmed != "" && !(separated && strings.HasPrefix(trimmed, "#")) {
		return "", errors.New("unexpected text after value")
	}
	return value.String(), nil
}
