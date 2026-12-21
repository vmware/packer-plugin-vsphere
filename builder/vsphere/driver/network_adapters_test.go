// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package driver

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/vmware/govmomi/object"
	"github.com/vmware/govmomi/vim25/types"
)

func networkBacking(name string) *types.VirtualEthernetCardNetworkBackingInfo {
	return &types.VirtualEthernetCardNetworkBackingInfo{
		VirtualDeviceDeviceBackingInfo: types.VirtualDeviceDeviceBackingInfo{DeviceName: name},
	}
}

func backingName(card *types.VirtualEthernetCard) string {
	switch b := card.Backing.(type) {
	case *types.VirtualEthernetCardNetworkBackingInfo:
		return b.DeviceName
	case *types.VirtualEthernetCardDistributedVirtualPortBackingInfo:
		return "dvs:" + b.Port.PortgroupKey
	}
	return ""
}

func testResolver(name string) (types.BaseVirtualDeviceBackingInfo, error) {
	if name == "missing" {
		return nil, errors.New("network 'missing' not found")
	}
	return networkBacking(name), nil
}

// testAdapters returns three adapters whose device keys sort differently from
// their unit numbers and their order in the list.
func testAdapters() object.VirtualDeviceList {
	unit := func(n int32) *int32 { return &n }
	e1000 := &types.VirtualE1000{VirtualEthernetCard: types.VirtualEthernetCard{
		VirtualDevice: types.VirtualDevice{
			Key: 4002, ControllerKey: 100, UnitNumber: unit(7),
			Backing:  networkBacking("net-c"),
			SlotInfo: &types.VirtualDevicePciBusSlotInfo{PciSlotNumber: 224},
		},
		AddressType: string(types.VirtualEthernetCardMacTypeGenerated),
		MacAddress:  "00:50:56:00:00:03",
	}}
	vmxnet3a := &types.VirtualVmxnet3{}
	vmxnet3a.Key = 4000
	vmxnet3a.ControllerKey = 100
	vmxnet3a.UnitNumber = unit(9)
	vmxnet3a.Backing = networkBacking("net-a")
	vmxnet3a.AddressType = string(types.VirtualEthernetCardMacTypeManual)
	vmxnet3a.MacAddress = "00:50:56:00:00:01"
	vmxnet3a.UptCompatibilityEnabled = types.NewBool(true)

	dvs := &types.VirtualVmxnet3{}
	dvs.Key = 4001
	dvs.ControllerKey = 100
	dvs.UnitNumber = unit(8)
	dvs.Backing = &types.VirtualEthernetCardDistributedVirtualPortBackingInfo{
		Port: types.DistributedVirtualSwitchPortConnection{SwitchUuid: "uuid", PortgroupKey: "dvpg-1", PortKey: "42", ConnectionCookie: 7},
	}
	dvs.AddressType = string(types.VirtualEthernetCardMacTypeAssigned)
	dvs.MacAddress = "00:50:56:00:00:02"

	disk := &types.VirtualDisk{VirtualDevice: types.VirtualDevice{Key: 2000}}
	return object.VirtualDeviceList{e1000, disk, dvs, vmxnet3a}
}

func editedCards(t *testing.T, changes []types.BaseVirtualDeviceConfigSpec) map[int32]*types.VirtualEthernetCard {
	t.Helper()
	out := map[int32]*types.VirtualEthernetCard{}
	for _, c := range changes {
		spec := c.GetVirtualDeviceConfigSpec()
		if spec.Operation != types.VirtualDeviceConfigSpecOperationEdit {
			t.Fatalf("unexpected operation %s", spec.Operation)
		}
		card := spec.Device.(types.BaseVirtualEthernetCard).GetVirtualEthernetCard()
		out[card.Key] = card
	}
	return out
}

func TestAdapterDeviceChanges_DeviceKeyOrder(t *testing.T) {
	devices := testAdapters()
	changes, err := adapterDeviceChanges(devices, []AdapterConfig{
		{Network: "red"},
		{Network: "green"},
		{Network: "blue"},
	}, testResolver)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	cards := editedCards(t, changes)
	want := map[int32]string{4000: "red", 4001: "green", 4002: "blue"}
	for key, network := range want {
		if got := backingName(cards[key]); got != network {
			t.Errorf("adapter key %d: network %q, want %q", key, got, network)
		}
	}
}

func TestAdapterDeviceChanges_CountMismatch(t *testing.T) {
	for _, n := range []int{2, 4} {
		_, err := adapterDeviceChanges(testAdapters(), make([]AdapterConfig, n), testResolver)
		if err == nil || !strings.Contains(err.Error(), "the source has 3 network adapter(s)") {
			t.Errorf("%d blocks: unexpected error %v", n, err)
		}
	}
}

func TestAdapterDeviceChanges_OmittedFieldsKeepSource(t *testing.T) {
	devices := testAdapters()
	changes, err := adapterDeviceChanges(devices, []AdapterConfig{
		{},
		{MacAddress: "00:50:56:ab:cd:ef"},
		{Passthrough: types.NewBool(false)},
	}, testResolver)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if len(changes) != 2 {
		t.Fatalf("expected 2 edits for 2 non-empty blocks, got %d", len(changes))
	}
	cards := editedCards(t, changes)

	if _, ok := cards[4000]; ok {
		t.Error("empty block produced an edit")
	}

	mac := cards[4001]
	if mac.AddressType != string(types.VirtualEthernetCardMacTypeManual) || mac.MacAddress != "00:50:56:ab:cd:ef" {
		t.Errorf("mac block: address %s/%s", mac.AddressType, mac.MacAddress)
	}
	if got := backingName(mac); got != "dvs:dvpg-1" {
		t.Errorf("mac block changed the network to %q", got)
	}
	if mac.UptCompatibilityEnabled != nil {
		t.Error("mac block changed passthrough")
	}

	pt := cards[4002]
	if pt.UptCompatibilityEnabled == nil || *pt.UptCompatibilityEnabled {
		t.Errorf("passthrough block: UptCompatibilityEnabled = %v, want false", pt.UptCompatibilityEnabled)
	}
	if got := backingName(pt); got != "net-c" || pt.MacAddress != "00:50:56:00:00:03" {
		t.Errorf("passthrough block changed network or address: %q %s", got, pt.MacAddress)
	}

	src := sortedEthernetCards(devices)
	if src[1].GetVirtualEthernetCard().MacAddress != "00:50:56:00:00:02" {
		t.Error("source adapter was modified")
	}
	if src[2].GetVirtualEthernetCard().UptCompatibilityEnabled != nil {
		t.Error("source adapter passthrough was modified")
	}
}

func TestAdapterDeviceChanges_SameTypeIsEdit(t *testing.T) {
	changes, err := adapterDeviceChanges(testAdapters(), []AdapterConfig{
		{NetworkCard: "vmxnet3"},
		{NetworkCard: "vmxnet3"},
		{NetworkCard: "e1000"},
	}, testResolver)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	for _, c := range changes {
		if op := c.GetVirtualDeviceConfigSpec().Operation; op != types.VirtualDeviceConfigSpecOperationEdit {
			t.Errorf("unchanged types should be edited in place, got %s", op)
		}
	}
}

func TestAdapterDeviceChanges_TypeChangeRecreatesInOrder(t *testing.T) {
	devices := testAdapters()
	changes, err := adapterDeviceChanges(devices, []AdapterConfig{
		{},
		{Network: "green"},
		{NetworkCard: "vmxnet3"},
	}, testResolver)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if len(changes) != 6 {
		t.Fatalf("expected 3 removes and 3 adds, got %d changes", len(changes))
	}

	var removed []int32
	var added []types.BaseVirtualEthernetCard
	for _, c := range changes {
		spec := c.GetVirtualDeviceConfigSpec()
		card := spec.Device.(types.BaseVirtualEthernetCard)
		switch spec.Operation {
		case types.VirtualDeviceConfigSpecOperationRemove:
			if len(added) > 0 {
				t.Fatal("removes must come before adds")
			}
			removed = append(removed, card.GetVirtualEthernetCard().Key)
		case types.VirtualDeviceConfigSpecOperationAdd:
			added = append(added, card)
		}
	}
	if !reflect.DeepEqual(removed, []int32{4000, 4001, 4002}) {
		t.Errorf("removed keys %v", removed)
	}

	wantTypes := []string{"*types.VirtualVmxnet3", "*types.VirtualVmxnet3", "*types.VirtualVmxnet3"}
	wantNetworks := []string{"net-a", "green", "net-c"}
	wantSlots := []int32{0, 0, 224}
	for i, card := range added {
		c := card.GetVirtualEthernetCard()
		if got := reflect.TypeOf(card).String(); got != wantTypes[i] {
			t.Errorf("adapter %d: type %s, want %s", i, got, wantTypes[i])
		}
		if got := backingName(c); got != wantNetworks[i] {
			t.Errorf("adapter %d: network %q, want %q", i, got, wantNetworks[i])
		}
		if c.Key != int32(-1-i) {
			t.Errorf("adapter %d: key %d, want %d", i, c.Key, -1-i)
		}
		if c.ControllerKey != 100 {
			t.Errorf("adapter %d: controller key %d, want 100", i, c.ControllerKey)
		}
		var slot int32
		if s, ok := c.SlotInfo.(*types.VirtualDevicePciBusSlotInfo); ok {
			slot = s.PciSlotNumber
		}
		if slot != wantSlots[i] {
			t.Errorf("adapter %d: PCI slot %d, want %d", i, slot, wantSlots[i])
		}
	}

	a0 := added[0].GetVirtualEthernetCard()
	if a0.AddressType != string(types.VirtualEthernetCardMacTypeManual) || a0.MacAddress != "00:50:56:00:00:01" {
		t.Errorf("adapter 0: address %s/%s, want manual 00:50:56:00:00:01", a0.AddressType, a0.MacAddress)
	}
	if a0.UptCompatibilityEnabled == nil || !*a0.UptCompatibilityEnabled {
		t.Error("adapter 0: passthrough not kept")
	}
	for i := 1; i < 3; i++ {
		if c := added[i].GetVirtualEthernetCard(); c.MacAddress != "" || c.AddressType != "" {
			t.Errorf("adapter %d: address %s/%s, want a new address", i, c.AddressType, c.MacAddress)
		}
	}

	dvs := added[1].GetVirtualEthernetCard()
	if dvs.Backing.(*types.VirtualEthernetCardNetworkBackingInfo).DeviceName != "green" {
		t.Error("adapter 1: block network not applied")
	}

	src := sortedEthernetCards(devices)
	if src[0].GetVirtualEthernetCard().Key != 4000 || src[2].GetVirtualEthernetCard().MacAddress != "00:50:56:00:00:03" {
		t.Error("source adapters were modified")
	}
}

func TestAdapterDeviceChanges_TypeChangeKeepsDistributedPortGroup(t *testing.T) {
	changes, err := adapterDeviceChanges(testAdapters(), []AdapterConfig{
		{NetworkCard: "e1000e"}, {}, {},
	}, testResolver)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	var adds []*types.VirtualEthernetCard
	for _, c := range changes {
		spec := c.GetVirtualDeviceConfigSpec()
		if spec.Operation == types.VirtualDeviceConfigSpecOperationAdd {
			adds = append(adds, spec.Device.(types.BaseVirtualEthernetCard).GetVirtualEthernetCard())
		}
	}
	backing, ok := adds[1].Backing.(*types.VirtualEthernetCardDistributedVirtualPortBackingInfo)
	if !ok {
		t.Fatalf("adapter 1: backing %T, want a distributed port backing", adds[1].Backing)
	}
	if backing.Port.SwitchUuid != "uuid" || backing.Port.PortgroupKey != "dvpg-1" || backing.Port.PortKey != "" || backing.Port.ConnectionCookie != 0 {
		t.Errorf("adapter 1: port %+v, want the switch and port group without the port", backing.Port)
	}
}

func TestAdapterDeviceChanges_Errors(t *testing.T) {
	if _, err := adapterDeviceChanges(testAdapters(), []AdapterConfig{{}, {Network: "missing"}, {}}, testResolver); err == nil ||
		!strings.Contains(err.Error(), "network_adapters[1]: network 'missing' not found") {
		t.Errorf("unexpected error for a missing network: %v", err)
	}
	if _, err := adapterDeviceChanges(testAdapters(), []AdapterConfig{{}, {}, {NetworkCard: "bogus"}}, testResolver); err == nil ||
		!strings.Contains(err.Error(), `network_adapters[2]: unknown network card type "bogus"`) {
		t.Errorf("unexpected error for an unknown type: %v", err)
	}
}

func TestValidateEthernetCardType(t *testing.T) {
	for _, name := range EthernetCardTypeNames {
		if err := ValidateEthernetCardType(name); err != nil {
			t.Errorf("%s: unexpected error %s", name, err)
		}
	}
	if err := ValidateEthernetCardType("VMXNET3"); err == nil {
		t.Error("expected an error for an unknown type")
	}
}

func TestFirstAdapterNetwork(t *testing.T) {
	if got := FirstAdapterNetwork([]AdapterConfig{{}, {Network: "a"}, {Network: "b"}}); got != "a" {
		t.Errorf("got %q, want a", got)
	}
	if got := FirstAdapterNetwork([]AdapterConfig{{}, {}}); got != "" {
		t.Errorf("got %q, want empty", got)
	}
}

func TestCountEthernetCardSpecs(t *testing.T) {
	changes := []types.BaseVirtualDeviceConfigSpec{
		&types.VirtualDeviceConfigSpec{Operation: types.VirtualDeviceConfigSpecOperationAdd, Device: &types.VirtualVmxnet3{}},
		&types.VirtualDeviceConfigSpec{Operation: types.VirtualDeviceConfigSpecOperationAdd, Device: &types.VirtualE1000{}},
		&types.VirtualDeviceConfigSpec{Operation: types.VirtualDeviceConfigSpecOperationAdd, Device: &types.VirtualDisk{}},
		&types.VirtualDeviceConfigSpec{Operation: types.VirtualDeviceConfigSpecOperationEdit, Device: &types.VirtualVmxnet3{}},
	}
	if got := CountEthernetCardSpecs(changes); got != 2 {
		t.Errorf("got %d, want 2", got)
	}
}

func addSourceAdapters(t *testing.T, vm VirtualMachine, network string) {
	t.Helper()
	d := vm.(*VirtualMachineDriver)
	backing, err := d.driver.networkBackingResolver(context.Background(), "")(network)
	if err != nil {
		t.Fatalf("resolving %s: %s", network, err)
	}
	var changes []types.BaseVirtualDeviceConfigSpec
	for i, kind := range []string{"e1000", "vmxnet3"} {
		device, err := (object.VirtualDeviceList{}).CreateEthernetCard(kind, backing)
		if err != nil {
			t.Fatal(err)
		}
		device.GetVirtualDevice().Key = int32(-10 - i)
		changes = append(changes, &types.VirtualDeviceConfigSpec{Operation: types.VirtualDeviceConfigSpecOperationAdd, Device: device})
	}
	if err := vm.Reconfigure(types.VirtualMachineConfigSpec{DeviceChange: changes}); err != nil {
		t.Fatalf("adding source adapters: %s", err)
	}
}

func adaptersOf(t *testing.T, vm VirtualMachine) []types.BaseVirtualEthernetCard {
	t.Helper()
	devices, err := vm.Devices()
	if err != nil {
		t.Fatal(err)
	}
	return sortedEthernetCards(devices)
}

func TestVirtualMachineDriver_CloneWithNetworkAdapters(t *testing.T) {
	sim := mustVPXSimulator(t)
	_, datastore := mustPreCreatedDatastore(t, sim)
	vm, _ := mustPreCreatedVM(t, sim)
	addSourceAdapters(t, vm, "VM Network")

	source := adaptersOf(t, vm)
	if len(source) != 3 {
		t.Fatalf("expected 3 source adapters, got %d", len(source))
	}
	sourceTypes := make([]string, len(source))
	sourceBackings := make([]string, len(source))
	for i, c := range source {
		sourceTypes[i] = reflect.TypeOf(c).String()
		sourceBackings[i] = backingName(c.GetVirtualEthernetCard())
	}

	clone := func(t *testing.T, name string, adapters []AdapterConfig) (VirtualMachine, error) {
		t.Helper()
		return vm.Clone(context.Background(), &CloneConfig{
			Name:            name,
			Host:            "DC0_H0",
			Datastore:       datastore.Name,
			NetworkAdapters: adapters,
		})
	}

	t.Run("three networks", func(t *testing.T) {
		cloned, err := clone(t, "three-networks", []AdapterConfig{
			{Network: "DC0_DVPG0"},
			{Network: "VM Network"},
			{Network: "DC0_DVPG0"},
		})
		if err != nil {
			t.Fatalf("unexpected error: %s", err)
		}
		got := adaptersOf(t, cloned)
		if len(got) != 3 {
			t.Fatalf("expected 3 adapters, got %d", len(got))
		}
		for _, i := range []int{0, 2} {
			if _, ok := got[i].GetVirtualEthernetCard().Backing.(*types.VirtualEthernetCardDistributedVirtualPortBackingInfo); !ok {
				t.Errorf("adapter %d: backing %T, want a distributed port group", i, got[i].GetVirtualEthernetCard().Backing)
			}
		}
		if name := backingName(got[1].GetVirtualEthernetCard()); name != "VM Network" {
			t.Errorf("adapter 1: network %q, want VM Network", name)
		}
		for i, c := range adaptersOf(t, vm) {
			if backingName(c.GetVirtualEthernetCard()) != sourceBackings[i] {
				t.Errorf("source adapter %d changed", i)
			}
		}
	})

	t.Run("mac address only on the second adapter", func(t *testing.T) {
		cloned, err := clone(t, "mac-only", []AdapterConfig{{}, {MacAddress: "00:50:56:ab:cd:ef"}, {}})
		if err != nil {
			t.Fatalf("unexpected error: %s", err)
		}
		got := adaptersOf(t, cloned)
		c := got[1].GetVirtualEthernetCard()
		if c.AddressType != string(types.VirtualEthernetCardMacTypeManual) || c.MacAddress != "00:50:56:ab:cd:ef" {
			t.Errorf("adapter 1: address %s/%s", c.AddressType, c.MacAddress)
		}
		if reflect.TypeOf(got[1]).String() != sourceTypes[1] || backingName(c) != sourceBackings[1] {
			t.Errorf("adapter 1: type or network changed")
		}
		adapters := networkAdaptersFromDevices(mustDevices(t, cloned))
		if adapters[1].MAC != "00:50:56:ab:cd:ef" {
			t.Errorf("ip_wait_adapter_index 1 has MAC %s", adapters[1].MAC)
		}
	})

	t.Run("passthrough set and omitted", func(t *testing.T) {
		cloned, err := clone(t, "passthrough", []AdapterConfig{{Passthrough: types.NewBool(false)}, {}, {Passthrough: types.NewBool(true)}})
		if err != nil {
			t.Fatalf("unexpected error: %s", err)
		}
		got := adaptersOf(t, cloned)
		if p := got[0].GetVirtualEthernetCard().UptCompatibilityEnabled; p == nil || *p {
			t.Errorf("adapter 0: passthrough %v, want false", p)
		}
		if p := got[2].GetVirtualEthernetCard().UptCompatibilityEnabled; p == nil || !*p {
			t.Errorf("adapter 2: passthrough %v, want true", p)
		}
		src := source[1].GetVirtualEthernetCard().UptCompatibilityEnabled
		if p := got[1].GetVirtualEthernetCard().UptCompatibilityEnabled; !reflect.DeepEqual(p, src) {
			t.Errorf("adapter 1: passthrough %v, want the source value %v", p, src)
		}
	})

	t.Run("network card change keeps index order", func(t *testing.T) {
		cloned, err := clone(t, "type-change", []AdapterConfig{{}, {NetworkCard: "vmxnet3", MacAddress: "00:50:56:00:00:11"}, {MacAddress: "00:50:56:00:00:12"}})
		if err != nil {
			t.Fatalf("unexpected error: %s", err)
		}
		got := adaptersOf(t, cloned)
		if len(got) != 3 {
			t.Fatalf("expected 3 adapters, got %d", len(got))
		}
		if reflect.TypeOf(got[0]).String() != sourceTypes[0] {
			t.Errorf("adapter 0: type %T, want %s", got[0], sourceTypes[0])
		}
		if _, ok := got[1].(*types.VirtualVmxnet3); !ok {
			t.Errorf("adapter 1: type %T, want vmxnet3", got[1])
		}
		if got[1].GetVirtualEthernetCard().MacAddress != "00:50:56:00:00:11" || got[2].GetVirtualEthernetCard().MacAddress != "00:50:56:00:00:12" {
			t.Errorf("adapters are not in index order: %s, %s", got[1].GetVirtualEthernetCard().MacAddress, got[2].GetVirtualEthernetCard().MacAddress)
		}
	})

	t.Run("linked clone", func(t *testing.T) {
		if err := vm.CreateSnapshot("network-adapters"); err != nil {
			t.Fatalf("creating snapshot: %s", err)
		}
		cloned, err := vm.Clone(context.Background(), &CloneConfig{
			Name:            "linked",
			Host:            "DC0_H0",
			Datastore:       datastore.Name,
			LinkedClone:     true,
			NetworkAdapters: []AdapterConfig{{}, {Network: "DC0_DVPG0"}, {MacAddress: "00:50:56:00:00:21"}},
		})
		if err != nil {
			t.Fatalf("unexpected error: %s", err)
		}
		got := adaptersOf(t, cloned)
		if _, ok := got[1].GetVirtualEthernetCard().Backing.(*types.VirtualEthernetCardDistributedVirtualPortBackingInfo); !ok {
			t.Errorf("adapter 1: backing %T, want a distributed port group", got[1].GetVirtualEthernetCard().Backing)
		}
		if got[2].GetVirtualEthernetCard().MacAddress != "00:50:56:00:00:21" {
			t.Errorf("adapter 2: MAC %s", got[2].GetVirtualEthernetCard().MacAddress)
		}
		for i, c := range adaptersOf(t, vm) {
			if backingName(c.GetVirtualEthernetCard()) != sourceBackings[i] {
				t.Errorf("source adapter %d changed", i)
			}
		}
	})

	t.Run("count mismatch fails before the clone", func(t *testing.T) {
		_, err := clone(t, "mismatch", []AdapterConfig{{}, {}})
		if err == nil || !strings.Contains(err.Error(), "'network_adapters' has 2 block(s), but the source has 3 network adapter(s)") {
			t.Fatalf("unexpected error: %v", err)
		}
		if _, err := newSimulatorDriver(sim).FindVM("mismatch"); err == nil {
			t.Error("a virtual machine was created despite the count mismatch")
		}
	})
}

func mustDevices(t *testing.T, vm VirtualMachine) object.VirtualDeviceList {
	t.Helper()
	devices, err := vm.Devices()
	if err != nil {
		t.Fatal(err)
	}
	return devices
}

func TestCreateOvfImportParams_NetworkAdapters(t *testing.T) {
	sim := mustVPXSimulator(t)
	d := newSimulatorDriver(sim)
	parse := &types.OvfParseDescriptorResult{Network: []types.OvfNetworkInfo{{Name: "Shared"}, {Name: "Other"}}}

	params, err := d.createOvfImportParams(&OvfDeployConfig{
		Name:            "vm",
		NetworkAdapters: []AdapterConfig{{}, {Network: "VM Network"}, {Network: "DC0_DVPG0"}},
	}, parse)
	if err != nil {
		t.Fatalf("unexpected error: %s", err)
	}
	if len(params.NetworkMapping) != 2 {
		t.Fatalf("expected 2 mappings, got %d", len(params.NetworkMapping))
	}
	vmNetwork, err := d.FindNetwork("VM Network")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range params.NetworkMapping {
		if m.Network != vmNetwork.network.Reference() {
			t.Errorf("OVF network %s mapped to %s, want the first block network", m.Name, m.Network)
		}
	}

	_, err = d.createOvfImportParams(&OvfDeployConfig{
		Name:            "vm",
		NetworkAdapters: []AdapterConfig{{}, {MacAddress: "00:50:56:00:00:01"}},
	}, parse)
	if err == nil || !strings.Contains(err.Error(), "OVF requires network mapping for Shared, Other; set 'network' on at least one 'network_adapters' block") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestApplyPostDeployNetworkAdapters(t *testing.T) {
	sim := mustVPXSimulator(t)
	vm, _ := mustPreCreatedVM(t, sim)
	addSourceAdapters(t, vm, "VM Network")
	d := vm.(*VirtualMachineDriver).driver
	ctx := context.Background()

	t.Run("count mismatch", func(t *testing.T) {
		err := d.applyOvfPostImportConfig(ctx, vm, &OvfDeployConfig{NetworkAdapters: []AdapterConfig{{Network: "VM Network"}}})
		if err == nil || !strings.Contains(err.Error(), "'network_adapters' has 1 block(s), but the source has 3 network adapter(s)") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("ovf_source adapters sharing a network get their own networks", func(t *testing.T) {
		before := adaptersOf(t, vm)
		err := d.applyOvfPostImportConfig(ctx, vm, &OvfDeployConfig{
			NetworkAdapters: []AdapterConfig{{}, {Network: "DC0_DVPG0"}, {}},
		})
		if err != nil {
			t.Fatalf("unexpected error: %s", err)
		}
		got := adaptersOf(t, vm)
		for _, i := range []int{0, 2} {
			if !reflect.DeepEqual(got[i].GetVirtualEthernetCard().Backing, before[i].GetVirtualEthernetCard().Backing) {
				t.Errorf("adapter %d: an adapter without a network should keep its network", i)
			}
		}
		if _, ok := got[1].GetVirtualEthernetCard().Backing.(*types.VirtualEthernetCardDistributedVirtualPortBackingInfo); !ok {
			t.Errorf("adapter 1: backing %T, want a distributed port group", got[1].GetVirtualEthernetCard().Backing)
		}
	})

	t.Run("content library OVF template", func(t *testing.T) {
		err := d.applyContentLibraryOvfPostDeploy(ctx, vm, &ContentLibraryDeployConfig{
			NetworkAdapters: []AdapterConfig{{MacAddress: "00:50:56:00:00:31"}, {}, {Network: "DC0_DVPG0"}},
		})
		if err != nil {
			t.Fatalf("unexpected error: %s", err)
		}
		got := adaptersOf(t, vm)
		if got[0].GetVirtualEthernetCard().MacAddress != "00:50:56:00:00:31" {
			t.Errorf("adapter 0: MAC %s", got[0].GetVirtualEthernetCard().MacAddress)
		}
		if _, ok := got[2].GetVirtualEthernetCard().Backing.(*types.VirtualEthernetCardDistributedVirtualPortBackingInfo); !ok {
			t.Errorf("adapter 2: backing %T, want a distributed port group", got[2].GetVirtualEthernetCard().Backing)
		}
	})

	t.Run("content library VM template", func(t *testing.T) {
		err := d.applyVmtxLibraryItemPostDeploy(ctx, vm.(*VirtualMachineDriver), &ContentLibraryDeployConfig{
			NetworkAdapters: []AdapterConfig{{Network: "VM Network"}, {NetworkCard: "vmxnet3"}, {}},
		})
		if err != nil {
			t.Fatalf("unexpected error: %s", err)
		}
		got := adaptersOf(t, vm)
		if len(got) != 3 {
			t.Fatalf("expected 3 adapters, got %d", len(got))
		}
		if _, ok := got[1].(*types.VirtualVmxnet3); !ok {
			t.Errorf("adapter 1: type %T, want vmxnet3", got[1])
		}
		if got[0].GetVirtualEthernetCard().MacAddress != "00:50:56:00:00:31" {
			t.Errorf("adapter 0: manual MAC not kept across recreation: %s", got[0].GetVirtualEthernetCard().MacAddress)
		}
	})
}
