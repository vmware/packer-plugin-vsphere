// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

//go:generate packer-sdc struct-markdown
//go:generate packer-sdc mapstructure-to-hcl2 -type Config

package iso

import (
	packerCommon "github.com/hashicorp/packer-plugin-sdk/common"
	"github.com/hashicorp/packer-plugin-sdk/communicator"
	"github.com/hashicorp/packer-plugin-sdk/multistep/commonsteps"
	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"
	"github.com/hashicorp/packer-plugin-sdk/template/config"
	"github.com/hashicorp/packer-plugin-sdk/template/interpolate"
	"github.com/vmware/packer-plugin-vsphere/builder/vsphere/common"
	"github.com/vmware/packer-plugin-vsphere/builder/vsphere/driver"
)

// unknownValue is what Packer passes for a value that it cannot resolve yet,
// such as a data source output during `packer validate`.
const unknownValue = "<unknown>"

type Config struct {
	packerCommon.PackerConfig `mapstructure:",squash"`
	commonsteps.HTTPConfig    `mapstructure:",squash"`
	commonsteps.CDConfig      `mapstructure:",squash"`

	common.ConnectConfig              `mapstructure:",squash"`
	CreateConfig                      `mapstructure:",squash"`
	common.LocationConfig             `mapstructure:",squash"`
	common.HardwareConfig             `mapstructure:",squash"`
	common.ConfigParamsConfig         `mapstructure:",squash"`
	common.FlagConfig                 `mapstructure:",squash"`
	commonsteps.ISOConfig             `mapstructure:",squash"`
	common.CDRomConfig                `mapstructure:",squash"`
	common.RemoveCDRomConfig          `mapstructure:",squash"`
	common.ReattachCDRomConfig        `mapstructure:",squash"`
	common.RemoveNetworkAdapterConfig `mapstructure:",squash"`
	common.RemoveVTPMConfig           `mapstructure:",squash"`
	common.RemoveVAppConfig           `mapstructure:",squash"`
	common.FloppyConfig               `mapstructure:",squash"`
	common.RunConfig                  `mapstructure:",squash"`
	common.BootConfig                 `mapstructure:",squash"`
	common.WaitIpConfig               `mapstructure:",squash"`
	Comm                              communicator.Config `mapstructure:",squash"`

	// The vApp Options for the virtual machine. For more information, refer to the
	// [vApp Options Configuration](/packer/plugins/builders/vmware/vsphere-iso#vapp-options-configuration)
	// section.
	VAppConfig common.VAppConfig `mapstructure:"vapp"`

	common.ShutdownConfig `mapstructure:",squash"`
	common.TagsConfig     `mapstructure:",squash"`

	// Create a snapshot of the virtual machine to use as a base for linked clones.
	// Defaults to `false`.
	CreateSnapshot bool `mapstructure:"create_snapshot"`
	// The name of the snapshot when `create_snapshot` is `true`.
	// Defaults to `Created By Packer`.
	SnapshotName string `mapstructure:"snapshot_name"`
	// Convert the virtual machine to a template after the build is complete.
	// Defaults to `false`.
	// If set to `true`, the virtual machine cannot be imported into a content library.
	ConvertToTemplate bool `mapstructure:"convert_to_template"`
	// The configuration for exporting the virtual machine to an OVF.
	// The virtual machine is not exported if [export configuration](#export-configuration) is not specified.
	Export *common.ExportConfig `mapstructure:"export"`
	// Import the virtual machine as a VM template or OVF template to a content library.
	// The template will not be imported if no
	// [content library destination configuration](#content-library-destination-configuration)
	// is specified. If set, `convert_to_template` must be set to `false`.
	ContentLibraryDestinationConfig *common.ContentLibraryDestinationConfig `mapstructure:"content_library_destination"`
	// Boot the virtual machine firmware from an HTTP or HTTPS URL instead of an
	// ISO image. Refer to the [network boot configuration](#network-boot-configuration)
	// section. Requires `firmware` to be `efi` or `efi-secure` and vSphere 8.0 Update 3
	// (ESXi 8.0.3) or later.
	NetworkBoot *common.NetworkBootConfig `mapstructure:"network_boot"`
	// Overwrite files in the local cache if they already exist.
	// Defaults to `false`.
	LocalCacheOverwrite bool `mapstructure:"local_cache_overwrite"`
	// Cleanup items added to the remote cache after the build is complete.
	// Defaults to `false`.
	//
	// -> **Note:** If the local cache overwrite flag is set to `true`, `RemoteCacheOverwrite` will
	// implicitly be set to `true`. This is to ensure consistency between the local and remote
	// cache.
	RemoteCacheCleanup bool `mapstructure:"remote_cache_cleanup"`
	// Overwrite files in the remote cache if they already exist.
	// Defaults to `false`.
	RemoteCacheOverwrite bool `mapstructure:"remote_cache_overwrite"`
	// The remote cache datastore to use for the build.
	// If not set, the datastore of the virtual machine is used.
	RemoteCacheDatastore string `mapstructure:"remote_cache_datastore"`
	// The directory path on the remote cache datastore to use for the build.
	// If not set, the default path is `packer_cache/`.
	RemoteCachePath string `mapstructure:"remote_cache_path"`

	ctx interpolate.Context
}

// Prepare processes and validates the configuration for building and exporting.
// It returns a list of warnings and an error if validation fails.
func (c *Config) Prepare(raws ...any) ([]string, error) {
	err := config.Decode(c, &config.DecodeOpts{
		PluginType:         common.BuilderId,
		Interpolate:        true,
		InterpolateContext: &c.ctx,
		InterpolateFilter: &interpolate.RenderFilter{
			Exclude: []string{
				"boot_command",
				// Rendered in Prepare, which keeps the HTTP server variables
				// for the run time.
				"network_boot",
			},
		},
	}, raws...)
	if err != nil {
		return nil, err
	}

	warnings := make([]string, 0)
	errs := new(packersdk.MultiError)

	if c.ISOUrls != nil || c.RawSingleISOUrl != "" {
		isoWarnings, isoErrs := c.prepareISO()
		warnings = append(warnings, isoWarnings...)
		errs = packersdk.MultiErrorAppend(errs, isoErrs...)
	}

	errs = packersdk.MultiErrorAppend(errs, c.ConnectConfig.Prepare()...)
	errs = packersdk.MultiErrorAppend(errs, c.CreateConfig.Prepare()...)
	errs = packersdk.MultiErrorAppend(errs, c.LocationConfig.Prepare()...)
	errs = packersdk.MultiErrorAppend(errs, c.HardwareConfig.Prepare()...)
	errs = packersdk.MultiErrorAppend(errs, c.FlagConfig.Prepare(&c.HardwareConfig)...)
	errs = packersdk.MultiErrorAppend(errs, c.HTTPConfig.Prepare(&c.ctx)...)
	errs = packersdk.MultiErrorAppend(errs, c.CDRomConfig.Prepare(&c.ReattachCDRomConfig)...)
	errs = packersdk.MultiErrorAppend(errs, c.CDConfig.Prepare(&c.ctx)...)
	errs = packersdk.MultiErrorAppend(errs, c.BootConfig.Prepare(&c.ctx)...)
	errs = packersdk.MultiErrorAppend(errs, c.WaitIpConfig.Prepare()...)
	if c.WaitAdapterIndex != nil && len(c.NICs) > 0 && *c.WaitAdapterIndex >= len(c.NICs) {
		errs = packersdk.MultiErrorAppend(errs, driver.AdapterIndexOutOfRangeError(*c.WaitAdapterIndex, len(c.NICs), "network adapters"))
	}
	errs = packersdk.MultiErrorAppend(errs, c.Comm.Prepare(&c.ctx)...)
	errs = packersdk.MultiErrorAppend(errs, c.VAppConfig.PrepareSSH(c.Comm)...)

	disableWarnings, disableErrs := c.ValidateDisableIpWait(c.Comm.Type, c.Comm.Host())
	warnings = append(warnings, disableWarnings...)
	errs = packersdk.MultiErrorAppend(errs, disableErrs...)

	shutdownWarnings, shutdownErrs := c.ShutdownConfig.Prepare(c.Comm)
	warnings = append(warnings, shutdownWarnings...)
	errs = packersdk.MultiErrorAppend(errs, shutdownErrs...)

	if c.NetworkBoot != nil {
		hasHTTPServer := c.HTTPDir != "" || len(c.HTTPContent) > 0
		nbWarnings, nbErrs := c.NetworkBoot.Prepare(&c.ctx, c.Firmware, hasHTTPServer, c.ConfigParams, c.BootOrder)
		warnings = append(warnings, nbWarnings...)
		errs = packersdk.MultiErrorAppend(errs, nbErrs...)
	}

	if c.Export != nil {
		errs = packersdk.MultiErrorAppend(errs, c.Export.Prepare(&c.ctx, &c.LocationConfig, &c.PackerConfig)...)
	}
	if c.ContentLibraryDestinationConfig != nil {
		errs = packersdk.MultiErrorAppend(errs, c.ContentLibraryDestinationConfig.Prepare(&c.LocationConfig)...)
	}

	exportOVF := c.Export != nil
	contentLibraryOVF := c.ContentLibraryDestinationConfig != nil && c.ContentLibraryDestinationConfig.Ovf
	warnings = append(warnings, c.RemoveVTPMConfig.Prepare(c.VTPMEnabled, exportOVF, contentLibraryOVF)...)
	errs = packersdk.MultiErrorAppend(errs, c.RemoveVAppConfig.Prepare()...)

	if len(errs.Errors) > 0 {
		return warnings, errs
	}

	return warnings, nil
}

// prepareISO validates the ISO options. An iso_checksum that is not known yet
// cannot be parsed, so only the other ISO options are validated. The value is
// left as is: if it were still unknown in a build, the download would fail
// instead of skipping verification.
func (c *Config) prepareISO() ([]string, []error) {
	if c.ISOChecksum != unknownValue {
		return c.ISOConfig.Prepare(&c.ctx)
	}

	// With "none", the SDK skips the checksum and returns only a warning about
	// its absence, which does not apply here.
	c.ISOChecksum = "none"
	_, errs := c.ISOConfig.Prepare(&c.ctx)
	c.ISOChecksum = unknownValue
	return nil, errs
}
