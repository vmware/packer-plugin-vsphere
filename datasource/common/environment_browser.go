// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"

	"github.com/vmware/govmomi/find"
	"github.com/vmware/govmomi/object"
	"github.com/vmware/govmomi/property"
	"github.com/vmware/govmomi/vim25"
	"github.com/vmware/govmomi/vim25/mo"
	"github.com/vmware/govmomi/vim25/types"
)

const vmxKeyPrefix = "vmx-"

// ValidateComputeTarget checks that exactly one of cluster or host is set.
func ValidateComputeTarget(cluster, host string) error {
	switch {
	case cluster != "" && host != "":
		return errors.New("only one of 'cluster' or 'host' can be set")
	case cluster == "" && host == "":
		return errors.New("one of 'cluster' or 'host' is required")
	}
	return nil
}

// TargetHost is a host that can run new virtual machines: connected, powered
// on and not in maintenance mode.
type TargetHost struct {
	Ref  types.ManagedObjectReference
	Name string
}

// ComputeTarget is a cluster or host together with the environment browser
// that describes the virtual machine configurations it supports.
type ComputeTarget struct {
	// Kind is either "cluster" or "host".
	Kind string
	// Name is the inventory name or path as configured.
	Name string
	// Browser is the environment browser of the cluster or of the host's
	// parent compute resource.
	Browser *object.EnvironmentBrowser
	// Host is set when the target is a host. It is passed to configuration
	// option queries.
	Host *types.ManagedObjectReference
	// Hosts lists the hosts that can run new virtual machines: every eligible
	// host of a cluster, or the host itself. It is never empty for a resolved
	// target.
	Hosts []TargetHost
}

// String returns a description such as "cluster w01-cl01".
func (t *ComputeTarget) String() string {
	return t.Kind + " " + t.Name
}

// HostRefs returns the references of the target's eligible hosts.
func (t *ComputeTarget) HostRefs() []types.ManagedObjectReference {
	refs := make([]types.ManagedObjectReference, len(t.Hosts))
	for i, h := range t.Hosts {
		refs[i] = h.Ref
	}
	return refs
}

// hostStateProperties are the host properties used to decide eligibility.
var hostStateProperties = []string{
	"name",
	"runtime.connectionState",
	"runtime.powerState",
	"runtime.inMaintenanceMode",
}

// HostIneligibility returns why a host cannot run new virtual machines, or an
// empty string when it can. A host must be connected, powered on and not in
// maintenance mode.
func HostIneligibility(host mo.HostSystem) string {
	var reasons []string
	if host.Runtime.ConnectionState != types.HostSystemConnectionStateConnected {
		state := string(host.Runtime.ConnectionState)
		if state == "" {
			state = "unknown"
		}
		reasons = append(reasons, "connection state "+state)
	}
	if host.Runtime.PowerState != types.HostSystemPowerStatePoweredOn {
		state := string(host.Runtime.PowerState)
		if state == "" {
			state = "unknown"
		}
		reasons = append(reasons, "power state "+state)
	}
	if host.Runtime.InMaintenanceMode {
		reasons = append(reasons, "in maintenance mode")
	}
	return strings.Join(reasons, ", ")
}

// ResolveComputeTarget finds the cluster or host, its environment browser and
// its eligible hosts. Exactly one of cluster or host must be set. Only read
// operations are made.
//
// A cluster must have at least one eligible host; ineligible hosts are logged
// and ignored. A host must itself be eligible.
func ResolveComputeTarget(ctx context.Context, client *vim25.Client, finder *find.Finder, cluster, host string) (*ComputeTarget, error) {
	if err := ValidateComputeTarget(cluster, host); err != nil {
		return nil, err
	}
	pc := property.DefaultCollector(client)

	if cluster != "" {
		cc, err := finder.ClusterComputeResource(ctx, cluster)
		if err != nil {
			return nil, fmt.Errorf("error finding cluster %s: %w", cluster, err)
		}
		browser, err := cc.EnvironmentBrowser(ctx)
		if err != nil {
			return nil, fmt.Errorf("error retrieving environment browser for cluster %s: %w", cluster, err)
		}
		var clusterMo mo.ClusterComputeResource
		if err := pc.RetrieveOne(ctx, cc.Reference(), []string{"host"}, &clusterMo); err != nil {
			return nil, fmt.Errorf("error retrieving hosts of cluster %s: %w", cluster, err)
		}
		if len(clusterMo.Host) == 0 {
			return nil, fmt.Errorf("cluster %s has no hosts", cluster)
		}
		var hosts []mo.HostSystem
		if err := pc.Retrieve(ctx, clusterMo.Host, hostStateProperties, &hosts); err != nil {
			return nil, fmt.Errorf("error retrieving host states for cluster %s: %w", cluster, err)
		}
		slices.SortFunc(hosts, func(a, b mo.HostSystem) int { return strings.Compare(a.Name, b.Name) })

		target := &ComputeTarget{Kind: "cluster", Name: cluster, Browser: browser}
		var excluded []string
		for _, h := range hosts {
			if reason := HostIneligibility(h); reason != "" {
				excluded = append(excluded, fmt.Sprintf("%s (%s)", h.Name, reason))
				continue
			}
			target.Hosts = append(target.Hosts, TargetHost{Ref: h.Reference(), Name: h.Name})
		}
		if len(target.Hosts) == 0 {
			return nil, fmt.Errorf("cluster %s has no hosts that are connected, powered on and not in maintenance mode: %s",
				cluster, strings.Join(excluded, "; "))
		}
		if len(excluded) > 0 {
			log.Printf("[INFO] Ignoring hosts in cluster %s that cannot run new virtual machines: %s", cluster, strings.Join(excluded, "; "))
		}
		return target, nil
	}

	hs, err := finder.HostSystem(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("error finding host %s: %w", host, err)
	}
	var hostMo mo.HostSystem
	if err := pc.RetrieveOne(ctx, hs.Reference(), append([]string{"parent"}, hostStateProperties...), &hostMo); err != nil {
		return nil, fmt.Errorf("error retrieving host %s: %w", host, err)
	}
	if reason := HostIneligibility(hostMo); reason != "" {
		return nil, fmt.Errorf("host %s cannot run new virtual machines (%s); it must be connected, powered on and not in maintenance mode", host, reason)
	}
	if hostMo.Parent == nil {
		return nil, fmt.Errorf("host %s has no parent compute resource", host)
	}
	browser, err := object.NewComputeResource(client, *hostMo.Parent).EnvironmentBrowser(ctx)
	if err != nil {
		return nil, fmt.Errorf("error retrieving environment browser for host %s: %w", host, err)
	}
	ref := hs.Reference()
	return &ComputeTarget{
		Kind:    "host",
		Name:    host,
		Browser: browser,
		Host:    &ref,
		Hosts:   []TargetHost{{Ref: ref, Name: hostMo.Name}},
	}, nil
}

// HardwareVersions summarizes the virtual hardware versions reported by an
// environment browser.
type HardwareVersions struct {
	// CreateSupported lists the versions that can be used to create virtual
	// machines, in ascending order.
	CreateSupported []int
	// Default is the version of the default configuration option, or 0 when
	// none is marked as default.
	Default int
	// Latest is the highest create-supported version, or 0 when there is none.
	Latest int

	// hosts maps each create-supported version to the hosts its descriptor
	// names. A nil entry means the descriptor applies to every host.
	hosts map[int][]types.ManagedObjectReference
}

// Supports reports whether version can be used to create virtual machines.
func (h HardwareVersions) Supports(version int) bool {
	return slices.Contains(h.CreateSupported, version)
}

// HostsFor returns the hosts, from candidates, on which version can be used
// to create virtual machines.
func (h HardwareVersions) HostsFor(version int, candidates []TargetHost) []TargetHost {
	if !h.Supports(version) {
		return nil
	}
	names := h.hosts[version]
	if names == nil {
		return candidates
	}
	var out []TargetHost
	for _, c := range candidates {
		if slices.Contains(names, c.Ref) {
			out = append(out, c)
		}
	}
	return out
}

// QueryHardwareVersions returns the hardware versions supported by at least
// one of the target's eligible hosts.
func QueryHardwareVersions(ctx context.Context, target *ComputeTarget) (HardwareVersions, error) {
	descriptors, err := target.Browser.QueryConfigOptionDescriptor(ctx)
	if err != nil {
		return HardwareVersions{}, fmt.Errorf("error querying hardware versions for %s: %w", target, err)
	}
	versions := HardwareVersionsFromDescriptors(descriptors, target.HostRefs())
	if len(versions.CreateSupported) == 0 {
		return versions, fmt.Errorf("no hardware versions that support virtual machine creation were reported for %s", target)
	}
	return versions, nil
}

// HardwareVersionsFromDescriptors summarizes configuration option descriptors.
// When hosts is not empty, only descriptors whose host list is empty or
// includes at least one of the hosts are considered. Descriptors whose key is
// not of the form "vmx-NN" are ignored.
func HardwareVersionsFromDescriptors(descriptors []types.VirtualMachineConfigOptionDescriptor, hosts []types.ManagedObjectReference) HardwareVersions {
	out := HardwareVersions{hosts: map[int][]types.ManagedObjectReference{}}
	for _, d := range descriptors {
		if len(hosts) > 0 && len(d.Host) > 0 && !slices.ContainsFunc(d.Host, func(h types.ManagedObjectReference) bool {
			return slices.Contains(hosts, h)
		}) {
			continue
		}
		version, ok := ParseVMXKey(d.Key)
		if !ok {
			continue
		}
		if d.DefaultConfigOption && out.Default == 0 {
			out.Default = version
		}
		if !d.CreateSupported {
			continue
		}
		existing, seen := out.hosts[version]
		switch {
		case !seen:
			out.CreateSupported = append(out.CreateSupported, version)
			if len(d.Host) > 0 {
				out.hosts[version] = slices.Clone(d.Host)
			} else {
				out.hosts[version] = nil
			}
		case existing != nil && len(d.Host) > 0:
			out.hosts[version] = append(existing, d.Host...)
		default:
			// Either descriptor applies to every host.
			out.hosts[version] = nil
		}
	}
	slices.Sort(out.CreateSupported)
	if n := len(out.CreateSupported); n > 0 {
		out.Latest = out.CreateSupported[n-1]
	}
	return out
}

// ParseVMXKey parses a configuration option key such as "vmx-19" and returns
// the version number. It returns false when the key does not have that form.
func ParseVMXKey(key string) (int, bool) {
	digits, ok := strings.CutPrefix(key, vmxKeyPrefix)
	if !ok || digits == "" {
		return 0, false
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	version, err := strconv.Atoi(digits)
	if err != nil || version <= 0 {
		return 0, false
	}
	return version, true
}

// VMXKey returns the configuration option key for a hardware version, such as
// "vmx-19".
func VMXKey(version int) string {
	return vmxKeyPrefix + strconv.Itoa(version)
}

// FormatVersions formats versions as a comma-separated list, such as
// "17, 18, 19", or "none" when the list is empty.
func FormatVersions(versions []int) string {
	if len(versions) == 0 {
		return "none"
	}
	parts := make([]string, len(versions))
	for i, v := range versions {
		parts[i] = strconv.Itoa(v)
	}
	return strings.Join(parts, ", ")
}

// UnsupportedVersionError returns the error for a hardware version that
// cannot be used to create virtual machines on the target.
func UnsupportedVersionError(target *ComputeTarget, version int, versions HardwareVersions) error {
	return fmt.Errorf("%s is not supported for creation on %s; supported: %s",
		VMXKey(version), target, FormatVersions(versions.CreateSupported))
}
