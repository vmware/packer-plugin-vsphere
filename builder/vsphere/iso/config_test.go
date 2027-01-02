// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package iso

import (
	"strings"
	"testing"
)

func TestISOConfig_AdapterIndexOutOfRange(t *testing.T) {
	raw := minimalISOConfig()
	raw["ip_wait_adapter_index"] = 18
	raw["network_adapters"] = []any{
		map[string]any{"network": "VM Network", "network_card": "vmxnet3"},
		map[string]any{"network": "VM Network", "network_card": "vmxnet3"},
		map[string]any{"network": "VM Network", "network_card": "vmxnet3"},
		map[string]any{"network": "VM Network", "network_card": "vmxnet3"},
	}
	c := new(Config)
	_, err := c.Prepare(raw)
	if err == nil {
		t.Fatal("expected ip_wait_adapter_index error")
	}
	want := "ip_wait_adapter_index is 18; valid indexes are 0 to 3 (4 network adapters)"
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("got %q, want it to contain %q", err.Error(), want)
	}
}

func TestISOConfig_DisableIpWaitRequiresHost(t *testing.T) {
	raw := minimalISOConfig()
	raw["disable_ip_wait"] = true
	c := new(Config)
	_, err := c.Prepare(raw)
	if err == nil {
		t.Fatal("expected disable_ip_wait error when ssh_host/winrm_host is unset")
	}
	if !strings.Contains(err.Error(), "disable_ip_wait") {
		t.Fatalf("expected disable_ip_wait error, got: %s", err)
	}
}

func TestISOConfig_DisableIpWaitWithSSHHost(t *testing.T) {
	raw := minimalISOConfig()
	raw["disable_ip_wait"] = true
	raw["ssh_host"] = "192.168.1.10"
	c := new(Config)
	warns, err := c.Prepare(raw)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	for _, w := range warns {
		if strings.Contains(w, "disable_ip_wait") {
			t.Fatalf("did not expect disable_ip_wait warning, got %#v", warns)
		}
	}
}

func TestISOConfig_DisableIpWaitWithCommunicatorNone(t *testing.T) {
	raw := minimalISOConfig()
	raw["disable_ip_wait"] = true
	raw["communicator"] = "none"
	delete(raw, "ssh_username")
	delete(raw, "ssh_password")
	c := new(Config)
	warns, err := c.Prepare(raw)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	for _, w := range warns {
		if strings.Contains(w, "disable_ip_wait") {
			t.Fatalf("did not expect disable_ip_wait warning with communicator none, got %#v", warns)
		}
	}
}

func minimalISOConfig() map[string]any {
	return map[string]any{
		"vcenter_server": "vc01.example.com",
		"username":       "administrator@vsphere.local",
		"password":       "VMw@re1!",
		"vm_name":        "vm-01",
		"host":           "esx01.example.com",
		"storage": map[string]any{
			"disk_size": 1024,
		},
		"ssh_username": "root",
		"ssh_password": "VMw@re1!",
	}
}

func TestISOConfig_RemoveVApp(t *testing.T) {
	tc := []struct {
		name    string
		extra   map[string]any
		wantErr string
	}{
		{name: "remove_vapp_config without a vapp block", extra: map[string]any{"remove_vapp_config": true}},
		{name: "remove_vapp_properties", extra: map[string]any{"remove_vapp_properties": []any{"user-data"}}},
		{name: "empty remove_vapp_properties", extra: map[string]any{"remove_vapp_properties": []any{}}, wantErr: "'remove_vapp_properties' must not be empty"},
		{
			name:    "both options",
			extra:   map[string]any{"remove_vapp_config": true, "remove_vapp_properties": []any{"user-data"}},
			wantErr: "'remove_vapp_properties' cannot be used with 'remove_vapp_config'",
		},
	}
	for _, c := range tc {
		t.Run(c.name, func(t *testing.T) {
			raw := minimalISOConfig()
			for k, v := range c.extra {
				raw[k] = v
			}
			_, err := new(Config).Prepare(raw)
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %s", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("got %v, want it to contain %q", err, c.wantErr)
			}
		})
	}
}

func TestISOConfig_ISOChecksum(t *testing.T) {
	const checksumError = "invalid checksum"
	for name, tc := range map[string]struct {
		checksum    string
		extra       map[string]any
		wantErr     string
		wantWarning bool
	}{
		"valid":                   {checksum: "md5:5be8a16beb26a256fe6c8c46960d0fc3"},
		"unknown":                 {checksum: "<unknown>"},
		"unknown with both URLs":  {checksum: "<unknown>", extra: map[string]any{"iso_urls": []any{"https://example.com/b.iso"}}, wantErr: "Only one of iso_url or iso_urls"},
		"none":                    {checksum: "none", wantWarning: true},
		"missing":                 {wantErr: "A checksum must be specified"},
		"invalid":                 {checksum: "md5:zz", wantErr: checksumError},
		"contains the marker":     {checksum: "md5:<unknown>", wantErr: checksumError},
		"unknown is case matched": {checksum: "<UNKNOWN>", wantErr: checksumError},
	} {
		t.Run(name, func(t *testing.T) {
			raw := minimalISOConfig()
			raw["iso_url"] = "https://example.com/a.iso"
			raw["iso_checksum"] = tc.checksum
			for k, v := range tc.extra {
				raw[k] = v
			}
			c := new(Config)
			warnings, err := c.Prepare(raw)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("expected error containing %q, got: %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %s", err)
			}
			// An unresolved value must never turn into "none", which would
			// turn off the verification of the download.
			if !strings.EqualFold(c.ISOChecksum, tc.checksum) {
				t.Errorf("expected iso_checksum %q to be kept, got %q", tc.checksum, c.ISOChecksum)
			}
			if got := strings.Contains(strings.Join(warnings, "\n"), "checksum"); got != tc.wantWarning {
				t.Errorf("unexpected warnings: %q", warnings)
			}
		})
	}
}

func TestISOConfig_NetworkBoot(t *testing.T) {
	tc := []struct {
		name     string
		extra    map[string]any
		wantErr  string
		wantWarn string
		wantURL  string
	}{
		{
			name:    "http",
			extra:   map[string]any{"firmware": "efi", "network_boot": map[string]any{"url": "http://boot.example.com/EFI/BOOT/grubx64.efi"}},
			wantURL: "http://boot.example.com/EFI/BOOT/grubx64.efi",
		},
		{
			name: "packer http server variables are kept for run time",
			extra: map[string]any{
				"firmware":       "efi",
				"http_directory": "http",
				"network_boot":   map[string]any{"url": "http://{{ .HTTPIP }}:{{ .HTTPPort }}/EFI/BOOT/grubx64.efi"},
			},
			wantURL: "http://{{ .HTTPIP }}:{{ .HTTPPort }}/EFI/BOOT/grubx64.efi",
		},
		{
			name: "http content also enables the packer http server",
			extra: map[string]any{
				"firmware":     "efi",
				"http_content": map[string]any{"/ks.cfg": "x"},
				"network_boot": map[string]any{"url": "http://{{ .HTTPIP }}:{{ .HTTPPort }}/a.efi"},
			},
		},
		{
			name:    "variables without an http server",
			extra:   map[string]any{"firmware": "efi", "network_boot": map[string]any{"url": "http://{{ .HTTPIP }}:{{ .HTTPPort }}/a.efi"}},
			wantErr: "http_directory",
		},
		{
			name:    "bios firmware",
			extra:   map[string]any{"network_boot": map[string]any{"url": "http://boot.example.com/a.efi"}},
			wantErr: `requires firmware "efi"`,
		},
		{
			name:    "missing url",
			extra:   map[string]any{"firmware": "efi", "network_boot": map[string]any{}},
			wantErr: `"url" is required`,
		},
		{
			name: "conflicting configuration parameter",
			extra: map[string]any{
				"firmware":                 "efi",
				"configuration_parameters": map[string]any{"networkBootUri": "http://x/a.efi"},
				"network_boot":             map[string]any{"url": "http://boot.example.com/a.efi"},
			},
			wantErr: `"networkBootUri" is set by "network_boot"`,
		},
		{
			name:     "boot order without ethernet",
			extra:    map[string]any{"firmware": "efi", "boot_order": "disk,cdrom", "network_boot": map[string]any{"url": "http://boot.example.com/a.efi"}},
			wantWarn: `does not include "ethernet"`,
		},
		{
			name:  "no network boot block changes nothing",
			extra: map[string]any{"firmware": "efi"},
		},
	}
	for _, tt := range tc {
		t.Run(tt.name, func(t *testing.T) {
			raw := minimalISOConfig()
			for k, v := range tt.extra {
				raw[k] = v
			}
			c := new(Config)
			warns, err := c.Prepare(raw)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("expected an error containing %q, got %v", tt.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %s", err)
			}
			if tt.wantWarn != "" {
				found := false
				for _, w := range warns {
					found = found || strings.Contains(w, tt.wantWarn)
				}
				if !found {
					t.Fatalf("expected a warning containing %q, got %v", tt.wantWarn, warns)
				}
			}
			if _, hasBlock := tt.extra["network_boot"]; !hasBlock {
				if c.NetworkBoot != nil {
					t.Fatal("expected no network boot configuration")
				}
				return
			}
			if c.NetworkBoot == nil {
				t.Fatal("expected the network boot configuration")
			}
			if c.NetworkBoot.Protocol != "httpv4" {
				t.Fatalf("expected the default protocol, got %q", c.NetworkBoot.Protocol)
			}
			if tt.wantURL != "" && c.NetworkBoot.URL != tt.wantURL {
				t.Fatalf("expected url %q, got %q", tt.wantURL, c.NetworkBoot.URL)
			}
		})
	}
}
