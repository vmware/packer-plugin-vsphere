// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

//go:generate packer-sdc struct-markdown
//go:generate packer-sdc mapstructure-to-hcl2 -type RemoveVAppConfig

package common

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/packer-plugin-sdk/multistep"
	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"
	"github.com/vmware/packer-plugin-vsphere/builder/vsphere/driver"
)

type RemoveVAppConfig struct {
	// The vApp property IDs to remove from the virtual machine after the
	// build is complete, before any snapshot, template conversion, content
	// library import, or export. Other vApp properties and settings are kept.
	// The IDs can include properties from the source and `public-keys` written
	// for an ephemeral SSH key.
	//
	// HCL Example:
	//
	// ```hcl
	// remove_vapp_properties = ["user-data", "public-keys"]
	// ```
	//
	// JSON Example:
	//
	// ```json
	// "remove_vapp_properties": ["user-data", "public-keys"]
	// ```
	//
	// ~> **Note:** The build fails if a listed property is not on the virtual
	// machine.
	RemoveVAppProperties []string `mapstructure:"remove_vapp_properties"`
	// Remove the vApp configuration from the virtual machine after the build
	// is complete, before any snapshot, template conversion, content library
	// import, or export. This removes all vApp properties, product
	// information, IP allocation settings, and OVF environment transports, and
	// turns off vApp options. Cannot be combined with `remove_vapp_properties`.
	// Defaults to `false`.
	RemoveVApp bool `mapstructure:"remove_vapp_config"`
}

func (c *RemoveVAppConfig) Prepare() []error {
	if c.RemoveVAppProperties == nil {
		return nil
	}

	var errs []error
	if c.RemoveVApp {
		errs = append(errs, fmt.Errorf("'remove_vapp_properties' cannot be used with 'remove_vapp_config'"))
	}
	if len(c.RemoveVAppProperties) == 0 {
		errs = append(errs, fmt.Errorf("'remove_vapp_properties' must not be empty"))
	}
	seen := make(map[string]bool, len(c.RemoveVAppProperties))
	for i, id := range c.RemoveVAppProperties {
		if strings.TrimSpace(id) == "" {
			errs = append(errs, fmt.Errorf("'remove_vapp_properties[%d]' must not be empty", i))
			continue
		}
		if seen[id] {
			errs = append(errs, fmt.Errorf("'remove_vapp_properties' lists %q more than once", id))
		}
		seen[id] = true
	}
	return errs
}

type StepRemoveVApp struct {
	Config *RemoveVAppConfig
}

func (s *StepRemoveVApp) Run(_ context.Context, state multistep.StateBag) multistep.StepAction {
	if len(s.Config.RemoveVAppProperties) == 0 && !s.Config.RemoveVApp {
		return multistep.ActionContinue
	}

	ui := state.Get("ui").(packersdk.Ui)
	vm := state.Get("vm").(driver.VirtualMachine)

	if s.Config.RemoveVApp {
		ui.Say("Removing vApp configuration...")
		if err := vm.RemoveVAppConfig(); err != nil {
			state.Put("error", fmt.Errorf("error removing vApp configuration: %v", err))
			return multistep.ActionHalt
		}
		return multistep.ActionContinue
	}

	ui.Sayf("Removing vApp properties: %s...", strings.Join(s.Config.RemoveVAppProperties, ", "))
	if err := vm.RemoveVAppProperties(s.Config.RemoveVAppProperties); err != nil {
		state.Put("error", fmt.Errorf("error removing vApp properties: %v", err))
		return multistep.ActionHalt
	}
	return multistep.ActionContinue
}

func (s *StepRemoveVApp) Cleanup(state multistep.StateBag) {}
