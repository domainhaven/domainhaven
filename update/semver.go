package update

import (
	"strconv"
	"strings"
)

// Version ist eine geparste SemVer-Version nach semver.org 2.0.0. Build-
// Metadaten (+...) werden beim Vergleich ignoriert, wie die Spezifikation es
// verlangt.
type Version struct {
	Major, Minor, Patch uint64
	// Pre sind die Teile der Vorabkennung, etwa ["rc", "1"]; leer bei einer
	// fertigen Version
	Pre []string
}

// ParseVersion liest "1.2.3", "v1.2.3", "1.2.3-rc.1" oder "1.2.3+abc".
// Kurzformen wie "1.2" sind keine gültige Version.
func ParseVersion(s string) (Version, bool) {
	s = strings.TrimPrefix(s, "v")
	if s == "" || len(s) > 128 {
		return Version{}, false
	}
	core, build, hasBuild := strings.Cut(s, "+")
	if hasBuild && !validIdentifiers(build, false) {
		return Version{}, false
	}
	core, pre, hasPre := strings.Cut(core, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return Version{}, false
	}
	var nums [3]uint64
	for i, p := range parts {
		n, ok := numeric(p)
		if !ok {
			return Version{}, false
		}
		nums[i] = n
	}
	v := Version{Major: nums[0], Minor: nums[1], Patch: nums[2]}
	if hasPre {
		if !validIdentifiers(pre, true) {
			return Version{}, false
		}
		v.Pre = strings.Split(pre, ".")
	}
	return v, true
}

// String setzt die Version ohne "v" und ohne Build-Metadaten zusammen.
func (v Version) String() string {
	s := strconv.FormatUint(v.Major, 10) + "." + strconv.FormatUint(v.Minor, 10) + "." + strconv.FormatUint(v.Patch, 10)
	if len(v.Pre) > 0 {
		s += "-" + strings.Join(v.Pre, ".")
	}
	return s
}

// Compare liefert -1, 0 oder 1, je nachdem ob v älter, gleich oder neuer
// als w ist. Eine Vorabversion ist älter als die fertige Version.
func (v Version) Compare(w Version) int {
	for _, d := range [3][2]uint64{{v.Major, w.Major}, {v.Minor, w.Minor}, {v.Patch, w.Patch}} {
		if d[0] != d[1] {
			if d[0] < d[1] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(v.Pre) == 0 && len(w.Pre) == 0:
		return 0
	case len(v.Pre) == 0:
		return 1
	case len(w.Pre) == 0:
		return -1
	}
	for i := 0; i < len(v.Pre) && i < len(w.Pre); i++ {
		if c := compareIdentifier(v.Pre[i], w.Pre[i]); c != 0 {
			return c
		}
	}
	switch {
	case len(v.Pre) < len(w.Pre):
		return -1
	case len(v.Pre) > len(w.Pre):
		return 1
	}
	return 0
}

// compareIdentifier vergleicht zwei Teile einer Vorabkennung: Zahlen
// numerisch, sonst nach ASCII; Zahlen sind kleiner als Text.
func compareIdentifier(a, b string) int {
	na, aNum := numeric(a)
	nb, bNum := numeric(b)
	switch {
	case aNum && bNum:
		switch {
		case na < nb:
			return -1
		case na > nb:
			return 1
		}
		return 0
	case aNum:
		return -1
	case bNum:
		return 1
	}
	return strings.Compare(a, b)
}

// numeric liest eine Zahl ohne führende Nullen.
func numeric(s string) (uint64, bool) {
	if s == "" || (len(s) > 1 && s[0] == '0') {
		return 0, false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseUint(s, 10, 64)
	return n, err == nil
}

// validIdentifiers prüft durch Punkte getrennte Teile aus [0-9A-Za-z-].
// In der Vorabkennung dürfen reine Zahlen keine führende Null haben.
func validIdentifiers(s string, pre bool) bool {
	for _, id := range strings.Split(s, ".") {
		if id == "" {
			return false
		}
		digits := true
		for _, r := range id {
			switch {
			case r >= '0' && r <= '9':
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '-':
				digits = false
			default:
				return false
			}
		}
		if pre && digits && len(id) > 1 && id[0] == '0' {
			return false
		}
	}
	return true
}
