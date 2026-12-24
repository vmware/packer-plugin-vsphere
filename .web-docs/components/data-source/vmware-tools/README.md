Type: `vsphere-vmware-tools`
Artifact BuilderId: `vsphere.vmware-tools`

This data source finds a VMware Tools release for Windows in the
[Broadcom package repository](https://packages-prod.broadcom.com/tools/) and
returns the URL and checksum of its ISO. Use it to install a specific or the
latest VMware Tools release with the `vsphere-iso` builder.

The data source does not connect to vCenter and does not download the ISO. The
builder downloads the ISO, caches it, and uploads it to the datastore.

Some releases are listed in the repository without an ISO. For `latest` or a
version constraint, the data source skips such a release and uses the next lower
match. For an exact version, it returns an error. If the repository cannot be
reached, the data source returns an error and never selects an older release.

~> **Note:** Pin an exact `version` for production builds. The release selected
by `latest` or a version constraint can change between builds.

~> **Note:** Data sources are evaluated when a build starts. `packer validate`
runs this lookup only with `-evaluate-datasources`; otherwise the outputs are
placeholders, and the `vsphere-iso` builder does not check the `iso_checksum`.

## Limitations

- The Windows ISO must be in `iso_paths`, because `iso_url` is used for the
  VMware Tools ISO. Both ISOs cannot come from URLs in the same build.
- The MD5 checksum detects a corrupt download. It does not protect against a
  compromised server, because the same server provides the checksum and the ISO.
- The system that runs Packer must be able to reach
  `packages-prod.broadcom.com` over HTTPS, even when the ISO is already cached.
  The standard proxy environment variables are honored. For an offline build,
  add a VMware Tools ISO to `iso_paths` instead. That ISO can come from the ESX
  host, a datastore, or a content library.
- Only ISOs for Windows guests are supported. Install `open-vm-tools` from the
  distribution's packages on Linux guests.
- The data source does not install VMware Tools. The unattended setup of the
  guest operating system must run the installer from the ISO.

## Configuration Reference

**Optional:**

<!-- Code generated from the comments of the Config struct in datasource/vmwaretools/data.go; DO NOT EDIT MANUALLY -->

- `version` (string) - The VMware Tools release to find. Defaults to `latest`. One of:
  
    - `latest` - The highest version that has an ISO.
    - An exact version (e.g. `13.1.10`). Returns an error if the release
      has no ISO. Omitted parts are zero, so `13.1` is `13.1.0`.
    - A version constraint (e.g. `~> 12.5` or `>= 12.4, < 13.0`). The
      highest matching version that has an ISO.

- `architecture` (string) - The architecture of the Windows guest operating system. One of `x64` or
  `arm64`. Defaults to `x64`.

<!-- End of code generated from the comments of the Config struct in datasource/vmwaretools/data.go; -->


## Output

<!-- Code generated from the comments of the DatasourceOutput struct in datasource/vmwaretools/data.go; DO NOT EDIT MANUALLY -->

- `iso_url` (string) - The URL of the VMware Tools ISO.

- `iso_checksum` (string) - The MD5 checksum of the ISO as reported by the Broadcom repository
  (`https://packages-prod.broadcom.com/tools`) or `none` if the Broadcom
  repository does not report a checksum.

- `version` (string) - The version of the selected release.

- `build` (string) - The build number of the selected release.

<!-- End of code generated from the comments of the DatasourceOutput struct in datasource/vmwaretools/data.go; -->


## Example Usage

### Build a Windows Template

The builder attaches the VMware Tools ISO from `iso_url` before the Windows ISO
from `iso_paths`. A typical guest then sees:

1. The VMware Tools ISO
2. The Windows ISO
3. The `cd_files` or `cd_content` disc, if one is configured

The VMware Tools ISO is not bootable. On EFI firmware the guest can still stop
at **Press any key to boot from CD or DVD...** for the Windows ISO. That prompt
is short. Send `<spacebar>` immediately and repeat it.

The data source does not install VMware Tools. After Windows Setup finishes,
the guest must run the installer from the Tools ISO, then enable WinRM.

Search several drive letters for the installer. The Windows ISO also contains
`setup.exe`, so identify the Tools disc by a file that exists only there, such
as `VMwareToolsUpgrader.exe` or `Program Files\VMware\VMware Tools`. Current
Windows Tools releases ship `setup.exe`. Older releases may ship `setup64.exe`.

Run the installer from the Tools ISO. Do not copy `setup.exe` to a local
directory first. Pass the MSI arguments as `/v"/qn ..."`. `setup.exe` starts
the installer and can exit before the install finishes, so wait until the
installer processes are gone. Exit codes `0` and `3010` are success. Then
confirm that the `VMTools` service exists. Packer cannot read the guest IP
address until VMware Tools reports it.

Windows Server 2022 and later include inbox `pvscsi` and `vmxnet3` drivers.
Older guests may still need the driver paths from the Tools ISO in
`autounattend.xml`.

```hcl
data "vsphere-vmware-tools" "windows" {
  version      = "13.1.10"
  architecture = "x64"
}

source "vsphere-iso" "windows" {
  vcenter_server = "vc01.example.com"
  username       = "administrator@vsphere.local"
  password       = "VMware1!"
  datacenter     = "dc-01"
  cluster        = "w01-cl01"
  datastore      = "w01-cl01-vsan01"

  vm_name              = "windows-server-2025"
  guest_os_type        = "windows2022srvNext_64Guest"
  firmware             = "efi-secure"
  CPUs                 = 2
  RAM                  = 4096
  cdrom_type           = "sata"
  disk_controller_type = ["pvscsi"]

  storage {
    disk_size             = 102400
    disk_thin_provisioned = true
  }

  network_adapters {
    network      = "VM Network"
    network_card = "vmxnet3"
  }

  # The Windows ISO.
  iso_paths = ["[w01-cl01-vsan01] iso/windows-server-2025.iso"]

  # The VMware Tools ISO.
  iso_url      = data.vsphere-vmware-tools.windows.iso_url
  iso_checksum = data.vsphere-vmware-tools.windows.iso_checksum

  cd_files = ["./autounattend.xml", "./scripts/"]

  boot_order   = "cdrom,disk"
  boot_wait    = "1s"
  boot_command = [
    "<spacebar><wait1s><spacebar><wait1s><spacebar><wait1s><spacebar><wait1s><spacebar>"
  ]
  shutdown_command = "shutdown /s /t 10 /f"

  communicator   = "winrm"
  winrm_username = "packer"
  winrm_password = "VMware1!"
}

build {
  sources = ["source.vsphere-iso.windows"]
}
```

### Stay Within a Release Line

```hcl
data "vsphere-vmware-tools" "windows" {
  version = "~> 12.5"
}
```

The constraint `~> 12.5` allows any 12.x release from 12.5.0. Use `~> 12.5.0` to
allow only 12.5.x releases.

### Find the Latest Release for Windows on Arm

```hcl
data "vsphere-vmware-tools" "windows" {
  architecture = "arm64"
}
```

~> **Note:** The `arm64` lookup is tested, but it has not been tested with a
complete Windows on Arm build.
