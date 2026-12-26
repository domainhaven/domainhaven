package config

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestNotificationsAreOffByDefault(t *testing.T) {
	t.Parallel()
	// Act
	cfg, err := Load("/data", env(nil), files(nil))

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Notify.Enabled() || cfg.Notify.NtfyURL != DefaultNtfyURL || cfg.Notify.Days != nil || cfg.BaseURL != "" {
		t.Errorf("notify = %+v, base = %q", cfg.Notify, cfg.BaseURL)
	}
}

func TestNotificationsFromConfigFileAndEnvironment(t *testing.T) {
	t.Parallel()
	// Arrange
	file := `{"accounts": [], "base_url": "https://file.example", "ntfy_url": "https://file.example/ntfy/",
		"ntfy_topic": "file-topic", "ntfy_priority": "low", "ntfy_tags": "a, b", "notify_days": "7,30,7"}`
	vars := map[string]string{EnvNtfyTopic: "env_topic-1", EnvBaseURL: "http://dh.lan:8080/"}

	// Act
	cfg, err := Load("/data", env(vars), files(map[string]string{"/data/config.json": file}))

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	n := cfg.Notify
	if !n.Enabled() || n.Topic != "env_topic-1" || n.NtfyURL != "https://file.example/ntfy" || n.Priority != 2 ||
		!slices.Equal(n.Tags, []string{"a", "b"}) || !slices.Equal(n.Days, []int{30, 7}) {
		t.Errorf("notify = %+v", n)
	}
	if cfg.BaseURL != "http://dh.lan:8080" {
		t.Errorf("base = %q", cfg.BaseURL)
	}
}

func TestNotificationSettingsAreValidated(t *testing.T) {
	t.Parallel()
	// Arrange
	vars := map[string]string{
		EnvNtfyURL: "http://ntfy.example", EnvNtfyTopic: "has space secret-topic", EnvNtfyPriority: "loud",
		EnvNtfyTags: "ok,not ok", EnvNotifyDays: "x", EnvBaseURL: "ftp://dh.example",
	}

	// Act
	_, err := Load("/data", env(vars), files(nil))

	// Assert
	if err == nil {
		t.Fatal("want errors")
	}
	for _, want := range []string{"ntfy URL", "ntfy topic", "ntfy priority", "ntfy tag", "notify days", "base URL"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error misses %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "secret-topic") {
		t.Errorf("error shows the topic: %v", err)
	}
}

func TestParseNtfyURL(t *testing.T) {
	t.Parallel()
	for in, ok := range map[string]bool{
		"https://ntfy.sh":              true,
		"https://ntfy.example/base/":   true,
		"https://ntfy.example:8443":    true,
		"http://ntfy.example":          false,
		"ftp://ntfy.example":           false,
		"https://":                     false,
		"https://user:pw@ntfy.example": false,
		"https://ntfy.example/?x=1":    false,
		"https://ntfy.example/#f":      false,
		"https://ntfy.example/%zz":     false,
	} {
		got, err := ParseNtfyURL(in, ModeProd)
		if (err == nil) != ok {
			t.Errorf("ParseNtfyURL(%q) = %q, %v", in, got, err)
		}
		if err != nil && strings.Contains(err.Error(), "pw") {
			t.Errorf("error shows the password: %v", err)
		}
	}
}

func TestParseBaseURL(t *testing.T) {
	t.Parallel()
	for in, ok := range map[string]bool{
		"https://dh.example/":        true,
		"http://192.168.1.2:8080/dh": true,
		"dh.example":                 false,
		"https://u:p@dh.example":     false,
		"https://dh.example/?a":      false,
		"https://dh.example/%zz":     false,
	} {
		if _, err := ParseBaseURL(in); (err == nil) != ok {
			t.Errorf("ParseBaseURL(%q) = %v", in, err)
		}
	}
}

func TestParsePriority(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]int{"1": 1, "min": 1, "LOW": 2, "2": 2, "default": 3, "3": 3, "high": 4, "4": 4, "max": 5, "urgent": 5, "5": 5} {
		if got, err := ParsePriority(in); err != nil || got != want {
			t.Errorf("ParsePriority(%q) = %d, %v", in, got, err)
		}
	}
	if _, err := ParsePriority("6"); err == nil {
		t.Error("6 accepted")
	}
}

func TestParseTags(t *testing.T) {
	t.Parallel()
	// Act
	tags, err := ParseTags(" a ,, b+c ")
	_, tooMany := ParseTags(strings.Repeat("t,", 11))

	// Assert
	if err != nil || !slices.Equal(tags, []string{"a", "b+c"}) || tooMany == nil {
		t.Errorf("tags = %v, %v, too many = %v", tags, err, tooMany)
	}
}

func TestParseDays(t *testing.T) {
	t.Parallel()
	for in, want := range map[string][]int{"30, 14,7,1": {30, 14, 7, 1}, "0": {0}, "1,1,90": {90, 1}, "none": {}, "Off": {}} {
		got, err := ParseDays(in)
		if err != nil || !slices.Equal(got, want) || got == nil {
			t.Errorf("ParseDays(%q) = %v, %v", in, got, err)
		}
	}
	for _, in := range []string{"-1", "3651", "a", ","} {
		if _, err := ParseDays(in); err == nil {
			t.Errorf("ParseDays(%q) accepted", in)
		}
	}
}

func TestParseNtfyURLAllowsPlainHTTPOnlyInDev(t *testing.T) {
	t.Parallel()
	for in, ok := range map[string]bool{
		"https://ntfy.sh":            true,
		"http://ntfy.local":          true,
		"http://192.168.1.5:8080/nt": true,
		"http://":                    false,
		"ftp://ntfy.example":         false,
		"http://u:pw@ntfy.local":     false,
		"http://ntfy.local/?x=1":     false,
	} {
		// Act
		got, err := ParseNtfyURL(in, ModeDev)

		// Assert
		if (err == nil) != ok {
			t.Errorf("ParseNtfyURL(%q, dev) = %q, %v", in, got, err)
		}
		if err != nil && strings.Contains(err.Error(), "pw") {
			t.Errorf("error shows the password: %v", err)
		}
	}
}

func TestParseNtfyURLNamesDevForPlainHTTPInProd(t *testing.T) {
	t.Parallel()
	// Act
	_, err := ParseNtfyURL("http://ntfy.local", ModeProd)

	// Assert
	if err == nil || !strings.Contains(err.Error(), EnvMode+"=dev") {
		t.Fatalf("err = %v, want a hint to %s=dev", err, EnvMode)
	}
}

func TestOpenTopicWarns(t *testing.T) {
	cases := map[string]struct {
		n    Notify
		want bool
	}{
		"off":               {Notify{NtfyURL: DefaultNtfyURL}, false},
		"public, short":     {Notify{NtfyURL: DefaultNtfyURL, Topic: "short"}, true},
		"public, 16 chars":  {Notify{NtfyURL: DefaultNtfyURL, Topic: "0123456789abcdef"}, false},
		"own server, short": {Notify{NtfyURL: "https://ntfy.portfolio.test", Topic: "short"}, true},
		"own server, long":  {Notify{NtfyURL: "https://ntfy.portfolio.test", Topic: "0123456789abcdef"}, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			got := tc.n.OpenTopicWarns()

			// Assert
			if got != tc.want {
				t.Errorf("OpenTopicWarns = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestShortPublicTopic(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		n    Notify
		want bool
	}{
		"off":                            {Notify{NtfyURL: DefaultNtfyURL}, false},
		"one character":                  {Notify{NtfyURL: DefaultNtfyURL, Topic: "a"}, true},
		"15 characters":                  {Notify{NtfyURL: DefaultNtfyURL, Topic: "dh-0123456789ab"}, true},
		"16 characters":                  {Notify{NtfyURL: DefaultNtfyURL, Topic: "dh-0123456789abc"}, false},
		"public server in capitals":      {Notify{NtfyURL: "https://NTFY.SH", Topic: "short"}, true},
		"own server":                     {Notify{NtfyURL: "https://ntfy.portfolio.test", Topic: "short"}, false},
		"own server with a similar name": {Notify{NtfyURL: "https://ntfy.sh.portfolio.test", Topic: "short"}, false},
	}
	if MinPublicTopicLength != 16 {
		t.Fatalf("MinPublicTopicLength = %d, want 16", MinPublicTopicLength)
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			got := tc.n.ShortPublicTopic()

			// Assert
			if got != tc.want {
				t.Errorf("ShortPublicTopic = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestKnownEnvListsSettingsAndTheirFileVariants(t *testing.T) {
	t.Parallel()
	// Act
	known := KnownEnv()

	// Assert
	for _, want := range []string{EnvMode, EnvAuth, EnvListenAddr, EnvNtfyURL, EnvAllowedHosts,
		EnvAuthUser + "_FILE", EnvAuthPassword + "_FILE", EnvNtfyToken + "_FILE"} {
		if !slices.Contains(known, want) {
			t.Errorf("KnownEnv lacks %s", want)
		}
	}
	for _, not := range []string{EnvMode + "_FILE", EnvNtfyURL + "_FILE", EnvPrefix + "VERSION"} {
		if slices.Contains(known, not) {
			t.Errorf("KnownEnv contains %s", not)
		}
	}
	if len(known) != len(ReservedEnv)+len(SecretEnv) {
		t.Errorf("%d names, want %d", len(known), len(ReservedEnv)+len(SecretEnv))
	}
}

func TestEverySettingNameInTheSourceIsKnown(t *testing.T) {
	t.Parallel()
	// Arrange: die Konstanten Env… aus dem Quelltext des Pakets. Eine neue
	// Einstellung, die in ReservedEnv fehlt, meldete der Start sonst als
	// unbekannte Variable
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			spec, ok := n.(*ast.ValueSpec)
			if !ok {
				return true
			}
			for i, id := range spec.Names {
				if !strings.HasPrefix(id.Name, "Env") || id.Name == "EnvPrefix" || i >= len(spec.Values) {
					continue
				}
				sum, ok := spec.Values[i].(*ast.BinaryExpr)
				if !ok {
					t.Errorf("%s is not EnvPrefix + \"…\"", id.Name)
					continue
				}
				lit, ok := sum.Y.(*ast.BasicLit)
				if !ok {
					t.Errorf("%s does not end with a string", id.Name)
					continue
				}
				value, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Errorf("%s: %v", id.Name, err)
					continue
				}
				names = append(names, EnvPrefix+value)
			}
			return true
		})
	}

	// Act
	known := KnownEnv()

	// Assert
	if len(names) != len(ReservedEnv) {
		t.Errorf("%d constants Env… in the source, %d names in ReservedEnv", len(names), len(ReservedEnv))
	}
	for _, name := range names {
		if !slices.Contains(known, name) {
			t.Errorf("%s is a setting, but not in ReservedEnv: the start would report it as unknown", name)
		}
	}
}
