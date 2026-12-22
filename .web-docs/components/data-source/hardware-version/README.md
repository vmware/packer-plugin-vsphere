Type: `vsphere-hardware-version`
Artifact BuilderId: `vsphere.hardware-version`

This data source checks which virtual hardware versions a compute cluster or
ESX host supports for creating virtual machines and returns the supported,
default, and latest versions. Use it to fail a build before a virtual machine
is created when the requested `vm_version` is not supported.

The data source queries the environment browser of the cluster, or of the
compute resource that contains the host, and makes no changes to vSphere. A
read-only role is sufficient.

Only hosts that can run new virtual machines are considered: connected,
powered on, and not in maintenance mode. For a cluster, other hosts are
ignored, and a value is reported as supported when at least one eligible host
supports it, because vSphere selects the host when the virtual machine is
created. A cluster with no eligible hosts, or a `host` that is not eligible,
results in an error.

When `vm_version` is set and virtual machines cannot be created with that
version, the data source returns an error that names the cluster or host and
lists the supported versions, for example:

```text
vmx-22 is not supported for creation on cluster w01-cl01; supported: 17, 18, 19, 20, 21
```

~> **Note:** Data sources are evaluated when a build starts. `packer validate`
runs this check only with `-evaluate-datasources`; otherwise the outputs are
placeholders.

## Configuration Reference

**Optional:**

<!-- Code generated from the comments of the Config struct in datasource/hardwareversion/data.go; DO NOT EDIT MANUALLY -->

- `cluster` (string) - The compute cluster to check, by inventory name or path
  (e.g. `w01-cl01` or `/dc-01/host/w01-cl01`). Exactly one of `cluster`
  or `host` is required. Only hosts that are connected, powered on, and
  not in maintenance mode are considered; a value is reported as supported
  when at least one of them supports it.

- `host` (string) - The ESXi host to check, by inventory name or path
  (e.g. `esx-01.example.com`). Exactly one of `cluster` or `host` is
  required. The host must be connected, powered on, and not in maintenance
  mode. Only the hardware versions available on this host are
  considered.

- `vm_version` (uint) - A virtual hardware version to confirm (e.g. `19` for `vmx-19`). When set,
  the data source returns an error if virtual machines cannot be created
  with this version on the cluster or host.

<!-- End of code generated from the comments of the Config struct in datasource/hardwareversion/data.go; -->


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

<!-- Code generated from the comments of the DatasourceOutput struct in datasource/hardwareversion/data.go; DO NOT EDIT MANUALLY -->

- `create_supported_versions` ([]int) - The virtual hardware versions that can be used to create virtual
  machines on the cluster or host, in ascending order.

- `default_version` (int) - The default virtual hardware version for new virtual machines on the
  cluster or host.

- `latest_version` (int) - The highest virtual hardware version that can be used to create virtual
  machines on the cluster or host.

- `vm_version` (int) - The confirmed `vm_version` when set; otherwise `default_version`. Can be
  passed to the `vm_version` option of the builders.

<!-- End of code generated from the comments of the DatasourceOutput struct in datasource/hardwareversion/data.go; -->


## Example Usage

### Confirm a Hardware Version

```hcl
data "vsphere-hardware-version" "check" {
  vcenter_server = "vc01.example.com"
  username       = "administrator@vsphere.local"
  password       = "VMware1!"
  datacenter     = "dc-01"
  cluster        = "w01-cl01"
  vm_version     = 21
}

source "vsphere-iso" "example" {
  vcenter_server = "vc01.example.com"
  username       = "administrator@vsphere.local"
  password       = "VMware1!"
  datacenter     = "dc-01"
  cluster        = "w01-cl01"
  datastore      = "w01-cl01-vsan01"
  vm_name        = "linux-debian"
  guest_os_type  = "debian12_64Guest"
  vm_version     = data.vsphere-hardware-version.check.vm_version
  communicator   = "none"
}

build {
  sources = ["source.vsphere-iso.example"]
}
```

### Use the Latest Supported Version on a Host

```hcl
data "vsphere-hardware-version" "host" {
  vcenter_server = "vc01.example.com"
  username       = "administrator@vsphere.local"
  password       = "VMware1!"
  datacenter     = "dc-01"
  host           = "esx-01.example.com"
}

locals {
  vm_version = data.vsphere-hardware-version.host.latest_version
}
```
