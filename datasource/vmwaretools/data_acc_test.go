// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package vmwaretools

import (
	"testing"

	"github.com/vmware/packer-plugin-vsphere/testing/acceptance"
)

// Runs against the live Broadcom repository; no vCenter instance is used.
func TestAccDatasourceVMwareTools(t *testing.T) {
	acceptance.RequireAcceptance(t)

	t.Run("exact", func(t *testing.T) {
		output := acceptance.ExecuteDatasource(t, &Datasource{}, map[string]any{"version": "13.1.10"})
		for name, expected := range map[string]string{
			"iso_url":      "https://packages-prod.broadcom.com/tools/releases/13.1.10/windows/VMware-tools-windows-13.1.10-25901045.iso",
			"iso_checksum": "md5:5be8a16beb26a256fe6c8c46960d0fc3",
			"version":      "13.1.10",
			"build":        "25901045",
		} {
			if got := output.GetAttr(name).AsString(); got != expected {
				t.Errorf("unexpected %s: expected %q, got %q", name, expected, got)
			}
		}
	})

	for _, arch := range []string{"x64", "arm64"} {
		t.Run("latest "+arch, func(t *testing.T) {
			output := acceptance.ExecuteDatasource(t, &Datasource{}, map[string]any{"architecture": arch})
			if output.GetAttr("iso_url").AsString() == "" {
				t.Fatal("expected a non-empty iso_url")
			}
			if checksum := output.GetAttr("iso_checksum").AsString(); checksum == "none" {
				t.Errorf("expected an MD5 checksum, got %q", checksum)
			}
		})
	}
}
