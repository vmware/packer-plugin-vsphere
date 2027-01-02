// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/hashicorp/go-version"
	"github.com/hashicorp/packer-plugin-sdk/multistep"
	packersdk "github.com/hashicorp/packer-plugin-sdk/packer"
	"github.com/vmware/packer-plugin-vsphere/builder/vsphere/driver"
)

const (
	stateNetworkBootCertPath = "network_boot_cert_path"
	stateNetworkBootApplied  = "network_boot_applied"
)

// StepNetworkBoot configures the virtual machine firmware to boot from a URL.
type StepNetworkBoot struct {
	Config                     *NetworkBootConfig
	Datastore                  string
	Host                       string
	SetHostForDatastoreUploads bool
}

// meetsNetworkBootVersion reports whether an ESXi version supports
// `network_boot`.
func meetsNetworkBootVersion(v string) (bool, error) {
	have, err := version.NewVersion(strings.TrimSpace(v))
	if err != nil {
		return false, fmt.Errorf("unable to parse host version %q: %w", v, err)
	}
	min, err := version.NewVersion(MinNetworkBootVersion)
	if err != nil {
		return false, err
	}
	return have.Compare(min) >= 0, nil
}

func (s *StepNetworkBoot) Run(_ context.Context, state multistep.StateBag) multistep.StepAction {
	ui := state.Get("ui").(packersdk.Ui)
	vm := state.Get("vm").(driver.VirtualMachine)
	d := state.Get("driver").(driver.Driver)

	fail := func(err error) multistep.StepAction {
		state.Put("error", err)
		ui.Errorf("%s", err)
		return multistep.ActionHalt
	}

	ui.Say("Configuring network boot...")
	ui.Say("Warning: " + NetworkBootExperimentalMessage)
	log.Printf("[WARN] %s", NetworkBootExperimentalMessage)

	hostVersion, err := vm.HostVersion()
	if err != nil {
		ui.Sayf("Warning: unable to read the host version; continuing without checking that it is %s or later: %s", MinNetworkBootVersion, err)
	} else if ok, err := meetsNetworkBootVersion(hostVersion); err != nil {
		ui.Sayf("Warning: %s; continuing without checking that the host is %s or later.", err, MinNetworkBootVersion)
	} else if !ok {
		return fail(fmt.Errorf("network_boot requires ESXi %s or later; the host is %s", MinNetworkBootVersion, hostVersion))
	}

	bootURL := s.Config.URL
	if s.Config.UsesHTTPServer() {
		ip, port, err := httpServerAddress(state)
		if err != nil {
			return fail(fmt.Errorf("network_boot: %w", err))
		}
		if port <= 0 {
			return fail(fmt.Errorf("network_boot: the HTTP server is not running; set \"http_directory\" or \"http_content\""))
		}
		bootURL = s.Config.RenderURL(ip, port)
	}

	params := map[string]string{
		networkBootProtocolKey: s.Config.Protocol,
		networkBootURIKey:      bootURL,
	}

	if s.Config.CACertificate != "" {
		certPath, err := s.prepareCertificate(state, d, vm, ui)
		if err != nil {
			return fail(err)
		}
		params[networkBootTLSPresent] = "TRUE"
		params[networkBootTLSFile] = certPath
	}

	if err := vm.AddConfigParams(params, nil); err != nil {
		return fail(fmt.Errorf("error setting network_boot settings: %w", err))
	}

	// vSphere stores the settings without reporting those it does not apply,
	// so read them back.
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	got, err := vm.GetExtraConfig(keys...)
	if err != nil {
		return fail(err)
	}
	for k, want := range params {
		if got[k] != want {
			return fail(fmt.Errorf("network_boot setting %q was not applied", k))
		}
	}

	state.Put(stateNetworkBootApplied, true)
	ui.Sayf("Network boot configured for %s.", redactURL(bootURL))
	return multistep.ActionContinue
}

// prepareCertificate returns the absolute path of the CA certificate the
// firmware reads. A local certificate is uploaded next to the virtual machine.
func (s *StepNetworkBoot) prepareCertificate(state multistep.StateBag, d driver.Driver, vm driver.VirtualMachine, ui packersdk.Ui) (string, error) {
	if s.Config.IsDatastoreCertificate() {
		return datastorePathToVMFS(s.Config.CACertificate)
	}

	der, err := loadCertificateDER(s.Config.CACertificate)
	if err != nil {
		return "", err
	}

	tmp, err := os.CreateTemp("", "packer-network-boot-*.der")
	if err != nil {
		return "", fmt.Errorf("error creating a temporary certificate file: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(der); err != nil {
		tmp.Close()
		return "", fmt.Errorf("error writing the temporary certificate file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}

	ds, err := resolveDatastore(state, d, s.Datastore, s.Host)
	if err != nil {
		return "", err
	}
	vmDir, err := vm.GetDir()
	if err != nil {
		return "", err
	}

	id := make([]byte, 6)
	if _, err := rand.Read(id); err != nil {
		return "", err
	}
	uploadPath := fmt.Sprintf("%s/packer-network-boot-%s.der", vmDir, hex.EncodeToString(id))

	ui.Say("Uploading the CA certificate for network boot...")
	if err := ds.UploadFile(tmp.Name(), uploadPath, s.Host, s.SetHostForDatastoreUploads); err != nil {
		return "", fmt.Errorf("error uploading the network_boot CA certificate: %w", err)
	}
	state.Put(stateNetworkBootCertPath, uploadPath)

	return fmt.Sprintf("/vmfs/volumes/%s/%s", ds.Name(), uploadPath), nil
}

func (s *StepNetworkBoot) Cleanup(state multistep.StateBag) {
	_, cancelled := state.GetOk(multistep.StateCancelled)
	_, halted := state.GetOk(multistep.StateHalted)
	if !cancelled && !halted {
		return
	}
	deleteUploadedNetworkBootCertificate(state, s.Datastore, s.Host)
}

// resolveDatastore returns the datastore resolved for the build, or finds the
// configured one.
func resolveDatastore(state multistep.StateBag, d driver.Driver, name, host string) (driver.Datastore, error) {
	if resolved, ok := state.GetOk("datastore"); ok {
		return resolved.(driver.Datastore), nil
	}
	return d.FindDatastore(name, host)
}

// deleteUploadedNetworkBootCertificate deletes the certificate that this
// plugin uploaded. A certificate the user supplied is never recorded in the
// state, so it is never deleted.
func deleteUploadedNetworkBootCertificate(state multistep.StateBag, datastore, host string) error {
	p, ok := state.GetOk(stateNetworkBootCertPath)
	if !ok {
		return nil
	}
	d := state.Get("driver").(driver.Driver)
	ds, err := resolveDatastore(state, d, datastore, host)
	if err != nil {
		return err
	}
	if err := ds.Delete(p.(string)); err != nil {
		return err
	}
	state.Remove(stateNetworkBootCertPath)
	return nil
}
