// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package hardwareversion

import (
	"slices"
	"testing"

	"github.com/vmware/packer-plugin-vsphere/testing/acceptance"
	"github.com/vmware/packer-plugin-vsphere/testing/env"
)

func TestAccDatasourceHardwareVersion(t *testing.T) {
	acceptance.RequireAcceptance(t)
	acc := env.AccFromEnv()

	targets := map[string]map[string]any{
		"cluster": {"cluster": acc.Cluster},
		"host":    {"host": acc.Host},
	}
	for name, filters := range targets {
		t.Run(name, func(t *testing.T) {
			output := acceptance.ExecuteDatasource(t, &Datasource{}, acceptance.DatasourceConfig(acc, filters))

			supported := intList(t, output.GetAttr("create_supported_versions"))
			if len(supported) == 0 {
				t.Fatal("expected at least one create-supported hardware version")
			}
			if !slices.IsSorted(supported) {
				t.Fatalf("expected create_supported_versions in ascending order, got %v", supported)
			}
			if got := intAttr(t, output, "latest_version"); got != supported[len(supported)-1] {
				t.Fatalf("unexpected latest_version: expected %d, got %d", supported[len(supported)-1], got)
			}
			defaultVersion := intAttr(t, output, "default_version")
			if got := intAttr(t, output, "vm_version"); got != defaultVersion {
				t.Fatalf("unexpected vm_version: expected default %d, got %d", defaultVersion, got)
			}
		})
	}
}
