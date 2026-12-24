// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package vmwaretools

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/hashicorp/go-version"
)

const (
	repositoryURL  = "https://packages-prod.broadcom.com/tools"
	requestTimeout = 30 * time.Second

	// maxVersionsSize limits how much of the versions file is read. The
	// published file is about 14 KiB.
	maxVersionsSize = 1 << 20
)

var (
	// errISONotFound reports that the repository has no ISO for a release.
	errISONotFound = errors.New("ISO not found")

	toolsVersionPattern = regexp.MustCompile(`^\d+(\.\d+)+$`)
	toolsBuildPattern   = regexp.MustCompile(`^\d+$`)
	md5ETagPattern      = regexp.MustCompile(`^"([0-9a-fA-F]{32})"$`)
)

type release struct {
	version *version.Version
	build   string
}

// repository reads VMware Tools releases from the Broadcom package repository.
type repository struct {
	baseURL string
	client  *http.Client
}

func newRepository() *repository {
	return &repository{
		baseURL: repositoryURL,
		// The default transport honors the standard proxy environment variables.
		client: &http.Client{
			Timeout: requestTimeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if req.URL.Scheme != "https" {
					return errors.New("redirect does not use HTTPS")
				}
				if len(via) >= 10 {
					return errors.New("stopped after 10 redirects")
				}
				return nil
			},
		},
	}
}

// releases returns the releases listed in the versions file.
func (r *repository) releases() ([]release, error) {
	url := r.baseURL + "/versions"
	resp, err := r.client.Get(url)
	if err != nil {
		return nil, fmt.Errorf("error reading VMware Tools versions: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("error reading VMware Tools versions from %s: unexpected status %s", url, resp.Status)
	}
	releases, err := parseReleases(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("error reading VMware Tools versions from %s: %w", url, err)
	}
	return releases, nil
}

// parseReleases reads the version-mapping file. Its columns are the internal
// Tools version, ESXi version, ESXi build, Tools version, and Tools build.
// Either build can be blank, so columns are matched from the end of the row.
func parseReleases(reader io.Reader) ([]release, error) {
	content, err := io.ReadAll(io.LimitReader(reader, maxVersionsSize+1))
	if err != nil {
		return nil, err
	}
	if len(content) > maxVersionsSize {
		return nil, fmt.Errorf("file is larger than %d bytes", maxVersionsSize)
	}

	var releases []release
	seen := make(map[string]bool)
	for line := range strings.Lines(string(content)) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		fields := strings.Fields(line)
		last := len(fields) - 1
		if last >= 2 && toolsVersionPattern.MatchString(fields[last]) {
			// Releases before 10.0.12 have no Tools build, which the name of
			// the ISO requires.
			continue
		}
		if last < 3 || !toolsVersionPattern.MatchString(fields[last-1]) || !toolsBuildPattern.MatchString(fields[last]) {
			log.Printf("[WARN] Ignoring unrecognized row in the VMware Tools versions file: %q", line)
			continue
		}

		key := fields[last-1] + "-" + fields[last]
		if seen[key] {
			continue
		}
		seen[key] = true

		v, err := version.NewVersion(fields[last-1])
		if err != nil {
			return nil, err
		}
		releases = append(releases, release{version: v, build: fields[last]})
	}
	if len(releases) == 0 {
		return nil, errors.New("no releases found; the file format may have changed")
	}
	return releases, nil
}

func (r *repository) isoURL(rel release, architecture string) string {
	name := "VMware-tools-windows"
	if architecture == architectureArm64 {
		name += "-arm"
	}
	v := rel.version.Original()
	return fmt.Sprintf("%s/releases/%s/windows/%s-%s-%s.iso", r.baseURL, v, name, v, rel.build)
}

// checksum confirms that the ISO exists and returns its checksum in the format
// used by the iso_checksum option. It returns errISONotFound only when the
// server reports that the file does not exist.
func (r *repository) checksum(url string) (string, error) {
	resp, err := r.client.Head(url)
	if err != nil {
		return "", err
	}
	_ = resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return "", errISONotFound
	default:
		return "", fmt.Errorf("unexpected status %s from %s", resp.Status, url)
	}

	etag := resp.Header.Get("ETag")
	if match := md5ETagPattern.FindStringSubmatch(etag); match != nil {
		return "md5:" + strings.ToLower(match[1]), nil
	}
	reason := fmt.Sprintf("the ETag %s is not an MD5 value", etag)
	if etag == "" {
		reason = "the server did not return an ETag"
	}
	log.Printf("[WARN] No checksum is available for %s: %s. Setting iso_checksum to \"none\".", url, reason)
	return "none", nil
}
