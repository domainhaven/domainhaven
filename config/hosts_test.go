package config

import (
	"slices"
	"strings"
	"testing"
)

func TestParseAllowedHosts(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		in   string
		want []string
	}{
		"empty":             {"", nil},
		"blank":             {" , ,", nil},
		"one":               {"domains.portfolio.test", []string{"domains.portfolio.test"}},
		"several":           {"domains.portfolio.test, domainhaven ,dh.internal", []string{"domains.portfolio.test", "domainhaven", "dh.internal"}},
		"upper case":        {"Domains.Portfolio.TEST", []string{"domains.portfolio.test"}},
		"final dot":         {"domains.portfolio.test.", []string{"domains.portfolio.test"}},
		"duplicates":        {"a.example,A.example,a.example.", []string{"a.example"}},
		"underscore":        {"domainhaven_app", []string{"domainhaven_app"}},
		"digits and dashes": {"dh-01.example", []string{"dh-01.example"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			got, err := ParseAllowedHosts(c.in)

			// Assert
			if err != nil || !slices.Equal(got, c.want) {
				t.Fatalf("ParseAllowedHosts(%q) = %v, %v; want %v", c.in, got, err, c.want)
			}
		})
	}
}

func TestParseAllowedHostsRefusesEverythingButNames(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"scheme":           "https://domains.portfolio.test",
		"port":             "domains.portfolio.test:8443",
		"path":             "domains.portfolio.test/ui",
		"wildcard":         "*.portfolio.test",
		"space":            "domains portfolio.test",
		"ipv6":             "::1",
		"ipv6 in brackets": "[::1]",
		"leading dash":     "-domains.portfolio.test",
		"empty label":      "domains..portfolio.test",
		"too long":         strings.Repeat("a", 254),
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			got, err := ParseAllowedHosts("ok.example," + in)

			// Assert
			if err == nil || !strings.Contains(err.Error(), EnvAllowedHosts) {
				t.Fatalf("ParseAllowedHosts(%q) = %v, %v; want an error that names %s", in, got, err, EnvAllowedHosts)
			}
		})
	}
}

func TestParseAllowedHostsReportsEveryInvalidEntry(t *testing.T) {
	t.Parallel()
	// Act
	_, err := ParseAllowedHosts("a.example:80, b.example/x")

	// Assert
	if err == nil || !strings.Contains(err.Error(), `"a.example:80"`) || !strings.Contains(err.Error(), `"b.example/x"`) {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadReadsAllowedHostsFromTheEnvironment(t *testing.T) {
	t.Parallel()
	// Arrange
	getenv := env(map[string]string{EnvAllowedHosts: "Domains.Portfolio.test, domainhaven"})

	// Act
	cfg, err := Load("/data", getenv, files(nil))

	// Assert
	if err != nil || !slices.Equal(cfg.AllowedHosts, []string{"domains.portfolio.test", "domainhaven"}) {
		t.Fatalf("AllowedHosts = %v, err = %v", cfg.AllowedHosts, err)
	}
}

func TestLoadRefusesInvalidAllowedHosts(t *testing.T) {
	t.Parallel()
	// Arrange
	getenv := env(map[string]string{EnvAllowedHosts: "https://domains.portfolio.test"})

	// Act
	_, err := Load("/data", getenv, files(nil))

	// Assert
	if err == nil || !strings.Contains(err.Error(), EnvAllowedHosts) {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadRefusesAllowedHostsInConfigFile(t *testing.T) {
	t.Parallel()
	// Act
	_, err := Load("/data", env(nil), files(map[string]string{"/data/config.json": `{"allowed_hosts": "domains.portfolio.test"}`}))

	// Assert
	if err == nil {
		t.Fatal("config.json with allowed_hosts was accepted; the list comes from the environment only")
	}
}

func TestAllowedHostsIsReserved(t *testing.T) {
	t.Parallel()
	// Assert
	if !slices.Contains(ReservedEnv, EnvAllowedHosts) {
		t.Fatalf("%s is not in ReservedEnv", EnvAllowedHosts)
	}
}

func TestHostNames(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		baseURL string
		allowed []string
		want    []string
	}{
		"nothing set":          {"", nil, nil},
		"base url":             {"https://domains.portfolio.test", nil, []string{"domains.portfolio.test"}},
		"base url with port":   {"https://Domains.Portfolio.test:8443/ui", nil, []string{"domains.portfolio.test"}},
		"base url ipv6":        {"http://[2001:db8::1]:8080", nil, []string{"2001:db8::1"}},
		"allowed hosts":        {"", []string{"domainhaven"}, []string{"domainhaven"}},
		"both":                 {"https://domains.portfolio.test", []string{"domainhaven"}, []string{"domainhaven", "domains.portfolio.test"}},
		"same name in both":    {"https://domains.portfolio.test", []string{"domains.portfolio.test"}, []string{"domains.portfolio.test"}},
		"base url final dot":   {"https://domains.portfolio.test./", nil, []string{"domains.portfolio.test"}},
		"base url from config": {"http://dh.internal:8080", []string{"a.example", "b.example"}, []string{"a.example", "b.example", "dh.internal"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			cfg := Config{BaseURL: c.baseURL, AllowedHosts: c.allowed}

			// Act
			got := cfg.HostNames()

			// Assert
			if !slices.Equal(got, c.want) {
				t.Fatalf("HostNames() = %v, want %v", got, c.want)
			}
		})
	}
}

func TestHostNamesFollowBaseURLFromEnvironmentAndConfigFile(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		vars  map[string]string
		files map[string]string
	}{
		"environment": {map[string]string{EnvBaseURL: "https://domains.portfolio.test/"}, nil},
		"config.json": {nil, map[string]string{"/data/config.json": `{"base_url": "https://domains.portfolio.test"}`}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			cfg, err := Load("/data", env(c.vars), files(c.files))

			// Assert
			if err != nil || !slices.Equal(cfg.HostNames(), []string{"domains.portfolio.test"}) {
				t.Fatalf("HostNames() = %v, err = %v", cfg.HostNames(), err)
			}
		})
	}
}

// Die Namen unter .local, .lan, .home.arpa und .internal stehen bewusst da:
// Die Prüfung erkennt an ihrer Endung das lokale Netz.
func TestHTTPSAndPlainHTTPHost(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		baseURL string
		https   bool
		plain   string
	}{
		"not set":            {"", false, ""},
		"https":              {"https://domains.portfolio.test", true, ""},
		"http public name":   {"http://domains.portfolio.test:8080", false, "domains.portfolio.test"},
		"http public ip":     {"http://203.0.113.10", false, "203.0.113.10"},
		"http public ipv6":   {"http://[2001:db8::1]:8080", false, "2001:db8::1"},
		"http localhost":     {"http://localhost:8080", false, ""},
		"http dev localhost": {"http://dh.localhost", false, ""},
		"http loopback":      {"http://127.0.0.1:8080", false, ""},
		"http loopback ipv6": {"http://[::1]:8080", false, ""},
		"http private ip":    {"http://192.168.1.20:8080", false, ""},
		"http private ipv6":  {"http://[fd00::20]", false, ""},
		"http link-local":    {"http://169.254.10.1", false, ""},
		"http single label":  {"http://nas:8080", false, ""},
		"http mdns":          {"http://nas.local", false, ""},
		"http home.arpa":     {"http://dh.home.arpa", false, ""},
		"http internal":      {"http://dh.internal:8080", false, ""},
		"http lan final dot": {"http://dh.lan.", false, ""},
		"http lookalike":     {"http://local.portfolio.test", false, "local.portfolio.test"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			cfg := Config{BaseURL: c.baseURL}

			// Act
			https, plain := cfg.HTTPS(), cfg.PlainHTTPHost()

			// Assert
			if https != c.https || plain != c.plain {
				t.Errorf("HTTPS() = %v, PlainHTTPHost() = %q, want %v, %q", https, plain, c.https, c.plain)
			}
		})
	}
}
