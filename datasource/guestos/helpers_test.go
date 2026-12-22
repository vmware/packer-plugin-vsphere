// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package guestos

import (
	"slices"
	"strings"
	"testing"

	"github.com/vmware/govmomi/vim25/types"
	dscommon "github.com/vmware/packer-plugin-vsphere/datasource/common"
)

func TestDefaultSupportLevels(t *testing.T) {
	levels := defaultSupportLevels()
	for _, excluded := range []string{"unsupported", "terminated"} {
		if slices.Contains(levels, excluded) {
			t.Errorf("default support levels include %q: %v", excluded, levels)
		}
	}
	for _, included := range []string{"supported", "legacy", "deprecated", "experimental", "techPreview"} {
		if !slices.Contains(levels, included) {
			t.Errorf("default support levels do not include %q: %v", included, levels)
		}
	}
}

func TestValidateSupportLevels(t *testing.T) {
	if err := validateSupportLevels(nil); err != nil {
		t.Errorf("nil: unexpected error: %s", err)
	}
	if err := validateSupportLevels([]string{"supported", "terminated"}); err != nil {
		t.Errorf("valid levels: unexpected error: %s", err)
	}
	err := validateSupportLevels([]string{"supported", "Supported", "bogus"})
	if err == nil {
		t.Fatal("expected an error for invalid levels")
	}
	for _, want := range []string{`"Supported"`, `"bogus"`, "techPreview"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %s", err, want)
		}
	}
}

func TestIsSupportLevelAllowed(t *testing.T) {
	allowed := defaultSupportLevels()
	tests := []struct {
		level string
		want  bool
	}{
		{"supported", true},
		{"legacy", true},
		{"unsupported", false},
		{"terminated", false},
		{"", true},
	}
	for _, tc := range tests {
		if got := isSupportLevelAllowed(tc.level, allowed); got != tc.want {
			t.Errorf("isSupportLevelAllowed(%q) = %t, want %t", tc.level, got, tc.want)
		}
	}
	if !isSupportLevelAllowed("terminated", []string{"terminated"}) {
		t.Error("explicitly allowed level was rejected")
	}
}

func TestCaseInsensitiveMatch(t *testing.T) {
	available := []string{"rhel9_64Guest", "windows2022srvNext_64Guest"}
	got, ok := caseInsensitiveMatch("Windows2022SrvNext_64Guest", available)
	if !ok || got != "windows2022srvNext_64Guest" {
		t.Fatalf("got %q, %t", got, ok)
	}
	if _, ok := caseInsensitiveMatch("ubuntu64Guest", available); ok {
		t.Fatal("unexpected match")
	}
}

func TestSuggestGuestIDs(t *testing.T) {
	available := []string{
		"centos7_64Guest",
		"dosGuest",
		"rhel8_64Guest",
		"rhel9_64Guest",
		"ubuntu64Guest",
		"windows11_64Guest",
		"windows2019srvNext_64Guest",
		"windows2022srvNext_64Guest",
		"windows9Server64Guest",
		"windows9_64Guest",
	}
	tests := []struct {
		name string
		id   string
		want []string
	}{
		{
			name: "prefix",
			id:   "rhel",
			want: []string{"rhel8_64Guest", "rhel9_64Guest"},
		},
		{
			name: "limited to five, sorted",
			id:   "windows",
			want: []string{"windows11_64Guest", "windows2019srvNext_64Guest", "windows2022srvNext_64Guest", "windows9Server64Guest", "windows9_64Guest"},
		},
		{
			name: "substring",
			id:   "srvNext",
			want: []string{"windows2019srvNext_64Guest", "windows2022srvNext_64Guest"},
		},
		{
			name: "candidate contained in the requested id",
			id:   "ubuntu64Guest_extra",
			want: []string{"ubuntu64Guest"},
		},
		{
			name: "short candidate is not matched inside the requested id",
			id:   "xdosGuest",
			want: nil,
		},
		{
			name: "shared prefix fallback",
			id:   "windows2025srvNext_64Guest",
			want: []string{"windows2022srvNext_64Guest", "windows2019srvNext_64Guest"},
		},
		{
			name: "no match",
			id:   "solaris11_64Guest",
			want: nil,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := suggestGuestIDs(tc.id, available, maxSuggestions)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("suggestGuestIDs(%q) = %v, want %v", tc.id, got, tc.want)
			}
		})
	}
}

func TestMergeGuests(t *testing.T) {
	h1 := dscommon.TargetHost{Name: "esx-01"}
	h2 := dscommon.TargetHost{Name: "esx-02"}
	results := []hostGuests{
		{host: h1, descriptors: []types.GuestOsDescriptor{
			{Id: "rhel9_64Guest", SupportedForCreate: true, FullName: "from esx-01"},
			{Id: "windows2022srvNext_64Guest", SupportedForCreate: false, FullName: "from esx-01"},
		}},
		{host: h2, descriptors: []types.GuestOsDescriptor{
			{Id: "rhel9_64Guest", SupportedForCreate: true, FullName: "from esx-02"},
			{Id: "windows2022srvNext_64Guest", SupportedForCreate: true, FullName: "from esx-02"},
			{Id: "ubuntu64Guest", SupportedForCreate: true, FullName: "from esx-02"},
		}},
	}

	merged := mergeGuests(results)
	got := map[string]string{}
	for _, d := range merged {
		if !d.SupportedForCreate {
			t.Errorf("%s: expected SupportedForCreate after merge", d.Id)
		}
		got[d.Id] = d.FullName
	}
	want := map[string]string{
		"rhel9_64Guest":              "from esx-01", // First host that supports it.
		"windows2022srvNext_64Guest": "from esx-02", // Only esx-02 supports it.
		"ubuntu64Guest":              "from esx-02",
	}
	if len(got) != len(want) {
		t.Fatalf("merged = %v, want %v", got, want)
	}
	for id, name := range want {
		if got[id] != name {
			t.Errorf("%s: details %q, want %q", id, got[id], name)
		}
	}

	if missing := hostsWithoutGuest(results, "windows2022srvNext_64Guest"); !slices.Equal(missing, []string{"esx-01"}) {
		t.Errorf("hostsWithoutGuest(windows2022srvNext_64Guest) = %v, want [esx-01]", missing)
	}
	if missing := hostsWithoutGuest(results, "rhel9_64Guest"); len(missing) != 0 {
		t.Errorf("hostsWithoutGuest(rhel9_64Guest) = %v, want none", missing)
	}
}

func TestBuilderFirmware(t *testing.T) {
	tests := []struct {
		recommended string
		secureBoot  bool
		want        string
	}{
		{"efi", true, "efi-secure"},
		{"efi", false, "efi"},
		{"bios", false, "bios"},
		{"bios", true, "bios"},
		{"", false, ""},
		{"csm", true, ""},
	}
	for _, tc := range tests {
		if got := builderFirmware(tc.recommended, tc.secureBoot); got != tc.want {
			t.Errorf("builderFirmware(%q, %t) = %q, want %q", tc.recommended, tc.secureBoot, got, tc.want)
		}
	}
}
