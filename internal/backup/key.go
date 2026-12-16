package backup

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
)

// KeyFingerprint is how a public key of age is named where it is shown or kept: the first 12 hexadecimal digits of the
// SHA-256 of its text.
func KeyFingerprint(key string) string {
	sum := sha256.Sum256([]byte(key))
	return "SHA256:" + hex.EncodeToString(sum[:])[:12]
}

// What CheckKey refuses. Neither repeats the key.
var (
	// ErrPrivateKey is a private key of age, which must never reach the server.
	ErrPrivateKey = errors.New("this is a private key, which must never be sent to the server: send the public key, which " +
		"starts with age1, and make a new pair when this one was seen by anybody else")
	// ErrNoKey is anything else that is not a public key of age.
	ErrNoKey = errors.New("this is not a public key of age: age1 and 58 more characters, as age-keygen prints it")
)

const bech32Alphabet = "qpzry9x8gf2tvdw0s3jn54khce6mua7l"

// CheckKey reports whether key is a public key of age (X25519): bech32 of 32 bytes under the name "age", checksum
// included, so a key with one wrong letter is found here, and not by the next backup. age itself takes it in lower case,
// as age-keygen prints it.
func CheckKey(key string) error {
	if strings.Contains(strings.ToUpper(key), "AGE-SECRET-KEY-") || strings.Contains(strings.ToUpper(key), "AGE-PLUGIN-") {
		return ErrPrivateKey
	}
	const prefix = "age1"
	if len(key) != 62 || !strings.HasPrefix(key, prefix) {
		return ErrNoKey
	}
	// The name "age" as the checksum takes it: the high bits of each letter, a zero, the low bits.
	values := []byte{'a' >> 5, 'g' >> 5, 'e' >> 5, 0, 'a' & 31, 'g' & 31, 'e' & 31}
	for _, c := range key[len(prefix):] {
		at := strings.IndexRune(bech32Alphabet, c)
		if at < 0 {
			return ErrNoKey
		}
		values = append(values, byte(at))
	}
	// 52 characters hold 260 bits: 32 bytes and four bits that must be zero.
	if values[7+51]&0x0f != 0 || polymod(values) != 1 {
		return ErrNoKey
	}
	return nil
}

// polymod is the checksum of bech32 (BIP 173): 1 for a whole string.
func polymod(values []byte) uint32 {
	sum := uint32(1)
	for _, v := range values {
		top := sum >> 25
		sum = (sum&0x1ffffff)<<5 ^ uint32(v)
		for i, g := range [5]uint32{0x3b6a57b2, 0x26508e6d, 0x1ea119fa, 0x3d4233dd, 0x2a1462b3} {
			if top>>i&1 == 1 {
				sum ^= g
			}
		}
	}
	return sum
}
