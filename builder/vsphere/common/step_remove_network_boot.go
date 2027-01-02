// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"context"
	"fmt"

	"github.com/hashicorp/packer-plugin-sdk/multistep"
	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"
	"github.com/vmware/govmomi/vim25/types"
	"github.com/vmware/packer-plugin-vsphere/builder/vsphere/driver"
)

// StepRemoveNetworkBoot removes the network boot settings and the uploaded CA
// certificate after the virtual machine shuts down, so they are not captured
// in a snapshot, template, export or content library item.
type StepRemoveNetworkBoot struct {
	Config    *NetworkBootConfig
	Datastore string
	Host      string
}

func (s *StepRemoveNetworkBoot) Run(_ context.Context, state multistep.StateBag) multistep.StepAction {
	if _, ok := state.GetOk(stateNetworkBootApplied); !ok {
		return multistep.ActionContinue
	}

	ui := state.Get("ui").(packersdk.Ui)
	vm := state.Get("vm").(driver.VirtualMachine)

	ui.Say("Removing network boot settings...")

	keys := NetworkBootKeys()
	spec := types.VirtualMachineConfigSpec{}
	for _, k := range keys {
		spec.ExtraConfig = append(spec.ExtraConfig, &types.OptionValue{Key: k, Value: ""})
	}
	if err := vm.Reconfigure(spec); err != nil {
		err = fmt.Errorf("failed to clear network_boot settings: %w", err)
		state.Put("error", err)
		ui.Errorf("%s", err)
		return multistep.ActionHalt
	}

	got, err := vm.GetExtraConfig(keys...)
	if err != nil {
		state.Put("error", err)
		ui.Errorf("%s", err)
		return multistep.ActionHalt
	}
	for _, k := range keys {
		if got[k] != "" {
			err := fmt.Errorf("failed to clear network_boot settings: %q is still set; stopping so it is not captured in the template", k)
			state.Put("error", err)
			ui.Errorf("%s", err)
			return multistep.ActionHalt
		}
	}

	if p, ok := state.GetOk(stateNetworkBootCertPath); ok {
		ui.Say("Deleting the network boot CA certificate...")
		if err := deleteUploadedNetworkBootCertificate(state, s.Datastore, s.Host); err != nil {
			ui.Sayf("Warning: unable to delete the uploaded CA certificate %q; delete it manually: %s", p, err)
		}
	}

	state.Remove(stateNetworkBootApplied)
	return multistep.ActionContinue
}

func (s *StepRemoveNetworkBoot) Cleanup(_ multistep.StateBag) {}
