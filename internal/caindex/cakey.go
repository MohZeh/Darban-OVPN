package caindex

import (
	"crypto"
	"crypto/x509"
	"encoding/pem"
	"os"
	"strings"
)

// CAKeyMatches is the check of the CA key in darban_preflight of lib/common.sh, where it can answer for sure: true
// when the key file holds an unencrypted private key whose public key is the one of the CA certificate. False means
// only that this could not be shown here, and the manager asks openssl, which says why in its own words: an
// encrypted key, one of a kind Go does not read, a PEM file openssl reads in some other way.
func CAKeyMatches(keyPath, certPath string) bool {
	der, err := readPEM(certPath, "CERTIFICATE", "X509 CERTIFICATE", "TRUSTED CERTIFICATE")
	if err != nil {
		return false
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return false
	}
	key, ok := readPrivateKey(keyPath)
	if !ok {
		return false
	}
	public, ok := key.Public().(interface{ Equal(crypto.PublicKey) bool })
	return ok && public.Equal(cert.PublicKey)
}

// readPrivateKey reads the first private key of a PEM file, as openssl pkey -in does, when it is not encrypted.
func readPrivateKey(path string) (crypto.Signer, bool) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxPEMSize {
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			return nil, false
		}
		var key any
		switch block.Type {
		case "PRIVATE KEY":
			key, err = x509.ParsePKCS8PrivateKey(block.Bytes)
		case "RSA PRIVATE KEY":
			key, err = x509.ParsePKCS1PrivateKey(block.Bytes)
		case "EC PRIVATE KEY":
			key, err = x509.ParseECPrivateKey(block.Bytes)
		default:
			// Another kind of key is the one openssl would read: this cannot answer for it.
			if strings.HasSuffix(block.Type, "PRIVATE KEY") {
				return nil, false
			}
			// Parameters and other blocks before the key, such as "EC PARAMETERS", are passed over as openssl does.
			continue
		}
		if err != nil || len(block.Headers) != 0 {
			return nil, false
		}
		signer, ok := key.(crypto.Signer)
		return signer, ok
	}
}
