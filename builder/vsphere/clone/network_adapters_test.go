// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package clone

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/hashicorp/packer-plugin-sdk/multistep"
	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"
	"github.com/vmware/packer-plugin-vsphere/builder/vsphere/driver"
)

func boolPtr(b bool) *bool { return &b }

func TestCloneConfig_NetworkAdapters(t *testing.T) {
	adapters := func(blocks ...map[string]any) []map[string]any { return blocks }

	tests := []struct {
		name    string
		extra   map[string]any
		wantErr []string
	}{
		{
			name: "valid blocks",
			extra: map[string]any{"network_adapters": adapters(
				map[string]any{"network": "VM Network", "network_card": "vmxnet3"},
				map[string]any{},
				map[string]any{"mac_address": "00:50:56:AB:CD:EF", "passthrough": false},
			)},
		},
		{
			name: "mac_address without network on a template block",
			extra: map[string]any{"network_adapters": adapters(
				map[string]any{"mac_address": "00:50:56:ab:cd:ef"},
			)},
		},
		{
			name: "combined with network",
			extra: map[string]any{
				"network":          "VM Network",
				"network_adapters": adapters(map[string]any{}),
			},
			wantErr: []string{"'network_adapters' cannot be used with 'network'"},
		},
		{
			name: "combined with mac_address",
			extra: map[string]any{
				"mac_address":      "00:50:56:ab:cd:ef",
				"network_adapters": adapters(map[string]any{}),
			},
			wantErr: []string{"'network_adapters' cannot be used with 'mac_address'"},
		},
		{
			name: "unknown network_card",
			extra: map[string]any{"network_adapters": adapters(
				map[string]any{}, map[string]any{"network_card": "bogus"},
			)},
			wantErr: []string{`network_adapters[1]: unknown network card type "bogus"`},
		},
		{
			name: "invalid mac_address",
			extra: map[string]any{"network_adapters": adapters(
				map[string]any{"mac_address": "00:50:56:ab:cd"},
			)},
			wantErr: []string{"network_adapters[0]: invalid 'mac_address'"},
		},
		{
			name: "ip_wait_adapter_index out of range",
			extra: map[string]any{
				"ip_wait_adapter_index": 2,
				"network_adapters":      adapters(map[string]any{}, map[string]any{}),
			},
			wantErr: []string{"ip_wait_adapter_index is 2; valid indexes are 0 to 1 (2 network adapters)"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			raw := minimalConfig()
			for k, v := range tc.extra {
				raw[k] = v
			}
			c := new(Config)
			_, err := c.Prepare(raw)
			if len(tc.wantErr) == 0 {
				if err != nil {
					t.Fatalf("unexpected error: %s", err)
				}
				return
			}
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, want := range tc.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err, want)
				}
			}
		})
	}
}

func TestCloneConfig_NetworkAdaptersDecode(t *testing.T) {
	raw := minimalConfig()
	raw["network_adapters"] = []map[string]any{
		{"network": "VM Network", "network_card": "vmxnet3"},
		{},
		{"mac_address": "00:50:56:AB:CD:EF", "passthrough": false},
	}
	c := new(Config)
	if _, err := c.Prepare(raw); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	want := []driver.AdapterConfig{
		{Network: "VM Network", NetworkCard: "vmxnet3"},
		{},
		{MacAddress: "00:50:56:ab:cd:ef", Passthrough: boolPtr(false)},
	}
	if diff := cmp.Diff(want, c.driverNetworkAdapters()); diff != "" {
		t.Fatalf("unexpected adapters (-want +got):\n%s", diff)
	}
}

func TestCloneConfig_NetworkAdaptersOmittedKeepsLegacyBehavior(t *testing.T) {
	raw := minimalConfig()
	raw["mac_address"] = "00:50:56:ab:cd:ef"
	c := new(Config)
	if _, err := c.Prepare(raw); err == nil || !strings.Contains(err.Error(), "'network' is required when 'mac_address' is specified") {
		t.Fatalf("unexpected error: %v", err)
	}
	if c.driverNetworkAdapters() != nil {
		t.Fatal("expected no adapters")
	}
}

func newStepState(d driver.Driver) *multistep.BasicStateBag {
	state := new(multistep.BasicStateBag)
	state.Put("ui", &packersdk.BasicUi{Reader: new(bytes.Buffer), Writer: new(bytes.Buffer)})
	state.Put("driver", d)
	return state
}

func TestStepCloneVM_TemplatePassesNetworkAdapters(t *testing.T) {
	driverMock := driver.NewMock()
	vmMock := new(driver.VirtualMachineMock)
	driverMock.VM = vmMock
	state := newStepState(driverMock)

	step := basicStepCloneVM()
	step.Config.NetworkAdapters = []NetworkAdapterConfig{
		{Network: "VM Network"},
		{MacAddress: "00:50:56:AB:CD:EF", Passthrough: boolPtr(true)},
	}
	if action := step.Run(context.Background(), state); action != multistep.ActionContinue {
		t.Fatalf("unexpected action %v: %v", action, state.Get("error"))
	}

	want := []driver.AdapterConfig{
		{Network: "VM Network"},
		{MacAddress: "00:50:56:ab:cd:ef", Passthrough: boolPtr(true)},
	}
	if diff := cmp.Diff(want, vmMock.CloneConfig.NetworkAdapters); diff != "" {
		t.Fatalf("unexpected adapters (-want +got):\n%s", diff)
	}
	if vmMock.CloneConfig.Network != "" || vmMock.CloneConfig.MacAddress != "" {
		t.Fatal("legacy network settings should be empty")
	}
}

func TestStepCloneVM_OvfPassesNetworkAdapters(t *testing.T) {
	driverMock := driver.NewMock()
	state := newStepState(driverMock)
	step := &StepCloneVM{
		Config: &CloneConfig{
			OvfSource:       &OvfSourceConfig{URL: "https://packages.example.com/artifacts/example.ovf"},
			NetworkAdapters: []NetworkAdapterConfig{{Network: "red"}, {Network: "blue"}},
		},
		Location: basicLocationConfig(),
	}
	if action := step.Run(context.Background(), state); action != multistep.ActionContinue {
		t.Fatalf("unexpected action %v: %v", action, state.Get("error"))
	}
	want := []driver.AdapterConfig{{Network: "red"}, {Network: "blue"}}
	if diff := cmp.Diff(want, driverMock.DeployOvfConfig.NetworkAdapters); diff != "" {
		t.Fatalf("unexpected adapters (-want +got):\n%s", diff)
	}
}

func TestStepCloneVM_ContentLibraryPassesNetworkAdapters(t *testing.T) {
	driverMock := driver.NewMock()
	state := newStepState(driverMock)
	step := &StepCloneVM{
		Config: &CloneConfig{
			ContentLibrarySource: &ContentLibrarySourceConfig{Library: "lib", Name: "item"},
			NetworkAdapters:      []NetworkAdapterConfig{{}, {NetworkCard: "vmxnet3"}},
		},
		Location: basicLocationConfig(),
	}
	if action := step.Run(context.Background(), state); action != multistep.ActionContinue {
		t.Fatalf("unexpected action %v: %v", action, state.Get("error"))
	}
	want := []driver.AdapterConfig{{}, {NetworkCard: "vmxnet3"}}
	if diff := cmp.Diff(want, driverMock.DeployContentLibraryItemConfig.NetworkAdapters); diff != "" {
		t.Fatalf("unexpected adapters (-want +got):\n%s", diff)
	}
}

func TestStepCloneVM_DeployFailureAfterCreateKeepsVMForCleanup(t *testing.T) {
	t.Run("ovf_source", func(t *testing.T) {
		driverMock := driver.NewMock()
		created := new(driver.VirtualMachineMock)
		driverMock.DeployOvfVM = created
		driverMock.DeployOvfShouldFail = true
		driverMock.DeployOvfVMOnError = true
		driverMock.DeployOvfError = fmt.Errorf("'network_adapters' has 1 block(s), but the source has 2 network adapter(s)")
		state := newStepState(driverMock)

		step := &StepCloneVM{
			Config: &CloneConfig{
				OvfSource:       &OvfSourceConfig{URL: "https://packages.example.com/artifacts/example.ovf"},
				NetworkAdapters: []NetworkAdapterConfig{{Network: "red"}},
			},
			Location: basicLocationConfig(),
		}
		if action := step.Run(context.Background(), state); action != multistep.ActionHalt {
			t.Fatalf("expected ActionHalt, got %v", action)
		}
		if vm, ok := state.GetOk("vm"); !ok || vm != created {
			t.Fatal("expected the created virtual machine in state")
		}

		state.Put(multistep.StateHalted, true)
		step.Cleanup(state)
		if !created.DestroyCalled {
			t.Fatal("expected the halt cleanup to destroy the virtual machine")
		}
	})

	t.Run("content_library_source", func(t *testing.T) {
		driverMock := driver.NewMock()
		created := new(driver.VirtualMachineMock)
		driverMock.DeployContentLibraryItemVM = created
		driverMock.DeployContentLibraryItemShouldFail = true
		driverMock.DeployContentLibraryItemVMOnError = true
		state := newStepState(driverMock)

		step := &StepCloneVM{
			Config: &CloneConfig{
				ContentLibrarySource: &ContentLibrarySourceConfig{Library: "lib", Name: "item"},
				NetworkAdapters:      []NetworkAdapterConfig{{}},
			},
			Location: basicLocationConfig(),
		}
		if action := step.Run(context.Background(), state); action != multistep.ActionHalt {
			t.Fatalf("expected ActionHalt, got %v", action)
		}
		if vm, ok := state.GetOk("vm"); !ok || vm != created {
			t.Fatal("expected the created virtual machine in state")
		}
	})

	t.Run("no virtual machine created", func(t *testing.T) {
		driverMock := driver.NewMock()
		driverMock.DeployOvfShouldFail = true
		state := newStepState(driverMock)
		step := &StepCloneVM{
			Config:   &CloneConfig{OvfSource: &OvfSourceConfig{URL: "https://packages.example.com/artifacts/example.ovf"}},
			Location: basicLocationConfig(),
		}
		step.Run(context.Background(), state)
		if _, ok := state.GetOk("vm"); ok {
			t.Fatal("expected no virtual machine in state")
		}
	})
}
