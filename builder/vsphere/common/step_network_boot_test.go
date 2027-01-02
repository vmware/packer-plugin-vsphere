// © Broadcom. All Rights Reserved.
// The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/hashicorp/packer-plugin-sdk/multistep"
	"github.com/vmware/packer-plugin-vsphere/builder/vsphere/driver"
)

func TestMeetsNetworkBootVersion(t *testing.T) {
	tests := []struct {
		version string
		want    bool
		wantErr bool
	}{
		{"7.0.3", false, false},
		{"7.0.2", false, false},
		{"8.0.0", false, false},
		{"8.0.2", false, false},
		{"8.0.2.00500", false, false},
		{"8.0.3", true, false},
		{"8.0.3.24022510", true, false},
		{"8.0.10", true, false},
		{"8.1.0", true, false},
		{"9.0.0", true, false},
		{"10.0.0", true, false},
		{" 8.0.3 ", true, false},
		{"", false, true},
		{"eight", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.version, func(t *testing.T) {
			got, err := meetsNetworkBootVersion(tt.version)
			if (err != nil) != tt.wantErr {
				t.Fatalf("unexpected error state: %v", err)
			}
			if got != tt.want {
				t.Fatalf("expected %v, got %v", tt.want, got)
			}
		})
	}
}

type networkBootFixture struct {
	state  *multistep.BasicStateBag
	vm     *driver.VirtualMachineMock
	ds     *driver.DatastoreMock
	errBuf *strings.Builder
}

func newNetworkBootFixture() *networkBootFixture {
	f := &networkBootFixture{
		errBuf: new(strings.Builder),
		vm:     &driver.VirtualMachineMock{HostVersionReturn: "8.0.3", GetDirResponse: "vm-dir"},
		ds:     &driver.DatastoreMock{NameReturn: "ds1"},
	}
	f.state = basicStateBag(f.errBuf)
	d := driver.NewMock()
	d.DatastoreMock = f.ds
	f.state.Put("driver", d)
	f.state.Put("vm", f.vm)
	f.state.Put("http_port", 0)
	return f
}

func (f *networkBootFixture) errorString() string {
	if v, ok := f.state.GetOk("error"); ok {
		return v.(error).Error()
	}
	return ""
}

func TestStepNetworkBoot_HTTP(t *testing.T) {
	f := newNetworkBootFixture()
	step := &StepNetworkBoot{Config: &NetworkBootConfig{URL: "http://boot.example.com/grubx64.efi", Protocol: "httpv4"}}

	if action := step.Run(context.Background(), f.state); action != multistep.ActionContinue {
		t.Fatalf("unexpected action %v: %s", action, f.errorString())
	}
	if len(f.vm.AddConfigParamsCalls) != 1 {
		t.Fatalf("expected one AddConfigParams call, got %d", len(f.vm.AddConfigParamsCalls))
	}
	want := map[string]string{"networkBootProtocol": "httpv4", "networkBootUri": "http://boot.example.com/grubx64.efi"}
	got := f.vm.AddConfigParamsCalls[0]
	if len(got) != len(want) {
		t.Fatalf("expected exactly %v, got %v", want, got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("expected %s=%q, got %q", k, v, got[k])
		}
	}
	if f.ds.UploadFileCalled {
		t.Fatal("http must not upload a certificate")
	}
	if _, ok := f.state.GetOk("network_boot_cert_path"); ok {
		t.Fatal("no certificate path expected")
	}
	if _, ok := f.state.GetOk("network_boot_applied"); !ok {
		t.Fatal("expected network_boot_applied in state")
	}
}

func TestStepNetworkBoot_HTTPSDatastoreCertificate(t *testing.T) {
	f := newNetworkBootFixture()
	step := &StepNetworkBoot{Config: &NetworkBootConfig{URL: "https://boot.example.com/grubx64.efi", Protocol: "httpv4", CACertificate: "[cas] certs/ca.der"}}

	if action := step.Run(context.Background(), f.state); action != multistep.ActionContinue {
		t.Fatalf("unexpected action %v: %s", action, f.errorString())
	}
	got := f.vm.AddConfigParamsCalls[0]
	if got["uefi.tls.CaCertificateDefault.present"] != "TRUE" {
		t.Fatalf("expected the certificate to be marked present: %v", got)
	}
	if got["uefi.tls.CaCertificateDefault.file0"] != "/vmfs/volumes/cas/certs/ca.der" {
		t.Fatalf("unexpected certificate path: %v", got)
	}
	if f.ds.UploadFileCalled {
		t.Fatal("a datastore certificate must not be uploaded")
	}
	if _, ok := f.state.GetOk("network_boot_cert_path"); ok {
		t.Fatal("a user-supplied certificate must not be recorded for deletion")
	}

	// Even on cancel, a user-supplied certificate is never deleted.
	f.state.Put(multistep.StateCancelled, true)
	step.Cleanup(f.state)
	if f.ds.DeleteCalled {
		t.Fatal("a user-supplied certificate must never be deleted")
	}
}

func TestStepNetworkBoot_HTTPSLocalCertificateUpload(t *testing.T) {
	_, pemBytes := testCert(t)
	cert := writeTemp(t, "ca.pem", pemBytes)

	f := newNetworkBootFixture()
	step := &StepNetworkBoot{
		Config:                     &NetworkBootConfig{URL: "https://boot.example.com/grubx64.efi", Protocol: "httpv4", CACertificate: cert},
		Host:                       "esx1",
		SetHostForDatastoreUploads: true,
	}

	if action := step.Run(context.Background(), f.state); action != multistep.ActionContinue {
		t.Fatalf("unexpected action %v: %s", action, f.errorString())
	}
	if !f.ds.UploadFileCalled {
		t.Fatal("expected the certificate to be uploaded")
	}
	if !strings.HasPrefix(f.ds.UploadFileDst, "vm-dir/packer-network-boot-") || !strings.HasSuffix(f.ds.UploadFileDst, ".der") {
		t.Fatalf("unexpected upload destination %q", f.ds.UploadFileDst)
	}
	if f.ds.UploadFileHost != "esx1" || !f.ds.UploadFileSetHost {
		t.Fatal("expected the host settings to be passed to the upload")
	}
	got := f.vm.AddConfigParamsCalls[0]
	if got["uefi.tls.CaCertificateDefault.file0"] != "/vmfs/volumes/ds1/"+f.ds.UploadFileDst {
		t.Fatalf("unexpected certificate path %q", got["uefi.tls.CaCertificateDefault.file0"])
	}
	if p, _ := f.state.GetOk("network_boot_cert_path"); p != f.ds.UploadFileDst {
		t.Fatalf("expected the upload path in state, got %v", p)
	}
}

func TestStepNetworkBoot_CancelDeletesUploadedCertificate(t *testing.T) {
	f := newNetworkBootFixture()
	f.state.Put("network_boot_cert_path", "vm-dir/packer-network-boot-abc.der")
	step := &StepNetworkBoot{Config: &NetworkBootConfig{}}

	step.Cleanup(f.state)
	if f.ds.DeleteCalled {
		t.Fatal("nothing must be deleted on success")
	}

	f.state.Put(multistep.StateCancelled, true)
	step.Cleanup(f.state)
	if !f.ds.DeleteCalled || f.ds.DeletePath != "vm-dir/packer-network-boot-abc.der" {
		t.Fatalf("expected the uploaded certificate to be deleted, got %q", f.ds.DeletePath)
	}
}

func TestStepNetworkBoot_PackerHTTPServer(t *testing.T) {
	tests := []struct {
		name string
		ip   string
		want string
	}{
		{"ipv4", "192.0.2.5", "http://192.0.2.5:8123/EFI/BOOT/grubx64.efi"},
		{"ipv6", "2001:db8::5", "http://[2001:db8::5]:8123/EFI/BOOT/grubx64.efi"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newNetworkBootFixture()
			f.state.Put("http_port", 8123)
			f.state.Put("http_bind_address", tt.ip)
			step := &StepNetworkBoot{Config: &NetworkBootConfig{URL: "http://{{ .HTTPIP }}:{{ .HTTPPort }}/EFI/BOOT/grubx64.efi", Protocol: "httpv4"}}

			if action := step.Run(context.Background(), f.state); action != multistep.ActionContinue {
				t.Fatalf("unexpected action %v: %s", action, f.errorString())
			}
			if got := f.vm.AddConfigParamsCalls[0]["networkBootUri"]; got != tt.want {
				t.Fatalf("expected %q, got %q", tt.want, got)
			}
		})
	}
}

func TestStepNetworkBoot_PackerHTTPServerNotRunning(t *testing.T) {
	f := newNetworkBootFixture()
	step := &StepNetworkBoot{Config: &NetworkBootConfig{URL: "http://{{ .HTTPIP }}:{{ .HTTPPort }}/a.efi", Protocol: "httpv4"}}

	if action := step.Run(context.Background(), f.state); action != multistep.ActionHalt {
		t.Fatalf("expected halt, got %v", action)
	}
	if !strings.Contains(f.errorString(), "HTTP server is not running") {
		t.Fatalf("unexpected error: %s", f.errorString())
	}
	if len(f.vm.AddConfigParamsCalls) != 0 {
		t.Fatal("no settings must be written")
	}
}

func TestStepNetworkBoot_Halts(t *testing.T) {
	_, pemBytes := testCert(t)
	cert := writeTemp(t, "ca.pem", pemBytes)
	httpCfg := &NetworkBootConfig{URL: "http://boot.example.com/a.efi", Protocol: "httpv4"}

	tests := []struct {
		name    string
		mutate  func(f *networkBootFixture)
		cfg     *NetworkBootConfig
		wantErr string
	}{
		{"host 7.0.3", func(f *networkBootFixture) { f.vm.HostVersionReturn = "7.0.3" }, httpCfg, "requires ESXi 8.0.3 or later; the host is 7.0.3"},
		{"host 8.0.2", func(f *networkBootFixture) { f.vm.HostVersionReturn = "8.0.2" }, httpCfg, "the host is 8.0.2"},
		{"settings not stored", func(f *networkBootFixture) {
			f.vm.DropExtraConfigKeys = map[string]bool{"networkBootUri": true}
		}, httpCfg, `network_boot setting "networkBootUri" was not applied`},
		{"tls setting not stored", func(f *networkBootFixture) {
			f.vm.DropExtraConfigKeys = map[string]bool{"uefi.tls.CaCertificateDefault.present": true}
		}, &NetworkBootConfig{URL: "https://b.example.com/a.efi", Protocol: "httpv4", CACertificate: "[d] c/ca.der"}, "uefi.tls.CaCertificateDefault.present"},
		{"write error", func(f *networkBootFixture) { f.vm.AddConfigParamsErr = errors.New("boom") }, httpCfg, "boom"},
		{"read-back error", func(f *networkBootFixture) { f.vm.GetExtraConfigErr = errors.New("no read") }, httpCfg, "no read"},
		{"upload error", func(f *networkBootFixture) { f.ds.UploadFileErr = errors.New("upload failed") },
			&NetworkBootConfig{URL: "https://b.example.com/a.efi", Protocol: "httpv4", CACertificate: cert}, "upload failed"},
		{"get dir error", func(f *networkBootFixture) { f.vm.GetDirErr = errors.New("no dir") },
			&NetworkBootConfig{URL: "https://b.example.com/a.efi", Protocol: "httpv4", CACertificate: cert}, "no dir"},
		{"missing local certificate", func(f *networkBootFixture) {},
			&NetworkBootConfig{URL: "https://b.example.com/a.efi", Protocol: "httpv4", CACertificate: "/nonexistent/ca.pem"}, "error reading certificate"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newNetworkBootFixture()
			tt.mutate(f)
			step := &StepNetworkBoot{Config: tt.cfg}
			if action := step.Run(context.Background(), f.state); action != multistep.ActionHalt {
				t.Fatalf("expected halt, got %v", action)
			}
			if !strings.Contains(f.errorString(), tt.wantErr) {
				t.Fatalf("expected an error containing %q, got %q", tt.wantErr, f.errorString())
			}
			if _, ok := f.state.GetOk("network_boot_applied"); ok {
				t.Fatal("network_boot_applied must not be set on failure")
			}
		})
	}
}

func TestStepNetworkBoot_UnknownHostVersionWarns(t *testing.T) {
	for name, mutate := range map[string]func(*networkBootFixture){
		"version unavailable": func(f *networkBootFixture) { f.vm.HostVersionErr = errors.New("no host") },
		"version unparsable":  func(f *networkBootFixture) { f.vm.HostVersionReturn = "weird" },
	} {
		t.Run(name, func(t *testing.T) {
			f := newNetworkBootFixture()
			mutate(f)
			step := &StepNetworkBoot{Config: &NetworkBootConfig{URL: "http://boot.example.com/a.efi", Protocol: "httpv4"}}
			if action := step.Run(context.Background(), f.state); action != multistep.ActionContinue {
				t.Fatalf("expected continue, got %v: %s", action, f.errorString())
			}
		})
	}
}

func TestStepRemoveNetworkBoot(t *testing.T) {
	cfg := &NetworkBootConfig{}

	t.Run("no network boot means no action", func(t *testing.T) {
		f := newNetworkBootFixture()
		if action := (&StepRemoveNetworkBoot{Config: cfg}).Run(context.Background(), f.state); action != multistep.ActionContinue {
			t.Fatalf("unexpected action %v", action)
		}
		if f.vm.ReconfigureCalled || f.ds.DeleteCalled {
			t.Fatal("nothing must happen without network_boot")
		}
	})

	t.Run("clears only the managed settings", func(t *testing.T) {
		f := newNetworkBootFixture()
		f.vm.ExtraConfig = map[string]string{
			"networkBootProtocol":                   "httpv4",
			"networkBootUri":                        "http://boot.example.com/a.efi",
			"uefi.tls.CaCertificateDefault.present": "TRUE",
			"uefi.tls.CaCertificateDefault.file0":   "/vmfs/volumes/ds/ca.der",
			"disk.EnableUUID":                       "TRUE",
		}
		f.state.Put("network_boot_applied", true)

		if action := (&StepRemoveNetworkBoot{Config: cfg}).Run(context.Background(), f.state); action != multistep.ActionContinue {
			t.Fatalf("unexpected action %v: %s", action, f.errorString())
		}
		if len(f.vm.ExtraConfig) != 1 || f.vm.ExtraConfig["disk.EnableUUID"] != "TRUE" {
			t.Fatalf("expected only the unrelated setting to remain: %v", f.vm.ExtraConfig)
		}
		if len(f.vm.ReconfigureSpec.ExtraConfig) != 4 {
			t.Fatalf("expected four keys to be cleared, got %d", len(f.vm.ReconfigureSpec.ExtraConfig))
		}
		if _, ok := f.state.GetOk("network_boot_applied"); ok {
			t.Fatal("expected network_boot_applied to be removed")
		}
	})

	t.Run("deletes an uploaded certificate", func(t *testing.T) {
		f := newNetworkBootFixture()
		f.state.Put("network_boot_applied", true)
		f.state.Put("network_boot_cert_path", "vm-dir/packer-network-boot-abc.der")

		if action := (&StepRemoveNetworkBoot{Config: cfg}).Run(context.Background(), f.state); action != multistep.ActionContinue {
			t.Fatalf("unexpected action %v: %s", action, f.errorString())
		}
		if !f.ds.DeleteCalled || f.ds.DeletePath != "vm-dir/packer-network-boot-abc.der" {
			t.Fatalf("expected the uploaded certificate to be deleted, got %q", f.ds.DeletePath)
		}
		if _, ok := f.state.GetOk("network_boot_cert_path"); ok {
			t.Fatal("expected the certificate path to be removed from state")
		}
	})

	t.Run("keeps a user-supplied certificate", func(t *testing.T) {
		f := newNetworkBootFixture()
		f.state.Put("network_boot_applied", true)
		if action := (&StepRemoveNetworkBoot{Config: cfg}).Run(context.Background(), f.state); action != multistep.ActionContinue {
			t.Fatalf("unexpected action %v", action)
		}
		if f.ds.DeleteCalled {
			t.Fatal("nothing must be deleted when the plugin did not upload a certificate")
		}
	})

	t.Run("certificate delete failure only warns", func(t *testing.T) {
		f := newNetworkBootFixture()
		f.ds.DeleteErr = errors.New("locked")
		f.state.Put("network_boot_applied", true)
		f.state.Put("network_boot_cert_path", "vm-dir/packer-network-boot-abc.der")
		f.vm.ExtraConfig = map[string]string{"networkBootUri": "x"}

		if action := (&StepRemoveNetworkBoot{Config: cfg}).Run(context.Background(), f.state); action != multistep.ActionContinue {
			t.Fatalf("a delete failure must not halt: %s", f.errorString())
		}
		if len(f.vm.ExtraConfig) != 0 {
			t.Fatal("settings must still be cleared")
		}
	})

	t.Run("halts when a setting cannot be cleared", func(t *testing.T) {
		f := newNetworkBootFixture()
		f.vm.ExtraConfig = map[string]string{"networkBootUri": "http://boot.example.com/a.efi"}
		f.vm.ReconfigureError = errors.New("reconfigure failed")
		f.state.Put("network_boot_applied", true)

		if action := (&StepRemoveNetworkBoot{Config: cfg}).Run(context.Background(), f.state); action != multistep.ActionHalt {
			t.Fatalf("expected halt, got %v", action)
		}
		if !strings.Contains(f.errorString(), "failed to clear network_boot settings") {
			t.Fatalf("unexpected error: %s", f.errorString())
		}
	})

	t.Run("halts when a setting remains after clearing", func(t *testing.T) {
		f := newNetworkBootFixture()
		f.vm.ExtraConfig = map[string]string{"networkBootUri": "http://boot.example.com/a.efi"}
		f.vm.DropExtraConfigKeys = map[string]bool{"networkBootUri": true} // writes are ignored
		f.state.Put("network_boot_applied", true)

		if action := (&StepRemoveNetworkBoot{Config: cfg}).Run(context.Background(), f.state); action != multistep.ActionHalt {
			t.Fatalf("expected halt, got %v", action)
		}
		if !strings.Contains(f.errorString(), `"networkBootUri" is still set`) {
			t.Fatalf("unexpected error: %s", f.errorString())
		}
		if f.ds.DeleteCalled {
			t.Fatal("the certificate must not be deleted when the build halts here")
		}
	})

	t.Run("halts when read-back fails", func(t *testing.T) {
		f := newNetworkBootFixture()
		f.vm.GetExtraConfigErr = errors.New("no read")
		f.state.Put("network_boot_applied", true)
		if action := (&StepRemoveNetworkBoot{Config: cfg}).Run(context.Background(), f.state); action != multistep.ActionHalt {
			t.Fatalf("expected halt, got %v", action)
		}
	})
}
