// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

//go:generate packer-sdc struct-markdown
//go:generate packer-sdc mapstructure-to-hcl2 -type NIC,CreateConfig

package iso

import (
	"context"
	"fmt"
	"path"
	"strings"

	"github.com/hashicorp/packer-plugin-sdk/multistep"
	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"
	"github.com/hashicorp/packer-plugin-sdk/packerbuilderdata"
	"github.com/vmware/packer-plugin-vsphere/builder/vsphere/common"
	"github.com/vmware/packer-plugin-vsphere/builder/vsphere/driver"
)

// If no adapter is defined, network tasks (communicators, most provisioners)
// will not work, so it's advised to define one.
//
// Example configuration with two network adapters:
//
// HCL Example:
//
// ```hcl
//
//	network_adapters {
//	    network = "VM Network"
//	    network_card = "vmxnet3"
//	}
//	network_adapters {
//	    network = "OtherNetwork"
//	    network_card = "vmxnet3"
//	}
//
// ```
//
// JSON Example:
//
// ```json
//
//	"network_adapters": [
//	  {
//	    "network": "VM Network",
//	    "network_card": "vmxnet3"
//	  },
//	  {
//	    "network": "OtherNetwork",
//	    "network_card": "vmxnet3"
//	  }
//	],
//
// ```
type NIC struct {
	// The network to which the virtual machine will connect.
	//
	// For example:
	//
	// - Name: `<NetworkName>`
	// - Inventory Path: `/<DatacenterName>/<FolderName>/<NetworkName>`
	// - Managed Object ID (Port Group): `Network:network-<xxxxx>`
	// - Managed Object ID (Distributed Port Group): `DistributedVirtualPortgroup::dvportgroup-<xxxxx>`
	// - Logical Switch UUID: `<uuid>`
	// - Segment ID: `/infra/segments/<SegmentID>`
	//
	// ~> **Note:** If more than one network resolves to the same name, either
	// the inventory path to network or an ID must be provided.
	//
	// ~> **Note:** If no network is specified, provide `host` to allow the
	// plugin to search for an available network.
	Network string `mapstructure:"network"`
	// The virtual machine network card type. For example `vmxnet3`.
	NetworkCard string `mapstructure:"network_card" required:"true"`
	// The network card MAC address. For example `00:50:56:00:00:00`.
	MacAddress string `mapstructure:"mac_address"`
	// Enable DirectPath I/O passthrough for the network device.
	// Defaults to `false`.
	Passthrough *bool `mapstructure:"passthrough"`
}

type CreateConfig struct {
	// Specifies the virtual machine hardware version. Defaults to the most
	// current virtual machine hardware version supported by the ESX host.
	// Refer to [KB 315655](https://knowledge.broadcom.com/external/article?articleNumber=315655)
	// for more information on supported virtual hardware versions.
	Version uint `mapstructure:"vm_version"`
	// The guest operating system identifier for the virtual machine.
	// Defaults to `otherGuest`.
	//
	// To get a list of supported guest operating system identifiers for your
	// ESX host, run the following PowerShell command using `VMware.PowerCLI`:
	//
	// ```powershell
	// Connect-VIServer -Server "vc01.example.com" -User "administrator@vsphere.local" -Password "password"
	// $esxHost = Get-VMHost -Name "esx01.example.com"
	// $compute = Get-View -Id $esxHost.ExtensionData.Parent
	// $browser = Get-View -Id $compute.EnvironmentBrowser
	// $spec = New-Object VMware.Vim.EnvironmentBrowserConfigOptionQuerySpec
	// $spec.Host = $esxHost.ExtensionData.MoRef
	// # Optional: set a hardware version; defaults to the host's default.
	// # $spec.Key = "vmx-21"
	// $options = $browser.QueryConfigOptionEx($spec)
	// $options.GuestOSDescriptor | Where-Object SupportedForCreate | Select-Object Id, FullName
	// ```
	GuestOSType   string               `mapstructure:"guest_os_type"`
	StorageConfig common.StorageConfig `mapstructure:",squash"`
	// The network adapters for the virtual machine.
	//
	// -> **Note:** If no network adapter is defined, all network-related
	// operations are skipped.
	NICs []NIC `mapstructure:"network_adapters"`
	// The USB controllers for the virtual machine.
	//
	// The available options for this setting are: `usb` and `xhci`.
	//
	// - `usb`: USB 2.0
	// - `xhci`: USB 3.0
	//
	// -> **Note:** A maximum of one of each controller type can be defined.
	USBController []string `mapstructure:"usb_controller"`
	// The annotations for the virtual machine.
	Notes string `mapstructure:"notes"`
	// Destroy the virtual machine after the build completes.
	// Defaults to `false`.
	Destroy bool `mapstructure:"destroy"`
}

func (c *CreateConfig) Prepare() []error {
	var errs []error

	if len(c.StorageConfig.DiskControllerType) == 0 {
		c.StorageConfig.DiskControllerType = append(c.StorageConfig.DiskControllerType, "")
	}

	// there should be at least one
	if len(c.StorageConfig.Storage) == 0 {
		errs = append(errs, fmt.Errorf("no storage devices have been defined"))
	}
	errs = append(errs, c.StorageConfig.Prepare()...)

	for i, storage := range c.StorageConfig.Storage {
		if storage.DiskControllerUnit != "" {
			errs = append(errs, fmt.Errorf("storage[%d]: 'disk_controller_unit' is only supported by the vsphere-clone builder", i))
		}
	}

	if c.GuestOSType == "" {
		c.GuestOSType = "otherGuest"
	}

	usbCount := 0
	xhciCount := 0

	for i, s := range c.USBController {
		switch s {
		// 1 and true for backwards compatibility
		case "usb", "1", "true":
			usbCount++
		case "xhci":
			xhciCount++
		// 0 and false for backwards compatibility
		case "false", "0":
			continue
		default:
			errs = append(errs, fmt.Errorf("usb_controller[%d] references an unknown usb controller", i))
		}
	}
	if usbCount > 1 || xhciCount > 1 {
		errs = append(errs, fmt.Errorf("there can only be one usb controller and one xhci controller"))
	}

	return errs
}

type StepCreateVM struct {
	Config        *CreateConfig
	Location      *common.LocationConfig
	Force         bool
	Firmware      string
	GeneratedData *packerbuilderdata.GeneratedData
}

// Run executes the step to create a virtual machine using the provided configuration and updates the state with the
// result.
func (s *StepCreateVM) Run(_ context.Context, state multistep.StateBag) multistep.StepAction {
	ui := state.Get("ui").(packersdk.Ui)
	d := state.Get("driver").(driver.Driver)
	vmPath := path.Join(s.Location.Folder, s.Location.VMName)

	err := d.PreCleanVM(ui, vmPath, s.Force, s.Location.Cluster, s.Location.Host, s.Location.ResourcePool)
	if err != nil {
		state.Put("error", err)
		return multistep.ActionHalt
	}

	ui.Say("Creating virtual machine...")

	var networkCards []driver.NIC
	for _, nic := range s.Config.NICs {
		networkCards = append(networkCards, driver.NIC{
			Network:     nic.Network,
			NetworkCard: nic.NetworkCard,
			MacAddress:  strings.ToLower(nic.MacAddress),
			Passthrough: nic.Passthrough,
		})
	}

	var disks []driver.Disk
	for _, disk := range s.Config.StorageConfig.Storage {
		dd := driver.Disk{
			DiskSize:            disk.DiskSize,
			DiskEagerlyScrub:    disk.DiskEagerlyScrub,
			DiskThinProvisioned: disk.DiskThinProvisioned,
			ControllerIndex:     disk.DiskControllerIndex,
		}
		if disk.StoragePolicyName != "" {
			id, err := d.FindStoragePolicyID(disk.StoragePolicyName)
			if err != nil {
				state.Put("error", fmt.Errorf("error resolving storage policy %q: %v", disk.StoragePolicyName, err))
				return multistep.ActionHalt
			}
			dd.StoragePolicyID = id
		}
		disks = append(disks, dd)
	}

	datastoreName := s.Location.Datastore
	var primaryDatastore driver.Datastore
	if ds, ok := state.GetOk("datastore"); ok {
		primaryDatastore = ds.(driver.Datastore)
		datastoreName = primaryDatastore.Name()
	}

	// Handle multi-disk placement when using a datastore cluster.
	placementInput := driver.StoragePlacementInput{
		StorageConfig: driver.StorageConfig{
			DiskControllerType: s.Config.StorageConfig.DiskControllerType,
			Storage:            disks,
		},
	}
	datastoreName, diskDatastores := common.ResolveMultiDiskDatastorePlacement(
		ui, d, s.Location.DatastoreCluster, placementInput, primaryDatastore, datastoreName,
	)

	if len(diskDatastores) == 0 {
		var err error
		datastoreName, diskDatastores, err = common.ResolveStoragePolicyDatastorePlacement(
			d, s.Location.Host, s.Location.Cluster, disks, primaryDatastore, datastoreName, s.Location.Datastore, s.Location.DatastoreCluster, common.StoragePolicyIDFromState(state),
		)
		if err != nil {
			state.Put("error", err)
			return multistep.ActionHalt
		}
	}

	if datastoreName == "" && s.Location.DatastoreCluster == "" {
		state.Put("error", fmt.Errorf("no datastore specified and no datastore resolved from cluster or storage policy"))
		return multistep.ActionHalt
	}

	vm, err := d.CreateVM(&driver.CreateConfig{
		StorageConfig: driver.StorageConfig{
			DiskControllerType: s.Config.StorageConfig.DiskControllerType,
			Storage:            disks,
			DiskDatastores:     diskDatastores,
		},
		Annotation:    s.Config.Notes,
		Name:          s.Location.VMName,
		Folder:        s.Location.Folder,
		Cluster:       s.Location.Cluster,
		Host:          s.Location.Host,
		ResourcePool:  s.Location.ResourcePool,
		Datastore:     datastoreName,
		GuestOS:       s.Config.GuestOSType,
		NICs:          networkCards,
		USBController: s.Config.USBController,
		Version:       s.Config.Version,
		Firmware:      s.Firmware,
	})
	if err != nil {
		state.Put("error", fmt.Errorf("error creating virtual machine: %v", err))
		return multistep.ActionHalt
	}
	if s.Config.Destroy {
		state.Put("destroy_vm", s.Config.Destroy)
	}
	state.Put("vm", vm)

	return multistep.ActionContinue
}

// Cleanup removes resources associated with the virtual machine based on the current state, including handling
// cancellations and errors.
func (s *StepCreateVM) Cleanup(state multistep.StateBag) {
	common.CleanupVM(state)
}
