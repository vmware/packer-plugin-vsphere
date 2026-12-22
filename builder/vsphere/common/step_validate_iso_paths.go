// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/hashicorp/packer-plugin-sdk/multistep"
	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"
	"github.com/vmware/govmomi/object"
	"github.com/vmware/packer-plugin-vsphere/builder/vsphere/driver"
)

type datastoreClusterFinder interface {
	FindDatastoreCluster(name string) (driver.DatastoreCluster, error)
}

// StepValidateISOPaths checks that each ISO file in `iso_paths` exists before
// the build creates any resources. Paths with an empty datastore name, such as
// "[] /vmimages/tools-isoimages/windows.iso", are skipped because they resolve
// on the host, which is not known until the virtual machine exists.
type StepValidateISOPaths struct {
	ISOPaths []string
}

func (s *StepValidateISOPaths) Run(_ context.Context, state multistep.StateBag) multistep.StepAction {
	if len(s.ISOPaths) == 0 {
		return multistep.ActionContinue
	}

	ui := state.Get("ui").(packersdk.Ui)
	d := state.Get("driver").(driver.Driver)

	ui.Say("Validating ISO paths...")

	var errs []error
	for _, isoPath := range s.ISOPaths {
		if err := validateISOPath(ui, d, isoPath); err != nil {
			errs = append(errs, err)
		}
	}

	if len(errs) > 0 {
		state.Put("error", fmt.Errorf("error validating 'iso_paths':\n%w", errors.Join(errs...)))
		return multistep.ActionHalt
	}

	return multistep.ActionContinue
}

func (s *StepValidateISOPaths) Cleanup(_ multistep.StateBag) {}

func validateISOPath(ui packersdk.Ui, d driver.Driver, isoPath string) error {
	if strings.TrimSpace(isoPath) == "" {
		return errors.New("invalid ISO path: empty string")
	}

	dsIsoPath := driver.NewDatastoreIsoPath(isoPath)
	if !dsIsoPath.Validate() {
		return fmt.Errorf("%q is not a valid ISO path", isoPath)
	}

	libPath, err := d.FindContentLibraryFileDatastorePath(dsIsoPath.GetFilePath())
	if err == nil {
		log.Printf("[INFO] ISO path %q found in content library at %q", isoPath, libPath)
		return nil
	}
	if !errors.Is(err, driver.ErrNotContentLibraryPath) {
		return fmt.Errorf("ISO path %q: %w", isoPath, err)
	}

	var dsPath object.DatastorePath
	if !dsPath.FromString(strings.TrimSpace(isoPath)) {
		return fmt.Errorf("ISO path %q: must be a datastore path, such as \"[datastore] path/file.iso\", or a content library path, such as \"library/item/file.iso\"", isoPath)
	}
	if dsPath.Datastore == "" {
		ui.Sayf("Skipping validation of ISO path %q: the path does not include a datastore name.", isoPath)
		return nil
	}

	ds, err := d.FindDatastore(dsPath.Datastore, "")
	if err != nil {
		if finder, ok := d.(datastoreClusterFinder); ok {
			if _, clusterErr := finder.FindDatastoreCluster(dsPath.Datastore); clusterErr == nil {
				return fmt.Errorf("ISO path %q: %q is a datastore cluster; use the name of the datastore in the cluster that contains the file", isoPath, dsPath.Datastore)
			}
		}
		return fmt.Errorf("ISO path %q: datastore %q not found: %w", isoPath, dsPath.Datastore, err)
	}

	// Stat paths are relative to the datastore root.
	filePath := strings.TrimLeft(dsPath.Path, "/")
	if err := ds.Stat(filePath); err != nil {
		if errors.Is(err, driver.ErrDatastoreFileNotFound) {
			return fmt.Errorf("ISO path %q: file %q not found on datastore %q", isoPath, filePath, dsPath.Datastore)
		}
		return fmt.Errorf("ISO path %q: error checking file on datastore %q: %w", isoPath, dsPath.Datastore, err)
	}

	log.Printf("[INFO] ISO path %q found on datastore %q", isoPath, dsPath.Datastore)
	return nil
}
