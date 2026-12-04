// Package config reads the connector settings: a file of "name = value" lines, then
// VOICEMAILDETECTOR_* environment variables, which win.
package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// DefaultPath is where setup writes the settings.
const DefaultPath = "/etc/voicemaildetector/config"

// DefaultSocket is where the service listens for calls from the dialplan.
const DefaultSocket = "/run/voicemaildetector/agi.sock"

// Config is everything the service needs.
type Config struct {
	// Key is the API key, vd_….
	Key string
	// API is host:port for TLS, or http://host:port for a plaintext local API.
	API string
	// Socket is the Unix socket the dialplan side connects to.
	Socket string
	// SocketGroup may connect to Socket; Asterisk runs as this group.
	SocketGroup string
	// OnError is the status given when no verdict could be had: NOTSURE, HUMAN or MACHINE.
	OnError string
	// DecisionTimeoutMs is used when the dialplan gives none.
	DecisionTimeoutMs int
	// Connections is how many connections to the API calls are spread over.
	Connections int
}

// Default returns the settings used where nothing else is given.
func Default() Config {
	return Config{
		API:               "api.voicemaildetector.com:443",
		Socket:            DefaultSocket,
		SocketGroup:       "asterisk",
		OnError:           "NOTSURE",
		DecisionTimeoutMs: 5000,
		Connections:       2,
	}
}

var names = map[string]func(*Config, string) error{
	"key":                 func(c *Config, v string) error { c.Key = v; return nil },
	"api":                 func(c *Config, v string) error { c.API = v; return nil },
	"socket":              func(c *Config, v string) error { c.Socket = v; return nil },
	"socket_group":        func(c *Config, v string) error { c.SocketGroup = v; return nil },
	"on_error":            func(c *Config, v string) error { c.OnError = strings.ToUpper(v); return nil },
	"decision_timeout_ms": func(c *Config, v string) error { return atoi(v, &c.DecisionTimeoutMs) },
	"connections":         func(c *Config, v string) error { return atoi(v, &c.Connections) },
}

// Load reads path, if it exists, and the environment.
func Load(path string) (Config, error) {
	c := Default()
	if f, err := os.Open(path); err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		for n := 1; sc.Scan(); n++ {
			line := strings.TrimSpace(sc.Text())
			if line == "" || line[0] == '#' {
				continue
			}
			name, value, ok := strings.Cut(line, "=")
			set, known := names[strings.TrimSpace(name)]
			if !ok || !known {
				return c, fmt.Errorf("%s:%d: expected one of the known settings as name = value", path, n)
			}
			if err := set(&c, strings.TrimSpace(value)); err != nil {
				return c, fmt.Errorf("%s:%d: %w", path, n, err)
			}
		}
		if err := sc.Err(); err != nil {
			return c, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return c, err
	}
	for name, set := range names {
		if v, ok := os.LookupEnv("VOICEMAILDETECTOR_" + strings.ToUpper(name)); ok {
			if err := set(&c, v); err != nil {
				return c, fmt.Errorf("VOICEMAILDETECTOR_%s: %w", strings.ToUpper(name), err)
			}
		}
	}
	return c, c.Validate()
}

// Validate checks the values that can be wrong.
func (c Config) Validate() error {
	switch c.OnError {
	case "NOTSURE", "HUMAN", "MACHINE":
	default:
		return fmt.Errorf("on_error must be NOTSURE, HUMAN or MACHINE, not %q", c.OnError)
	}
	if c.DecisionTimeoutMs < 3000 || c.DecisionTimeoutMs > 30000 {
		return errors.New("decision_timeout_ms must be between 3000 and 30000")
	}
	if c.Connections < 1 || c.Connections > 64 {
		return errors.New("connections must be between 1 and 64")
	}
	return nil
}

func atoi(v string, dst *int) error {
	n, err := strconv.Atoi(v)
	if err != nil {
		return fmt.Errorf("%q is not a whole number", v)
	}
	*dst = n
	return nil
}
