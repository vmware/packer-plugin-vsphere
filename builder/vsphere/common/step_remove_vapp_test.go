// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/hashicorp/packer-plugin-sdk/multistep"
	"github.com/vmware/packer-plugin-vsphere/builder/vsphere/driver"
)

func TestStepRemoveVApp_Run(t *testing.T) {
	tc := []struct {
		name           string
		config         RemoveVAppConfig
		vmMock         *driver.VirtualMachineMock
		expectedAction multistep.StepAction
		expectedVmMock *driver.VirtualMachineMock
		errMessage     string
	}{
		{
			name:           "Skip when neither option is set.",
			vmMock:         new(driver.VirtualMachineMock),
			expectedAction: multistep.ActionContinue,
			expectedVmMock: new(driver.VirtualMachineMock),
		},
		{
			name:           "Remove vApp properties.",
			config:         RemoveVAppConfig{RemoveVAppProperties: []string{"user-data", "public-keys"}},
			vmMock:         new(driver.VirtualMachineMock),
			expectedAction: multistep.ActionContinue,
			expectedVmMock: &driver.VirtualMachineMock{
				RemoveVAppPropertiesCalled: true,
				RemoveVAppPropertiesIDs:    []string{"user-data", "public-keys"},
			},
		},
		{
			name:           "Fail to remove vApp properties.",
			config:         RemoveVAppConfig{RemoveVAppProperties: []string{"user-data"}},
			vmMock:         &driver.VirtualMachineMock{RemoveVAppPropertiesErr: fmt.Errorf("vApp properties not found on the virtual machine: user-data")},
			expectedAction: multistep.ActionHalt,
			expectedVmMock: &driver.VirtualMachineMock{
				RemoveVAppPropertiesCalled: true,
				RemoveVAppPropertiesIDs:    []string{"user-data"},
			},
			errMessage: "error removing vApp properties: vApp properties not found on the virtual machine: user-data",
		},
		{
			name:           "Remove vApp configuration.",
			config:         RemoveVAppConfig{RemoveVApp: true},
			vmMock:         new(driver.VirtualMachineMock),
			expectedAction: multistep.ActionContinue,
			expectedVmMock: &driver.VirtualMachineMock{RemoveVAppConfigCalled: true},
		},
		{
			name:           "Fail to remove vApp configuration.",
			config:         RemoveVAppConfig{RemoveVApp: true},
			vmMock:         &driver.VirtualMachineMock{RemoveVAppConfigErr: fmt.Errorf("reconfigure failed")},
			expectedAction: multistep.ActionHalt,
			expectedVmMock: &driver.VirtualMachineMock{RemoveVAppConfigCalled: true},
			errMessage:     "error removing vApp configuration: reconfigure failed",
		},
	}

	for _, c := range tc {
		t.Run(c.name, func(t *testing.T) {
			state := basicStateBag(nil)
			state.Put("vm", c.vmMock)
			step := &StepRemoveVApp{Config: &c.config}

			if action := step.Run(context.Background(), state); action != c.expectedAction {
				t.Fatalf("unexpected action: expected '%#v', but returned '%#v'", c.expectedAction, action)
			}
			err, ok := state.Get("error").(error)
			if ok {
				if err.Error() != c.errMessage {
					t.Fatalf("unexpected error: expected '%s', but returned '%s'", c.errMessage, err)
				}
			} else if c.errMessage != "" {
				t.Fatalf("unexpected success, expected error: '%s'", c.errMessage)
			}

			if diff := cmp.Diff(c.vmMock, c.expectedVmMock, cmpopts.IgnoreInterfaces(struct{ error }{})); diff != "" {
				t.Fatalf("unexpected '%s' calls: %s", "VirtualMachine", diff)
			}
		})
	}
}

func TestRemoveVAppConfig_Prepare(t *testing.T) {
	tc := []struct {
		name    string
		config  RemoveVAppConfig
		wantErr []string
	}{
		{name: "Defaults."},
		{name: "Remove vApp configuration.", config: RemoveVAppConfig{RemoveVApp: true}},
		{name: "Remove vApp properties.", config: RemoveVAppConfig{RemoveVAppProperties: []string{"user-data", "public-keys"}}},
		{
			name:    "Both options.",
			config:  RemoveVAppConfig{RemoveVApp: true, RemoveVAppProperties: []string{"user-data"}},
			wantErr: []string{"'remove_vapp_properties' cannot be used with 'remove_vapp_config'"},
		},
		{
			name:    "Empty list.",
			config:  RemoveVAppConfig{RemoveVAppProperties: []string{}},
			wantErr: []string{"'remove_vapp_properties' must not be empty"},
		},
		{
			name:    "Empty and blank IDs.",
			config:  RemoveVAppConfig{RemoveVAppProperties: []string{"user-data", "", " "}},
			wantErr: []string{"'remove_vapp_properties[1]' must not be empty", "'remove_vapp_properties[2]' must not be empty"},
		},
		{
			name:    "Duplicate ID.",
			config:  RemoveVAppConfig{RemoveVAppProperties: []string{"user-data", "hostname", "user-data"}},
			wantErr: []string{`'remove_vapp_properties' lists "user-data" more than once`},
		},
	}

	for _, c := range tc {
		t.Run(c.name, func(t *testing.T) {
			errs := c.config.Prepare()
			var got []string
			for _, err := range errs {
				got = append(got, err.Error())
			}
			if strings.Join(got, "\n") != strings.Join(c.wantErr, "\n") {
				t.Fatalf("unexpected errors:\n got: %q\nwant: %q", got, c.wantErr)
			}
		})
	}
}
