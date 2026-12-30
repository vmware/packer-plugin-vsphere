// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package acceptance

import (
	"testing"

	"github.com/vmware/packer-plugin-vsphere/testing/env"
)

func TestMissingSupervisorCore(t *testing.T) {
	missing := missingSupervisorCore(env.AccConfig{})
	if len(missing) != 5 {
		t.Fatalf("empty config missing vars: got %v", missing)
	}

	acc := env.AccConfig{
		SupervisorKubeconfig:   "/tmp/kubeconfig",
		SupervisorNamespace:    "ns",
		SupervisorClass:        "class",
		SupervisorStorageClass: "storage",
		SupervisorImage:        "image",
	}
	if got := missingSupervisorCore(acc); len(got) != 0 {
		t.Fatalf("complete config missing vars: got %v", got)
	}
}
