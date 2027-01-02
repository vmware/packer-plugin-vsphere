// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"strings"
	"testing"

	"github.com/hashicorp/packer-plugin-sdk/template/interpolate"
)

func TestNetworkBootConfig_Prepare(t *testing.T) {
	_, pemBytes := testCert(t)
	cert := writeTemp(t, "ca.pem", pemBytes)
	key := writeTemp(t, "key.pem", []byte("-----BEGIN PRIVATE KEY-----\nMAMCAQE=\n-----END PRIVATE KEY-----\n"))

	tests := []struct {
		name         string
		cfg          NetworkBootConfig
		firmware     string
		httpServer   bool
		params       map[string]string
		bootOrder    string
		wantErr      string
		wantWarn     string
		wantProtocol string
		userVars     map[string]string
		wantURL      string
	}{
		{name: "http", cfg: NetworkBootConfig{URL: "http://boot.example.com/a/grubx64.efi"}, firmware: "efi", wantProtocol: "httpv4"},
		{name: "http with query", cfg: NetworkBootConfig{URL: "http://boot.example.com/a.efi?x=1&y=2"}, firmware: "efi"},
		{name: "http port", cfg: NetworkBootConfig{URL: "http://boot.example.com:8080/a.efi"}, firmware: "efi"},
		{name: "ipv6 host", cfg: NetworkBootConfig{URL: "http://[2001:db8::1]/a.efi", Protocol: "httpv6"}, firmware: "efi", wantProtocol: "httpv6"},
		{name: "https with local cert", cfg: NetworkBootConfig{URL: "https://boot.example.com/a.efi", CACertificate: cert}, firmware: "efi"},
		{name: "https with datastore cert", cfg: NetworkBootConfig{URL: "https://boot.example.com/a.efi", CACertificate: "[ds1] certs/ca.der"}, firmware: "efi"},
		{name: "packer http server", cfg: NetworkBootConfig{URL: "http://{{ .HTTPIP }}:{{ .HTTPPort }}/EFI/BOOT/grubx64.efi"}, firmware: "efi", httpServer: true, wantURL: "http://{{ .HTTPIP }}:{{ .HTTPPort }}/EFI/BOOT/grubx64.efi"},
		{name: "packer http server compact tokens", cfg: NetworkBootConfig{URL: "http://{{.HTTPIP}}:{{.HTTPPort}}/a.efi"}, firmware: "efi", httpServer: true},
		{name: "user variable in cert path", cfg: NetworkBootConfig{URL: "https://boot.example.com/a.efi", CACertificate: "{{ user `ca` }}"}, firmware: "efi", userVars: map[string]string{"ca": cert}},
		{name: "user variable in url keeps runtime tokens", cfg: NetworkBootConfig{URL: "http://{{ .HTTPIP }}:{{ .HTTPPort }}/{{ user `dir` }}/a.efi"}, firmware: "efi", httpServer: true, userVars: map[string]string{"dir": "rhel9"}, wantURL: "http://{{ .HTTPIP }}:{{ .HTTPPort }}/rhel9/a.efi"},

		{name: "missing url", cfg: NetworkBootConfig{}, firmware: "efi", wantErr: `"url" is required`},
		{name: "ftp scheme", cfg: NetworkBootConfig{URL: "ftp://boot.example.com/a.efi"}, firmware: "efi", wantErr: "must use http or https"},
		{name: "no scheme", cfg: NetworkBootConfig{URL: "boot.example.com/a.efi"}, firmware: "efi", wantErr: "must use http or https"},
		{name: "no host", cfg: NetworkBootConfig{URL: "http:///a.efi"}, firmware: "efi", wantErr: "must include a host"},
		{name: "no path", cfg: NetworkBootConfig{URL: "http://boot.example.com"}, firmware: "efi", wantErr: "path of the boot file"},
		{name: "root path only", cfg: NetworkBootConfig{URL: "http://boot.example.com/"}, firmware: "efi", wantErr: "path of the boot file"},
		{name: "credentials", cfg: NetworkBootConfig{URL: "http://user:pass@boot.example.com/a.efi"}, firmware: "efi", wantErr: "username or password"},
		{name: "username only", cfg: NetworkBootConfig{URL: "http://user@boot.example.com/a.efi"}, firmware: "efi", wantErr: "username or password"},
		{name: "unknown template", cfg: NetworkBootConfig{URL: "http://{{ .Other }}/a.efi"}, firmware: "efi", wantErr: "template"},
		{name: "secure boot firmware", cfg: NetworkBootConfig{URL: "http://boot.example.com/a.efi"}, firmware: "efi-secure", wantErr: `does not support firmware "efi-secure"`},
		{name: "bios firmware", cfg: NetworkBootConfig{URL: "http://boot.example.com/a.efi"}, firmware: "bios", wantErr: `requires firmware "efi"`},
		{name: "empty firmware", cfg: NetworkBootConfig{URL: "http://boot.example.com/a.efi"}, firmware: "", wantErr: `requires firmware "efi"`},
		{name: "bad protocol", cfg: NetworkBootConfig{URL: "http://boot.example.com/a.efi", Protocol: "ipv4"}, firmware: "efi", wantErr: `"protocol" must be`},
		{name: "https needs cert", cfg: NetworkBootConfig{URL: "https://boot.example.com/a.efi"}, firmware: "efi", wantErr: `"ca_certificate" is required`},
		{name: "http rejects cert", cfg: NetworkBootConfig{URL: "http://boot.example.com/a.efi", CACertificate: cert}, firmware: "efi", wantErr: "not allowed when"},
		{name: "http token without server", cfg: NetworkBootConfig{URL: "http://{{ .HTTPIP }}:{{ .HTTPPort }}/a.efi"}, firmware: "efi", wantErr: "http_directory"},
		{name: "http port token alone without server", cfg: NetworkBootConfig{URL: "http://boot.example.com:{{ .HTTPPort }}/a.efi"}, firmware: "efi", wantErr: "http_directory"},
		{name: "https with packer server", cfg: NetworkBootConfig{URL: "https://{{ .HTTPIP }}:{{ .HTTPPort }}/a.efi", CACertificate: cert}, firmware: "efi", httpServer: true, wantErr: "does not support https"},
		{name: "missing local cert", cfg: NetworkBootConfig{URL: "https://boot.example.com/a.efi", CACertificate: "/nonexistent/ca.pem"}, firmware: "efi", wantErr: "invalid \"ca_certificate\""},
		{name: "private key as cert", cfg: NetworkBootConfig{URL: "https://boot.example.com/a.efi", CACertificate: key}, firmware: "efi", wantErr: "private key"},
		{name: "datastore cert not der", cfg: NetworkBootConfig{URL: "https://boot.example.com/a.efi", CACertificate: "[ds1] certs/ca.pem"}, firmware: "efi", wantErr: "ending in \".der\""},
		{name: "datastore cert traversal", cfg: NetworkBootConfig{URL: "https://boot.example.com/a.efi", CACertificate: "[ds1] ../x/ca.der"}, firmware: "efi", wantErr: `".."`},
		{name: "configuration_parameters conflict", cfg: NetworkBootConfig{URL: "http://boot.example.com/a.efi"}, firmware: "efi", params: map[string]string{"networkBootUri": "x"}, wantErr: `"networkBootUri" is set by`},
		{name: "configuration_parameters tls conflict", cfg: NetworkBootConfig{URL: "http://boot.example.com/a.efi"}, firmware: "efi", params: map[string]string{"uefi.tls.CaCertificateDefault.file0": "x"}, wantErr: "is set by"},
		{name: "unrelated parameters are fine", cfg: NetworkBootConfig{URL: "http://boot.example.com/a.efi"}, firmware: "efi", params: map[string]string{"disk.EnableUUID": "TRUE"}},
		{name: "boot order with ethernet", cfg: NetworkBootConfig{URL: "http://boot.example.com/a.efi"}, firmware: "efi", bootOrder: "disk,ethernet"},
		{name: "boot order without ethernet warns", cfg: NetworkBootConfig{URL: "http://boot.example.com/a.efi"}, firmware: "efi", bootOrder: "disk,cdrom", wantWarn: "does not include \"ethernet\""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := &interpolate.Context{UserVariables: tt.userVars}
			cfg := tt.cfg
			warns, errs := cfg.Prepare(ctx, tt.firmware, tt.httpServer, tt.params, tt.bootOrder)

			if tt.wantErr != "" {
				var joined []string
				for _, e := range errs {
					joined = append(joined, e.Error())
				}
				if !strings.Contains(strings.Join(joined, "\n"), tt.wantErr) {
					t.Fatalf("expected an error containing %q, got %v", tt.wantErr, errs)
				}
				return
			}
			if len(errs) > 0 {
				t.Fatalf("unexpected errors: %v", errs)
			}
			if len(warns) == 0 || warns[0] != NetworkBootExperimentalMessage {
				t.Fatalf("expected the experimental warning first, got %v", warns)
			}
			warns = warns[1:]
			if strings.HasPrefix(tt.cfg.URL, "https://") {
				if len(warns) == 0 || warns[0] != NetworkBootHTTPSWarning {
					t.Fatalf("expected the https warning, got %v", warns)
				}
				warns = warns[1:]
			}
			if tt.wantWarn != "" {
				if len(warns) != 1 || !strings.Contains(warns[0], tt.wantWarn) {
					t.Fatalf("expected a warning containing %q, got %v", tt.wantWarn, warns)
				}
			} else if len(warns) != 0 {
				t.Fatalf("unexpected warnings: %v", warns)
			}
			if tt.wantProtocol != "" && cfg.Protocol != tt.wantProtocol {
				t.Fatalf("expected protocol %q, got %q", tt.wantProtocol, cfg.Protocol)
			}
			if tt.wantURL != "" && cfg.URL != tt.wantURL {
				t.Fatalf("expected url %q, got %q", tt.wantURL, cfg.URL)
			}
			if cfg.Protocol == "" {
				t.Fatal("expected the protocol to default")
			}
		})
	}
}

func TestNetworkBootConfig_RenderURL(t *testing.T) {
	c := &NetworkBootConfig{URL: "http://{{ .HTTPIP }}:{{ .HTTPPort }}/EFI/BOOT/grubx64.efi"}
	if got := c.RenderURL("192.0.2.5", 8080); got != "http://192.0.2.5:8080/EFI/BOOT/grubx64.efi" {
		t.Fatalf("unexpected url: %s", got)
	}
	if got := c.RenderURL("2001:db8::5", 8080); got != "http://[2001:db8::5]:8080/EFI/BOOT/grubx64.efi" {
		t.Fatalf("expected brackets for ipv6: %s", got)
	}
	if got := c.RenderURL("[2001:db8::5]", 8080); got != "http://[2001:db8::5]:8080/EFI/BOOT/grubx64.efi" {
		t.Fatalf("expected no double brackets: %s", got)
	}
	plain := &NetworkBootConfig{URL: "http://boot.example.com/a.efi"}
	if got := plain.RenderURL("192.0.2.5", 1); got != plain.URL {
		t.Fatalf("a url without tokens must not change: %s", got)
	}
}
