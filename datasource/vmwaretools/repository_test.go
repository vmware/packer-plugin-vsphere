// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package vmwaretools

import (
	"net/http"
	"strings"
	"testing"
)

func TestParseReleases_SavedFile(t *testing.T) {
	releases, err := parseReleases(strings.NewReader(savedVersions(t)))
	if err != nil {
		t.Fatal(err)
	}

	builds := make(map[string]string)
	for _, r := range releases {
		if _, ok := builds[r.version.Original()]; ok {
			t.Errorf("version %s appears more than once", r.version)
		}
		builds[r.version.Original()] = r.build
	}
	for version, build := range map[string]string{
		"13.1.10": "25901045", // First row.
		"12.5.4":  "24964629", // Repeated rows.
		"11.2.0":  "16938113", // Blank ESXi build.
		"10.0.12": "4448496",  // Last row with a Tools build.
	} {
		if builds[version] != build {
			t.Errorf("unexpected build for %s: expected %s, got %q", version, build, builds[version])
		}
	}
	// Without a Tools build number there is no ISO name to look for.
	if build, ok := builds["10.0.9"]; ok {
		t.Errorf("expected 10.0.9 to be ignored, got build %q", build)
	}
}

func TestParseReleases_Invalid(t *testing.T) {
	for name, content := range map[string]string{
		"empty":         "",
		"only comments": "# comment\n",
		"HTML":          "<html>\n<body>Sign in to continue</body>\n</html>\n",
		"too large":     "1 esx/0.0 13.1.10 25901045\n" + strings.Repeat("# comment\n", maxVersionsSize/10+1),
	} {
		t.Run(name, func(t *testing.T) {
			if releases, err := parseReleases(strings.NewReader(content)); err == nil {
				t.Fatalf("expected an error, got %d releases", len(releases))
			}
		})
	}
}

func TestReleases_ServerFailure(t *testing.T) {
	server := newTestServer(t, "", nil)
	repo := server.repository()

	_, err := repo.releases()
	expectError(t, err, server.URL+"/tools/versions")

	server.Close()
	_, err = repo.releases()
	expectError(t, err, server.URL+"/tools/versions")
}

func TestNewRepository(t *testing.T) {
	repo := newRepository()
	if !strings.HasPrefix(repo.baseURL, "https://") {
		t.Errorf("expected an HTTPS base URL, got %s", repo.baseURL)
	}
	if repo.client.Timeout <= 0 {
		t.Error("expected a request timeout")
	}
	// The default transport uses the standard proxy environment variables.
	if repo.client.Transport != nil && repo.client.Transport != http.DefaultTransport {
		t.Error("expected the default transport")
	}
}
