package main

import (
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"

	"go.yaml.in/yaml/v3"
)

type Config struct {
	RequestLogging bool          `yaml:"request_logging"`
	Listen         string        `yaml:"listen"`
	Policy         string        `yaml:"policy"`
	SharedLimit    int           `yaml:"shared_limit"`
	Routes         []RouteConfig `yaml:"routes"`
}

type RouteConfig struct {
	Name     string        `yaml:"name"`
	Path     string        `yaml:"path"`
	Upstream string        `yaml:"upstream"`
	Timeout  time.Duration `yaml:"timeout"`
	Limit    int           `yaml:"limit"`
}

func parseConfig(args []string) (Config, error) {
	fs := flag.NewFlagSet("gateway", flag.ContinueOnError)
	file := fs.String("config", "", "YAML configuration file (only -listen may override it)")
	policy := fs.String("policy", "isolated", "Admission policy: shared, isolated or unlimited")
	sharedLimit := fs.Int("shared-limit", 2, "Shared concurrency limit")
	accountLimit := fs.Int("account-limit", 1, "Account concurrency limit")
	reportLimit := fs.Int("report-limit", 1, "Report concurrency limit")
	timeout := fs.Duration("timeout", 10*time.Second, "Forwarding deadline")
	listenAddr := fs.String("listen", "127.0.0.1:8080", "Gateway listening address")
	accountURL := fs.String("account-url", "http://127.0.0.1:8081", "Account backend URL")
	reportURL := fs.String("report-url", "http://127.0.0.1:8082", "Report backend URL")

	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}
	if fs.NArg() != 0 {
		return Config{}, fmt.Errorf("unexpected positional arguments")
	}

	// Visit reports only explicit flags, including values equal to their defaults.
	explicit := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
	cfg := Config{RequestLogging: true}
	if explicit["config"] {
		for name := range explicit {
			if name != "config" && name != "listen" {
				return Config{}, fmt.Errorf("-%s cannot be combined with -config", name)
			}
		}
		f, err := os.Open(*file)
		if err != nil {
			return Config{}, err
		}
		defer f.Close()
		dec := yaml.NewDecoder(f)
		dec.KnownFields(true)
		if err := dec.Decode(&cfg); err != nil {
			return Config{}, fmt.Errorf("decode config: %w", err)
		}
		if err := dec.Decode(new(any)); err != io.EOF {
			return Config{}, fmt.Errorf("expected a single YAML document")
		}
		if explicit["listen"] {
			cfg.Listen = *listenAddr
		}
	} else {
		cfg = Config{RequestLogging: true, Listen: *listenAddr, Policy: *policy, SharedLimit: *sharedLimit, Routes: []RouteConfig{
			{Name: "accounts", Path: "/accounts", Upstream: *accountURL, Timeout: *timeout, Limit: *accountLimit},
			{Name: "reports", Path: "/reports", Upstream: *reportURL, Timeout: *timeout, Limit: *reportLimit},
		}}
	}
	return cfg, cfg.validate()
}

func (cfg Config) validate() error {
	host, port, err := net.SplitHostPort(cfg.Listen)
	if err != nil || (host != "" && !validHost(host)) || (port != "0" && !validPort(port)) {
		return fmt.Errorf("listen must be a valid host:port")
	}
	switch cfg.Policy {
	case "shared":
		if cfg.SharedLimit <= 0 {
			return fmt.Errorf("shared policy requires a positive shared_limit")
		}
	case "isolated", "unlimited":
	default:
		return fmt.Errorf("unsupported policy %q", cfg.Policy)
	}
	if cfg.SharedLimit < 0 {
		return fmt.Errorf("negative shared_limit")
	}
	if len(cfg.Routes) == 0 {
		return fmt.Errorf("at least one route is required")
	}
	names, paths := map[string]bool{}, map[string]bool{}
	for i, r := range cfg.Routes {
		if strings.TrimSpace(r.Name) == "" || names[r.Name] {
			return fmt.Errorf("route %d: missing or duplicate name", i+1)
		}
		names[r.Name] = true
		if !strings.HasPrefix(r.Path, "/") || path.Clean(r.Path) != r.Path || paths[r.Path] ||
			strings.ContainsAny(r.Path, "{}%?# \\") || strings.IndexFunc(r.Path, unicode.IsControl) >= 0 {
			return fmt.Errorf("route %q: invalid or duplicate path", r.Name)
		}
		paths[r.Path] = true
		if !validOrigin(r.Upstream) {
			return fmt.Errorf("route %q: invalid upstream origin", r.Name)
		}
		if r.Timeout <= 0 {
			return fmt.Errorf("route %q: timeout must be positive", r.Name)
		}
		if r.Limit < 0 || (cfg.Policy == "isolated" && r.Limit == 0) {
			return fmt.Errorf("route %q: invalid limit", r.Name)
		}
	}
	return nil
}

func validOrigin(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil ||
		(u.Path != "" && u.Path != "/") || strings.ContainsAny(raw, "?#") || !validHost(u.Hostname()) {
		return false
	}
	if u.Port() != "" {
		return validPort(u.Port()) && u.Host == net.JoinHostPort(u.Hostname(), u.Port())
	}
	if strings.Contains(u.Hostname(), ":") {
		return u.Host == "["+u.Hostname()+"]"
	}
	return u.Host == u.Hostname()
}

func validPort(port string) bool {
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n > 0
}

func validHost(host string) bool {
	if net.ParseIP(host) != nil {
		return true
	}
	host = strings.TrimSuffix(host, ".")
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}
