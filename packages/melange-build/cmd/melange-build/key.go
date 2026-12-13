package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// prepareKey makes sure the private key is at file and its public key at
// file.pub, and describes where the private key came from.
func prepareKey(file, secret string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return "", err
	}
	var data []byte
	var source string
	write := true
	if strings.TrimSpace(secret) != "" {
		data, source = []byte(strings.TrimSpace(secret)+"\n"), "$APK_SIGNING_KEY"
	} else {
		existing, err := os.ReadFile(file)
		switch {
		case err == nil:
			data, source, write = existing, "the existing "+file, false
		case errors.Is(err, os.ErrNotExist):
			k, err := rsa.GenerateKey(rand.Reader, 4096)
			if err != nil {
				return "", err
			}
			data = pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)})
			source = "a throwaway key"
		default:
			return "", err
		}
	}

	pub, err := publicKey(data)
	if err != nil {
		return "", fmt.Errorf("signing key from %s: %w", source, err)
	}
	if write {
		if err := os.WriteFile(file, data, 0o600); err != nil {
			return "", err
		}
	}
	return source, os.WriteFile(file+".pub", pub, 0o644)
}

func publicKey(private []byte) ([]byte, error) {
	block, _ := pem.Decode(private)
	if block == nil {
		return nil, errors.New("not a PEM file")
	}
	var key *rsa.PrivateKey
	switch block.Type {
	case "RSA PRIVATE KEY":
		k, err := x509.ParsePKCS1PrivateKey(block.Bytes)
		if err != nil {
			return nil, err
		}
		key = k
	case "PRIVATE KEY":
		k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, err
		}
		var ok bool
		if key, ok = k.(*rsa.PrivateKey); !ok {
			return nil, errors.New("not an RSA key")
		}
	default:
		return nil, fmt.Errorf("unsupported PEM type %q", block.Type)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), nil
}
