// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

//go:generate packer-sdc struct-markdown
//go:generate packer-sdc mapstructure-to-hcl2 -type Config,DatasourceOutput

package hardwareversion

import (
	"errors"
	"fmt"

	"github.com/hashicorp/hcl/v2/hcldec"
	"github.com/hashicorp/packer-plugin-sdk/common"
	"github.com/hashicorp/packer-plugin-sdk/hcl2helper"
	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"
	"github.com/hashicorp/packer-plugin-sdk/template/config"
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
	// mode. Only the hardware versions available on this host are
	// considered.
	Host string `mapstructure:"host"`
	// A virtual hardware version to confirm (e.g. `19` for `vmx-19`). When set,
	// the data source returns an error if virtual machines cannot be created
	// with this version on the cluster or host.
	Version uint `mapstructure:"vm_version"`
}

type Datasource struct {
	config Config
}

type DatasourceOutput struct {
	// The virtual hardware versions that can be used to create virtual
	// machines on the cluster or host, in ascending order.
	CreateSupportedVersions []int `mapstructure:"create_supported_versions"`
	// The default virtual hardware version for new virtual machines on the
	// cluster or host.
	DefaultVersion int `mapstructure:"default_version"`
	// The highest virtual hardware version that can be used to create virtual
	// machines on the cluster or host.
	LatestVersion int `mapstructure:"latest_version"`
	// The confirmed `vm_version` when set; otherwise `default_version`. Can be
	// passed to the `vm_version` option of the builders.
	Version int `mapstructure:"vm_version"`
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

	target, err := dscommon.ResolveComputeTarget(vcDriver.Ctx, vcDriver.VimClient, vcDriver.Finder, d.config.Cluster, d.config.Host)
	if err != nil {
		return cty.NullVal(cty.EmptyObject), err
	}

	versions, err := dscommon.QueryHardwareVersions(vcDriver.Ctx, target)
	if err != nil {
		return cty.NullVal(cty.EmptyObject), err
	}

	output, err := buildOutput(target, versions, int(d.config.Version))
	if err != nil {
		return cty.NullVal(cty.EmptyObject), err
	}

	return hcl2helper.HCL2ValueFromConfig(output, d.OutputSpec()), nil
}

func buildOutput(target *dscommon.ComputeTarget, versions dscommon.HardwareVersions, requested int) (DatasourceOutput, error) {
	output := DatasourceOutput{
		CreateSupportedVersions: versions.CreateSupported,
		DefaultVersion:          versions.Default,
		LatestVersion:           versions.Latest,
		Version:                 versions.Default,
	}
	if requested != 0 {
		if !versions.Supports(requested) {
			return DatasourceOutput{}, dscommon.UnsupportedVersionError(target, requested, versions)
		}
		output.Version = requested
	}
	return output, nil
}
