// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"context"
	"reflect"
	"testing"

	"github.com/hashicorp/packer-plugin-sdk/multistep"
	"github.com/vmware/govmomi/vim25/types"
	"github.com/vmware/packer-plugin-vsphere/builder/vsphere/driver"
)

func bootOrderTypes(order []types.BaseVirtualMachineBootOptionsBootableDevice) []string {
	var out []string
	for _, o := range order {
		switch o.(type) {
		case *types.VirtualMachineBootOptionsBootableDiskDevice:
			out = append(out, "disk")
		case *types.VirtualMachineBootOptionsBootableCdromDevice:
			out = append(out, "cdrom")
		case *types.VirtualMachineBootOptionsBootableEthernetDevice:
			out = append(out, "ethernet")
		default:
			out = append(out, "other")
		}
	}
	return out
}

func TestStepRun_TemporaryBootOrder(t *testing.T) {
	tests := []struct {
		name  string
		step  *StepRun
		wants []string
	}{
		{"default is disk,cdrom", &StepRun{Config: &RunConfig{}, SetOrder: true}, []string{"disk", "cdrom"}},
		{"network boot default is disk,ethernet", &StepRun{Config: &RunConfig{}, SetOrder: true, DefaultOrder: []string{"disk", "ethernet"}}, []string{"disk", "ethernet"}},
		{"configured order wins over the default", &StepRun{Config: &RunConfig{BootOrder: "cdrom,disk"}, SetOrder: true, DefaultOrder: []string{"disk", "ethernet"}}, []string{"cdrom", "disk"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sim := mustVPXSimulator(t)
			vm, machine := mustPreCreatedVM(t, sim)
			_ = vm.PowerOff()

			state := basicStateBag(nil)
			state.Put("vm", vm.(*driver.VirtualMachineDriver))

			if action := tt.step.Run(context.Background(), state); action != multistep.ActionContinue {
				t.Fatalf("unexpected action %v: %v", action, state.Get("error"))
			}

			got := bootOrderTypes(machine.Config.BootOptions.BootOrder)
			if !reflect.DeepEqual(got, tt.wants) {
				t.Fatalf("expected boot order %v, got %v", tt.wants, got)
			}
		})
	}
}
