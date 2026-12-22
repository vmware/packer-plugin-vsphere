Type: `vsphere-guest-os`
Artifact BuilderId: `vsphere.guest-os`

This data source checks which guest operating system identifiers a compute
cluster or ESX host supports for creating virtual machines with a virtual
hardware version, and returns the recommended settings for a guest operating
system. Use it to fail a build before a virtual machine is created when the
requested `guest_os_type` and `vm_version` combination is not supported.

The data source queries the environment browser of the cluster, or of the
compute resource that contains the host, and makes no changes to vSphere. A
read-only role is sufficient.

Only hosts that can run new virtual machines are considered: connected,
powered on, and not in maintenance mode. For a cluster, other hosts are
ignored, and a value is reported as supported when at least one eligible host
supports it, because vSphere selects the host when the virtual machine is
created. A cluster with no eligible hosts, or a `host` that is not eligible,
results in an error.

The data source returns an error when:

- `vm_version` is set and virtual machines cannot be created with that
  version. The error lists the supported versions.
- `guest_os_type` is set and virtual machines cannot be created with that
  identifier and hardware version. The match is case-sensitive. When an
  identifier differs only by case, the error suggests it (for example,
  `did you mean windows2022srvNext_64Guest?`); otherwise it lists up to five
  similar identifiers.
- `guest_os_type` is set and its support level is not in
  `allowed_support_levels`. The error names the support level.

~> **Note:** Data sources are evaluated when a build starts. `packer validate`
runs this check only with `-evaluate-datasources`; otherwise the outputs are
placeholders.

## Configuration Reference

**Optional:**

<!-- Code generated from the comments of the Config struct in datasource/guestos/data.go; DO NOT EDIT MANUALLY -->

- `cluster` (string) - The compute cluster to check, by inventory name or path
  (e.g. `w01-cl01` or `/dc-01/host/w01-cl01`). Exactly one of `cluster`
  or `host` is required. Only hosts that are connected, powered on, and
  not in maintenance mode are considered; a value is reported as supported
  when at least one of them supports it.

- `host` (string) - The ESXi host to check, by inventory name or path
  (e.g. `esx-01.example.com`). Exactly one of `cluster` or `host` is
  required. The host must be connected, powered on, and not in maintenance
  mode.

- `vm_version` (uint) - The virtual hardware version to check against (e.g. `19` for `vmx-19`).
  Defaults to the default hardware version of the cluster or host. The
  data source returns an error if virtual machines cannot be created with
  this version.

- `guest_os_type` (string) - A guest operating system identifier to confirm
  (e.g. `windows2022srvNext_64Guest`). The match is exact and
  case-sensitive. When set, the data source returns an error if the
  identifier cannot be used to create virtual machines with the hardware
  version, or if its support level is not in `allowed_support_levels`.

- `family` (string) - Filter the returned `guest_os_types` list to one guest operating system
  family (e.g. `windowsGuest`, `linuxGuest`, `darwinGuestFamily`,
  `otherGuestFamily`). Does not affect the `guest_os_type` check.

- `allowed_support_levels` ([]string) - The support levels accepted for `guest_os_type`. Valid values are
  `supported`, `legacy`, `deprecated`, `experimental`, `techPreview`,
  `unsupported`, and `terminated`. Defaults to every level except
  `unsupported` and `terminated`.

<!-- End of code generated from the comments of the Config struct in datasource/guestos/data.go; -->


### Connection Configuration

**Optional:**

<!-- Code generated from the comments of the ConnectConfig struct in builder/vsphere/common/step_connect.go; DO NOT EDIT MANUALLY -->

- `vcenter_server` (string) - The fully qualified domain name or IP address of the vCenter instance.

- `username` (string) - The username to authenticate with the vCenter instance.

- `password` (string) - The password to authenticate with the vCenter instance.

- `insecure_connection` (bool) - Do not validate the certificate of the vCenter instance.
  Defaults to `false`.
  
  -> **Note:** This option is beneficial in scenarios where the certificate
  is self-signed or does not meet standard validation criteria.

- `datacenter` (string) - The name of the datacenter object in the vSphere inventory.
  
  -> **Note:** Required if more than one datacenter object exists in the
  vSphere inventory.

<!-- End of code generated from the comments of the ConnectConfig struct in builder/vsphere/common/step_connect.go; -->


## Output

<!-- Code generated from the comments of the DatasourceOutput struct in datasource/guestos/data.go; DO NOT EDIT MANUALLY -->

- `vm_version` (int) - The virtual hardware version that was checked: `vm_version` when set,
  otherwise the default hardware version of the cluster or host. Can be
  passed to the `vm_version` option of the builders.

- `guest_os_types` ([]string) - The guest operating system identifiers that can be used to create
  virtual machines with the hardware version, filtered by `family` when
  set, in sorted order.

- `guest_os_type` (string) - The confirmed guest operating system identifier. Can be passed to the
  `guest_os_type` option of the builders. Empty when `guest_os_type` is not
  set, as are the remaining outputs.

- `full_name` (string) - The full name of the guest operating system
  (e.g. `Red Hat Enterprise Linux 9 (64-bit)`).

- `family` (string) - The guest operating system family (e.g. `windowsGuest`).

- `support_level` (string) - The support level of the guest operating system (e.g. `supported`).

- `recommended_firmware` (string) - The recommended firmware type (e.g. `efi` or `bios`).

- `firmware` (string) - The recommended firmware as a value for the `firmware` option of the
  builders: `efi-secure` when the recommended firmware is `efi` and UEFI
  Secure Boot is enabled by default (`default_secure_boot`), otherwise
  `efi` or `bios`. Empty when vSphere reports no recommendation, which
  leaves the builder default in place.

- `supported_firmware` ([]string) - The supported firmware types. Empty when `guest_os_type` is not set.

- `recommended_disk_controller` (string) - The recommended disk controller type.

- `recommended_scsi_controller` (string) - The recommended SCSI controller type.

- `recommended_ethernet_card` (string) - The recommended network adapter type.

- `recommended_mem_mb` (int) - The recommended memory size, in MB.

- `recommended_disk_size_mb` (int) - The recommended disk size, in MB.

- `supports_secure_boot` (bool) - Whether UEFI Secure Boot is supported.

- `default_secure_boot` (bool) - Whether UEFI Secure Boot is enabled by default.

- `supports_tpm20` (bool) - Whether a TPM 2.0 device is supported.

- `recommended_tpm20` (bool) - Whether a TPM 2.0 device is recommended.

<!-- End of code generated from the comments of the DatasourceOutput struct in datasource/guestos/data.go; -->


## Example Usage

### Confirm a Guest OS and Hardware Version

```hcl
data "vsphere-guest-os" "check" {
  vcenter_server = "vc01.example.com"
  username       = "administrator@vsphere.local"
  password       = "VMware1!"
  datacenter     = "dc-01"
  cluster        = "w01-cl01"
  vm_version     = 21
  guest_os_type  = "windows2022srvNext_64Guest"
}

source "vsphere-iso" "example" {
  vcenter_server = "vc01.example.com"
  username       = "administrator@vsphere.local"
  password       = "VMware1!"
  datacenter     = "dc-01"
  cluster        = "w01-cl01"
  datastore      = "w01-cl01-vsan01"
  vm_name        = "windows-server-2025"
  guest_os_type  = data.vsphere-guest-os.check.guest_os_type
  vm_version     = data.vsphere-guest-os.check.vm_version
  firmware       = data.vsphere-guest-os.check.firmware
  RAM            = data.vsphere-guest-os.check.recommended_mem_mb
  communicator   = "none"
}

build {
  sources = ["source.vsphere-iso.example"]
}
```

### List Linux Guest OS Identifiers on a Host

```hcl
data "vsphere-guest-os" "linux" {
  vcenter_server = "vc01.example.com"
  username       = "administrator@vsphere.local"
  password       = "VMware1!"
  datacenter     = "dc-01"
  host           = "esx-01.example.com"
  family         = "linuxGuest"
}

locals {
  linux_guest_os_types = data.vsphere-guest-os.linux.guest_os_types
}
```

### Allow Only Fully Supported Guest Operating Systems

```hcl
data "vsphere-guest-os" "strict" {
  vcenter_server         = "vc01.example.com"
  username               = "administrator@vsphere.local"
  password               = "VMware1!"
  datacenter             = "dc-01"
  cluster                = "w01-cl01"
  guest_os_type          = "rhel9_64Guest"
  allowed_support_levels = ["supported"]
}
```
