// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/packer-plugin-sdk/multistep"
	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"
	"github.com/vmware/govmomi/object"
	"github.com/vmware/govmomi/simulator"
	"github.com/vmware/govmomi/vim25/soap"
	"github.com/vmware/packer-plugin-vsphere/builder/vsphere/driver"
	"github.com/vmware/packer-plugin-vsphere/testing/vcsim"
)

func TestStepValidateISOPaths_Run(t *testing.T) {
	notFound := fmt.Errorf("%w: cannot stat", driver.ErrDatastoreFileNotFound)

	newDriver := func() *driver.Mock {
		return &driver.Mock{
			ContentLibraryResolveDefault: true,
			FindDatastoreByName: map[string]driver.Datastore{
				"ds1": &driver.DatastoreMock{
					StatErrByPath: map[string]error{
						"iso/missing.iso": notFound,
						"iso/denied.iso":  errors.New("permission denied"),
					},
				},
			},
		}
	}

	tc := []struct {
		name          string
		isoPaths      []string
		driver        func() *driver.Mock
		expectAction  multistep.StepAction
		errContains   []string
		errNotContain []string
		uiContains    string
		check         func(t *testing.T, d *driver.Mock)
	}{
		{
			name:         "No ISO paths skips the step",
			isoPaths:     nil,
			driver:       newDriver,
			expectAction: multistep.ActionContinue,
			check: func(t *testing.T, d *driver.Mock) {
				if d.FindDatastoreCalled {
					t.Error("expected no datastore lookup")
				}
			},
		},
		{
			name:         "Datastore path that exists",
			isoPaths:     []string{"[ds1] iso/ubuntu.iso"},
			driver:       newDriver,
			expectAction: multistep.ActionContinue,
			check: func(t *testing.T, d *driver.Mock) {
				ds := d.FindDatastoreByName["ds1"].(*driver.DatastoreMock)
				if len(ds.StatPaths) != 1 || ds.StatPaths[0] != "iso/ubuntu.iso" {
					t.Errorf("unexpected stat paths: %v", ds.StatPaths)
				}
			},
		},
		{
			name:         "Datastore path with a leading slash",
			isoPaths:     []string{"[ds1] /iso/ubuntu.iso"},
			driver:       newDriver,
			expectAction: multistep.ActionContinue,
			check: func(t *testing.T, d *driver.Mock) {
				ds := d.FindDatastoreByName["ds1"].(*driver.DatastoreMock)
				if len(ds.StatPaths) != 1 || ds.StatPaths[0] != "iso/ubuntu.iso" {
					t.Errorf("unexpected stat paths: %v", ds.StatPaths)
				}
			},
		},
		{
			name:         "Datastore path where the file is missing",
			isoPaths:     []string{"[ds1] iso/missing.iso"},
			driver:       newDriver,
			expectAction: multistep.ActionHalt,
			errContains:  []string{`file "iso/missing.iso" not found on datastore "ds1"`},
		},
		{
			name:          "Datastore stat failure that is not a missing file",
			isoPaths:      []string{"[ds1] iso/denied.iso"},
			driver:        newDriver,
			expectAction:  multistep.ActionHalt,
			errContains:   []string{`error checking file on datastore "ds1"`, "permission denied"},
			errNotContain: []string{"not found on datastore"},
		},
		{
			name:         "Datastore that does not exist",
			isoPaths:     []string{"[nope] iso/ubuntu.iso"},
			driver:       newDriver,
			expectAction: multistep.ActionHalt,
			errContains:  []string{`datastore "nope" not found`},
		},
		{
			name:         "Content library path that exists",
			isoPaths:     []string{"Library/ubuntu/ubuntu.iso"},
			expectAction: multistep.ActionContinue,
			driver: func() *driver.Mock {
				d := newDriver()
				d.ContentLibraryPaths = map[string]string{
					"Library/ubuntu/ubuntu.iso": "[ds1] contentlib-1/2/ubuntu_abc.iso",
				}
				return d
			},
			check: func(t *testing.T, d *driver.Mock) {
				if d.FindDatastoreCalled {
					t.Error("expected no datastore lookup for a content library path")
				}
			},
		},
		{
			name:         "Content library item that does not exist",
			isoPaths:     []string{"Library/missing/ubuntu.iso"},
			expectAction: multistep.ActionHalt,
			driver: func() *driver.Mock {
				d := newDriver()
				d.ContentLibraryErrs = map[string]error{
					"Library/missing/ubuntu.iso": errors.New(`content library "Library": item "missing" not found`),
				}
				return d
			},
			errContains: []string{`ISO path "Library/missing/ubuntu.iso"`, `item "missing" not found`},
		},
		{
			name:         "Content library file that does not exist",
			isoPaths:     []string{"Library/ubuntu/missing.iso"},
			expectAction: multistep.ActionHalt,
			driver: func() *driver.Mock {
				d := newDriver()
				d.ContentLibraryErrs = map[string]error{
					"Library/ubuntu/missing.iso": errors.New(`content library "Library", item "ubuntu": error finding file "missing.iso"`),
				}
				return d
			},
			errContains: []string{`error finding file "missing.iso"`},
		},
		{
			name:         "Three-part datastore path falls through when no content library matches",
			isoPaths:     []string{"[ds1] iso/linux/ubuntu.iso"},
			driver:       newDriver,
			expectAction: multistep.ActionContinue,
			check: func(t *testing.T, d *driver.Mock) {
				ds := d.FindDatastoreByName["ds1"].(*driver.DatastoreMock)
				if len(ds.StatPaths) != 1 || ds.StatPaths[0] != "iso/linux/ubuntu.iso" {
					t.Errorf("unexpected stat paths: %v", ds.StatPaths)
				}
			},
		},
		{
			name:         "Path with an empty datastore name is skipped",
			isoPaths:     []string{"[] /vmfs/volumes/ds1/iso/ubuntu.iso"},
			driver:       newDriver,
			expectAction: multistep.ActionContinue,
			uiContains:   "Skipping validation of ISO path",
			check: func(t *testing.T, d *driver.Mock) {
				if d.FindDatastoreCalled {
					t.Error("expected no datastore lookup for a path without a datastore name")
				}
			},
		},
		{
			name:         "ESXi host path to the VMware Tools ISO is skipped",
			isoPaths:     []string{"[] /vmimages/tools-isoimages/windows.iso"},
			driver:       newDriver,
			expectAction: multistep.ActionContinue,
			uiContains:   `Skipping validation of ISO path "[] /vmimages/tools-isoimages/windows.iso"`,
			check: func(t *testing.T, d *driver.Mock) {
				if d.FindDatastoreCalled {
					t.Error("expected no datastore lookup for an ESXi host path")
				}
			},
		},
		{
			name: "Path without brackets that is not a content library path",
			isoPaths: []string{
				"iso/ubuntu.iso",
				"nolib/item/file.iso",
				"/vmimages/tools-isoimages/windows.iso",
			},
			driver:       newDriver,
			expectAction: multistep.ActionHalt,
			errContains: []string{
				`ISO path "iso/ubuntu.iso": must be a datastore path`,
				`ISO path "nolib/item/file.iso": must be a datastore path`,
				`ISO path "/vmimages/tools-isoimages/windows.iso": must be a datastore path`,
			},
			check: func(t *testing.T, d *driver.Mock) {
				if d.FindDatastoreCalled {
					t.Error("expected no datastore lookup for a path without brackets")
				}
			},
		},
		{
			name:         "Empty path",
			isoPaths:     []string{""},
			driver:       newDriver,
			expectAction: multistep.ActionHalt,
			errContains:  []string{"invalid ISO path: empty string"},
		},
		{
			name:         "Invalid path",
			isoPaths:     []string{"[ds1] [ds2] iso/ubuntu.iso"},
			driver:       newDriver,
			expectAction: multistep.ActionHalt,
			errContains:  []string{"is not a valid ISO path"},
		},
		{
			name: "All failures are reported together",
			isoPaths: []string{
				"[ds1] iso/ubuntu.iso",
				"[ds1] iso/missing.iso",
				"[nope] iso/ubuntu.iso",
				"",
			},
			driver:       newDriver,
			expectAction: multistep.ActionHalt,
			errContains: []string{
				`file "iso/missing.iso" not found on datastore "ds1"`,
				`datastore "nope" not found`,
				"invalid ISO path: empty string",
			},
			errNotContain: []string{`"[ds1] iso/ubuntu.iso"`},
		},
	}

	for _, c := range tc {
		t.Run(c.name, func(t *testing.T) {
			out := new(bytes.Buffer)
			state := new(multistep.BasicStateBag)
			state.Put("ui", &packersdk.BasicUi{
				Reader:      new(bytes.Buffer),
				Writer:      out,
				ErrorWriter: new(bytes.Buffer),
			})
			d := c.driver()
			state.Put("driver", d)

			step := &StepValidateISOPaths{ISOPaths: c.isoPaths}
			action := step.Run(context.TODO(), state)
			if action != c.expectAction {
				t.Fatalf("expected action %v, got %v", c.expectAction, action)
			}

			rawErr, hasErr := state.GetOk("error")
			if c.expectAction == multistep.ActionContinue && hasErr {
				t.Fatalf("unexpected error: %v", rawErr)
			}
			if c.expectAction == multistep.ActionHalt {
				if !hasErr {
					t.Fatal("expected an error in state")
				}
				msg := rawErr.(error).Error()
				for _, want := range c.errContains {
					if !strings.Contains(msg, want) {
						t.Errorf("expected error to contain %q, got:\n%s", want, msg)
					}
				}
				for _, unwanted := range c.errNotContain {
					if strings.Contains(msg, unwanted) {
						t.Errorf("expected error not to contain %q, got:\n%s", unwanted, msg)
					}
				}
			}

			if c.uiContains != "" && !strings.Contains(out.String(), c.uiContains) {
				t.Errorf("expected UI output to contain %q, got:\n%s", c.uiContains, out.String())
			}

			if c.check != nil {
				c.check(t, d)
			}
		})
	}
}

func TestStepValidateISOPaths_Simulator(t *testing.T) {
	model := simulator.VPX()
	model.Machine = 1
	model.Datastore = 2
	model.Pod = 1
	sim, err := vcsim.NewSimulator(model)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	t.Cleanup(sim.Stop)

	datastores, err := sim.Finder.DatastoreList(sim.Ctx, "*")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if len(datastores) != 2 {
		t.Fatalf("expected 2 datastores, got %d", len(datastores))
	}
	if err := sim.ApplyDatastoreClusterConfiguration([]vcsim.SimulatedDatastoreClusterConfig{
		{Name: "ds-cluster", MemberIndexes: []int{1}},
	}); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	standalone := datastores[0].Name()
	member := datastores[1].Name()

	for _, ds := range []*object.Datastore{datastores[0], datastores[1]} {
		if err := object.NewFileManager(sim.Client.Client).MakeDirectory(sim.Ctx, ds.Path("iso"), sim.Datacenter, true); err != nil {
			t.Fatalf("unexpected error: %s", err)
		}
		content := []byte("iso")
		p := soap.DefaultUpload
		p.ContentLength = int64(len(content))
		if err := ds.Upload(sim.Ctx, bytes.NewReader(content), "iso/ubuntu.iso", &p); err != nil {
			t.Fatalf("unexpected error: %s", err)
		}
	}

	// The library helper indexes datastores in its own list order.
	list, err := sim.Finder.DatastoreList(sim.Ctx, "*")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	memberIndex := -1
	for i, ds := range list {
		if ds.Name() == member {
			memberIndex = i
			if !strings.Contains(ds.InventoryPath, "/ds-cluster/") {
				t.Fatalf("expected datastore %q to be in the datastore cluster, got %q", member, ds.InventoryPath)
			}
		}
	}
	if err := sim.ApplyContentLibraryConfiguration([]vcsim.SimulatedContentLibraryConfig{
		{Name: "Library", DatastoreIndex: memberIndex},
	}); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if err := sim.ApplyContentLibraryItemConfiguration([]vcsim.SimulatedContentLibraryItemConfig{
		{Library: "Library", Name: "ubuntu", Type: "iso", Files: []string{"ubuntu.iso"}},
	}); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	tc := []struct {
		name        string
		isoPaths    []string
		expectHalt  bool
		errContains []string
	}{
		{
			name: "Existing files on a standalone datastore, a clustered datastore, and in a content library",
			isoPaths: []string{
				fmt.Sprintf("[%s] iso/ubuntu.iso", standalone),
				fmt.Sprintf("[%s] iso/ubuntu.iso", member),
				"Library/ubuntu/ubuntu.iso",
			},
		},
		{
			name:        "Missing file on a clustered datastore",
			isoPaths:    []string{fmt.Sprintf("[%s] iso/missing.iso", member)},
			expectHalt:  true,
			errContains: []string{fmt.Sprintf(`file "iso/missing.iso" not found on datastore %q`, member)},
		},
		{
			name:        "Missing directory on a standalone datastore",
			isoPaths:    []string{fmt.Sprintf("[%s] nope/ubuntu.iso", standalone)},
			expectHalt:  true,
			errContains: []string{fmt.Sprintf(`file "nope/ubuntu.iso" not found on datastore %q`, standalone)},
		},
		{
			name:        "Datastore cluster name used as the datastore",
			isoPaths:    []string{"[ds-cluster] iso/ubuntu.iso"},
			expectHalt:  true,
			errContains: []string{`"ds-cluster" is a datastore cluster`},
		},
		{
			name:        "Missing content library item",
			isoPaths:    []string{"Library/missing/ubuntu.iso"},
			expectHalt:  true,
			errContains: []string{`content library "Library": item "missing" not found`},
		},
		{
			name:        "Missing file in a content library item",
			isoPaths:    []string{"Library/ubuntu/missing.iso"},
			expectHalt:  true,
			errContains: []string{`content library "Library", item "ubuntu": error finding file "missing.iso"`},
		},
	}

	for _, c := range tc {
		t.Run(c.name, func(t *testing.T) {
			state := basicStateBag(nil)
			state.Put("driver", newSimulatorDriver(sim))

			action := (&StepValidateISOPaths{ISOPaths: c.isoPaths}).Run(context.TODO(), state)
			rawErr, hasErr := state.GetOk("error")
			if !c.expectHalt {
				if action != multistep.ActionContinue || hasErr {
					t.Fatalf("expected the step to continue, got action %v and error %v", action, rawErr)
				}
				return
			}
			if action != multistep.ActionHalt || !hasErr {
				t.Fatalf("expected the step to halt with an error, got action %v", action)
			}
			msg := rawErr.(error).Error()
			for _, want := range c.errContains {
				if !strings.Contains(msg, want) {
					t.Errorf("expected error to contain %q, got:\n%s", want, msg)
				}
			}
		})
	}
}
