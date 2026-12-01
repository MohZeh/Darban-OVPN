package cafile

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// cert makes a self-signed certificate named cn, a CA or not, as PEM.
func cert(t *testing.T, cn string, ca bool) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(time.Now().UnixNano()),
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Unix(2000000000, 0),
		BasicConstraintsValid: true,
		IsCA:                  ca,
	}
	if ca {
		tmpl.KeyUsage = x509.KeyUsageCertSign | x509.KeyUsageCRLSign
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func file(t *testing.T, dir, name string, parts ...[]byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, bytes.Join(parts, nil), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func call(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	rc := Run(args, &stdout, &stderr)
	return rc, stdout.String(), stderr.String()
}

func idOf(t *testing.T, p []byte) string {
	t.Helper()
	block, _ := pem.Decode(p)
	sum := sha256.Sum256(block.Bytes)
	return hex.EncodeToString(sum[:])
}

func TestATwoCertificateCAFilePassesTheChecks(t *testing.T) {
	dir := t.TempDir()
	mine, other := cert(t, "Darban OpenVPN CA", true), cert(t, "Old CA", true)
	tool := file(t, dir, "tool.crt", mine)
	// As OpenVPN reads it: text around the blocks, this tool's CA second.
	server := file(t, dir, "ca.crt", []byte("Certificate:\n    Data: ...\n"), other, []byte("\n"), mine)
	rc, out, errText := call("check", "--server", server, "--tool", tool)
	want := "ca\t" + idOf(t, other) + "\t2000000000\tOld CA\tother\nca\t" + idOf(t, mine) + "\t2000000000\tDarban OpenVPN CA\ttool\n"
	if rc != 0 || out != want {
		t.Fatalf("check: %d %q %q", rc, out, errText)
	}
	if rc, out, _ := call("list", "--file", server); rc != 0 || strings.Count(out, "\n") != 2 {
		t.Fatalf("list: %d %q", rc, out)
	}
	if rc, out, _ := call("id", "--file", tool); rc != 0 || out != idOf(t, mine)+"\n" || len(strings.TrimSpace(out)) != 64 {
		t.Fatalf("id: %d %q", rc, out)
	}
	// The ID of this tool's CA is one value: a file of two is not this tool's CA alone.
	if rc, _, errText := call("id", "--file", server); rc != 1 || !strings.Contains(errText, "2 certificates") {
		t.Fatalf("id of two: %d %q", rc, errText)
	}
}

func TestAServerCAFileWithoutThisToolsCAFails(t *testing.T) {
	dir := t.TempDir()
	mine, other, third := cert(t, "Darban OpenVPN CA", true), cert(t, "Other", true), cert(t, "Third", true)
	tool := file(t, dir, "tool.crt", mine)
	server := file(t, dir, "ca.crt", other, third)
	rc, out, errText := call("check", "--server", server, "--tool", tool)
	if rc != 1 || strings.Count(out, "\tother\n") != 2 || !strings.Contains(errText, "does not hold this tool's CA "+idOf(t, mine)) {
		t.Fatalf("%d %q %q", rc, out, errText)
	}
}

func TestWhatIsNotACAFileIsRefused(t *testing.T) {
	dir := t.TempDir()
	mine := cert(t, "Darban OpenVPN CA", true)
	tool := file(t, dir, "tool.crt", mine)
	key := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte{1, 2, 3}})
	broken := []byte("-----BEGIN CERTIFICATE-----\nnot base64 at all\n-----END CERTIFICATE-----\n")
	for why, parts := range map[string][][]byte{
		"empty":             {},
		"text only":         {[]byte("hello\n")},
		"a private key":     {mine, key},
		"not a CA":          {mine, cert(t, "client", false)},
		"a broken block":    {mine, broken},
		"a truncated block": {mine, []byte("-----BEGIN CERTIFICATE-----\nMIIB\n")},
	} {
		server := file(t, dir, "ca.crt", parts...)
		if rc, _, errText := call("check", "--server", server, "--tool", tool); rc != 1 || !strings.HasPrefix(errText, "ERROR: ") {
			t.Errorf("%s: %d %q", why, rc, errText)
		}
	}
	if rc, _, _ := call("check", "--server", filepath.Join(dir, "missing"), "--tool", tool); rc != 1 {
		t.Errorf("a missing file: %d", rc)
	}
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{{}, {"other"}, {"id"}, {"list"}, {"check", "--server", "x"}, {"id", "--file", "x", "extra"},
		{"list", "--file", "x", "--tool", "y"}} {
		if rc, _, errText := call(args...); rc != 2 || !strings.Contains(errText, "darban-core ca") {
			t.Errorf("%q: %d", args, rc)
		}
	}
}
