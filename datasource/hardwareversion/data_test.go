// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package hardwareversion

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

// testInventory holds the simulator inventory names used by the tests.
type testInventory struct {
	cluster        string
	clusterHost0   string // Supports vmx-17 through vmx-20.
	clusterHost1   string // Supports vmx-17 through vmx-21.
	standaloneHost string // Uses the simulator's default descriptors.
}

// newTestSimulator starts a simulator with one cluster of two hosts and one
// standalone host. The cluster's environment browser reports vmx-17 through
// vmx-21 as create-supported with vmx-20 as the default; vmx-21 is available
// only on the second cluster host, and vmx-16 is not create-supported.
func newTestSimulator(t *testing.T) (*vcsim.Simulator, common.ConnectConfig, testInventory) {
	t.Helper()

	model := simulator.VPX()
	model.Cluster = 1
	model.ClusterHost = 2
	model.Host = 1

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
	clusterHosts, err := sim.Finder.HostSystemList(sim.Ctx, cluster.InventoryPath+"/*")
	if err != nil || len(clusterHosts) != 2 {
		t.Fatalf("error listing simulator cluster hosts: %v (found %d)", err, len(clusterHosts))
	}
	allHosts, err := sim.Finder.HostSystemList(sim.Ctx, "*")
	if err != nil {
		t.Fatalf("error listing simulator hosts: %s", err)
	}
	var standalone string
	for _, h := range allHosts {
		if !strings.HasPrefix(h.InventoryPath, cluster.InventoryPath+"/") {
			standalone = h.Name()
		}
	}
	if standalone == "" {
		t.Fatal("standalone simulator host not found")
	}

	h0 := clusterHosts[0].Reference()
	h1 := clusterHosts[1].Reference()
	descriptors := []types.VirtualMachineConfigOptionDescriptor{
		{Key: "vmx-16", CreateSupported: false, RunSupported: true},
		{Key: "vmx-17", CreateSupported: true, Host: []types.ManagedObjectReference{h0, h1}},
		{Key: "vmx-18", CreateSupported: true, Host: []types.ManagedObjectReference{h0, h1}},
		{Key: "vmx-19", CreateSupported: true},
		{Key: "vmx-20", CreateSupported: true, DefaultConfigOption: true},
		{Key: "vmx-21", CreateSupported: true, Host: []types.ManagedObjectReference{h1}},
		{Key: "unparseable", CreateSupported: true},
	}
	err = sim.ConfigureEnvironmentBrowser(cluster.Reference(), func(b *simulator.EnvironmentBrowser) {
		b.QueryConfigOptionDescriptorResponse.Returnval = descriptors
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

	return sim, connectConfig, testInventory{
		cluster:        cluster.Name(),
		clusterHost0:   clusterHosts[0].Name(),
		clusterHost1:   clusterHosts[1].Name(),
		standaloneHost: standalone,
	}
}

func TestDatasource_Configure(t *testing.T) {
	connectConfig := common.ConnectConfig{
		VCenterServer: "vc01.example.com",
		Username:      "user",
		Password:      "pass",
	}

	tests := []struct {
		name       string
		config     Config
		wantErrors []string
	}{
		{
			name:   "cluster only",
			config: Config{ConnectConfig: connectConfig, Cluster: "w01-cl01"},
		},
		{
			name:   "host only",
			config: Config{ConnectConfig: connectConfig, Host: "esx-01"},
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
			config:     Config{Cluster: "w01-cl01"},
			wantErrors: []string{"'vcenter_server' is required", "'username' is required", "'password' is required"},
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
	_, connectConfig, inv := newTestSimulator(t)

	tests := []struct {
		name          string
		config        Config
		wantErr       string
		wantSupported []int
		wantDefault   int
		wantLatest    int
		wantVersion   int
	}{
		{
			name:          "cluster default version",
			config:        Config{Cluster: inv.cluster},
			wantSupported: []int{17, 18, 19, 20, 21},
			wantDefault:   20,
			wantLatest:    21,
			wantVersion:   20,
		},
		{
			name:          "cluster explicit valid version",
			config:        Config{Cluster: inv.cluster, Version: 19},
			wantSupported: []int{17, 18, 19, 20, 21},
			wantDefault:   20,
			wantLatest:    21,
			wantVersion:   19,
		},
		{
			name:    "cluster unsupported version",
			config:  Config{Cluster: inv.cluster, Version: 22},
			wantErr: "vmx-22 is not supported for creation on cluster " + inv.cluster + "; supported: 17, 18, 19, 20, 21",
		},
		{
			name:    "cluster version that is not create-supported",
			config:  Config{Cluster: inv.cluster, Version: 16},
			wantErr: "vmx-16 is not supported for creation on cluster " + inv.cluster,
		},
		{
			name:          "host target filters descriptors by host",
			config:        Config{Host: inv.clusterHost0},
			wantSupported: []int{17, 18, 19, 20},
			wantDefault:   20,
			wantLatest:    20,
			wantVersion:   20,
		},
		{
			name:    "host target rejects version only on another host",
			config:  Config{Host: inv.clusterHost0, Version: 21},
			wantErr: "vmx-21 is not supported for creation on host " + inv.clusterHost0 + "; supported: 17, 18, 19, 20",
		},
		{
			name:          "host target includes host-specific version",
			config:        Config{Host: inv.clusterHost1, Version: 21},
			wantSupported: []int{17, 18, 19, 20, 21},
			wantDefault:   20,
			wantLatest:    21,
			wantVersion:   21,
		},
		{
			name:    "cluster not found",
			config:  Config{Cluster: "does-not-exist"},
			wantErr: "error finding cluster does-not-exist",
		},
		{
			name:    "host not found",
			config:  Config{Host: "does-not-exist"},
			wantErr: "error finding host does-not-exist",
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

			if got := intList(t, result.GetAttr("create_supported_versions")); !slices.Equal(got, tc.wantSupported) {
				t.Errorf("create_supported_versions = %v, want %v", got, tc.wantSupported)
			}
			if got := intAttr(t, result, "default_version"); got != tc.wantDefault {
				t.Errorf("default_version = %d, want %d", got, tc.wantDefault)
			}
			if got := intAttr(t, result, "latest_version"); got != tc.wantLatest {
				t.Errorf("latest_version = %d, want %d", got, tc.wantLatest)
			}
			if got := intAttr(t, result, "vm_version"); got != tc.wantVersion {
				t.Errorf("vm_version = %d, want %d", got, tc.wantVersion)
			}
		})
	}
}

func TestDatasource_Execute_StandaloneHost(t *testing.T) {
	_, connectConfig, inv := newTestSimulator(t)

	ds := Datasource{config: Config{ConnectConfig: connectConfig, Host: inv.standaloneHost}}
	if err := ds.Configure(); err != nil {
		t.Fatalf("failed to configure datasource: %s", err)
	}
	result, err := ds.Execute()
	if err != nil {
		t.Fatalf("unexpected failure: %s", err)
	}

	supported := intList(t, result.GetAttr("create_supported_versions"))
	if len(supported) == 0 {
		t.Fatal("expected create-supported versions for the standalone host")
	}
	if !slices.IsSorted(supported) {
		t.Errorf("create_supported_versions is not sorted: %v", supported)
	}
	if got := intAttr(t, result, "latest_version"); got != supported[len(supported)-1] {
		t.Errorf("latest_version = %d, want %d", got, supported[len(supported)-1])
	}
	defaultVersion := intAttr(t, result, "default_version")
	if !slices.Contains(supported, defaultVersion) {
		t.Errorf("default_version %d is not in %v", defaultVersion, supported)
	}
	if got := intAttr(t, result, "vm_version"); got != defaultVersion {
		t.Errorf("vm_version = %d, want default %d", got, defaultVersion)
	}
}

func TestDatasource_OutputSpec(t *testing.T) {
	spec := (&Datasource{}).OutputSpec()
	for _, name := range []string{"create_supported_versions", "default_version", "latest_version", "vm_version"} {
		if _, ok := spec[name]; !ok {
			t.Errorf("output spec is missing %q", name)
		}
	}
}

func intAttr(t *testing.T, v cty.Value, name string) int {
	t.Helper()
	return bigToInt(t, v.GetAttr(name).AsBigFloat())
}

func intList(t *testing.T, v cty.Value) []int {
	t.Helper()
	var out []int
	for _, e := range v.AsValueSlice() {
		out = append(out, bigToInt(t, e.AsBigFloat()))
	}
	return out
}

func bigToInt(t *testing.T, f *big.Float) int {
	t.Helper()
	i, acc := f.Int64()
	if acc != big.Exact {
		t.Fatalf("value %s is not an integer", f)
	}
	return int(i)
}

// setHostRuntime changes the runtime state of a simulated host.
func setHostRuntime(t *testing.T, sim *vcsim.Simulator, name string, change func(*types.HostRuntimeInfo)) {
	t.Helper()
	hs, err := sim.Finder.HostSystem(sim.Ctx, name)
	if err != nil {
		t.Fatalf("error finding simulator host %s: %s", name, err)
	}
	simHost, ok := sim.Model.Map().Get(hs.Reference()).(*simulator.HostSystem)
	if !ok {
		t.Fatalf("error resolving simulator host %s", name)
	}
	change(&simHost.Runtime)
}

func TestDatasource_Execute_HostState(t *testing.T) {
	sim, connectConfig, inv := newTestSimulator(t)

	// vmx-21 is only on the second cluster host; once that host is in
	// maintenance mode the cluster no longer offers it.
	setHostRuntime(t, sim, inv.clusterHost1, func(r *types.HostRuntimeInfo) { r.InMaintenanceMode = true })

	execute := func(config Config) (cty.Value, error) {
		config.ConnectConfig = connectConfig
		ds := Datasource{config: config}
		if err := ds.Configure(); err != nil {
			t.Fatalf("failed to configure datasource: %s", err)
		}
		return ds.Execute()
	}

	result, err := execute(Config{Cluster: inv.cluster})
	if err != nil {
		t.Fatalf("unexpected failure: %s", err)
	}
	if got, want := intList(t, result.GetAttr("create_supported_versions")), []int{17, 18, 19, 20}; !slices.Equal(got, want) {
		t.Errorf("create_supported_versions = %v, want %v", got, want)
	}
	if got := intAttr(t, result, "latest_version"); got != 20 {
		t.Errorf("latest_version = %d, want 20", got)
	}

	_, err = execute(Config{Cluster: inv.cluster, Version: 21})
	if want := "vmx-21 is not supported for creation on cluster " + inv.cluster + "; supported: 17, 18, 19, 20"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("error = %v, want it to contain %q", err, want)
	}

	_, err = execute(Config{Host: inv.clusterHost1})
	if want := "host " + inv.clusterHost1 + " cannot run new virtual machines (in maintenance mode)"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("error = %v, want it to contain %q", err, want)
	}

	setHostRuntime(t, sim, inv.clusterHost0, func(r *types.HostRuntimeInfo) {
		r.ConnectionState = types.HostSystemConnectionStateDisconnected
	})
	_, err = execute(Config{Cluster: inv.cluster})
	for _, want := range []string{
		"cluster " + inv.cluster + " has no hosts that are connected, powered on and not in maintenance mode",
		inv.clusterHost0 + " (connection state disconnected)",
		inv.clusterHost1 + " (in maintenance mode)",
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want it to contain %q", err, want)
		}
	}
}
