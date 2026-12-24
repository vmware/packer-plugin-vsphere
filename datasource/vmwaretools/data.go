// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

//go:generate packer-sdc struct-markdown
//go:generate packer-sdc mapstructure-to-hcl2 -type Config,DatasourceOutput

package vmwaretools

import (
	"errors"
	"fmt"
	"log"
	"slices"

	"github.com/hashicorp/go-version"
	"github.com/hashicorp/hcl/v2/hcldec"
	"github.com/hashicorp/packer-plugin-sdk/common"
	"github.com/hashicorp/packer-plugin-sdk/hcl2helper"
	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"
	"github.com/hashicorp/packer-plugin-sdk/template/config"
	"github.com/zclconf/go-cty/cty"
)

const (
	versionLatest     = "latest"
	architectureX64   = "x64"
	architectureArm64 = "arm64"
)

type Config struct {
	common.PackerConfig `mapstructure:",squash"`

	// The VMware Tools release to find. Defaults to `latest`. One of:
	//
	//   - `latest` - The highest version that has an ISO.
	//   - An exact version (e.g. `13.1.10`). Returns an error if the release
	//     has no ISO. Omitted parts are zero, so `13.1` is `13.1.0`.
	//   - A version constraint (e.g. `~> 12.5` or `>= 12.4, < 13.0`). The
	//     highest matching version that has an ISO.
	Version string `mapstructure:"version"`
	// The architecture of the Windows guest operating system. One of `x64` or
	// `arm64`. Defaults to `x64`.
	Architecture string `mapstructure:"architecture"`
}

type Datasource struct {
	config Config
	// exact and constraints hold the parsed version option. Both are nil for
	// the latest release.
	exact       *version.Version
	constraints version.Constraints
	repo        *repository
}

type DatasourceOutput struct {
	// The URL of the VMware Tools ISO. Can be passed to the `iso_url` option of
	// the `vsphere-iso` builder.
	ISOUrl string `mapstructure:"iso_url"`
	// The MD5 checksum of the ISO as reported by the server (e.g.
	// `md5:5be8a16beb26a256fe6c8c46960d0fc3`), or `none` if the server does
	// not report one. Can be passed to the `iso_checksum` option of the
	// `vsphere-iso` builder.
	ISOChecksum string `mapstructure:"iso_checksum"`
	// The version of the selected release (e.g. `13.1.10`).
	Version string `mapstructure:"version"`
	// The build number of the selected release (e.g. `25901045`).
	Build string `mapstructure:"build"`
}

func (d *Datasource) ConfigSpec() hcldec.ObjectSpec {
	return d.config.FlatMapstructure().HCL2Spec()
}

func (d *Datasource) Configure(raws ...any) error {
	err := config.Decode(&d.config, nil, raws...)
	if err != nil {
		return err
	}

	if d.config.Version == "" {
		d.config.Version = versionLatest
	}
	if d.config.Architecture == "" {
		d.config.Architecture = architectureX64
	}

	var errs error
	if d.config.Version != versionLatest {
		if d.exact, err = version.NewVersion(d.config.Version); err != nil {
			if d.constraints, err = version.NewConstraint(d.config.Version); err != nil {
				errs = packersdk.MultiErrorAppend(errs, fmt.Errorf(
					"'version' must be 'latest', an exact version, or a version constraint; got %q", d.config.Version))
			}
		}
	}
	if d.config.Architecture != architectureX64 && d.config.Architecture != architectureArm64 {
		errs = packersdk.MultiErrorAppend(errs, fmt.Errorf(
			"'architecture' must be 'x64' or 'arm64'; got %q", d.config.Architecture))
	}

	return errs
}

func (d *Datasource) OutputSpec() hcldec.ObjectSpec {
	return (&DatasourceOutput{}).FlatMapstructure().HCL2Spec()
}

func (d *Datasource) Execute() (cty.Value, error) {
	if d.repo == nil {
		d.repo = newRepository()
	}

	output, err := d.find()
	if err != nil {
		return cty.NullVal(cty.EmptyObject), err
	}
	return hcl2helper.HCL2ValueFromConfig(output, d.OutputSpec()), nil
}

// find returns the highest matching release that has an ISO.
func (d *Datasource) find() (DatasourceOutput, error) {
	releases, err := d.repo.releases()
	if err != nil {
		return DatasourceOutput{}, err
	}

	releases = slices.DeleteFunc(releases, func(r release) bool { return !d.matches(r.version) })
	slices.SortStableFunc(releases, func(a, b release) int { return b.version.Compare(a.version) })

	for _, r := range releases {
		v := r.version.Original()
		url := d.repo.isoURL(r, d.config.Architecture)
		checksum, err := d.repo.checksum(url)
		if errors.Is(err, errISONotFound) {
			log.Printf("[INFO] Skipping VMware Tools %s: no %s ISO at %s", v, d.config.Architecture, url)
			continue
		}
		if err != nil {
			// Any other failure must not select an older release.
			return DatasourceOutput{}, fmt.Errorf("error checking the ISO for VMware Tools %s: %w", v, err)
		}
		return DatasourceOutput{ISOUrl: url, ISOChecksum: checksum, Version: v, Build: r.build}, nil
	}

	return DatasourceOutput{}, fmt.Errorf(
		"VMware Tools ISO not found for version %q and architecture %q; use a different 'version' or 'architecture'",
		d.config.Version, d.config.Architecture)
}

func (d *Datasource) matches(v *version.Version) bool {
	switch {
	case d.exact != nil:
		return v.Equal(d.exact)
	case d.constraints != nil:
		return d.constraints.Check(v)
	default:
		return true
	}
}
