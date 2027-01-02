// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"strings"
)

// loadCertificateDER reads a file that holds exactly one X.509 certificate,
// in PEM or DER form, and returns it as DER. Private keys and files with more
// than one certificate are rejected.
func loadCertificateDER(filePath string) ([]byte, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("error reading certificate %q: %w", filePath, err)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, fmt.Errorf("certificate %q is empty", filePath)
	}

	if block, _ := pem.Decode(data); block != nil {
		var certs [][]byte
		rest := data
		for {
			var b *pem.Block
			b, rest = pem.Decode(rest)
			if b == nil {
				break
			}
			switch b.Type {
			case "CERTIFICATE":
				certs = append(certs, b.Bytes)
			case "PRIVATE KEY", "RSA PRIVATE KEY", "EC PRIVATE KEY", "ENCRYPTED PRIVATE KEY":
				return nil, fmt.Errorf("%q contains a private key; provide only the CA certificate", filePath)
			default:
				return nil, fmt.Errorf("%q contains an unsupported PEM block %q; provide a single certificate", filePath, b.Type)
			}
		}
		if len(certs) != 1 {
			return nil, fmt.Errorf("%q must contain exactly one certificate, found %d", filePath, len(certs))
		}
		if _, err := x509.ParseCertificate(certs[0]); err != nil {
			return nil, fmt.Errorf("%q is not a valid certificate: %w", filePath, err)
		}
		return certs[0], nil
	}

	cert, err := x509.ParseCertificate(data)
	if err != nil {
		return nil, fmt.Errorf("%q is not a PEM or DER encoded certificate: %w", filePath, err)
	}
	return cert.Raw, nil
}

// datastorePathToVMFS converts a datastore path, such as "[ds1] certs/ca.der",
// to the absolute path the firmware needs, "/vmfs/volumes/ds1/certs/ca.der".
func datastorePathToVMFS(p string) (string, error) {
	p = strings.TrimSpace(p)
	if !strings.HasPrefix(p, "[") {
		return "", fmt.Errorf("%q is not a datastore path, such as \"[datastore] path/file.der\"", p)
	}
	end := strings.Index(p, "]")
	if end <= 1 {
		return "", fmt.Errorf("%q is missing the datastore name", p)
	}
	datastore := p[1:end]
	rel := strings.TrimSpace(p[end+1:])
	if rel == "" {
		return "", fmt.Errorf("%q is missing a file path", p)
	}
	if strings.Contains(datastore, "/") || datastore == "." || datastore == ".." {
		return "", fmt.Errorf("%q has an invalid datastore name", p)
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("%q must not contain control characters", p)
		}
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%q must not contain \"..\"", p)
		}
	}
	clean := strings.TrimLeft(path.Clean("/"+rel), "/")
	if clean == "" {
		return "", errors.New("datastore path is missing a file path")
	}
	return "/vmfs/volumes/" + datastore + "/" + clean, nil
}

// redactURL returns the URL without its query string and fragment, which may
// hold secrets, for display in the build output.
func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(invalid URL)"
	}
	hadExtra := u.RawQuery != "" || u.Fragment != ""
	u.RawQuery = ""
	u.Fragment = ""
	u.User = nil
	out := u.String()
	if hadExtra {
		out += "?..."
	}
	return out
}
