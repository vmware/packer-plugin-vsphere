// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package acceptance

import (
	"strings"
	"testing"

	"github.com/vmware/packer-plugin-vsphere/testing/env"
)

// RequireSupervisor skips the test unless the five core Supervisor ACC
// variables are set.
func RequireSupervisor(t *testing.T, acc env.AccConfig) {
	t.Helper()
	missing := missingSupervisorCore(acc)
	if len(missing) == 0 {
		return
	}
	t.Skipf("Supervisor acceptance tests skipped: set %s", strings.Join(missing, ", "))
}

// RequireSupervisorPublish skips the test unless a publish content library is set.
func RequireSupervisorPublish(t *testing.T, acc env.AccConfig) {
	t.Helper()
	if acc.SupervisorPublishLocation == "" {
		t.Skipf("set %s to run the Supervisor publish ACC row", env.SupervisorPublishLocation)
	}
}

// RequireSupervisorImport skips the test unless import URL and location are set.
// An https:// import URL also requires the CA PEM.
func RequireSupervisorImport(t *testing.T, acc env.AccConfig) {
	t.Helper()
	var missing []string
	if acc.SupervisorImportURL == "" {
		missing = append(missing, env.SupervisorImportURL)
	}
	if acc.SupervisorImportLocation == "" {
		missing = append(missing, env.SupervisorImportLocation)
	}
	if strings.HasPrefix(acc.SupervisorImportURL, "https://") && acc.SupervisorImportCACert == "" {
		missing = append(missing, env.SupervisorImportCACert)
	}
	if len(missing) == 0 {
		return
	}
	t.Skipf("Supervisor import ACC row skipped: set %s", strings.Join(missing, ", "))
}

func missingSupervisorCore(acc env.AccConfig) []string {
	var missing []string
	if acc.SupervisorKubeconfig == "" {
		missing = append(missing, env.SupervisorKubeconfig)
	}
	if acc.SupervisorNamespace == "" {
		missing = append(missing, env.SupervisorNamespace)
	}
	if acc.SupervisorClass == "" {
		missing = append(missing, env.SupervisorClass)
	}
	if acc.SupervisorStorageClass == "" {
		missing = append(missing, env.SupervisorStorageClass)
	}
	if acc.SupervisorImage == "" {
		missing = append(missing, env.SupervisorImage)
	}
	return missing
}
