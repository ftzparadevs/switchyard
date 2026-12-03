// Package config loads the gateway's YAML configuration.
package config

import (
	"fmt"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Listen    string              `yaml:"listen"`
	Providers []Provider          `yaml:"providers"`
	Routes    map[string][]Route  `yaml:"routes"`
	Keys      []Key               `yaml:"keys"`
	Pricing   map[string]Price    `yaml:"pricing"`
	Retry     Retry               `yaml:"retry"`
	Breaker   Breaker             `yaml:"breaker"`
	Cache     Cache               `yaml:"cache"`
	Timeouts  Timeouts            `yaml:"timeouts"`
}

type Provider struct {
	Name             string        `yaml:"name"`
	Type             string        `yaml:"type"` // openai | anthropic | mock
	BaseURL          string        `yaml:"base_url"`
	APIKey           string        `yaml:"api_key"`
	DefaultMaxTokens int           `yaml:"default_max_tokens"`
	Latency          time.Duration `yaml:"latency"`     // mock only
	FailStatus       int           `yaml:"fail_status"` // mock only
}

type Route struct {
	Target string `yaml:"target"` // "provider/model"
}

type Key struct {
	Name      string   `yaml:"name"`
	Key       string   `yaml:"key"`
	RPM       int      `yaml:"rpm"`
	BudgetUSD float64  `yaml:"budget_usd"`
	Models    []string `yaml:"models"` // allowed aliases; empty means all
}

// Price is USD per million tokens.
type Price struct {
	Input  float64 `yaml:"input"`
	Output float64 `yaml:"output"`
}

type Retry struct {
	MaxAttempts int           `yaml:"max_attempts"`
	BaseBackoff time.Duration `yaml:"base_backoff"`
	MaxBackoff  time.Duration `yaml:"max_backoff"`
}

type Breaker struct {
	Threshold int           `yaml:"threshold"`
	Cooldown  time.Duration `yaml:"cooldown"`
}

type Cache struct {
	MaxEntries int           `yaml:"max_entries"`
	TTL        time.Duration `yaml:"ttl"`
}

type Timeouts struct {
	Upstream time.Duration `yaml:"upstream"`
}

// Load reads path, expands ${ENV_VARS} (so secrets stay out of the file) and validates.
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse([]byte(os.ExpandEnv(string(raw))))
}

func Parse(raw []byte) (*Config, error) {
	c := Config{
		Listen:   ":8080",
		Retry:    Retry{MaxAttempts: 2, BaseBackoff: 200 * time.Millisecond, MaxBackoff: 2 * time.Second},
		Breaker:  Breaker{Threshold: 5, Cooldown: 30 * time.Second},
		Cache:    Cache{MaxEntries: 10_000, TTL: 10 * time.Minute},
		Timeouts: Timeouts{Upstream: 120 * time.Second},
	}
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true) // a typo in the config should fail loudly, not be ignored
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	return &c, c.validate()
}

func (c *Config) validate() error {
	names := map[string]bool{}
	for _, p := range c.Providers {
		switch p.Type {
		case "openai", "anthropic", "mock":
		default:
			return fmt.Errorf("provider %q: unknown type %q", p.Name, p.Type)
		}
		if p.Name == "" || names[p.Name] {
			return fmt.Errorf("provider name %q is empty or duplicated", p.Name)
		}
		if p.Type != "mock" && p.BaseURL == "" {
			return fmt.Errorf("provider %q: base_url is required", p.Name)
		}
		names[p.Name] = true
	}
	for alias, rs := range c.Routes {
		if len(rs) == 0 {
			return fmt.Errorf("route %q has no targets", alias)
		}
		for _, r := range rs {
			prov, model, ok := strings.Cut(r.Target, "/")
			if !ok || model == "" || !names[prov] {
				return fmt.Errorf("route %q: target %q must be <known provider>/<model>", alias, r.Target)
			}
		}
	}
	if len(c.Keys) == 0 {
		return fmt.Errorf("at least one key is required: the gateway never runs open")
	}
	seen := map[string]bool{}
	for _, k := range c.Keys {
		if len(k.Key) < 16 {
			return fmt.Errorf("key %q: must be at least 16 characters (is the env var set?)", k.Name)
		}
		if seen[k.Key] {
			return fmt.Errorf("key %q: duplicated key value", k.Name)
		}
		seen[k.Key] = true
	}
	if c.Retry.MaxAttempts < 1 {
		return fmt.Errorf("retry.max_attempts must be >= 1")
	}
	return nil
}
