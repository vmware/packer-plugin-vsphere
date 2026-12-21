// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package guestos

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/vmware/govmomi/vim25/types"
	dscommon "github.com/vmware/packer-plugin-vsphere/datasource/common"
)

const (
	maxSuggestions  = 5
	minReverseMatch = 5
)

// excludedByDefault lists the support levels that are not accepted unless
// set explicitly in allowed_support_levels.
var excludedByDefault = []types.GuestOsDescriptorSupportLevel{
	types.GuestOsDescriptorSupportLevelUnsupported,
	types.GuestOsDescriptorSupportLevelTerminated,
}

// defaultSupportLevels returns every known support level except those in
// excludedByDefault.
func defaultSupportLevels() []string {
	var levels []string
	for _, level := range types.GuestOsDescriptorSupportLevel("").Values() {
		if !slices.Contains(excludedByDefault, level) {
			levels = append(levels, string(level))
		}
	}
	return levels
}

// validateSupportLevels checks that every level is a known support level.
func validateSupportLevels(levels []string) error {
	valid := types.GuestOsDescriptorSupportLevel("").Strings()
	var invalid []string
	for _, level := range levels {
		if !slices.Contains(valid, level) {
			invalid = append(invalid, fmt.Sprintf("%q", level))
		}
	}
	if len(invalid) > 0 {
		return fmt.Errorf("invalid 'allowed_support_levels' value(s) %s; valid values: %s",
			strings.Join(invalid, ", "), strings.Join(valid, ", "))
	}
	return nil
}

// isSupportLevelAllowed reports whether level is in allowed. An empty level,
// which older vSphere releases may report, is allowed.
func isSupportLevelAllowed(level string, allowed []string) bool {
	return level == "" || slices.Contains(allowed, level)
}

// caseInsensitiveMatch returns the identifier that equals id when case is
// ignored, if there is one.
func caseInsensitiveMatch(id string, available []string) (string, bool) {
	for _, candidate := range available {
		if strings.EqualFold(candidate, id) {
			return candidate, true
		}
	}
	return "", false
}

// suggestGuestIDs returns up to limit identifiers similar to id. Candidates
// that start with id (ignoring case and a trailing "Guest" or "_64Guest")
// rank first, then candidates that contain it or are contained in it. When
// nothing matches that way, candidates that share a long prefix with id are
// returned.
func suggestGuestIDs(id string, available []string, limit int) []string {
	needle := normalizeGuestID(id)
	if needle == "" {
		return nil
	}

	type scored struct {
		id    string
		score int
	}
	var matches []scored
	for _, candidate := range available {
		c := normalizeGuestID(candidate)
		// Matching a short candidate inside the requested identifier (for
		// example "dos" inside another name) is noise, so the reverse checks
		// need a minimum length.
		reverse := len(c) >= minReverseMatch
		switch {
		case strings.HasPrefix(c, needle) || (reverse && strings.HasPrefix(needle, c)):
			matches = append(matches, scored{candidate, 0})
		case strings.Contains(c, needle) || (reverse && strings.Contains(needle, c)):
			matches = append(matches, scored{candidate, 1})
		}
	}
	if len(matches) == 0 {
		// Fall back to identifiers that share a long common prefix, so that,
		// for example, an unavailable "windows2025srvNext_64Guest" suggests
		// "windows2022srvNext_64Guest".
		threshold := max(minReverseMatch, len(needle)/2)
		for _, candidate := range available {
			if n := commonPrefixLen(normalizeGuestID(candidate), needle); n >= threshold {
				// Longer shared prefixes rank first.
				matches = append(matches, scored{candidate, 2 + len(needle) - n})
			}
		}
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score < matches[j].score
		}
		return matches[i].id < matches[j].id
	})

	var out []string
	for _, m := range matches {
		if len(out) == limit {
			break
		}
		out = append(out, m.id)
	}
	return out
}

func commonPrefixLen(a, b string) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

func normalizeGuestID(id string) string {
	s := strings.ToLower(id)
	s = strings.TrimSuffix(s, "guest")
	s = strings.TrimSuffix(s, "_64")
	return s
}

// hostGuests is the guest operating system list reported for one host.
type hostGuests struct {
	host        dscommon.TargetHost
	descriptors []types.GuestOsDescriptor
}

// mergeGuests merges per-host guest lists. A guest is create-supported when
// any host reports it so; its details come from the first such host.
func mergeGuests(results []hostGuests) []types.GuestOsDescriptor {
	var merged []types.GuestOsDescriptor
	index := map[string]int{}
	for _, r := range results {
		for _, d := range r.descriptors {
			i, seen := index[d.Id]
			switch {
			case !seen:
				index[d.Id] = len(merged)
				merged = append(merged, d)
			case d.SupportedForCreate && !merged[i].SupportedForCreate:
				merged[i] = d
			}
		}
	}
	return merged
}

// hostsWithoutGuest returns the names of hosts that cannot create id.
func hostsWithoutGuest(results []hostGuests, id string) []string {
	var names []string
	for _, r := range results {
		if !slices.ContainsFunc(r.descriptors, func(d types.GuestOsDescriptor) bool {
			return d.Id == id && d.SupportedForCreate
		}) {
			names = append(names, r.host.Name)
		}
	}
	return names
}
