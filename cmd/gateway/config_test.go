package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const sample = `listen: 127.0.0.1:8888
policy: isolated
routes:
  - name: reports
    path: /reports
    upstream: https://localhost:8082
    timeout: 500ms
    limit: 2
`

func configFile(t *testing.T, data string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "gateway.yaml")
	if err := os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestExampleMatchesLegacyDefaults(t *testing.T) {
	legacy, err := parseConfig(nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := parseConfig([]string{"-config", filepath.Join("..", "..", "gateway.example.yaml")})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != legacy.Listen || cfg.Policy != legacy.Policy || !slices.Equal(cfg.Routes, legacy.Routes) {
		t.Fatalf("example %+v differs from legacy defaults %+v", cfg, legacy)
	}
}

func TestConfigPrecedence(t *testing.T) {
	file := configFile(t, sample)
	cfg, err := parseConfig([]string{"-config", file})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != "127.0.0.1:8888" || cfg.Routes[0].Timeout != 500*time.Millisecond || cfg.Routes[0].Limit != 2 {
		t.Fatal(cfg)
	}
	cfg, err = parseConfig([]string{"-listen=127.0.0.1:8080", "-config", file})
	if err != nil || cfg.Listen != "127.0.0.1:8080" {
		t.Fatal(cfg, err)
	}
	for _, arg := range []string{"-policy=isolated", "-timeout=10s", "-shared-limit=2", "-report-limit=1", "-account-limit=1", "-account-url=http://localhost", "-report-url=http://localhost"} {
		if _, err := parseConfig([]string{"-config", file, arg}); err == nil || !strings.Contains(err.Error(), "cannot be combined") {
			t.Errorf("%s: %v", arg, err)
		}
	}
	cfg, err = parseConfig([]string{"-report-limit=5", "-timeout=1s"})
	if err != nil || cfg.Policy != "isolated" || cfg.Routes[0].Limit != 1 || cfg.Routes[1].Limit != 5 || cfg.Routes[1].Timeout != time.Second {
		t.Fatal(cfg, err)
	}
}

func TestInvalidConfig(t *testing.T) {
	for _, change := range [][2]string{
		{"8888", "65536"}, {"127.0.0.1:8888", "localhost"}, {"isolated", "unknown"}, {"isolated", "shared"},
		{"500ms", "0s"}, {"500ms", "slow"}, {"limit: 2", "limit: 0"}, {"limit: 2", "limti: 2"},
		{"https://localhost:8082", "ftp://host"}, {"localhost:8082", "host:99999"}, {"localhost:8082", "host/path"},
		{"/reports", "/reports/"}, {"/reports", "/{route}"}, {"routes:", "unknown: true\nroutes:"},
	} {
		file := configFile(t, strings.Replace(sample, change[0], change[1], 1))
		if _, err := parseConfig([]string{"-config", file}); err == nil {
			t.Errorf("accepted %q", change[1])
		}
	}
	for _, data := range []string{
		sample + "---\n" + sample,
		sample + "  - {name: reports, path: /other, upstream: http://host, timeout: 1s, limit: 1}",
		sample + "  - {name: other, path: /reports, upstream: http://host, timeout: 1s, limit: 1}",
		"listen: localhost:8080\npolicy: unlimited\nroutes: []",
	} {
		if _, err := parseConfig([]string{"-config", configFile(t, data)}); err == nil {
			t.Errorf("accepted invalid config %s", data)
		}
	}
}

func TestYAMLRouting(t *testing.T) {
	backend := func(name string) string {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, name+r.URL.RequestURI()) }))
		t.Cleanup(s.Close)
		return s.URL
	}
	file := configFile(t, fmt.Sprintf(`listen: localhost:8080
policy: shared
shared_limit: 2
routes:
  - {name: accounts, path: /accounts, upstream: %s, timeout: 5s}
  - {name: reports, path: /reports, upstream: %s, timeout: 5s}
  - {name: archive, path: /reports/archive, upstream: %s, timeout: 5s}
`, backend("accounts"), backend("reports"), backend("archive")))
	cfg, err := parseConfig([]string{"-config", file})
	if err != nil {
		t.Fatal(err)
	}
	handler := buildHandler(cfg.Routes, cfg.Policy, cfg.SharedLimit)
	for target, name := range map[string]string{"/accounts": "accounts", "/reports": "reports", "/reports/42": "reports", "/reports/archive": "archive", "/reports/archive/42?q=1": "archive", "/reports/archive-old": "reports", "/reports-old": ""} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
		if name == "" {
			if w.Code != 404 {
				t.Errorf("%s got %d", target, w.Code)
			}
		} else if w.Code != 200 || w.Body.String() != name+target {
			t.Errorf("%s got %d %q", target, w.Code, w.Body.String())
		}
	}
}
