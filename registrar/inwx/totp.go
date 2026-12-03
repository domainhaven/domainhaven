package inwx

import (
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // G505: RFC 6238 schreibt HMAC-SHA-1 vor, INWX erwartet genau das
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"
)

// totp berechnet den sechsstelligen Code nach RFC 6238 (SHA-1, 30 s), den
// account.unlock erwartet. SHA-1 ist hier durch den Standard vorgegeben.
func totp(secret string, now time.Time) (string, error) {
	cleaned := strings.ToUpper(strings.NewReplacer(" ", "", "-", "", "=", "").Replace(secret))
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(cleaned)
	if err != nil || len(key) == 0 {
		return "", errors.New("TOTP secret is not valid base32")
	}
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(now.Unix()/30)) //nolint:gosec // G115: Unix-Zeit nach 1970 ist positiv
	mac := hmac.New(sha1.New, key)
	mac.Write(counter[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	code := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", code%1_000_000), nil
}
