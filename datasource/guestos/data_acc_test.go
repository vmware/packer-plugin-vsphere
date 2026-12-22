// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package guestos

import (
	"slices"
	"testing"

	"github.com/vmware/packer-plugin-vsphere/testing/acceptance"
	"github.com/vmware/packer-plugin-vsphere/testing/env"
)

func TestAccDatasourceGuestOS(t *testing.T) {
	acceptance.RequireAcceptance(t)
	acc := env.AccFromEnv()

	targets := map[string]map[string]any{
		"cluster": {"cluster": acc.Cluster},
		"host":    {"host": acc.Host},
	}
	for name, filters := range targets {
		t.Run(name, func(t *testing.T) {
			output := acceptance.ExecuteDatasource(t, &Datasource{}, acceptance.DatasourceConfig(acc, filters))

			if got := intAttr(t, output, "vm_version"); got <= 0 {
				t.Fatalf("expected a positive vm_version, got %d", got)
			}
			guests := stringList(output.GetAttr("guest_os_types"))
			if len(guests) == 0 {
				t.Fatal("expected at least one create-supported guest OS type")
			}
			if !slices.IsSorted(guests) {
				t.Fatal("expected guest_os_types in sorted order")
			}

			// Confirm one of the returned identifiers and check its details.
			config := map[string]any{"guest_os_type": guests[0]}
			for k, v := range filters {
				config[k] = v
			}
			detail := acceptance.ExecuteDatasource(t, &Datasource{}, acceptance.DatasourceConfig(acc, config))
			if got := detail.GetAttr("guest_os_type").AsString(); got != guests[0] {
				t.Fatalf("unexpected guest_os_type: expected %q, got %q", guests[0], got)
			}
			if got := detail.GetAttr("family").AsString(); got == "" {
				t.Fatal("expected a non-empty family")
			}
		})
	}
}
