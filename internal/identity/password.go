package identity

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// The rules of a password, which the core keeps whatever the console checks.
const (
	MinPassword = 10
	MaxPassword = 128
)

// hashIterations is the PBKDF2-HMAC-SHA256 work of a new hash. The tests make it smaller.
var hashIterations = defaultHashIterations

const defaultHashIterations = 600_000

// Password is a password as it is kept: PBKDF2-HMAC-SHA256, from the Go standard library, with its own salt.
type Password struct {
	Iterations int    `json:"iterations"`
	Salt       string `json:"salt"`
	Hash       string `json:"hash"`
}

func (p *Password) valid() error {
	salt, err1 := base64.RawStdEncoding.DecodeString(p.Salt)
	hash, err2 := base64.RawStdEncoding.DecodeString(p.Hash)
	if p.Iterations < 1000 || p.Iterations > 10_000_000 || err1 != nil || err2 != nil || len(salt) < 16 || len(hash) != 32 {
		return errors.New("the password hash is not valid")
	}
	return nil
}

// HashWorkForTests sets the work of new hashes, for the tests of other packages that hash many passwords. Outside a
// test binary it does nothing.
func HashWorkForTests(n int) {
	if testing.Testing() {
		hashIterations = n
	}
}

// HashPassword checks password against the rules, then hashes it.
func HashPassword(password string) (*Password, error) {
	if err := CheckPassword(password); err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	hash, err := pbkdf2.Key(sha256.New, password, salt, hashIterations, 32)
	if err != nil {
		return nil, err
	}
	return &Password{Iterations: hashIterations, Salt: base64.RawStdEncoding.EncodeToString(salt),
		Hash: base64.RawStdEncoding.EncodeToString(hash)}, nil
}

// Matches reports whether password is the one p was made from, in a time that does not depend on where they differ.
// internal/auth signs in with it.
func (p *Password) Matches(password string) bool {
	if p == nil || p.valid() != nil {
		return false
	}
	salt, _ := base64.RawStdEncoding.DecodeString(p.Salt)
	want, _ := base64.RawStdEncoding.DecodeString(p.Hash)
	got, err := pbkdf2.Key(sha256.New, password, salt, p.Iterations, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

// NoMatch takes as long as Matches does with a hash of today's work, and is false: a sign-in as nobody, or as a
// person without a password, costs the same as one with a wrong password.
func NoMatch(password string) bool {
	pbkdf2.Key(sha256.New, password, []byte("darban: no person"), hashIterations, 32)
	return false
}

// common are words that, with digits or signs around them, make most of the passwords found in leaks.
var common = map[string]bool{
	"password": true, "passw0rd": true, "p@ssword": true, "p@ssw0rd": true, "qwerty": true, "qwertyuiop": true,
	"asdfgh": true, "asdfghjkl": true, "zxcvbnm": true, "admin": true, "administrator": true, "root": true,
	"letmein": true, "welcome": true, "iloveyou": true, "monkey": true, "dragon": true, "football": true,
	"baseball": true, "sunshine": true, "princess": true, "master": true, "superman": true, "trustno1": true,
	"changeme": true, "default": true, "secret": true, "darban": true, "darbanovpn": true, "openvpn": true,
	"vpn": true, "server": true, "test": true, "guest": true, "user": true, "login": true, "abc": true,
	"1q2w3e4r": true, "1q2w3e4r5t": true, "1qaz2wsx": true, "1qaz2wsx3edc": true, "zaq12wsx": true, "qazwsx": true,
	"azerty": true, "iran": true, "tehran": true, "salam": true, "khoda": true, "ali": true,
}

// sequences are runs of keys that are not a password, in either direction.
var sequences = []string{"0123456789012345678901234567890", "abcdefghijklmnopqrstuvwxyz", "qwertyuiopasdfghjklzxcvbnm",
	"1qaz2wsx3edc4rfv5tgb6yhn7ujm8ik9ol0p"}

// CheckPassword refuses a password that is short, too long, holds a control character, or is common: digits only,
// a common word with only digits or signs around it, a run of keys, or one character or two again and again.
func CheckPassword(password string) error {
	if !utf8.ValidString(password) || strings.IndexFunc(password, unicode.IsControl) >= 0 {
		return fmt.Errorf("%w: it holds a character that is not text", ErrPassword)
	}
	n := utf8.RuneCountInString(password)
	if n < MinPassword {
		return fmt.Errorf("%w: it is shorter than %d characters", ErrPassword, MinPassword)
	}
	if n > MaxPassword {
		return fmt.Errorf("%w: it is longer than %d characters", ErrPassword, MaxPassword)
	}
	lower := strings.ToLower(password)
	core := strings.TrimFunc(lower, func(r rune) bool { return !unicode.IsLetter(r) })
	distinct := map[rune]bool{}
	for _, r := range lower {
		distinct[r] = true
	}
	weak := core == "" || common[core] || common[lower] || len(distinct) <= 3
	for _, run := range sequences {
		if strings.Contains(run, lower) || strings.Contains(reverse(run), lower) {
			weak = true
		}
	}
	if weak {
		return fmt.Errorf("%w: it is too common or too easy to guess", ErrPassword)
	}
	return nil
}

func reverse(s string) string {
	r := []rune(s)
	for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
		r[i], r[j] = r[j], r[i]
	}
	return string(r)
}
