// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

//go:generate packer-sdc struct-markdown
//go:generate packer-sdc mapstructure-to-hcl2 -type Config,DatasourceOutput

package guestos

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2/hcldec"
	"github.com/hashicorp/packer-plugin-sdk/common"
	"github.com/hashicorp/packer-plugin-sdk/hcl2helper"
	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"
	"github.com/hashicorp/packer-plugin-sdk/template/config"
	"github.com/vmware/govmomi/vim25/types"
	vsphere "github.com/vmware/packer-plugin-vsphere/builder/vsphere/common"
	"github.com/vmware/packer-plugin-vsphere/builder/vsphere/driver"
	dscommon "github.com/vmware/packer-plugin-vsphere/datasource/common"
	"github.com/zclconf/go-cty/cty"
)

type Config struct {
	common.PackerConfig   `mapstructure:",squash"`
	vsphere.ConnectConfig `mapstructure:",squash"`

	// The compute cluster to check, by inventory name or path
	// (e.g. `w01-cl01` or `/dc-01/host/w01-cl01`). Exactly one of `cluster`
	// or `host` is required. Only hosts that are connected, powered on, and
	// not in maintenance mode are considered; a value is reported as supported
	// when at least one of them supports it.
	Cluster string `mapstructure:"cluster"`
	// The ESXi host to check, by inventory name or path
	// (e.g. `esx-01.example.com`). Exactly one of `cluster` or `host` is
	// required. The host must be connected, powered on, and not in maintenance
	// mode.
	Host string `mapstructure:"host"`
	// The virtual hardware version to check against (e.g. `19` for `vmx-19`).
	// Defaults to the default hardware version of the cluster or host. The
	// data source returns an error if virtual machines cannot be created with
	// this version.
	Version uint `mapstructure:"vm_version"`
	// A guest operating system identifier to confirm
	// (e.g. `windows2022srvNext_64Guest`). The match is exact and
	// case-sensitive. When set, the data source returns an error if the
	// identifier cannot be used to create virtual machines with the hardware
	// version, or if its support level is not in `allowed_support_levels`.
	GuestOsType string `mapstructure:"guest_os_type"`
	// Filter the returned `guest_os_types` list to one guest operating system
	// family (e.g. `windowsGuest`, `linuxGuest`, `darwinGuestFamily`,
	// `otherGuestFamily`). Does not affect the `guest_os_type` check.
	Family string `mapstructure:"family"`
	// The support levels accepted for `guest_os_type`. Valid values are
	// `supported`, `legacy`, `deprecated`, `experimental`, `techPreview`,
	// `unsupported`, and `terminated`. Defaults to every level except
	// `unsupported` and `terminated`.
	AllowedSupportLevels []string `mapstructure:"allowed_support_levels"`
}

type Datasource struct {
	config Config
}

type DatasourceOutput struct {
	// The virtual hardware version that was checked: `vm_version` when set,
	// otherwise the default hardware version of the cluster or host. Can be
	// passed to the `vm_version` option of the builders.
	Version int `mapstructure:"vm_version"`
	// The guest operating system identifiers that can be used to create
	// virtual machines with the hardware version, filtered by `family` when
	// set, in sorted order.
	GuestOsTypes []string `mapstructure:"guest_os_types"`
	// The confirmed guest operating system identifier. Can be passed to the
	// `guest_os_type` option of the builders. Empty when `guest_os_type` is not
	// set, as are the remaining outputs.
	GuestOsType string `mapstructure:"guest_os_type"`
	// The full name of the guest operating system
	// (e.g. `Red Hat Enterprise Linux 9 (64-bit)`).
	FullName string `mapstructure:"full_name"`
	// The guest operating system family (e.g. `windowsGuest`).
	Family string `mapstructure:"family"`
	// The support level of the guest operating system (e.g. `supported`).
	SupportLevel string `mapstructure:"support_level"`
	// The recommended firmware type (e.g. `efi` or `bios`).
	RecommendedFirmware string `mapstructure:"recommended_firmware"`
	// The recommended firmware as a value for the `firmware` option of the
	// builders: `efi-secure` when the recommended firmware is `efi` and UEFI
	// Secure Boot is enabled by default (`default_secure_boot`), otherwise
	// `efi` or `bios`. Empty when vSphere reports no recommendation, which
	// leaves the builder default in place.
	Firmware string `mapstructure:"firmware"`
	// The supported firmware types. Empty when `guest_os_type` is not set.
	SupportedFirmware []string `mapstructure:"supported_firmware"`
	// The recommended disk controller type.
	RecommendedDiskController string `mapstructure:"recommended_disk_controller"`
	// The recommended SCSI controller type.
	RecommendedSCSIController string `mapstructure:"recommended_scsi_controller"`
	// The recommended network adapter type.
	RecommendedEthernetCard string `mapstructure:"recommended_ethernet_card"`
	// The recommended memory size, in MB.
	RecommendedMemMB int `mapstructure:"recommended_mem_mb"`
	// The recommended disk size, in MB.
	RecommendedDiskSizeMB int `mapstructure:"recommended_disk_size_mb"`
	// Whether UEFI Secure Boot is supported.
	SupportsSecureBoot bool `mapstructure:"supports_secure_boot"`
	// Whether UEFI Secure Boot is enabled by default.
	DefaultSecureBoot bool `mapstructure:"default_secure_boot"`
	// Whether a TPM 2.0 device is supported.
	SupportsTPM20 bool `mapstructure:"supports_tpm20"`
	// Whether a TPM 2.0 device is recommended.
	RecommendedTPM20 bool `mapstructure:"recommended_tpm20"`
}

func (d *Datasource) ConfigSpec() hcldec.ObjectSpec {
	return d.config.FlatMapstructure().HCL2Spec()
}

func (d *Datasource) Configure(raws ...any) error {
	err := config.Decode(&d.config, nil, raws...)
	if err != nil {
		return err
	}

	var errs error
	if d.config.VCenterServer == "" {
		errs = packersdk.MultiErrorAppend(errs, errors.New("'vcenter_server' is required"))
	}
	if d.config.Username == "" {
		errs = packersdk.MultiErrorAppend(errs, errors.New("'username' is required"))
	}
	if d.config.Password == "" {
		errs = packersdk.MultiErrorAppend(errs, errors.New("'password' is required"))
	}
	if err := dscommon.ValidateComputeTarget(d.config.Cluster, d.config.Host); err != nil {
		errs = packersdk.MultiErrorAppend(errs, err)
	}
	if err := validateSupportLevels(d.config.AllowedSupportLevels); err != nil {
		errs = packersdk.MultiErrorAppend(errs, err)
	}
	if len(d.config.AllowedSupportLevels) == 0 {
		d.config.AllowedSupportLevels = defaultSupportLevels()
	}

	return errs
}

func (d *Datasource) OutputSpec() hcldec.ObjectSpec {
	return (&DatasourceOutput{}).FlatMapstructure().HCL2Spec()
}

func (d *Datasource) Execute() (cty.Value, error) {
	driverConfig := &driver.ConnectConfig{
		VCenterServer:      d.config.VCenterServer,
		Username:           d.config.Username,
		Password:           d.config.Password,
		InsecureConnection: d.config.InsecureConnection,
		Datacenter:         d.config.Datacenter,
	}

	dr, err := driver.NewDriver(driverConfig)
	if err != nil {
		return cty.NullVal(cty.EmptyObject), fmt.Errorf("failed to initialize driver: %w", err)
	}

	vcDriver := dr.(*driver.VCenterDriver)
	ctx := vcDriver.Ctx

	target, err := dscommon.ResolveComputeTarget(ctx, vcDriver.VimClient, vcDriver.Finder, d.config.Cluster, d.config.Host)
	if err != nil {
		return cty.NullVal(cty.EmptyObject), err
	}

	versions, err := dscommon.QueryHardwareVersions(ctx, target)
	if err != nil {
		return cty.NullVal(cty.EmptyObject), err
	}

	version, err := resolveVersion(target, versions, int(d.config.Version))
	if err != nil {
		return cty.NullVal(cty.EmptyObject), err
	}

	descriptors, err := queryGuests(ctx, target, version, versions, d.config.GuestOsType)
	if err != nil {
		return cty.NullVal(cty.EmptyObject), err
	}

	output, err := buildOutput(target, version, descriptors, d.config)
	if err != nil {
		return cty.NullVal(cty.EmptyObject), err
	}

	return hcl2helper.HCL2ValueFromConfig(output, d.OutputSpec()), nil
}

// queryGuests returns the guest operating system descriptors for version.
// For a cluster, each eligible host that supports version is queried and the
// lists are merged, so a guest is included when at least one of those hosts
// can create it. When the requested guest is missing on some hosts, they are
// logged, as vSphere chooses the host when the virtual machine is created.
func queryGuests(ctx context.Context, target *dscommon.ComputeTarget, version int, versions dscommon.HardwareVersions, guestID string) ([]types.GuestOsDescriptor, error) {
	key := dscommon.VMXKey(version)
	hosts := versions.HostsFor(version, target.Hosts)
	if len(hosts) == 0 {
		return nil, dscommon.UnsupportedVersionError(target, version, versions)
	}

	var results []hostGuests
	for _, h := range hosts {
		ref := h.Ref
		option, err := target.Browser.QueryConfigOption(ctx, &types.EnvironmentBrowserConfigOptionQuerySpec{
			Key:  key,
			Host: &ref,
		})
		where := target.String()
		if target.Kind == "cluster" {
			where = fmt.Sprintf("host %s in %s", h.Name, target)
		}
		if err != nil {
			return nil, fmt.Errorf("error querying guest operating systems for %s on %s: %w; supported hardware versions: %s",
				key, where, err, dscommon.FormatVersions(versions.CreateSupported))
		}
		if option == nil {
			return nil, fmt.Errorf("no configuration options were returned for %s on %s; supported hardware versions: %s",
				key, where, dscommon.FormatVersions(versions.CreateSupported))
		}
		results = append(results, hostGuests{host: h, descriptors: option.GuestOSDescriptor})
	}

	if guestID != "" {
		if missing := hostsWithoutGuest(results, guestID); len(missing) > 0 && len(missing) < len(results) {
			log.Printf("[WARN] Only %d of %d eligible hosts in %s can create guest_os_type %s with %s; vSphere selects the host. Hosts without it: %s",
				len(results)-len(missing), len(results), target, guestID, key, strings.Join(missing, ", "))
		}
	}
	return mergeGuests(results), nil
}

// resolveVersion returns the requested hardware version, or the default when
// none is requested, and checks that it supports virtual machine creation.
func resolveVersion(target *dscommon.ComputeTarget, versions dscommon.HardwareVersions, requested int) (int, error) {
	if requested == 0 {
		if versions.Default == 0 {
			return 0, fmt.Errorf("no default hardware version was reported for %s; set 'vm_version' to one of: %s",
				target, dscommon.FormatVersions(versions.CreateSupported))
		}
		requested = versions.Default
	}
	if !versions.Supports(requested) {
		return 0, dscommon.UnsupportedVersionError(target, requested, versions)
	}
	return requested, nil
}

func buildOutput(target *dscommon.ComputeTarget, version int, descriptors []types.GuestOsDescriptor, cfg Config) (DatasourceOutput, error) {
	createSupported := make([]types.GuestOsDescriptor, 0, len(descriptors))
	for _, d := range descriptors {
		if d.SupportedForCreate {
			createSupported = append(createSupported, d)
		}
	}

	// Lists are never nil, so unset outputs are empty lists rather than null
	// and functions such as length() work on them.
	output := DatasourceOutput{
		Version:           version,
		GuestOsTypes:      guestIDs(createSupported, cfg.Family),
		SupportedFirmware: []string{},
	}

	if cfg.GuestOsType == "" {
		return output, nil
	}

	idx := slices.IndexFunc(createSupported, func(d types.GuestOsDescriptor) bool {
		return d.Id == cfg.GuestOsType
	})
	if idx < 0 {
		return DatasourceOutput{}, unknownGuestError(target, version, cfg.GuestOsType, guestIDs(createSupported, ""))
	}
	guest := createSupported[idx]

	allowed := cfg.AllowedSupportLevels
	if len(allowed) == 0 {
		allowed = defaultSupportLevels()
	}
	if !isSupportLevelAllowed(guest.SupportLevel, allowed) {
		return DatasourceOutput{}, fmt.Errorf("guest_os_type %s has support level %q for %s on %s; allowed support levels: %s",
			guest.Id, guest.SupportLevel, dscommon.VMXKey(version), target, strings.Join(allowed, ", "))
	}

	output.GuestOsType = guest.Id
	output.FullName = guest.FullName
	output.Family = guest.Family
	output.SupportLevel = guest.SupportLevel
	output.RecommendedFirmware = guest.RecommendedFirmware
	output.Firmware = builderFirmware(guest.RecommendedFirmware, boolValue(guest.DefaultSecureBoot))
	if guest.SupportedFirmware != nil {
		output.SupportedFirmware = guest.SupportedFirmware
	}
	output.RecommendedDiskController = guest.RecommendedDiskController
	output.RecommendedSCSIController = guest.RecommendedSCSIController
	output.RecommendedEthernetCard = guest.RecommendedEthernetCard
	output.RecommendedMemMB = int(guest.RecommendedMemMB)
	output.RecommendedDiskSizeMB = int(guest.RecommendedDiskSizeMB)
	output.SupportsSecureBoot = boolValue(guest.SupportsSecureBoot)
	output.DefaultSecureBoot = boolValue(guest.DefaultSecureBoot)
	output.SupportsTPM20 = boolValue(guest.SupportsTPM20)
	output.RecommendedTPM20 = boolValue(guest.RecommendedTPM20)
	return output, nil
}

// guestIDs returns the sorted, de-duplicated identifiers of the descriptors,
// limited to family when it is set.
func guestIDs(descriptors []types.GuestOsDescriptor, family string) []string {
	ids := make([]string, 0, len(descriptors))
	for _, d := range descriptors {
		if family != "" && d.Family != family {
			continue
		}
		ids = append(ids, d.Id)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func unknownGuestError(target *dscommon.ComputeTarget, version int, id string, available []string) error {
	msg := fmt.Sprintf("guest_os_type %s is not supported for creation with %s on %s", id, dscommon.VMXKey(version), target)
	if match, ok := caseInsensitiveMatch(id, available); ok {
		return fmt.Errorf("%s; did you mean %s?", msg, match)
	}
	if similar := suggestGuestIDs(id, available, maxSuggestions); len(similar) > 0 {
		return fmt.Errorf("%s; similar: %s", msg, strings.Join(similar, ", "))
	}
	return errors.New(msg)
}

// builderFirmware maps a recommended firmware type and the default Secure
// Boot setting to a value for the builders' `firmware` option, which combines
// the two as `efi-secure`. Unknown firmware types map to an empty string.
func builderFirmware(recommended string, defaultSecureBoot bool) string {
	switch types.GuestOsDescriptorFirmwareType(recommended) {
	case types.GuestOsDescriptorFirmwareTypeEfi:
		if defaultSecureBoot {
			return "efi-secure"
		}
		return "efi"
	case types.GuestOsDescriptorFirmwareTypeBios:
		return "bios"
	}
	return ""
}

func boolValue(b *bool) bool {
	return b != nil && *b
}
