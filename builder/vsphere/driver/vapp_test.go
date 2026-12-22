// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package driver

import (
	"context"
	"testing"

	"github.com/vmware/govmomi/vim25/types"
)

func TestNewVAppConfigSpec(t *testing.T) {
	spec := newVAppConfigSpec(map[string]string{
		"hostname":    "host1",
		"public-keys": "ssh-rsa AAA",
	})

	if spec == nil {
		t.Fatal("expected non-nil VmConfigSpec")
	}
	if len(spec.Property) != 2 {
		t.Fatalf("expected 2 properties, got %d", len(spec.Property))
	}
	if len(spec.OvfEnvironmentTransport) != 2 {
		t.Fatalf("expected guestInfo transports, got %v", spec.OvfEnvironmentTransport)
	}

	ids := make(map[string]types.VAppPropertySpec)
	for _, p := range spec.Property {
		if p.Operation != types.ArrayUpdateOperationAdd {
			t.Fatalf("expected add operation for %s, got %s", p.Info.Id, p.Operation)
		}
		ids[p.Info.Id] = p
	}

	if ids["public-keys"].Info.Label != "SSH Public Keys" {
		t.Fatalf("unexpected label for public-keys: %s", ids["public-keys"].Info.Label)
	}
	if ids["hostname"].Info.Value != "host1" {
		t.Fatalf("unexpected hostname value: %s", ids["hostname"].Info.Value)
	}
}

func TestBuildVAppConfigSpecNoVAppWithoutEnable(t *testing.T) {
	_, err := buildVAppConfigSpecFromInfo(nil, false, map[string]string{"hostname": "host1"})
	if err == nil {
		t.Fatal("expected error when vApp is missing and enable is false")
	}
}

func TestBuildVAppConfigSpecEditsExistingProperty(t *testing.T) {
	userConfigurable := true
	vApp := &types.VmConfigInfo{
		Property: []types.VAppPropertyInfo{
			{
				Key:              7,
				Id:               "hostname",
				UserConfigurable: &userConfigurable,
			},
		},
	}

	spec, err := buildVAppConfigSpecFromInfo(vApp, false, map[string]string{"hostname": "new-host"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if spec == nil || len(spec.Property) != 1 {
		t.Fatalf("expected one property spec, got %#v", spec)
	}
	if spec.Property[0].Operation != types.ArrayUpdateOperationEdit {
		t.Fatalf("expected edit operation, got %s", spec.Property[0].Operation)
	}
	if spec.Property[0].Info.Value != "new-host" {
		t.Fatalf("unexpected value: %s", spec.Property[0].Info.Value)
	}
}

func TestBuildVAppConfigSpecAddsMissingPropertyWhenEnabled(t *testing.T) {
	userConfigurable := true
	vApp := &types.VmConfigInfo{
		Property: []types.VAppPropertyInfo{
			{
				Key:              1,
				Id:               "hostname",
				UserConfigurable: &userConfigurable,
			},
		},
	}

	spec, err := buildVAppConfigSpecFromInfo(vApp, true, map[string]string{
		"hostname":    "host1",
		"public-keys": "ssh-rsa AAA",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if spec == nil || len(spec.Property) != 2 {
		t.Fatalf("expected edit and add operations, got %#v", spec)
	}
}

func TestRemoveVAppPropertiesSpec(t *testing.T) {
	info := &types.VmConfigInfo{Property: []types.VAppPropertyInfo{
		{Key: 1, Id: "hostname", UserConfigurable: types.NewBool(true)},
		{Key: 2, Id: "user-data", UserConfigurable: types.NewBool(true)},
		{Key: 5, Id: "locked", UserConfigurable: types.NewBool(false)},
		{Key: 7, Id: "public-keys", UserConfigurable: types.NewBool(true)},
	}}

	spec, err := removeVAppPropertiesSpec(info, []string{"user-data", "locked", "public-keys"})
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	want := []int32{2, 5, 7}
	if len(spec.Property) != len(want) {
		t.Fatalf("expected %d property changes, got %d", len(want), len(spec.Property))
	}
	for i, p := range spec.Property {
		if p.Operation != types.ArrayUpdateOperationRemove {
			t.Errorf("property %d: operation %s, want remove", i, p.Operation)
		}
		if p.RemoveKey != want[i] {
			t.Errorf("property %d: removeKey %v, want %d", i, p.RemoveKey, want[i])
		}
		if p.Info == nil || p.Info.Key != want[i] {
			t.Errorf("property %d: info key %v, want %d", i, p.Info, want[i])
		}
	}
	if spec.Product != nil || spec.OvfEnvironmentTransport != nil || spec.IpAssignment != nil {
		t.Error("expected only property changes")
	}
}

func TestRemoveVAppPropertiesSpec_Missing(t *testing.T) {
	info := &types.VmConfigInfo{Property: []types.VAppPropertyInfo{{Key: 1, Id: "hostname"}}}

	_, err := removeVAppPropertiesSpec(info, []string{"user-data", "hostname", "public-keys"})
	if err == nil || err.Error() != "vApp properties not found on the virtual machine: user-data, public-keys" {
		t.Fatalf("unexpected error: %v", err)
	}

	_, err = removeVAppPropertiesSpec(nil, []string{"user-data"})
	if err == nil || err.Error() != "vApp properties not found on the virtual machine: user-data" {
		t.Fatalf("unexpected error without a vApp configuration: %v", err)
	}
}

func TestRemoveVAppConfigSpec(t *testing.T) {
	spec := removeVAppConfigSpec()
	if spec.VAppConfigRemoved == nil || !*spec.VAppConfigRemoved {
		t.Fatal("expected vAppConfigRemoved to be true")
	}
	if spec.VAppConfig != nil {
		t.Fatal("expected vAppConfig to be unset")
	}
}

func TestVirtualMachineDriver_RemoveVAppProperties(t *testing.T) {
	sim := mustVPXSimulator(t)
	vm, _ := mustPreCreatedVM(t, sim)
	v := vm.(*VirtualMachineDriver)
	if err := v.Reconfigure(types.VirtualMachineConfigSpec{VAppConfig: newVAppConfigSpec(map[string]string{
		"hostname": "host1", "user-data": "e30=", "public-keys": "",
	})}); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	if err := v.RemoveVAppProperties([]string{"user-data", "missing"}); err == nil {
		t.Fatal("expected an error for a missing property")
	}
	if err := v.RemoveVAppProperties([]string{"user-data", "public-keys"}); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	props, err := v.Properties(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, p := range props.Config.VAppConfig.GetVmConfigInfo().Property {
		ids = append(ids, p.Id)
	}
	if len(ids) != 1 || ids[0] != "hostname" {
		t.Fatalf("unexpected remaining properties: %v", ids)
	}
}
