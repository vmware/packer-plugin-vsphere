// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package acceptance

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/vmware/govmomi/vim25/mo"
	"github.com/vmware/govmomi/vim25/types"
	"github.com/vmware/packer-plugin-vsphere/builder/vsphere/driver"
)

// VAppPropertyIDs returns the sorted vApp property IDs of a virtual machine,
// or nil when it has no vApp configuration.
func VAppPropertyIDs(d driver.Driver, ref types.ManagedObjectReference) ([]string, error) {
	c := d.(*driver.VCenterDriver)
	var vm mo.VirtualMachine
	if err := c.Client.RetrieveOne(c.Ctx, ref, []string{"config.vAppConfig"}, &vm); err != nil {
		return nil, fmt.Errorf("cannot read vApp configuration: %v", err)
	}
	if vm.Config == nil {
		return nil, nil
	}
	return vAppIDs(vm.Config.VAppConfig), nil
}

// CheckLogOrder asserts that first appears in the build log before second.
func CheckLogOrder(logfile, first, second string) error {
	log, err := os.ReadFile(logfile)
	if err != nil {
		return fmt.Errorf("cannot read build log: %v", err)
	}
	i, j := strings.Index(string(log), first), strings.Index(string(log), second)
	if i < 0 || j < 0 || i > j {
		return fmt.Errorf("expected %q before %q in the build log %s", first, second, logfile)
	}
	return nil
}

// CheckVAppPropertyIDs compares vApp property IDs with the expected IDs.
// A nil want expects no vApp configuration.
func CheckVAppPropertyIDs(label string, got, want []string) error {
	if want == nil && got != nil {
		return fmt.Errorf("%s: expected no vApp configuration, got properties [%s]", label, strings.Join(got, ", "))
	}
	if want != nil && got == nil {
		return fmt.Errorf("%s: expected vApp properties [%s], got no vApp configuration", label, strings.Join(want, ", "))
	}
	want = slices.Sorted(slices.Values(want))
	if !slices.Equal(got, want) {
		return fmt.Errorf("%s: expected vApp properties [%s], got [%s]", label, strings.Join(want, ", "), strings.Join(got, ", "))
	}
	return nil
}

func vAppIDs(config types.BaseVmConfigInfo) []string {
	if config == nil {
		return nil
	}
	ids := []string{}
	for _, p := range config.GetVmConfigInfo().Property {
		ids = append(ids, p.Id)
	}
	slices.Sort(ids)
	return ids
}
