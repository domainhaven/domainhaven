package config

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
)

// prefixes liest Netze für die Erwartungen der Tests.
func prefixes(t *testing.T, list ...string) []netip.Prefix {
	t.Helper()
	var out []netip.Prefix
	for _, s := range list {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}

func TestParseTrustedProxies(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		in   string
		want []string
	}{
		"empty":                      {"", nil},
		"blank entries":              {" , ,", nil},
		"ipv4 address":               {"192.0.2.10", []string{"192.0.2.10/32"}},
		"ipv4 network":               {"172.18.0.0/16", []string{"172.18.0.0/16"}},
		"ipv6 address":               {"2001:db8::10", []string{"2001:db8::10/128"}},
		"ipv6 network":               {"2001:db8:1::/48", []string{"2001:db8:1::/48"}},
		"several with spaces":        {" 172.18.0.0/16 ,192.0.2.10, 2001:db8::/32 ", []string{"172.18.0.0/16", "192.0.2.10/32", "2001:db8::/32"}},
		"duplicates":                 {"192.0.2.10, 192.0.2.10/32, ::ffff:192.0.2.10", []string{"192.0.2.10/32"}},
		"4in6 address":               {"::ffff:192.0.2.10", []string{"192.0.2.10/32"}},
		"4in6 network":               {"::ffff:192.0.2.0/120", []string{"192.0.2.0/24"}},
		"4in6 network of every ipv4": {"::ffff:0:0/96", []string{"0.0.0.0/0"}},
		"every address":              {"0.0.0.0/0, ::/0", []string{"0.0.0.0/0", "::/0"}},
		"upper case ipv6":            {"2001:DB8::A", []string{"2001:db8::a/128"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			want := prefixes(t, c.want...)

			// Act
			got, err := ParseTrustedProxies(c.in)

			// Assert
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("ParseTrustedProxies(%q) = %v, %v; want %v", c.in, got, err, want)
			}
		})
	}
}

func TestParseTrustedProxiesRefusesInvalidEntries(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"host name":          "proxy.internal",
		"ipv4 with port":     "192.0.2.10:443",
		"ipv6 in brackets":   "[2001:db8::10]",
		"ipv6 with port":     "[2001:db8::10]:443",
		"zone":               "fe80::1%eth0",
		"network with zone":  "fe80::%eth0/64",
		"prefix too long":    "192.0.2.0/33",
		"prefix missing":     "192.0.2.0/",
		"prefix not numeric": "192.0.2.0/x",
		"leading zeros":      "192.000.002.010",
		"range":              "192.0.2.1-192.0.2.9",
		"wildcard":           "192.0.2.*",
		"scheme":             "http://192.0.2.10",
		"host bits set":      "192.0.2.7/24",
		"ipv6 host bits set": "2001:db8::7/32",
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			got, err := ParseTrustedProxies("192.0.2.10, " + in)

			// Assert
			if err == nil || !strings.Contains(err.Error(), EnvTrustedProxies) || !strings.Contains(err.Error(), `"`+in+`"`) {
				t.Fatalf("ParseTrustedProxies(%q) = %v, %v; want an error that names %s and the entry", in, got, err, EnvTrustedProxies)
			}
		})
	}
}

func TestParseTrustedProxiesNamesTheNetworkForHostBits(t *testing.T) {
	t.Parallel()
	// Act
	_, err := ParseTrustedProxies("192.0.2.7/24")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "192.0.2.0/24") {
		t.Fatalf("err = %v; want the network 192.0.2.0/24 as the fix", err)
	}
}

func TestParseTrustedProxiesReportsEveryInvalidEntry(t *testing.T) {
	t.Parallel()
	// Act
	_, err := ParseTrustedProxies("192.0.2.10:443, 172.18.0.0/16, proxy.internal")

	// Assert
	if err == nil || !strings.Contains(err.Error(), `"192.0.2.10:443"`) || !strings.Contains(err.Error(), `"proxy.internal"`) ||
		strings.Contains(err.Error(), `"172.18.0.0/16"`) {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadReadsTrustedProxiesFromTheEnvironment(t *testing.T) {
	t.Parallel()
	// Arrange
	getenv := env(map[string]string{EnvTrustedProxies: "172.18.0.0/16, 192.0.2.10"})

	// Act
	cfg, err := Load("/data", getenv, files(nil))

	// Assert
	if want := prefixes(t, "172.18.0.0/16", "192.0.2.10/32"); err != nil || !slices.Equal(cfg.TrustedProxies, want) {
		t.Fatalf("TrustedProxies = %v, %v; want %v", cfg.TrustedProxies, err, want)
	}
}

func TestLoadWithoutTrustedProxiesTrustsNoOne(t *testing.T) {
	t.Parallel()
	// Act
	cfg, err := Load("/data", env(nil), files(nil))

	// Assert
	if err != nil || cfg.TrustedProxies != nil {
		t.Fatalf("TrustedProxies = %v, %v; want none", cfg.TrustedProxies, err)
	}
}

func TestLoadRefusesInvalidTrustedProxies(t *testing.T) {
	t.Parallel()
	// Arrange
	getenv := env(map[string]string{EnvTrustedProxies: "172.18.0.1/16"})

	// Act
	_, err := Load("/data", getenv, files(nil))

	// Assert
	if err == nil || !strings.Contains(err.Error(), EnvTrustedProxies) {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadTakesTrustedProxiesNotFromTheConfigFile(t *testing.T) {
	t.Parallel()
	// Act
	_, err := Load("/data", env(nil), files(map[string]string{"/data/config.json": `{"trusted_proxies": "0.0.0.0/0"}`}))

	// Assert
	if err == nil {
		t.Fatal("config.json with trusted_proxies was accepted; the list comes from the environment only")
	}
}

func TestTrustedProxiesIsReserved(t *testing.T) {
	t.Parallel()
	// Assert
	if !slices.Contains(ReservedEnv, EnvTrustedProxies) {
		t.Fatalf("%s is not in ReservedEnv", EnvTrustedProxies)
	}
}

func TestTrustedProxiesForEveryAddress(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		in   string
		want []string
	}{
		"none":               {"", nil},
		"proxies only":       {"172.18.0.0/16, 2001:db8::/32", nil},
		"every ipv4":         {"172.18.0.0/16, 0.0.0.0/0", []string{"0.0.0.0/0"}},
		"every ipv6":         {"::/0", []string{"::/0"}},
		"both":               {"0.0.0.0/0, ::/0", []string{"0.0.0.0/0", "::/0"}},
		"every ipv4 as 4in6": {"::ffff:0:0/96", []string{"0.0.0.0/0"}},
		"half of ipv4":       {"0.0.0.0/1", nil},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			trusted, err := ParseTrustedProxies(c.in)
			if err != nil {
				t.Fatal(err)
			}
			cfg := Config{TrustedProxies: trusted}

			// Act
			got := cfg.TrustedProxiesForEveryAddress()

			// Assert
			if want := prefixes(t, c.want...); !slices.Equal(got, want) {
				t.Fatalf("TrustedProxiesForEveryAddress() = %v, want %v", got, want)
			}
		})
	}
}

func TestTrustedProxiesTooWide(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		in   string
		want []string
	}{
		"none":                    {"", nil},
		"docker networks":         {"172.18.0.0/16, 192.0.2.7, 2001:db8::/32, fd00:1::/64", nil},
		"ipv4 at the limit":       {"10.0.0.0/8", nil},
		"ipv4 wider than /8":      {"10.0.0.0/8, 8.0.0.0/7", []string{"8.0.0.0/7"}},
		"halves of ipv4":          {"0.0.0.0/1, 128.0.0.0/1", []string{"0.0.0.0/1", "128.0.0.0/1"}},
		"halves of ipv6":          {"::/1, 8000::/1", []string{"::/1", "8000::/1"}},
		"ipv6 wider than /32":     {"2001:db8::/32, fc00::/7", []string{"fc00::/7"}},
		"4in6 maps to ipv4 bits":  {"::ffff:10.0.0.0/104", nil},
		"every address separate":  {"0.0.0.0/0, ::/0", nil},
		"wide 4in6 is ipv4 range": {"::ffff:0.0.0.0/97", []string{"0.0.0.0/1"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			trusted, err := ParseTrustedProxies(c.in)
			if err != nil {
				t.Fatal(err)
			}
			cfg := Config{TrustedProxies: trusted}

			// Act
			got := cfg.TrustedProxiesTooWide()

			// Assert
			if want := prefixes(t, c.want...); !slices.Equal(got, want) {
				t.Fatalf("TrustedProxiesTooWide() = %v, want %v", got, want)
			}
		})
	}
}
