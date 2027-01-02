// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testCert(t *testing.T) (der []byte, pemBytes []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err = x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return der, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func writeTemp(t *testing.T, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadCertificateDER(t *testing.T) {
	der, pemBytes := testCert(t)
	_, pemBytes2 := testCert(t)
	keyDER := []byte{0x30, 0x03, 0x02, 0x01, 0x01}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})

	tests := []struct {
		name    string
		data    []byte
		wantErr string
	}{
		{"pem", pemBytes, ""},
		{"der", der, ""},
		{"two certificates", append(append([]byte{}, pemBytes...), pemBytes2...), "exactly one certificate"},
		{"private key", keyPEM, "private key"},
		{"certificate and private key", append(append([]byte{}, pemBytes...), keyPEM...), "private key"},
		{"empty", []byte("  \n"), "empty"},
		{"garbage", []byte("not a certificate"), "not a PEM or DER"},
		{"bad pem body", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("junk")}), "not a valid certificate"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := loadCertificateDER(writeTemp(t, "ca", tt.data))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("expected error containing %q, got %v", tt.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %s", err)
			}
			if string(got) != string(der) {
				t.Fatal("expected the DER bytes of the certificate")
			}
		})
	}

	if _, err := loadCertificateDER(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("expected an error for a missing file")
	}
}

func TestDatastorePathToVMFS(t *testing.T) {
	tests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"[ds1] certs/ca.der", "/vmfs/volumes/ds1/certs/ca.der", false},
		{"[ds1]   certs/ca.der", "/vmfs/volumes/ds1/certs/ca.der", false},
		{"[ds1] /certs/ca.der", "/vmfs/volumes/ds1/certs/ca.der", false},
		{"[my datastore] a b/ca.der", "/vmfs/volumes/my datastore/a b/ca.der", false},
		{"[ds1] certs//ca.der", "/vmfs/volumes/ds1/certs/ca.der", false},
		{"[ds1] ../other/ca.der", "", true},
		{"[ds1] certs/../../ca.der", "", true},
		{"certs/ca.der", "", true},
		{"[] certs/ca.der", "", true},
		{"[ds1]", "", true},
		{"[a/b] ca.der", "", true},
		{"[..] x/ca.der", "", true},
		{"[.] x/ca.der", "", true},
		{"[ds1] certs/ca\n.der", "", true},
		{"[ds1] certs/ca\x00.der", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := datastorePathToVMFS(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("unexpected error state: %v", err)
			}
			if got != tt.want {
				t.Fatalf("expected %q, got %q", tt.want, got)
			}
		})
	}
}

func TestRedactURL(t *testing.T) {
	tests := map[string]string{
		"http://boot.example.com/a.efi":                    "http://boot.example.com/a.efi",
		"https://boot.example.com:8443/a.efi?token=secret": "https://boot.example.com:8443/a.efi?...",
		"http://boot.example.com/a.efi#frag":               "http://boot.example.com/a.efi?...",
		"http://user:pass@boot.example.com/a.efi":          "http://boot.example.com/a.efi",
		"http://[2001:db8::1]:8080/a.efi?x=1":              "http://[2001:db8::1]:8080/a.efi?...",
		"http://%zz/a.efi":                                 "(invalid URL)",
	}
	for in, want := range tests {
		if got := redactURL(in); got != want {
			t.Errorf("redactURL(%q) = %q, want %q", in, got, want)
		}
		if strings.Contains(redactURL(in), "secret") || strings.Contains(redactURL(in), "pass@") {
			t.Errorf("redactURL(%q) leaked a secret", in)
		}
	}
}
