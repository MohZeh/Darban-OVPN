package certcheck

import (
	"crypto"
	"crypto/x509"
	"encoding/pem"
	"net/netip"
	"strings"
)

// maxKey is the largest key file this reads.
const maxKey = 1 << 20

// coversName is whether a certificate names a host, as "openssl x509 -checkhost" says: a DNS name of its subject
// alternative names, a wildcard in the first label allowed; its common name only when it has no DNS name.
func coversName(c *x509.Certificate, host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "" {
		return false
	}
	names := c.DNSNames
	if len(names) == 0 {
		names = commonNames(c)
	}
	for _, name := range names {
		if matchName(strings.ToLower(strings.TrimSuffix(name, ".")), host) {
			return true
		}
	}
	return false
}

// matchName compares a name of a certificate, which may have a * in its first label, with a host name; both in lower
// case. The * stands for one or more characters of that one label, and a wildcard needs two more labels after it.
func matchName(pattern, host string) bool {
	if pattern == host {
		return pattern != ""
	}
	first, tail, found := strings.Cut(pattern, ".")
	star := strings.IndexByte(first, '*')
	if !found || star < 0 || strings.Count(first, "*") != 1 || !strings.Contains(tail, ".") || strings.Contains(tail, "*") {
		return false
	}
	label, hostTail, found := strings.Cut(host, ".")
	if !found || hostTail != tail || strings.HasPrefix(label, "xn--") {
		return false
	}
	prefix, suffix := first[:star], first[star+1:]
	return len(label) > len(prefix)+len(suffix) && strings.HasPrefix(label, prefix) && strings.HasSuffix(label, suffix)
}

// coversIP is whether a certificate names an IP address among its subject alternative names, as
// "openssl x509 -checkip" says. Its common name does not count.
func coversIP(c *x509.Certificate, address string) bool {
	want, err := netip.ParseAddr(address)
	if err != nil {
		return false
	}
	for _, ip := range c.IPAddresses {
		if have, ok := netip.AddrFromSlice(ip); ok && have.Unmap() == want.Unmap() {
			return true
		}
	}
	return false
}

// keyState is whether the private key of a file is the key of a certificate: match or mismatch; encrypted for a key
// that needs a password, which is never tried; unreadable for any other file or key this cannot read, so the caller
// that must know can ask openssl.
func keyState(c *x509.Certificate, path string) string {
	data, err := readFile(path, maxKey, nil)
	if err != nil {
		return "unreadable"
	}
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			return "unreadable"
		}
		var key any
		switch block.Type {
		case "ENCRYPTED PRIVATE KEY":
			return "encrypted"
		case "PRIVATE KEY":
			key, err = x509.ParsePKCS8PrivateKey(block.Bytes)
		case "RSA PRIVATE KEY":
			key, err = x509.ParsePKCS1PrivateKey(block.Bytes)
		case "EC PRIVATE KEY":
			key, err = x509.ParseECPrivateKey(block.Bytes)
		default:
			if strings.HasSuffix(block.Type, "PRIVATE KEY") {
				return "unreadable"
			}
			// A certificate, parameters or other text before the key are passed over, as openssl pkey does.
			continue
		}
		if len(block.Headers) != 0 {
			// Proc-Type and DEK-Info: the old encryption of a PEM file.
			if _, old := block.Headers["DEK-Info"]; old {
				return "encrypted"
			}
			return "unreadable"
		}
		if err != nil {
			return "unreadable"
		}
		signer, ok := key.(crypto.Signer)
		if !ok {
			return "unreadable"
		}
		public, ok := signer.Public().(interface{ Equal(crypto.PublicKey) bool })
		if !ok {
			return "unreadable"
		}
		if public.Equal(c.PublicKey) {
			return "match"
		}
		return "mismatch"
	}
}
