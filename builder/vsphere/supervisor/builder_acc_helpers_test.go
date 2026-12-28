// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package supervisor

import (
	"strings"
	"testing"

	imgregv1 "github.com/vmware-tanzu/image-registry-operator-api/api/v1alpha1"
	vmopv1 "github.com/vmware-tanzu/vm-operator/api/v1alpha3"
	vmopv1common "github.com/vmware-tanzu/vm-operator/api/v1alpha3/common"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

func TestUniqueAccName(t *testing.T) {
	name := uniqueAccName("acc-pub-")
	if !strings.HasPrefix(name, "acc-pub-") {
		t.Fatalf("uniqueAccName prefix: got %q", name)
	}
	if name == "acc-pub-00000000" {
		t.Fatalf("uniqueAccName used the constant fallback: %q", name)
	}
	if len(name) != len("acc-pub-")+8 {
		t.Fatalf("uniqueAccName length: got %q", name)
	}
}

func TestVmiMatchesLibraryImage(t *testing.T) {
	item := &imgregv1.ContentLibraryItem{
		ObjectMeta: metav1.ObjectMeta{Name: "clitem-abc"},
		Spec:       imgregv1.ContentLibraryItemSpec{UUID: types.UID("uuid-1")},
	}

	t.Run("matches item uuid", func(t *testing.T) {
		vmi := vmopv1.VirtualMachineImage{
			ObjectMeta: metav1.ObjectMeta{Name: "vmi-other"},
			Status:     vmopv1.VirtualMachineImageStatus{ProviderItemID: "uuid-1"},
		}
		if !vmiMatchesLibraryImage(vmi, "lib-a", "acc-pub-11111111", item) {
			t.Fatal("expected UUID match")
		}
	})

	t.Run("matches converted item name", func(t *testing.T) {
		vmi := vmopv1.VirtualMachineImage{
			ObjectMeta: metav1.ObjectMeta{Name: "vmi-abc"},
		}
		if !vmiMatchesLibraryImage(vmi, "lib-a", "acc-pub-11111111", item) {
			t.Fatal("expected clitem-to-vmi name match")
		}
	})

	t.Run("matches providerRef library", func(t *testing.T) {
		vmi := vmopv1.VirtualMachineImage{
			ObjectMeta: metav1.ObjectMeta{Name: "vmi-xyz"},
			Spec: vmopv1.VirtualMachineImageSpec{
				ProviderRef: &vmopv1common.LocalObjectRef{Name: "lib-a"},
			},
			Status: vmopv1.VirtualMachineImageStatus{Name: "acc-pub-11111111"},
		}
		if !vmiMatchesLibraryImage(vmi, "lib-a", "acc-pub-11111111", nil) {
			t.Fatal("expected providerRef library match")
		}
		if vmiMatchesLibraryImage(vmi, "lib-b", "acc-pub-11111111", nil) {
			t.Fatal("did not expect a different library to match")
		}
	})

	t.Run("matches unique ACC name when providerRef is empty", func(t *testing.T) {
		vmi := vmopv1.VirtualMachineImage{
			ObjectMeta: metav1.ObjectMeta{Name: "vmi-xyz"},
			Status:     vmopv1.VirtualMachineImageStatus{Name: "acc-imp-22222222"},
		}
		if !vmiMatchesLibraryImage(vmi, "lib-a", "acc-imp-22222222", nil) {
			t.Fatal("expected unique ACC display name match")
		}
	})

	t.Run("rejects unrelated display name", func(t *testing.T) {
		vmi := vmopv1.VirtualMachineImage{
			ObjectMeta: metav1.ObjectMeta{Name: "vmi-xyz"},
			Status:     vmopv1.VirtualMachineImageStatus{Name: "ubuntu-ovf"},
		}
		if vmiMatchesLibraryImage(vmi, "lib-a", "acc-pub-11111111", nil) {
			t.Fatal("did not expect unrelated image to match")
		}
	})
}

func TestItemMatchesLibraryImage(t *testing.T) {
	t.Run("matches library ref", func(t *testing.T) {
		item := imgregv1.ContentLibraryItem{
			Status: imgregv1.ContentLibraryItemStatus{
				Name:              "acc-pub-11111111",
				ContentLibraryRef: &imgregv1.NameAndKindRef{Name: "lib-a"},
			},
		}
		if !itemMatchesLibraryImage(item, "lib-a", "acc-pub-11111111") {
			t.Fatal("expected library ref match")
		}
		if itemMatchesLibraryImage(item, "lib-b", "acc-pub-11111111") {
			t.Fatal("did not expect a different library to match")
		}
	})

	t.Run("matches unique ACC name when library ref is empty", func(t *testing.T) {
		item := imgregv1.ContentLibraryItem{
			Status: imgregv1.ContentLibraryItemStatus{Name: "acc-imp-22222222"},
		}
		if !itemMatchesLibraryImage(item, "lib-a", "acc-imp-22222222") {
			t.Fatal("expected unique ACC display name match")
		}
	})

	t.Run("rejects unrelated display name", func(t *testing.T) {
		item := imgregv1.ContentLibraryItem{
			Status: imgregv1.ContentLibraryItemStatus{Name: "ubuntu-ovf"},
		}
		if itemMatchesLibraryImage(item, "lib-a", "acc-pub-11111111") {
			t.Fatal("did not expect unrelated item to match")
		}
	})
}

func TestRealizedVMIName(t *testing.T) {
	if got := realizedVMIName("clitem-abc"); got != "vmi-abc" {
		t.Fatalf("realizedVMIName: got %q", got)
	}
	if got := realizedVMIName("other"); got != "" {
		t.Fatalf("realizedVMIName unrelated: got %q", got)
	}
}

func TestImportImageTypeFromURL(t *testing.T) {
	cases := map[string]string{
		"https://example.com/image.ovf":          "ovf",
		"https://example.com/image.ova?token=1":  "ovf",
		"https://example.com/image.iso":          "iso",
		"https://example.com/image.ISO#download": "iso",
		"https://example.com/image":              "",
	}
	for rawURL, want := range cases {
		if got := importImageTypeFromURL(rawURL); got != want {
			t.Errorf("%s: got %q, want %q", rawURL, got, want)
		}
	}
}
