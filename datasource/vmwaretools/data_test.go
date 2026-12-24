// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package vmwaretools

import (
	"bytes"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zclconf/go-cty/cty"
)

const (
	testMD5   = "5be8a16beb26a256fe6c8c46960d0fc3"
	latestISO = "/tools/releases/13.1.10/windows/VMware-tools-windows-13.1.10-25901045.iso"
	gapISO    = "/tools/releases/13.0.10/windows/VMware-tools-windows-13.0.10-25056151.iso"
)

// testServer is a stand-in for the repository that records its requests.
type testServer struct {
	*httptest.Server
	mu       sync.Mutex
	requests []string
}

func (s *testServer) recorded() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

// newTestServer serves versions and answers every ISO request with a valid
// ETag, except for paths that have an entry in isos.
func newTestServer(t *testing.T, versions string, isos map[string]http.HandlerFunc) *testServer {
	t.Helper()
	s := &testServer{}
	s.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests = append(s.requests, r.Method+" "+r.URL.Path)
		s.mu.Unlock()

		if r.URL.Path == "/tools/versions" {
			_, _ = io.WriteString(w, versions)
			return
		}
		if handler, ok := isos[r.URL.Path]; ok {
			handler(w, r)
			return
		}
		w.Header().Set("ETag", `"`+testMD5+`"`)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *testServer) repository() *repository {
	repo := newRepository()
	repo.baseURL = s.URL + "/tools"
	repo.client.Transport = s.Client().Transport
	return repo
}

func status(code int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
}

func etag(value string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if value != "" {
			w.Header().Set("ETag", value)
		}
	}
}

func savedVersions(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("testdata/versions")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(previous) })
	return &buf
}

func execute(t *testing.T, repo *repository, config map[string]any) (cty.Value, error) {
	t.Helper()
	d := &Datasource{repo: repo}
	if err := d.Configure(config); err != nil {
		t.Fatalf("unexpected configuration error: %s", err)
	}
	return d.Execute()
}

func expectError(t *testing.T, err error, substrings ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, s := range substrings {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("expected error to contain %q, got: %s", s, err)
		}
	}
}

func TestConfigure(t *testing.T) {
	for _, version := range []string{"", "latest", "13.1.10", "~> 12.5", ">= 12.0, < 13.0"} {
		if err := new(Datasource).Configure(map[string]any{"version": version}); err != nil {
			t.Errorf("version %q: unexpected error: %s", version, err)
		}
	}

	d := new(Datasource)
	if err := d.Configure(map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if d.config.Version != "latest" || d.config.Architecture != "x64" {
		t.Errorf("unexpected defaults: %q, %q", d.config.Version, d.config.Architecture)
	}

	expectError(t, new(Datasource).Configure(map[string]any{"version": "newest"}), "'version'", "newest")
	expectError(t, new(Datasource).Configure(map[string]any{"architecture": "x86"}), "'architecture'", "x86")
	expectError(t, new(Datasource).Configure(map[string]any{"version": "newest", "architecture": "x86"}),
		"'version'", "'architecture'")
}

func TestExecute_Outputs(t *testing.T) {
	server := newTestServer(t, savedVersions(t), nil)

	output, err := execute(t, server.repository(), map[string]any{"version": "13.1.10", "architecture": "x64"})
	if err != nil {
		t.Fatal(err)
	}
	for name, expected := range map[string]string{
		"iso_url":      server.URL + latestISO,
		"iso_checksum": "md5:" + testMD5,
		"version":      "13.1.10",
		"build":        "25901045",
	} {
		if got := output.GetAttr(name).AsString(); got != expected {
			t.Errorf("unexpected %s: expected %q, got %q", name, expected, got)
		}
	}

	// One read of the versions file, and only HEAD requests for ISOs.
	expected := []string{"GET /tools/versions", "HEAD " + latestISO}
	if got := server.recorded(); !slices.Equal(got, expected) {
		t.Errorf("unexpected requests: expected %q, got %q", expected, got)
	}
}

func TestExecute_Selection(t *testing.T) {
	saved := savedVersions(t)
	unordered := "12454 esx/0.0 12.5.6 25941300\n13350 esx/0.0 13.1.6 25833820\n"

	for _, tc := range []struct {
		name, versions, version, arch string
		expectedVersion, expectedFile string
	}{
		{"latest is the highest version", unordered, "latest", "x64", "13.1.6", "VMware-tools-windows-13.1.6-25833820.iso"},
		{"latest compares numbers, not text", saved, "latest", "x64", "13.1.10", "VMware-tools-windows-13.1.10-25901045.iso"},
		{"pessimistic constraint", saved, "~> 12.5", "x64", "12.5.6", "VMware-tools-windows-12.5.6-25941300.iso"},
		{"range constraint", saved, ">= 12.0, < 12.4", "x64", "12.3.5", "VMware-tools-windows-12.3.5-22544099.iso"},
		{"arm64", saved, "13.1.10", "arm64", "13.1.10", "VMware-tools-windows-arm-13.1.10-25901045.iso"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := newTestServer(t, tc.versions, nil)
			output, err := execute(t, server.repository(), map[string]any{"version": tc.version, "architecture": tc.arch})
			if err != nil {
				t.Fatal(err)
			}
			if got := output.GetAttr("version").AsString(); got != tc.expectedVersion {
				t.Errorf("unexpected version: expected %q, got %q", tc.expectedVersion, got)
			}
			if got := output.GetAttr("iso_url").AsString(); !strings.HasSuffix(got, "/"+tc.expectedFile) {
				t.Errorf("unexpected iso_url: expected file %q, got %q", tc.expectedFile, got)
			}
		})
	}
}

func TestExecute_MissingISO(t *testing.T) {
	missing := map[string]http.HandlerFunc{gapISO: status(http.StatusNotFound)}

	t.Run("constraint falls back", func(t *testing.T) {
		logs := captureLog(t)
		server := newTestServer(t, savedVersions(t), missing)
		output, err := execute(t, server.repository(), map[string]any{"version": "~> 13.0.0"})
		if err != nil {
			t.Fatal(err)
		}
		if got := output.GetAttr("version").AsString(); got != "13.0.5" {
			t.Errorf("unexpected version: expected 13.0.5, got %s", got)
		}
		if !strings.Contains(logs.String(), "Skipping VMware Tools 13.0.10") {
			t.Errorf("expected the log to name the skipped version, got: %s", logs)
		}
	})

	t.Run("exact version fails", func(t *testing.T) {
		server := newTestServer(t, savedVersions(t), missing)
		_, err := execute(t, server.repository(), map[string]any{"version": "13.0.10"})
		expectError(t, err, "not found", "13.0.10", "x64")
		if got := len(server.recorded()); got != 2 {
			t.Errorf("expected no other version to be tried, got requests %q", server.recorded())
		}
	})

	t.Run("no match has an ISO", func(t *testing.T) {
		server := newTestServer(t, "13322 esx/0.0 13.0.10 25056151\n", missing)
		_, err := execute(t, server.repository(), map[string]any{})
		expectError(t, err, "not found", "latest", "x64")
	})

	for _, version := range []string{"99.0.0", "~> 99.0", "10.0.9"} {
		t.Run("not listed "+version, func(t *testing.T) {
			server := newTestServer(t, savedVersions(t), nil)
			_, err := execute(t, server.repository(), map[string]any{"version": version, "architecture": "arm64"})
			expectError(t, err, "not found", version, "arm64")
		})
	}
}

func TestExecute_ServerFailure(t *testing.T) {
	for _, code := range []int{http.StatusServiceUnavailable, http.StatusForbidden} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			server := newTestServer(t, savedVersions(t), map[string]http.HandlerFunc{latestISO: status(code)})
			_, err := execute(t, server.repository(), map[string]any{})
			expectError(t, err, http.StatusText(code))
			if got := len(server.recorded()); got != 2 {
				t.Errorf("expected no older version to be tried, got requests %q", server.recorded())
			}
		})
	}

	t.Run("timeout", func(t *testing.T) {
		server := newTestServer(t, savedVersions(t), map[string]http.HandlerFunc{
			latestISO: func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() },
		})
		repo := server.repository()
		repo.client.Timeout = 500 * time.Millisecond
		_, err := execute(t, repo, map[string]any{})
		expectError(t, err, "13.1.10")
		if got := len(server.recorded()); got != 2 {
			t.Errorf("expected no older version to be tried, got requests %q", server.recorded())
		}
	})

	t.Run("redirect to HTTP", func(t *testing.T) {
		server := newTestServer(t, savedVersions(t), map[string]http.HandlerFunc{
			latestISO: http.RedirectHandler("http://127.0.0.1:1/tools.iso", http.StatusFound).ServeHTTP,
		})
		_, err := execute(t, server.repository(), map[string]any{})
		expectError(t, err, "HTTPS")
	})
}

func TestExecute_Checksum(t *testing.T) {
	for name, tc := range map[string]struct{ etag, expected string }{
		"strong MD5":           {`"` + testMD5 + `"`, "md5:" + testMD5},
		"missing":              {"", "none"},
		"weak":                 {`W/"` + testMD5 + `"`, "none"},
		"multipart":            {`"` + testMD5 + `-19"`, "none"},
		"not hexadecimal":      {`"` + strings.Repeat("z", 32) + `"`, "none"},
		"unquoted hexadecimal": {testMD5, "none"},
	} {
		t.Run(name, func(t *testing.T) {
			logs := captureLog(t)
			server := newTestServer(t, savedVersions(t), map[string]http.HandlerFunc{latestISO: etag(tc.etag)})
			output, err := execute(t, server.repository(), map[string]any{})
			if err != nil {
				t.Fatal(err)
			}
			if got := output.GetAttr("iso_checksum").AsString(); got != tc.expected {
				t.Errorf("unexpected iso_checksum: expected %q, got %q", tc.expected, got)
			}
			if logged := strings.Contains(logs.String(), "ETag"); logged != (tc.expected == "none") {
				t.Errorf("unexpected log: %s", logs)
			}
		})
	}
}
