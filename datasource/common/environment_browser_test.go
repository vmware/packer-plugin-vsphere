// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"slices"
	"testing"

	"github.com/vmware/govmomi/vim25/mo"
	"github.com/vmware/govmomi/vim25/types"
)

func TestParseVMXKey(t *testing.T) {
	tests := []struct {
		key    string
		want   int
		wantOK bool
	}{
		{key: "vmx-19", want: 19, wantOK: true},
		{key: "vmx-4", want: 4, wantOK: true},
		{key: "vmx-021", want: 21, wantOK: true},
		{key: "vmx-", wantOK: false},
		{key: "vmx-0", wantOK: false},
		{key: "vmx--1", wantOK: false},
		{key: "vmx-+1", wantOK: false},
		{key: "vmx-19a", wantOK: false},
		{key: "VMX-19", wantOK: false},
		{key: "19", wantOK: false},
		{key: "", wantOK: false},
		{key: "vmx-99999999999999999999", wantOK: false},
	}
	for _, tc := range tests {
		t.Run(tc.key, func(t *testing.T) {
			got, ok := ParseVMXKey(tc.key)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("ParseVMXKey(%q) = %d, %t; want %d, %t", tc.key, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestVMXKey(t *testing.T) {
	if got := VMXKey(21); got != "vmx-21" {
		t.Fatalf("VMXKey(21) = %q, want vmx-21", got)
	}
}

func TestFormatVersions(t *testing.T) {
	if got := FormatVersions([]int{17, 18, 19}); got != "17, 18, 19" {
		t.Fatalf("unexpected format: %q", got)
	}
	if got := FormatVersions(nil); got != "none" {
		t.Fatalf("unexpected format for empty list: %q", got)
	}
}

func TestValidateComputeTarget(t *testing.T) {
	if err := ValidateComputeTarget("cl", ""); err != nil {
		t.Fatalf("cluster only: unexpected error: %s", err)
	}
	if err := ValidateComputeTarget("", "esx"); err != nil {
		t.Fatalf("host only: unexpected error: %s", err)
	}
	if err := ValidateComputeTarget("cl", "esx"); err == nil {
		t.Fatal("both set: expected an error")
	}
	if err := ValidateComputeTarget("", ""); err == nil {
		t.Fatal("neither set: expected an error")
	}
}

func TestHardwareVersionsFromDescriptors(t *testing.T) {
	h1 := types.ManagedObjectReference{Type: "HostSystem", Value: "host-1"}
	h2 := types.ManagedObjectReference{Type: "HostSystem", Value: "host-2"}
	descriptors := []types.VirtualMachineConfigOptionDescriptor{
		{Key: "vmx-21", CreateSupported: true, Host: []types.ManagedObjectReference{h2}},
		{Key: "vmx-16", CreateSupported: false},
		{Key: "vmx-17", CreateSupported: true, Host: []types.ManagedObjectReference{h1, h2}},
		{Key: "vmx-19", CreateSupported: true},
		{Key: "vmx-20", CreateSupported: true, DefaultConfigOption: true},
		{Key: "vmx-20", CreateSupported: true},
		{Key: "not-a-version", CreateSupported: true, DefaultConfigOption: true},
	}

	all := HardwareVersionsFromDescriptors(descriptors, nil)
	if want := []int{17, 19, 20, 21}; !slices.Equal(all.CreateSupported, want) {
		t.Errorf("all hosts: create supported = %v, want %v", all.CreateSupported, want)
	}
	if all.Default != 20 || all.Latest != 21 {
		t.Errorf("all hosts: default/latest = %d/%d, want 20/21", all.Default, all.Latest)
	}
	if !all.Supports(21) || all.Supports(16) {
		t.Errorf("all hosts: unexpected Supports result")
	}

	host1 := HardwareVersionsFromDescriptors(descriptors, []types.ManagedObjectReference{h1})
	if want := []int{17, 19, 20}; !slices.Equal(host1.CreateSupported, want) {
		t.Errorf("host-1: create supported = %v, want %v", host1.CreateSupported, want)
	}
	if host1.Latest != 20 {
		t.Errorf("host-1: latest = %d, want 20", host1.Latest)
	}

	h3 := types.ManagedObjectReference{Type: "HostSystem", Value: "host-3"}
	host3 := HardwareVersionsFromDescriptors(descriptors, []types.ManagedObjectReference{h3})
	if want := []int{19, 20}; !slices.Equal(host3.CreateSupported, want) {
		t.Errorf("host-3: create supported = %v, want %v", host3.CreateSupported, want)
	}

	both := HardwareVersionsFromDescriptors(descriptors, []types.ManagedObjectReference{h1, h3})
	if want := []int{17, 19, 20}; !slices.Equal(both.CreateSupported, want) {
		t.Errorf("host-1 and host-3: create supported = %v, want %v", both.CreateSupported, want)
	}

	empty := HardwareVersionsFromDescriptors(nil, nil)
	if empty.Default != 0 || empty.Latest != 0 || len(empty.CreateSupported) != 0 {
		t.Errorf("empty: unexpected result %+v", empty)
	}
}

func TestHardwareVersionsHostsFor(t *testing.T) {
	h1 := TargetHost{Ref: types.ManagedObjectReference{Type: "HostSystem", Value: "host-1"}, Name: "esx-01"}
	h2 := TargetHost{Ref: types.ManagedObjectReference{Type: "HostSystem", Value: "host-2"}, Name: "esx-02"}
	descriptors := []types.VirtualMachineConfigOptionDescriptor{
		{Key: "vmx-19", CreateSupported: true},
		{Key: "vmx-20", CreateSupported: true, Host: []types.ManagedObjectReference{h1.Ref}},
		{Key: "vmx-21", CreateSupported: true, Host: []types.ManagedObjectReference{h2.Ref}},
		{Key: "vmx-21", CreateSupported: true, Host: []types.ManagedObjectReference{h1.Ref}},
		{Key: "vmx-16", CreateSupported: false},
	}
	versions := HardwareVersionsFromDescriptors(descriptors, nil)
	candidates := []TargetHost{h1, h2}

	names := func(hosts []TargetHost) []string {
		var out []string
		for _, h := range hosts {
			out = append(out, h.Name)
		}
		return out
	}
	tests := []struct {
		version int
		want    []string
	}{
		{19, []string{"esx-01", "esx-02"}},
		{20, []string{"esx-01"}},
		{21, []string{"esx-01", "esx-02"}},
		{16, nil},
		{22, nil},
	}
	for _, tc := range tests {
		if got := names(versions.HostsFor(tc.version, candidates)); !slices.Equal(got, tc.want) {
			t.Errorf("HostsFor(%d) = %v, want %v", tc.version, got, tc.want)
		}
	}
}

func TestHostIneligibility(t *testing.T) {
	host := func(conn types.HostSystemConnectionState, power types.HostSystemPowerState, maintenance bool) mo.HostSystem {
		var h mo.HostSystem
		h.Runtime.ConnectionState = conn
		h.Runtime.PowerState = power
		h.Runtime.InMaintenanceMode = maintenance
		return h
	}
	connected := types.HostSystemConnectionStateConnected
	on := types.HostSystemPowerStatePoweredOn
	tests := []struct {
		name string
		host mo.HostSystem
		want string
	}{
		{"eligible", host(connected, on, false), ""},
		{"maintenance", host(connected, on, true), "in maintenance mode"},
		{"disconnected", host(types.HostSystemConnectionStateDisconnected, on, false), "connection state disconnected"},
		{"powered off", host(connected, types.HostSystemPowerStatePoweredOff, false), "power state poweredOff"},
		{"several", host(types.HostSystemConnectionStateNotResponding, types.HostSystemPowerStateStandBy, true),
			"connection state notResponding, power state standBy, in maintenance mode"},
		{"unset", mo.HostSystem{}, "connection state unknown, power state unknown"},
	}
	for _, tc := range tests {
		if got := HostIneligibility(tc.host); got != tc.want {
			t.Errorf("%s: HostIneligibility = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestUnsupportedVersionError(t *testing.T) {
	target := &ComputeTarget{Kind: "cluster", Name: "w01-cl01"}
	versions := HardwareVersions{CreateSupported: []int{17, 18, 19, 20, 21}}
	err := UnsupportedVersionError(target, 22, versions)
	want := "vmx-22 is not supported for creation on cluster w01-cl01; supported: 17, 18, 19, 20, 21"
	if err == nil || err.Error() != want {
		t.Fatalf("unexpected error: %v; want %q", err, want)
	}
}
