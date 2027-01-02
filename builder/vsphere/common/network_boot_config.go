// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

//go:generate packer-sdc struct-markdown
//go:generate packer-sdc mapstructure-to-hcl2 -type NetworkBootConfig

package common

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/hashicorp/packer-plugin-sdk/template/interpolate"
)

const (
	// NetworkBootProtocolHTTPv4 boots over IPv4.
	NetworkBootProtocolHTTPv4 = "httpv4"
	// NetworkBootProtocolHTTPv6 boots over IPv6.
	NetworkBootProtocolHTTPv6 = "httpv6"

	// MinNetworkBootVersion is the lowest ESXi version that supports
	// `network_boot`.
	MinNetworkBootVersion = "8.0.3"

	networkBootProtocolKey = "networkBootProtocol"
	networkBootURIKey      = "networkBootUri"
	networkBootTLSPresent  = "uefi.tls.CaCertificateDefault.present"
	networkBootTLSFile     = "uefi.tls.CaCertificateDefault.file0"
)

// NetworkBootExperimentalMessage is shown whenever network_boot is used.
const NetworkBootExperimentalMessage = "network_boot is an experimental feature. Its configuration, behavior, " +
	"and supported guest operating systems may change in a future release, and it is not covered by " +
	"compatibility guarantees. Please report issues at " +
	"https://github.com/vmware/packer-plugin-vsphere/issues."

// NetworkBootHTTPSWarning is shown when network_boot uses an https URL.
const NetworkBootHTTPSWarning = "network_boot with an https url is experimental and limited. The firmware verifies the " +
	"server with ca_certificate and downloads the boot loader, but the boot loader that ships with most " +
	"distributions, including the GRUB of RHEL-family distributions, cannot read files over https, so the " +
	"boot stops there. Use an http url unless your boot loader supports TLS."

var (
	httpIPToken   = regexp.MustCompile(`\{\{\s*\.HTTPIP\s*\}\}`)
	httpPortToken = regexp.MustCompile(`\{\{\s*\.HTTPPort\s*\}\}`)
)

// NetworkBootConfig is the configuration to boot the virtual machine firmware
// from an HTTP or HTTPS URL instead of an ISO image.
//
// -> **Experimental:** `network_boot` is an experimental feature. Its
// configuration, behavior, and supported guest operating systems may change in
// a future release, and it is not covered by compatibility guarantees. Packer
// prints a warning when it is used.
type NetworkBootConfig struct {
	// The URL of the EFI boot loader to boot from, using `http` or `https`.
	// The URL must not include a username or password. To use the HTTP server
	// that Packer starts (`http_directory` or `http_content`), use the
	// `{{ .HTTPIP }}` and `{{ .HTTPPort }}` template variables, for example
	// `http://{{ .HTTPIP }}:{{ .HTTPPort }}/EFI/BOOT/grubx64.efi`. Do not add
	// brackets around `{{ .HTTPIP }}`; they are added for IPv6 addresses.
	//
	// -> **Note:** Do not put secrets in the URL. It is stored in the virtual
	// machine's advanced settings until the build removes it. Packer does not
	// print the query string or fragment.
	//
	// -> **Note:** The boot loader must be able to continue the boot on its
	// own. For RHEL-family distributions, use `grubx64.efi`, not the shim
	// (`BOOTX64.EFI`).
	//
	// ~> **Experimental:** `https` is experimental and limited. Use `http` unless
	// your boot loader supports TLS.
	URL string `mapstructure:"url" required:"true"`
	// The network protocol to use: `httpv4` or `httpv6`.
	// Defaults to `httpv4`.
	Protocol string `mapstructure:"protocol"`
	// The CA certificate the firmware uses to verify an `https` server. Required
	// when `url` uses `https`, and not allowed with `http`.
	//
	// ~> **Experimental:** `https` support is experimental and limited. The
	// firmware can download the boot loader over `https`, but the boot loader
	// that ships with most distributions, such as the GRUB of RHEL-family
	// distributions, cannot continue over `https`. See the limitations in the
	// Network Boot Configuration section.
	//
	// Specify either the path to a local file containing one X.509 certificate
	// in PEM or DER format, or a path to an existing DER file on a datastore,
	// such as `[datastore] certs/boot-ca.der`. A local file is uploaded to the
	// virtual machine folder for the build and deleted after the build.
	// A file on a datastore is never deleted.
	//
	// ~> **Note:** The firmware trusting the CA does not make the operating
	// system installer trust it. Downloads by the installer, such as the
	// kickstart file or packages, are separate connections.
	CACertificate string `mapstructure:"ca_certificate"`
}

// Prepare renders and validates the configuration. The boot URL may use the
// `{{ .HTTPIP }}` and `{{ .HTTPPort }}` template variables, which are rendered
// when the build runs.
func (c *NetworkBootConfig) Prepare(ctx *interpolate.Context, firmware string, hasHTTPServer bool, params map[string]string, bootOrder string) ([]string, []error) {
	// The first warning always marks the feature as experimental so that it
	// appears in `packer validate` and `packer build` output.
	warnings := []string{NetworkBootExperimentalMessage}
	var errs []error

	// Render user variables while keeping the run-time template variables.
	saved := ctx.Data
	ctx.Data = &struct{ HTTPIP, HTTPPort string }{"{{ .HTTPIP }}", "{{ .HTTPPort }}"}
	for _, f := range []*string{&c.URL, &c.Protocol, &c.CACertificate} {
		rendered, err := interpolate.Render(*f, ctx)
		if err != nil {
			errs = append(errs, fmt.Errorf("network_boot: error rendering %q: %w", *f, err))
			continue
		}
		*f = rendered
	}
	ctx.Data = saved

	if c.Protocol == "" {
		c.Protocol = NetworkBootProtocolHTTPv4
	}
	if c.Protocol != NetworkBootProtocolHTTPv4 && c.Protocol != NetworkBootProtocolHTTPv6 {
		errs = append(errs, fmt.Errorf("network_boot: \"protocol\" must be %q or %q", NetworkBootProtocolHTTPv4, NetworkBootProtocolHTTPv6))
	}

	switch firmware {
	case "efi":
	case "efi-secure":
		errs = append(errs, fmt.Errorf("network_boot does not support firmware \"efi-secure\": the virtual machine "+
			"firmware refuses to run the boot loader that is downloaded over HTTP. Build with firmware \"efi\" and "+
			"enable Secure Boot on the resulting virtual machine or template afterwards"))
	default:
		errs = append(errs, fmt.Errorf("network_boot requires firmware \"efi\""))
	}

	scheme := ""
	switch {
	case strings.TrimSpace(c.URL) == "":
		errs = append(errs, fmt.Errorf("network_boot: \"url\" is required"))
	default:
		u, err := c.parseURL()
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("network_boot: invalid \"url\": %w", err))
		case u.Scheme != "http" && u.Scheme != "https":
			errs = append(errs, fmt.Errorf("network_boot: \"url\" must use http or https"))
		case u.Hostname() == "":
			errs = append(errs, fmt.Errorf("network_boot: \"url\" must include a host"))
		case u.Path == "" || u.Path == "/":
			errs = append(errs, fmt.Errorf("network_boot: \"url\" must include the path of the boot file"))
		case u.User != nil:
			errs = append(errs, fmt.Errorf("network_boot: \"url\" must not include a username or password"))
		default:
			scheme = u.Scheme
		}
	}

	if c.UsesHTTPServer() {
		if !hasHTTPServer {
			errs = append(errs, fmt.Errorf("network_boot: \"url\" uses {{ .HTTPIP }} or {{ .HTTPPort }}, which requires \"http_directory\" or \"http_content\""))
		}
		if scheme == "https" {
			errs = append(errs, fmt.Errorf("network_boot: the HTTP server started by Packer does not support https; use an http url or a separate https server"))
		}
	}

	switch scheme {
	case "https":
		warnings = append(warnings, NetworkBootHTTPSWarning)
		if c.CACertificate == "" {
			errs = append(errs, fmt.Errorf("network_boot: \"ca_certificate\" is required when \"url\" uses https"))
		}
	case "http":
		if c.CACertificate != "" {
			errs = append(errs, fmt.Errorf("network_boot: \"ca_certificate\" is not allowed when \"url\" uses http"))
		}
	}

	if c.CACertificate != "" {
		if c.IsDatastoreCertificate() {
			if !strings.HasSuffix(strings.ToLower(strings.TrimSpace(c.CACertificate)), ".der") {
				errs = append(errs, fmt.Errorf("network_boot: \"ca_certificate\" on a datastore must be a DER file ending in \".der\""))
			} else if _, err := datastorePathToVMFS(c.CACertificate); err != nil {
				errs = append(errs, fmt.Errorf("network_boot: invalid \"ca_certificate\": %w", err))
			}
		} else if _, err := loadCertificateDER(c.CACertificate); err != nil {
			errs = append(errs, fmt.Errorf("network_boot: invalid \"ca_certificate\": %w", err))
		}
	}

	for _, key := range NetworkBootKeys() {
		if _, ok := params[key]; ok {
			errs = append(errs, fmt.Errorf("network_boot: %q is set by \"network_boot\"; remove it from \"configuration_parameters\"", key))
		}
	}

	if bootOrder != "" && !containsBootDevice(bootOrder, "ethernet") {
		warnings = append(warnings, "network_boot: \"boot_order\" does not include \"ethernet\"; the virtual machine will not boot from the network")
	}

	return warnings, errs
}

// parseURL parses the URL after replacing the run-time template variables
// with sample values.
func (c *NetworkBootConfig) parseURL() (*url.URL, error) {
	s := httpIPToken.ReplaceAllString(c.URL, "192.0.2.1")
	s = httpPortToken.ReplaceAllString(s, "80")
	if strings.Contains(s, "{{") {
		return nil, fmt.Errorf("only {{ .HTTPIP }} and {{ .HTTPPort }} can be used as template variables")
	}
	return url.Parse(s)
}

// UsesHTTPServer reports whether the URL refers to the HTTP server started by
// Packer.
func (c *NetworkBootConfig) UsesHTTPServer() bool {
	return httpIPToken.MatchString(c.URL) || httpPortToken.MatchString(c.URL)
}

// IsHTTPS reports whether the URL uses https.
func (c *NetworkBootConfig) IsHTTPS() bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.URL)), "https://")
}

// IsDatastoreCertificate reports whether the CA certificate is a path on a
// datastore instead of a local file.
func (c *NetworkBootConfig) IsDatastoreCertificate() bool {
	return strings.HasPrefix(strings.TrimSpace(c.CACertificate), "[")
}

// RenderURL replaces the HTTP server template variables with the address of
// the HTTP server. IPv6 addresses are enclosed in brackets.
func (c *NetworkBootConfig) RenderURL(ip string, port int) string {
	if strings.Contains(ip, ":") && !strings.HasPrefix(ip, "[") {
		ip = "[" + ip + "]"
	}
	s := httpIPToken.ReplaceAllString(c.URL, ip)
	return httpPortToken.ReplaceAllString(s, fmt.Sprint(port))
}

// NetworkBootKeys returns the advanced settings that `network_boot` manages.
func NetworkBootKeys() []string {
	return []string{networkBootProtocolKey, networkBootURIKey, networkBootTLSPresent, networkBootTLSFile}
}

func containsBootDevice(order, device string) bool {
	for _, d := range strings.Split(order, ",") {
		if strings.TrimSpace(d) == device {
			return true
		}
	}
	return false
}
