// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package driver

import (
	"bytes"
	"errors"
	"testing"

	"github.com/vmware/govmomi/object"
	"github.com/vmware/govmomi/simulator"
	"github.com/vmware/govmomi/vim25/soap"
)

func TestDatastoreIsoPath(t *testing.T) {
	tc := []struct {
		isoPath  string
		filePath string
		valid    bool
	}{
		{
			isoPath:  "[datastore] dir/subdir/file",
			filePath: "dir/subdir/file",
			valid:    true,
		},
		{
			isoPath:  "[] dir/subdir/file",
			filePath: "dir/subdir/file",
			valid:    true,
		},
		{
			isoPath:  "dir/subdir/file",
			filePath: "dir/subdir/file",
			valid:    true,
		},
		{
			isoPath:  "[datastore] /dir/subdir/file",
			filePath: "/dir/subdir/file",
			valid:    true,
		},
		{
			isoPath: "/dir/subdir/file [datastore] ",
			valid:   false,
		},
		{
			isoPath: "[datastore][] /dir/subdir/file",
			valid:   false,
		},
		{
			isoPath: "[data/store] /dir/subdir/file",
			valid:   false,
		},
		{
			isoPath:  "[data store] /dir/sub dir/file",
			filePath: "/dir/sub dir/file",
			valid:    true,
		},
		{
			isoPath:  "   [datastore] /dir/subdir/file",
			filePath: "/dir/subdir/file",
			valid:    true,
		},
		{
			isoPath:  "[datastore]    /dir/subdir/file",
			filePath: "/dir/subdir/file",
			valid:    true,
		},
		{
			isoPath:  "[datastore] /dir/subdir/file     ",
			filePath: "/dir/subdir/file",
			valid:    true,
		},
		{
			isoPath:  "[привѣ́тъ] /привѣ́тъ/привѣ́тъ/привѣ́тъ",
			filePath: "/привѣ́тъ/привѣ́тъ/привѣ́тъ",
			valid:    true,
		},
		// Test case for #9846
		{
			isoPath:  "[ISO-StorageLun9] Linux/rhel-8.0-x86_64-dvd.iso",
			filePath: "Linux/rhel-8.0-x86_64-dvd.iso",
			valid:    true,
		},
	}

	for i, c := range tc {
		dsIsoPath := &DatastoreIsoPath{path: c.isoPath}
		if dsIsoPath.Validate() != c.valid {
			t.Fatalf("%d expected '%s' to be '%t', but returned '%t'", i, c.isoPath, c.valid, !c.valid)
		}
		if !c.valid {
			continue
		}
		filePath := dsIsoPath.GetFilePath()
		if filePath != c.filePath {
			t.Fatalf("%d expected '%s', but returned '%s'", i, c.filePath, filePath)
		}
	}
}

func TestVCenterDriver_FindDatastore(t *testing.T) {
	sim := mustVPXSimulator(t)

	_, datastore := mustPreCreatedDatastore(t, sim)
	_, host := mustPreCreatedHost(t, sim)

	tc := []struct {
		name       string
		datastore  string
		host       string
		fail       bool
		errMessage string
	}{
		{
			name:      "should find datastore when name is provided",
			datastore: datastore.Name,
			fail:      false,
		},
		{
			name: "should find datastore when only host is provided",
			host: host.Name,
			fail: false,
		},
		{
			name:      "should not find invalid datastore",
			datastore: "invalid",
			fail:      true,
		},
		{
			name: "should not find invalid host",
			host: "invalid",
			fail: true,
		},
	}

	for _, c := range tc {
		t.Run(c.name, func(t *testing.T) {
			ds, err := newSimulatorDriver(sim).FindDatastore(c.datastore, c.host)
			if c.fail {
				if err == nil {
					t.Fatal("unexpected success: expected failure")
				}
				if c.errMessage != "" && err.Error() != c.errMessage {
					t.Fatalf("unexpected error: expected '%s', but returned '%s'", c.errMessage, err)
				}
			} else {
				if err != nil {
					t.Fatalf("unexpected error: '%s'", err)
				}
				if ds == nil {
					t.Fatalf("unexpected result: expected '%s', but returned '%s'", c.datastore, ds)
				}
			}
		})
	}
}

func TestVCenterDriver_MultipleDatastoreError(t *testing.T) {
	model := simulator.ESX()
	model.Datastore = 2
	sim := mustCustomSimulator(t, model)

	_, host := mustPreCreatedHost(t, sim)

	_, err := newSimulatorDriver(sim).FindDatastore("", host.Name)
	if err == nil {
		t.Fatal("unexpected success: expected failure")
	}
	if err.Error() != "host has multiple datastores; specify the datastore name" {
		t.Fatalf("unexpected error: '%s'", err)
	}
}

func TestDatastoreDriver_Stat(t *testing.T) {
	sim := mustVPXSimulator(t)
	_, simDs := mustPreCreatedDatastore(t, sim)
	ds, err := newSimulatorDriver(sim).FindDatastore(simDs.Name, "")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	dsObj, err := sim.Finder.Datastore(sim.Ctx, simDs.Name)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if err := object.NewFileManager(sim.Client.Client).MakeDirectory(sim.Ctx, dsObj.Path("iso"), sim.Datacenter, true); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	content := []byte("iso")
	p := soap.DefaultUpload
	p.ContentLength = int64(len(content))
	if err := dsObj.Upload(sim.Ctx, bytes.NewReader(content), "iso/ubuntu.iso", &p); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	tc := []struct {
		name     string
		path     string
		notFound bool
	}{
		{name: "existing file", path: "iso/ubuntu.iso"},
		{name: "missing file", path: "iso/missing.iso", notFound: true},
		{name: "missing directory", path: "nope/ubuntu.iso", notFound: true},
	}

	for _, c := range tc {
		t.Run(c.name, func(t *testing.T) {
			err := ds.Stat(c.path)
			if !c.notFound {
				if err != nil {
					t.Fatalf("unexpected error: %s", err)
				}
				if !ds.FileExists(c.path) {
					t.Fatal("expected FileExists to return true")
				}
				return
			}
			if !errors.Is(err, ErrDatastoreFileNotFound) {
				t.Fatalf("expected ErrDatastoreFileNotFound, got %v", err)
			}
			if ds.FileExists(c.path) {
				t.Fatal("expected FileExists to return false")
			}
		})
	}
}

func TestDatastoreDriver_DirExists(t *testing.T) {
	sim := mustVPXSimulator(t)
	_, simDs := mustPreCreatedDatastore(t, sim)
	ds, err := newSimulatorDriver(sim).FindDatastore(simDs.Name, "")
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if err := ds.MakeDirectory(ds.ResolvePath("cache/nested")); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}

	tc := []struct {
		path   string
		exists bool
	}{
		{path: "cache", exists: true},
		{path: "cache/nested", exists: true},
		{path: "missing", exists: false},
		{path: "missing/nested", exists: false},
		{path: "cache/missing", exists: false},
	}

	for _, c := range tc {
		t.Run(c.path, func(t *testing.T) {
			if got := ds.DirExists(c.path); got != c.exists {
				t.Fatalf("expected DirExists(%q) to return %t, got %t", c.path, c.exists, got)
			}
		})
	}
}

func TestVCenterDriver_newDatastoreFromRef(t *testing.T) {
	sim := mustVPXSimulator(t)
	_, simDs := mustPreCreatedDatastore(t, sim)
	d := newSimulatorDriver(sim)

	ds, err := d.newDatastoreFromRef(simDs.Reference())
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if ds.Name() != simDs.Name {
		t.Fatalf("expected name %q, got %q", simDs.Name, ds.Name())
	}
	if got, want := ds.ResolvePath("iso/file.iso"), "["+simDs.Name+"] iso/file.iso"; got != want {
		t.Fatalf("expected path %q, got %q", want, got)
	}
	if err := ds.MakeDirectory(ds.ResolvePath("iso")); err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if !ds.DirExists("iso") {
		t.Fatal("expected the directory to exist")
	}
}
