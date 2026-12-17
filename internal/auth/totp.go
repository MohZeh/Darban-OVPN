package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"time"
)

// TOTP is RFC 6238 with what every authenticator app takes by default: HMAC-SHA1, six digits, steps of 30 seconds.
// A code is taken for the step before, the one of now and the one after, so a clock a little off still signs in.
const (
	totpPeriod = 30
	totpDigits = 6
	totpIssuer = "Darban"
)

var base32NoPad = base32.StdEncoding.WithPadding(base32.NoPadding)

// newSecret is a TOTP secret of 160 random bits, in base32 as authenticator apps take it.
func newSecret() (string, error) {
	raw := make([]byte, 20)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base32NoPad.EncodeToString(raw), nil
}

// codeAt is the code of secret for step.
func codeAt(secret string, step int64) (string, error) {
	key, err := base32NoPad.DecodeString(secret)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha1.New, key)
	binary.Write(mac, binary.BigEndian, uint64(step))
	sum := mac.Sum(nil)
	at := sum[len(sum)-1] & 0x0f
	value := binary.BigEndian.Uint32(sum[at:at+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", value%1_000_000), nil
}

func stepOf(t time.Time) int64 { return t.Unix() / totpPeriod }

// checkCode finds the step code is of, around now and after the step after: each code is taken once. It is false
// for a code that is not six digits.
func checkCode(secret, code string, now time.Time, after int64) (int64, bool) {
	if len(code) != totpDigits {
		return 0, false
	}
	for _, c := range code {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	found := int64(0)
	for step := stepOf(now) - 1; step <= stepOf(now)+1; step++ {
		want, err := codeAt(secret, step)
		if err != nil {
			return 0, false
		}
		if subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 && step > after && found == 0 {
			found = step
		}
	}
	return found, found != 0
}

// totpURI is what the console draws the QR code of: the otpauth link authenticator apps read.
func totpURI(secret, label string) string {
	query := url.Values{"secret": {secret}, "issuer": {totpIssuer}, "algorithm": {"SHA1"},
		"digits": {fmt.Sprint(totpDigits)}, "period": {fmt.Sprint(totpPeriod)}}
	return "otpauth://totp/" + url.PathEscape(totpIssuer+":"+label) + "?" + query.Encode()
}
