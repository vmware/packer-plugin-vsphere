# © Broadcom. All Rights Reserved.
# The term "Broadcom" refers to Broadcom Inc. and/or its subsidiaries.
# SPDX-License-Identifier: MPL-2.0

// Minimum Version: vSphere 8.0 Update 3 (ESX 8.0.3)
//
// Boots a RHEL-family 9 installer from a URL, with no ISO and no boot_command.
//
// Prepare the web server content:
//   1. Copy the contents of the RHEL-family 9 DVD, including `.treeinfo`, to the
//      `http/rhel9/` directory of this example, or to a web server you run.
//   2. Replace `rhel9/EFI/BOOT/grub.cfg` with the `grub.cfg` in this directory,
//      after setting `SERVER` to the address of the machine running Packer.
//
// This example uses the HTTP server that Packer starts. Because `grub.cfg` is a
// static file, set `http_ip` and use one port (`http_port_min` equal to
// `http_port_max`) so the address in `grub.cfg` is known in advance.

packer {
  required_plugins {
    vsphere = {
      version = "~> 2"
      source  = "github.com/vmware/vsphere"
    }
  }
}

variable "vm_name_prefix" {
  type        = string
  default     = "rhel9-network-boot"
  description = "Prefix for naming the virtual machine."
}

variable "username" {
  type        = string
  default     = "administrator@vsphere.local"
  sensitive   = true
  description = "The username for authenticating with the vCenter instance."
}

variable "password" {
  type        = string
  default     = "VMw@re1!"
  sensitive   = true
  description = "The password for authenticating with the vCenter instance."
}

variable "vcenter_server" {
  type        = string
  default     = "vc01.example.com"
  description = "The vCenter instance used for managing the ESX host."
}

variable "host" {
  type        = string
  default     = "esx01.example.com"
  description = "The ESX host where the virtual machine will be built."
}

variable "datastore" {
  type        = string
  default     = "local-ssd01-esx01"
  description = "The datastore for the virtual machine."
}

variable "insecure_connection" {
  type        = bool
  default     = true
  description = "Set to true to allow insecure connections to the vCenter instance."
}

variable "http_ip" {
  type        = string
  default     = "192.168.1.10"
  description = "The address of the machine running Packer, reachable from the virtual machine."
}

variable "http_port" {
  type        = number
  default     = 8080
  description = "The port for the HTTP server. Must match `grub.cfg`."
}

source "vsphere-iso" "rhel-network-boot" {
  vcenter_server      = var.vcenter_server
  username            = var.username
  password            = var.password
  insecure_connection = var.insecure_connection

  host      = var.host
  datastore = var.datastore

  vm_name       = "${var.vm_name_prefix}-${formatdate("YYYYMMDD-hhmm", timestamp())}"
  guest_os_type = "rhel9_64Guest"
  firmware      = "efi"
  CPUs          = 2
  RAM           = 4096

  network_adapters {
    network      = "VM Network"
    network_card = "vmxnet3"
  }

  storage {
    disk_size             = 20480
    disk_thin_provisioned = true
  }

  // The firmware boots from the URL, so there is no iso_url, iso_paths or boot_command.
  network_boot {
    // Point to grubx64.efi, not the shim (BOOTX64.EFI).
    url = "http://{{ .HTTPIP }}:{{ .HTTPPort }}/rhel9/EFI/BOOT/grubx64.efi"
  }

  http_directory = "http"
  http_ip        = var.http_ip
  http_port_min  = var.http_port
  http_port_max  = var.http_port

  // The installer fetches packages over the network, and the boot files are
  // large, so allow plenty of time. Anaconda powers the machine off when done.
  communicator     = "none"
  shutdown_timeout = "90m"
}

build {
  sources = ["source.vsphere-iso.rhel-network-boot"]
}
