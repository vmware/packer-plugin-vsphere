// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package acceptance

import (
	"strings"
	"testing"
)

func TestNewSupervisorSourceName(t *testing.T) {
	name := NewSupervisorSourceName()
	if name == "" {
		t.Fatal("NewSupervisorSourceName returned empty name")
	}
	if len(name) > 15 {
		t.Fatalf("NewSupervisorSourceName length %d exceeds 15: %q", len(name), name)
	}
	if !strings.HasPrefix(name, "acc") {
		t.Fatalf("NewSupervisorSourceName prefix: got %q", name)
	}
}
