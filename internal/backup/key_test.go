package backup

import (
	"errors"
	"strings"
	"testing"
)

// testKey is a public key of age with a whole checksum: that of the API's examples.
const testKey = "age1qyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqs3290gq"

func TestCheckKey(t *testing.T) {
	// The second is the recipient of age's own documentation.
	for _, key := range []string{testKey, "age1ql3z7hjy54pw3hyww5ayyfg7zqgvc7w3j2elw8zmrj2kg5sfn9aqmcac8p"} {
		if err := CheckKey(key); err != nil {
			t.Errorf("%s: %v", key, err)
		}
	}
	for what, key := range map[string]string{
		"empty": "", "one letter wrong": strings.Replace(testKey, "qyqs3290gq", "qyqs3290gp", 1),
		"two letters changed places": strings.Replace(testKey, "3290gq", "2390gq", 1),
		"too short":                  testKey[:61], "too long": testKey + "q", "upper case": strings.ToUpper(testKey),
		"a letter bech32 has not": "age1" + strings.Repeat("b", 58), "no checksum": "age1" + strings.Repeat("q", 58),
		"a path": "/etc/openvpn/server/ca.key", "a URL": "https://example.com/key.txt",
		"an option": "--recipients-file=/etc/shadow", "a line more": testKey + "\nx",
	} {
		if err := CheckKey(key); !errors.Is(err, ErrNoKey) {
			t.Errorf("%s: %v", what, err)
		}
	}
	for _, key := range []string{"AGE-SECRET-KEY-1" + strings.Repeat("Q", 58), "age-secret-key-1" + strings.Repeat("q", 58),
		"# created\nAGE-SECRET-KEY-1" + strings.Repeat("Q", 58), "AGE-PLUGIN-YUBIKEY-1QQQ"} {
		err := CheckKey(key)
		if !errors.Is(err, ErrPrivateKey) {
			t.Errorf("a private key: %v", err)
		} else if strings.Contains(strings.ToLower(err.Error()), "qqq") {
			t.Errorf("the error repeats the key: %v", err)
		}
	}
}

func TestKeyFingerprint(t *testing.T) {
	a, b := KeyFingerprint(testKey), KeyFingerprint(testKey+"x")
	if len(a) != len("SHA256:")+12 || a == b || a != KeyFingerprint(testKey) {
		t.Errorf("%q %q", a, b)
	}
}
