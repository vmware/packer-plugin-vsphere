// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package guestos

import (
	"math/big"
	"slices"
	"strings"
	"testing"

	"github.com/vmware/govmomi/simulator"
	"github.com/vmware/govmomi/vim25/types"
	"github.com/vmware/packer-plugin-vsphere/builder/vsphere/common"
	"github.com/vmware/packer-plugin-vsphere/testing/vcsim"
	"github.com/zclconf/go-cty/cty"
)

// testGuests are the guest operating system descriptors returned by the
// simulated environment browser.
var testGuests = []types.GuestOsDescriptor{
	{
		Id:                        "windows2022srvNext_64Guest",
		Family:                    "windowsGuest",
		FullName:                  "Microsoft Windows Server 2025 (64-bit)",
		SupportLevel:              "supported",
		SupportedForCreate:        true,
		RecommendedFirmware:       "efi",
		SupportedFirmware:         []string{"bios", "efi"},
		RecommendedDiskController: "pvscsi",
		RecommendedSCSIController: "pvscsi",
		RecommendedEthernetCard:   "vmxnet3",
		RecommendedMemMB:          4096,
		RecommendedDiskSizeMB:     92160,
		SupportsSecureBoot:        types.NewBool(true),
		DefaultSecureBoot:         types.NewBool(true),
		SupportsTPM20:             types.NewBool(true),
		// RecommendedTPM20 is left nil and must be reported as false.
	},
	{
		Id:                 "windows2019srvNext_64Guest",
		Family:             "windowsGuest",
		SupportLevel:       "supported",
		SupportedForCreate: true,
	},
	{
		Id:                 "rhel9_64Guest",
		Family:             "linuxGuest",
		SupportLevel:       "supported",
		SupportedForCreate: true,
	},
	{
		Id:                 "ubuntu64Guest",
		Family:             "linuxGuest",
		SupportLevel:       "supported",
		SupportedForCreate: true,
	},
	{
		Id:                 "centos7_64Guest",
		Family:             "linuxGuest",
		SupportLevel:       "unsupported",
		SupportedForCreate: true,
	},
	{
		Id:                 "win2000ProGuest",
		Family:             "windowsGuest",
		SupportLevel:       "terminated",
		SupportedForCreate: false,
	},
}

// newTestSimulator starts a simulator with one cluster of two hosts. The
// cluster reports vmx-17 through vmx-21 as create-supported with vmx-20 as
// the default (vmx-21 only on the second host) and testGuests as its guest
// operating systems. It returns the connection settings, the cluster name and
// the cluster host names.
func newTestSimulator(t *testing.T) (*vcsim.Simulator, common.ConnectConfig, string, []string) {
	t.Helper()

	model := simulator.VPX()
	model.Cluster = 1
	model.ClusterHost = 2
	model.Host = 0

	sim, err := vcsim.NewSimulator(model)
	if err != nil {
		t.Fatalf("error creating vCenter simulator: %s", err)
	}
	t.Cleanup(sim.Stop)

	clusters, err := sim.Finder.ClusterComputeResourceList(sim.Ctx, "*")
	if err != nil || len(clusters) != 1 {
		t.Fatalf("error listing simulator clusters: %v (found %d)", err, len(clusters))
	}
	cluster := clusters[0]
	hosts, err := sim.Finder.HostSystemList(sim.Ctx, cluster.InventoryPath+"/*")
	if err != nil || len(hosts) != 2 {
		t.Fatalf("error listing simulator cluster hosts: %v (found %d)", err, len(hosts))
	}

	h1 := hosts[1].Reference()
	err = sim.ConfigureEnvironmentBrowser(cluster.Reference(), func(b *simulator.EnvironmentBrowser) {
		b.QueryConfigOptionDescriptorResponse.Returnval = []types.VirtualMachineConfigOptionDescriptor{
			{Key: "vmx-17", CreateSupported: true},
			{Key: "vmx-18", CreateSupported: true},
			{Key: "vmx-19", CreateSupported: true},
			{Key: "vmx-20", CreateSupported: true, DefaultConfigOption: true},
			{Key: "vmx-21", CreateSupported: true, Host: []types.ManagedObjectReference{h1}},
		}
		b.QueryConfigOptionResponse.Returnval = &types.VirtualMachineConfigOption{
			Version:           "vmx-20",
			GuestOSDescriptor: slices.Clone(testGuests),
		}
	})
	if err != nil {
		t.Fatalf("error configuring environment browser: %s", err)
	}

	password, _ := sim.Server.URL.User.Password()
	connectConfig := common.ConnectConfig{
		VCenterServer:      sim.Server.URL.Host,
		Username:           sim.Server.URL.User.Username(),
		Password:           password,
		InsecureConnection: true,
		Datacenter:         sim.Datacenter.Name(),
	}
	return sim, connectConfig, cluster.Name(), []string{hosts[0].Name(), hosts[1].Name()}
}

func TestDatasource_Configure(t *testing.T) {
	connectConfig := common.ConnectConfig{
		VCenterServer: "vc01.example.com",
		Username:      "user",
		Password:      "pass",
	}

	tests := []struct {
		name        string
		config      Config
		wantErrors  []string
		wantAllowed []string
	}{
		{
			name:        "cluster only uses default support levels",
			config:      Config{ConnectConfig: connectConfig, Cluster: "w01-cl01"},
			wantAllowed: defaultSupportLevels(),
		},
		{
			name:        "host only with explicit support levels",
			config:      Config{ConnectConfig: connectConfig, Host: "esx-01", AllowedSupportLevels: []string{"supported"}},
			wantAllowed: []string{"supported"},
		},
		{
			name:       "both cluster and host",
			config:     Config{ConnectConfig: connectConfig, Cluster: "w01-cl01", Host: "esx-01"},
			wantErrors: []string{"only one of 'cluster' or 'host'"},
		},
		{
			name:       "neither cluster nor host",
			config:     Config{ConnectConfig: connectConfig},
			wantErrors: []string{"one of 'cluster' or 'host' is required"},
		},
		{
			name:       "missing connection settings",
			config:     Config{Host: "esx-01"},
			wantErrors: []string{"'vcenter_server' is required", "'username' is required", "'password' is required"},
		},
		{
			name:       "invalid support level",
			config:     Config{ConnectConfig: connectConfig, Cluster: "w01-cl01", AllowedSupportLevels: []string{"supported", "bogus"}},
			wantErrors: []string{`invalid 'allowed_support_levels' value(s) "bogus"`},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ds := Datasource{config: tc.config}
			err := ds.Configure()
			if len(tc.wantErrors) == 0 {
				if err != nil {
					t.Fatalf("unexpected error: %s", err)
				}
				if !slices.Equal(ds.config.AllowedSupportLevels, tc.wantAllowed) {
					t.Errorf("allowed_support_levels = %v, want %v", ds.config.AllowedSupportLevels, tc.wantAllowed)
				}
				return
			}
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, want := range tc.wantErrors {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err, want)
				}
			}
		})
	}
}

func TestDatasource_Execute(t *testing.T) {
	_, connectConfig, cluster, hosts := newTestSimulator(t)
	allCreateSupported := []string{
		"centos7_64Guest",
		"rhel9_64Guest",
		"ubuntu64Guest",
		"windows2019srvNext_64Guest",
		"windows2022srvNext_64Guest",
	}

	tests := []struct {
		name        string
		config      Config
		wantErr     string
		wantVersion int
		wantGuests  []string
		wantGuest   string
	}{
		{
			name:        "cluster default version",
			config:      Config{Cluster: cluster},
			wantVersion: 20,
			wantGuests:  allCreateSupported,
		},
		{
			name:        "host target",
			config:      Config{Host: hosts[1], Version: 21},
			wantVersion: 21,
			wantGuests:  allCreateSupported,
		},
		{
			name:        "explicit valid version",
			config:      Config{Cluster: cluster, Version: 18},
			wantVersion: 18,
			wantGuests:  allCreateSupported,
		},
		{
			name:    "unsupported version",
			config:  Config{Cluster: cluster, Version: 22},
			wantErr: "vmx-22 is not supported for creation on cluster " + cluster + "; supported: 17, 18, 19, 20, 21",
		},
		{
			name:    "version available only on another host",
			config:  Config{Host: hosts[0], Version: 21},
			wantErr: "vmx-21 is not supported for creation on host " + hosts[0] + "; supported: 17, 18, 19, 20",
		},
		{
			name:        "valid guest ID",
			config:      Config{Cluster: cluster, GuestOsType: "windows2022srvNext_64Guest"},
			wantVersion: 20,
			wantGuests:  allCreateSupported,
			wantGuest:   "windows2022srvNext_64Guest",
		},
		{
			name:    "unknown guest ID with similar IDs",
			config:  Config{Cluster: cluster, GuestOsType: "windows2025srvNext_64Guest"},
			wantErr: "guest_os_type windows2025srvNext_64Guest is not supported for creation with vmx-20 on cluster " + cluster + "; similar: windows2022srvNext_64Guest, windows2019srvNext_64Guest",
		},
		{
			name:    "unknown guest ID without similar IDs",
			config:  Config{Cluster: cluster, GuestOsType: "solaris11_64Guest"},
			wantErr: "guest_os_type solaris11_64Guest is not supported for creation with vmx-20 on cluster " + cluster,
		},
		{
			name:    "guest ID that is not create-supported",
			config:  Config{Cluster: cluster, GuestOsType: "win2000ProGuest"},
			wantErr: "guest_os_type win2000ProGuest is not supported for creation",
		},
		{
			name:    "case-only mismatch",
			config:  Config{Cluster: cluster, GuestOsType: "Windows2022SrvNext_64Guest"},
			wantErr: "did you mean windows2022srvNext_64Guest?",
		},
		{
			name:    "disallowed support level",
			config:  Config{Cluster: cluster, GuestOsType: "centos7_64Guest"},
			wantErr: `guest_os_type centos7_64Guest has support level "unsupported" for vmx-20 on cluster ` + cluster,
		},
		{
			name:        "explicitly allowed support level",
			config:      Config{Cluster: cluster, GuestOsType: "centos7_64Guest", AllowedSupportLevels: []string{"supported", "unsupported"}},
			wantVersion: 20,
			wantGuests:  allCreateSupported,
			wantGuest:   "centos7_64Guest",
		},
		{
			name:        "family filter",
			config:      Config{Cluster: cluster, Family: "windowsGuest"},
			wantVersion: 20,
			wantGuests:  []string{"windows2019srvNext_64Guest", "windows2022srvNext_64Guest"},
		},
		{
			name:        "family filter with no matches returns an empty list",
			config:      Config{Cluster: cluster, Family: "darwinGuestFamily"},
			wantVersion: 20,
			wantGuests:  nil,
		},
		{
			name:        "family filter does not affect the guest check",
			config:      Config{Cluster: cluster, Family: "windowsGuest", GuestOsType: "rhel9_64Guest"},
			wantVersion: 20,
			wantGuests:  []string{"windows2019srvNext_64Guest", "windows2022srvNext_64Guest"},
			wantGuest:   "rhel9_64Guest",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.config.ConnectConfig = connectConfig
			ds := Datasource{config: tc.config}
			if err := ds.Configure(); err != nil {
				t.Fatalf("failed to configure datasource: %s", err)
			}

			result, err := ds.Execute()
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, but execution succeeded", tc.wantErr)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error %q does not contain %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected failure: %s", err)
			}

			if got := intAttr(t, result, "vm_version"); got != tc.wantVersion {
				t.Errorf("vm_version = %d, want %d", got, tc.wantVersion)
			}
			if result.GetAttr("guest_os_types").IsNull() {
				t.Errorf("guest_os_types is null, want a list")
			}
			if got := stringList(result.GetAttr("guest_os_types")); !slices.Equal(got, tc.wantGuests) {
				t.Errorf("guest_os_types = %v, want %v", got, tc.wantGuests)
			}
			if got := result.GetAttr("guest_os_type").AsString(); got != tc.wantGuest {
				t.Errorf("guest_os_type = %q, want %q", got, tc.wantGuest)
			}
			if tc.wantGuest == "" {
				if got := result.GetAttr("full_name").AsString(); got != "" {
					t.Errorf("full_name = %q, want empty", got)
				}
				if fw := result.GetAttr("supported_firmware"); fw.IsNull() || fw.LengthInt() != 0 {
					t.Errorf("supported_firmware = %#v, want an empty list", fw)
				}
				if got := intAttr(t, result, "recommended_mem_mb"); got != 0 {
					t.Errorf("recommended_mem_mb = %d, want 0", got)
				}
			}
		})
	}
}

func TestDatasource_Execute_GuestDetails(t *testing.T) {
	_, connectConfig, cluster, _ := newTestSimulator(t)

	ds := Datasource{config: Config{
		ConnectConfig: connectConfig,
		Cluster:       cluster,
		GuestOsType:   "windows2022srvNext_64Guest",
	}}
	if err := ds.Configure(); err != nil {
		t.Fatalf("failed to configure datasource: %s", err)
	}
	result, err := ds.Execute()
	if err != nil {
		t.Fatalf("unexpected failure: %s", err)
	}

	wantStrings := map[string]string{
		"guest_os_type":               "windows2022srvNext_64Guest",
		"full_name":                   "Microsoft Windows Server 2025 (64-bit)",
		"family":                      "windowsGuest",
		"support_level":               "supported",
		"recommended_firmware":        "efi",
		"firmware":                    "efi-secure",
		"recommended_disk_controller": "pvscsi",
		"recommended_scsi_controller": "pvscsi",
		"recommended_ethernet_card":   "vmxnet3",
	}
	for name, want := range wantStrings {
		if got := result.GetAttr(name).AsString(); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if got := stringList(result.GetAttr("supported_firmware")); !slices.Equal(got, []string{"bios", "efi"}) {
		t.Errorf("supported_firmware = %v, want [bios efi]", got)
	}
	if got := intAttr(t, result, "recommended_mem_mb"); got != 4096 {
		t.Errorf("recommended_mem_mb = %d, want 4096", got)
	}
	if got := intAttr(t, result, "recommended_disk_size_mb"); got != 92160 {
		t.Errorf("recommended_disk_size_mb = %d, want 92160", got)
	}
	wantBools := map[string]bool{
		"supports_secure_boot": true,
		"default_secure_boot":  true,
		"supports_tpm20":       true,
		"recommended_tpm20":    false, // nil in the descriptor.
	}
	for name, want := range wantBools {
		if got := result.GetAttr(name).True(); got != want {
			t.Errorf("%s = %t, want %t", name, got, want)
		}
	}
}

func TestDatasource_OutputSpec(t *testing.T) {
	spec := (&Datasource{}).OutputSpec()
	for _, name := range []string{
		"vm_version", "guest_os_types", "guest_os_type", "full_name", "family",
		"support_level", "recommended_firmware", "firmware", "supported_firmware",
		"recommended_disk_controller", "recommended_scsi_controller",
		"recommended_ethernet_card", "recommended_mem_mb",
		"recommended_disk_size_mb", "supports_secure_boot",
		"default_secure_boot", "supports_tpm20", "recommended_tpm20",
	} {
		if _, ok := spec[name]; !ok {
			t.Errorf("output spec is missing %q", name)
		}
	}
}

func intAttr(t *testing.T, v cty.Value, name string) int {
	t.Helper()
	i, acc := v.GetAttr(name).AsBigFloat().Int64()
	if acc != big.Exact {
		t.Fatalf("%s is not an integer", name)
	}
	return int(i)
}

func stringList(v cty.Value) []string {
	if v.IsNull() {
		return nil
	}
	var out []string
	for _, e := range v.AsValueSlice() {
		out = append(out, e.AsString())
	}
	return out
}

func TestDatasource_Execute_HostState(t *testing.T) {
	sim, connectConfig, cluster, hosts := newTestSimulator(t)

	hs, err := sim.Finder.HostSystem(sim.Ctx, hosts[1])
	if err != nil {
		t.Fatalf("error finding simulator host: %s", err)
	}
	sim.Model.Map().Get(hs.Reference()).(*simulator.HostSystem).Runtime.InMaintenanceMode = true

	execute := func(config Config) (cty.Value, error) {
		config.ConnectConfig = connectConfig
		ds := Datasource{config: config}
		if err := ds.Configure(); err != nil {
			t.Fatalf("failed to configure datasource: %s", err)
		}
		return ds.Execute()
	}

	// The cluster still has one eligible host.
	result, err := execute(Config{Cluster: cluster, GuestOsType: "rhel9_64Guest"})
	if err != nil {
		t.Fatalf("unexpected failure: %s", err)
	}
	if got := result.GetAttr("guest_os_type").AsString(); got != "rhel9_64Guest" {
		t.Errorf("guest_os_type = %q, want rhel9_64Guest", got)
	}

	// vmx-21 was only offered by the host now in maintenance mode.
	_, err = execute(Config{Cluster: cluster, Version: 21})
	if want := "vmx-21 is not supported for creation on cluster " + cluster + "; supported: 17, 18, 19, 20"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("error = %v, want it to contain %q", err, want)
	}

	_, err = execute(Config{Host: hosts[1]})
	if want := "host " + hosts[1] + " cannot run new virtual machines (in maintenance mode)"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("error = %v, want it to contain %q", err, want)
	}
}
