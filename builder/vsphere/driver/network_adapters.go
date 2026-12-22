// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package driver

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/vmware/govmomi/object"
	"github.com/vmware/govmomi/vim25/types"
)

// EthernetCardTypeNames lists the accepted network card types.
var EthernetCardTypeNames = []string{"e1000", "e1000e", "pcnet32", "sriov", "vmxnet", "vmxnet2", "vmxnet3", "vmxnet3vrdma"}

// ValidateEthernetCardType returns an error when name is not a known network
// card type.
func ValidateEthernetCardType(name string) error {
	if _, err := (object.VirtualDeviceList{}).CreateEthernetCard(name, nil); err != nil {
		return fmt.Errorf("unknown network card type %q; valid types are %s", name, strings.Join(EthernetCardTypeNames, ", "))
	}
	return nil
}

// AdapterConfig configures one existing network adapter. Empty and nil fields
// keep the adapter's current value.
type AdapterConfig struct {
	Network     string
	NetworkCard string
	MacAddress  string
	Passthrough *bool
}

func (a AdapterConfig) isEmpty() bool {
	return a.Network == "" && a.NetworkCard == "" && a.MacAddress == "" && a.Passthrough == nil
}

// FirstAdapterNetwork returns the first network set in adapters, or an empty
// string.
func FirstAdapterNetwork(adapters []AdapterConfig) string {
	for _, a := range adapters {
		if a.Network != "" {
			return a.Network
		}
	}
	return ""
}

type backingResolver func(network string) (types.BaseVirtualDeviceBackingInfo, error)

// sortedEthernetCards returns the ethernet adapters in device key order, the
// order used by ip_wait_adapter_index.
func sortedEthernetCards(devices object.VirtualDeviceList) []types.BaseVirtualEthernetCard {
	var cards []types.BaseVirtualEthernetCard
	for _, d := range devices {
		if card, ok := d.(types.BaseVirtualEthernetCard); ok {
			cards = append(cards, card)
		}
	}
	sort.SliceStable(cards, func(i, j int) bool {
		return cards[i].GetVirtualEthernetCard().Key < cards[j].GetVirtualEthernetCard().Key
	})
	return cards
}

// AdapterCountError reports a mismatch between blocks and source adapters.
func AdapterCountError(blocks, adapters int) error {
	return fmt.Errorf("'network_adapters' has %d block(s), but the source has %d network adapter(s); define one block per source network adapter, in order", blocks, adapters)
}

// CountEthernetCardSpecs returns the number of ethernet adapters added by
// changes.
func CountEthernetCardSpecs(changes []types.BaseVirtualDeviceConfigSpec) int {
	n := 0
	for _, c := range changes {
		spec := c.GetVirtualDeviceConfigSpec()
		if spec.Operation != types.VirtualDeviceConfigSpecOperationAdd || spec.Device == nil {
			continue
		}
		if _, ok := spec.Device.(types.BaseVirtualEthernetCard); ok {
			n++
		}
	}
	return n
}

// adapterDeviceChanges edits the adapters in place, unless a type changes. Then
// every adapter is recreated in index order, because vSphere assigns new device
// keys in the order adapters are added.
func adapterDeviceChanges(devices object.VirtualDeviceList, adapters []AdapterConfig, resolve backingResolver) ([]types.BaseVirtualDeviceConfigSpec, error) {
	cards := sortedEthernetCards(devices)
	if len(adapters) != len(cards) {
		return nil, AdapterCountError(len(adapters), len(cards))
	}

	backings := make([]types.BaseVirtualDeviceBackingInfo, len(adapters))
	newTypes := make([]types.BaseVirtualEthernetCard, len(adapters))
	recreate := false
	for i, a := range adapters {
		if a.Network != "" {
			backing, err := resolve(a.Network)
			if err != nil {
				return nil, fmt.Errorf("network_adapters[%d]: %w", i, err)
			}
			backings[i] = backing
		}
		if a.NetworkCard != "" {
			device, err := (object.VirtualDeviceList{}).CreateEthernetCard(a.NetworkCard, nil)
			if err != nil {
				return nil, fmt.Errorf("network_adapters[%d]: %w", i, ValidateEthernetCardType(a.NetworkCard))
			}
			card := device.(types.BaseVirtualEthernetCard)
			if reflect.TypeOf(card) != reflect.TypeOf(cards[i]) {
				newTypes[i] = card
				recreate = true
			}
		}
	}

	if !recreate {
		var changes []types.BaseVirtualDeviceConfigSpec
		for i, a := range adapters {
			if a.isEmpty() {
				continue
			}
			device := copyDevice(cards[i].(types.BaseVirtualDevice)).(types.BaseVirtualEthernetCard)
			applyAdapterConfig(device.GetVirtualEthernetCard(), a, backings[i])
			changes = append(changes, &types.VirtualDeviceConfigSpec{
				Operation: types.VirtualDeviceConfigSpecOperationEdit,
				Device:    device.(types.BaseVirtualDevice),
			})
		}
		return changes, nil
	}

	changes := make([]types.BaseVirtualDeviceConfigSpec, 0, 2*len(cards))
	for _, card := range cards {
		changes = append(changes, &types.VirtualDeviceConfigSpec{
			Operation: types.VirtualDeviceConfigSpecOperationRemove,
			Device:    card.(types.BaseVirtualDevice),
		})
	}
	for i, a := range adapters {
		source := cards[i].GetVirtualEthernetCard()
		device := newTypes[i]
		if device == nil {
			device = copyDevice(cards[i].(types.BaseVirtualDevice)).(types.BaseVirtualEthernetCard)
			*device.GetVirtualEthernetCard() = types.VirtualEthernetCard{}
		}
		card := device.GetVirtualEthernetCard()
		card.Key = int32(-1 - i)
		card.ControllerKey = source.ControllerKey
		card.SlotInfo = source.SlotInfo
		card.Connectable = source.Connectable
		card.WakeOnLanEnabled = source.WakeOnLanEnabled
		card.UptCompatibilityEnabled = source.UptCompatibilityEnabled
		card.Backing = reusableBacking(source.Backing)
		if source.AddressType == string(types.VirtualEthernetCardMacTypeManual) {
			card.AddressType = source.AddressType
			card.MacAddress = source.MacAddress
		}
		applyAdapterConfig(card, a, backings[i])
		changes = append(changes, &types.VirtualDeviceConfigSpec{
			Operation: types.VirtualDeviceConfigSpecOperationAdd,
			Device:    device.(types.BaseVirtualDevice),
		})
	}
	return changes, nil
}

func applyAdapterConfig(card *types.VirtualEthernetCard, a AdapterConfig, backing types.BaseVirtualDeviceBackingInfo) {
	if backing != nil {
		card.Backing = backing
	}
	if a.MacAddress != "" {
		card.AddressType = string(types.VirtualEthernetCardMacTypeManual)
		card.MacAddress = a.MacAddress
	}
	if a.Passthrough != nil {
		card.UptCompatibilityEnabled = types.NewBool(*a.Passthrough)
	}
}

// reusableBacking drops the distributed port, which belongs to the removed
// adapter.
func reusableBacking(backing types.BaseVirtualDeviceBackingInfo) types.BaseVirtualDeviceBackingInfo {
	if dvs, ok := backing.(*types.VirtualEthernetCardDistributedVirtualPortBackingInfo); ok {
		return &types.VirtualEthernetCardDistributedVirtualPortBackingInfo{
			Port: types.DistributedVirtualSwitchPortConnection{
				SwitchUuid:   dvs.Port.SwitchUuid,
				PortgroupKey: dvs.Port.PortgroupKey,
			},
		}
	}
	return backing
}

func copyDevice(device types.BaseVirtualDevice) types.BaseVirtualDevice {
	v := reflect.ValueOf(device).Elem()
	c := reflect.New(v.Type())
	c.Elem().Set(v)
	return c.Interface().(types.BaseVirtualDevice)
}

func (d *VCenterDriver) networkBackingResolver(ctx context.Context, host string) backingResolver {
	return func(name string) (types.BaseVirtualDeviceBackingInfo, error) {
		network, err := findNetwork(name, host, d)
		if err != nil {
			return nil, fmt.Errorf("error finding network %q: %w", name, err)
		}
		backing, err := network.EthernetCardBackingInfo(ctx)
		if err != nil {
			return nil, fmt.Errorf("error finding ethernet card backing info for network %q: %w", name, err)
		}
		return backing, nil
	}
}

func (vm *VirtualMachineDriver) configureNetworkAdapters(ctx context.Context, adapters []AdapterConfig, host string) error {
	if len(adapters) == 0 {
		return nil
	}
	devices, err := vm.Devices()
	if err != nil {
		return fmt.Errorf("error finding virtual machine devices: %w", err)
	}
	changes, err := adapterDeviceChanges(devices, adapters, vm.driver.networkBackingResolver(ctx, host))
	if err != nil {
		return err
	}
	if len(changes) == 0 {
		return nil
	}
	return vm.Reconfigure(types.VirtualMachineConfigSpec{DeviceChange: changes})
}
