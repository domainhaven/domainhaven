package update

import (
	"slices"
	"testing"
)

func TestParseVersion(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in   string
		want string
		ok   bool
	}{
		{in: "0.1.0", want: "0.1.0", ok: true},
		{in: "v1.2.3", want: "1.2.3", ok: true},
		{in: "1.2.3-rc.1", want: "1.2.3-rc.1", ok: true},
		{in: "1.2.3+sha.abc", want: "1.2.3", ok: true},
		{in: "1.2.3-alpha-1.0a+build.7", want: "1.2.3-alpha-1.0a", ok: true},
		{in: "10.20.30", want: "10.20.30", ok: true},
		{in: ""},
		{in: "v"},
		{in: "dev"},
		{in: "edge"},
		{in: "1.2"},
		{in: "1.2.3.4"},
		{in: "01.2.3"},
		{in: "1.2.3-01"},
		{in: "1.2.3-"},
		{in: "1.2.3-rc..1"},
		{in: "1.2.3+"},
		{in: "1.2.3+a_b"},
		{in: "1.2.3-rc/1"},
		{in: "1.-2.3"},
		{in: "99999999999999999999.0.0"},
		{in: "1.2.3-<script>"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			// Act
			v, ok := ParseVersion(tt.in)

			// Assert
			if ok != tt.ok {
				t.Fatalf("ok = %v, want %v", ok, tt.ok)
			}
			if ok && v.String() != tt.want {
				t.Fatalf("String() = %q, want %q", v.String(), tt.want)
			}
		})
	}
}

func TestParseVersionRejectsVeryLongInput(t *testing.T) {
	t.Parallel()
	long := "1.2.3-" + string(make([]byte, 200))
	if _, ok := ParseVersion(long); ok {
		t.Fatal("ok = true for a 206-byte version")
	}
}

func TestCompareFollowsSemVerPrecedence(t *testing.T) {
	t.Parallel()
	// Arrange: Reihenfolge aus semver.org, Abschnitt 11, ergänzt um Kernteile
	ordered := []string{
		"0.1.0",
		"0.9.9",
		"1.0.0-alpha",
		"1.0.0-alpha.1",
		"1.0.0-alpha.beta",
		"1.0.0-beta",
		"1.0.0-beta.2",
		"1.0.0-beta.11",
		"1.0.0-rc.1",
		"1.0.0",
		"1.0.1",
		"1.1.0",
		"2.0.0",
		"10.0.0",
	}
	versions := make([]Version, len(ordered))
	for i, s := range ordered {
		v, ok := ParseVersion(s)
		if !ok {
			t.Fatalf("ParseVersion(%q) failed", s)
		}
		versions[i] = v
	}

	// Act und Assert: jedes Paar in beide Richtungen
	for i := range versions {
		for j := range versions {
			got := versions[i].Compare(versions[j])
			want := 0
			switch {
			case i < j:
				want = -1
			case i > j:
				want = 1
			}
			if got != want {
				t.Errorf("Compare(%s, %s) = %d, want %d", ordered[i], ordered[j], got, want)
			}
		}
	}
}

func TestCompareIgnoresBuildMetadata(t *testing.T) {
	t.Parallel()
	a, _ := ParseVersion("1.0.0+one")
	b, _ := ParseVersion("1.0.0+two")
	if a.Compare(b) != 0 {
		t.Fatal("build metadata changed the order")
	}
}

func TestSortWithCompare(t *testing.T) {
	t.Parallel()
	// Arrange
	in := []string{"0.2.0", "0.10.0", "0.2.0-rc.1", "0.1.0"}
	vs := make([]Version, len(in))
	for i, s := range in {
		vs[i], _ = ParseVersion(s)
	}

	// Act
	slices.SortFunc(vs, Version.Compare)

	// Assert
	got := make([]string, len(vs))
	for i, v := range vs {
		got[i] = v.String()
	}
	if want := []string{"0.1.0", "0.2.0-rc.1", "0.2.0", "0.10.0"}; !slices.Equal(got, want) {
		t.Fatalf("sorted = %v, want %v", got, want)
	}
}
