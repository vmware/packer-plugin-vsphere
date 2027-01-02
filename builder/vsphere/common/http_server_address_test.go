// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"errors"
	"strings"
	"testing"

	"github.com/hashicorp/packer-plugin-sdk/multistep"
)

func TestHTTPServerAddress(t *testing.T) {
	tests := []struct {
		name     string
		state    map[string]any
		wantIP   string
		wantPort int
		wantErr  string
	}{
		{"bind address", map[string]any{"http_port": 8080, "http_bind_address": "192.0.2.10"}, "192.0.2.10", 8080, ""},
		{"http ip", map[string]any{"http_port": 8081, "http_ip": "192.0.2.11"}, "192.0.2.11", 8081, ""},
		{"last non-empty wins", map[string]any{"http_port": 9000, "http_bind_address": "192.0.2.10", "http_ip": "192.0.2.12"}, "192.0.2.12", 9000, ""},
		{"empty values skipped", map[string]any{"http_port": 9000, "http_bind_address": "192.0.2.10", "http_ip": ""}, "192.0.2.10", 9000, ""},
		{"no server", map[string]any{"http_port": 0}, "", 0, ""},
		{"no address", map[string]any{"http_port": 8080}, "", 8080, "error determining IP address"},
		{"invalid http ip", map[string]any{"http_port": 8080, "http_ip": "not-an-ip"}, "", 8080, "error using IP address not-an-ip"},
		{"default bind address rejected as http ip", map[string]any{"http_port": 8080, "http_ip": "0.0.0.0"}, "", 8080, "error using IP address 0.0.0.0"},
		{"unknown interface", map[string]any{"http_port": 8080, "http_interface": "does-not-exist0"}, "", 8080, "error using interface does-not-exist0"},
		{"port missing", map[string]any{"http_bind_address": "192.0.2.10"}, "", 0, "http_port"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := new(multistep.BasicStateBag)
			for k, v := range tt.state {
				state.Put(k, v)
			}
			ip, port, err := httpServerAddress(state)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("expected error containing %q, got %v", tt.wantErr, err)
				}
				if tt.name == "port missing" && !errors.Is(err, errHTTPPortNotInState) {
					t.Fatal("expected errHTTPPortNotInState")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %s", err)
			}
			if ip != tt.wantIP || port != tt.wantPort {
				t.Fatalf("expected %q:%d, got %q:%d", tt.wantIP, tt.wantPort, ip, port)
			}
		})
	}
}
