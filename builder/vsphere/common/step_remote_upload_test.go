// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/hashicorp/packer-plugin-sdk/multistep"
	"github.com/vmware/govmomi/simulator"
	"github.com/vmware/packer-plugin-vsphere/builder/vsphere/driver"
	"github.com/vmware/packer-plugin-vsphere/testing/vcsim"
)

func TestStepRemoteUpload_Run(t *testing.T) {
	state := basicStateBag(nil)
	dsMock := driver.DatastoreMock{
		DirExistsReturn: false,
	}
	driverMock := driver.NewMock()
	driverMock.DatastoreMock = &dsMock
	state.Put("driver", driverMock)
	state.Put("iso_path", "[datastore] iso/path")

	step := &StepRemoteUpload{
		Datastore:                  "datastore",
		Host:                       "host",
		SetHostForDatastoreUploads: false,
	}

	if action := step.Run(context.Background(), state); action == multistep.ActionHalt {
		t.Fatalf("unexpected action: expected '%#v', but returned '%#v'", multistep.ActionContinue, action)
	}

	if !driverMock.FindDatastoreCalled {
		t.Fatalf("unexpected result: '%s' should be called", "FindDatastore")
	}
	if !driverMock.DatastoreMock.FileExistsCalled {
		t.Fatalf("unexpected result: '%s' should be called", "FileExists")
	}
	if !driverMock.DatastoreMock.MakeDirectoryCalled {
		t.Fatalf("unexpected result: '%s' should be called", "MakeDirectory")
	}
	if !driverMock.DatastoreMock.UploadFileCalled {
		t.Fatalf("unexpected result: '%s' should be called", "UploadFile")
	}
	remotePath, ok := state.GetOk("iso_remote_path")
	if !ok {
		t.Fatalf("unexpected state: '%s' not found", "iso_remote_path")
	}
	expectedRemovePath := fmt.Sprintf("[%s] packer_cache/path", driverMock.DatastoreMock.Name())
	if remotePath != expectedRemovePath {
		t.Fatalf("unexpected result: expected '%s', but returned '%s' for '%s'", expectedRemovePath, remotePath, "iso_remote_path")
	}
}

func TestStepRemoteUpload_SkipRun(t *testing.T) {
	state := basicStateBag(nil)
	driverMock := driver.NewMock()
	state.Put("driver", driverMock)

	step := &StepRemoteUpload{}

	if action := step.Run(context.Background(), state); action == multistep.ActionHalt {
		t.Fatalf("unexpected action: expected '%#v', but returned '%#v'", multistep.ActionContinue, action)
	}

	if driverMock.FindDatastoreCalled {
		t.Fatalf("unexpected result: '%s' should not be called", "FindDatastore")
	}
	if _, ok := state.GetOk("iso_remote_path"); ok {
		t.Fatalf("unexpected state: '%s' should not be found", "iso_remote_path")
	}
}

func TestStepRemoteUpload_Simulator(t *testing.T) {
	model := simulator.VPX()
	model.Machine = 1
	model.Pod = 1
	sim, err := vcsim.NewSimulator(model)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	t.Cleanup(sim.Stop)
	if err := sim.ApplyDatastoreClusterConfiguration([]vcsim.SimulatedDatastoreClusterConfig{
		{Name: "ds-cluster", MemberIndexes: []int{0}},
	}); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	d := newSimulatorDriver(sim)
	ds, _, err := d.SelectDatastoreFromCluster("ds-cluster")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	dir := t.TempDir()
	for _, name := range []string{"first.iso", "second.iso"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("iso"), 0o600); err != nil {
			t.Fatalf("unexpected error: %s", err)
		}
	}

	for _, name := range []string{"first.iso", "second.iso"} {
		state := basicStateBag(nil)
		state.Put("driver", d)
		state.Put("datastore", ds)
		state.Put("iso_path", filepath.Join(dir, name))

		step := &StepRemoteUpload{}
		if action := step.Run(context.Background(), state); action != multistep.ActionContinue {
			t.Fatalf("unexpected action uploading %s: %v, error: %v", name, action, state.Get("error"))
		}
		if !ds.DirExists(DefaultRemoteCachePath) {
			t.Fatalf("expected the remote cache directory to exist after uploading %s", name)
		}
		if !ds.FileExists(DefaultRemoteCachePath + "/" + name) {
			t.Fatalf("expected %s to exist in the remote cache", name)
		}
	}
}
