# =============================================================================
# main.tf — Totem Finder DEV/TEST LXC on Proxmox
#
# A disposable sandbox to build and iterate on totemd. Provisions an
# unprivileged Debian LXC and installs the full toolchain (Go, Node.js, Python,
# sqlite3, build tools) via bootstrap-dev.sh. It runs NO application — you SSH in
# and build/test by hand. Destroy + re-apply to get a clean box in minutes.
#
#   terraform apply   -var-file=../env/dev.tfvars     # create
#   terraform destroy -var-file=../env/dev.tfvars     # nuke
#   (re-apply to rebuild — nothing on this box is precious)
# =============================================================================

terraform {
  required_version = ">= 1.10.0" # ephemeral variables

  required_providers {
    proxmox = {
      source  = "Telmate/proxmox"
      version = "3.0.2-rc04"
    }
  }
}

provider "proxmox" {
  pm_api_url          = local.proxmox_api_url
  pm_tls_insecure     = var.pm_tls_insecure
  pm_api_token_id     = var.pm_api_token_id
  pm_api_token_secret = var.pm_api_token_secret
}

locals {
  proxmox_api_url = var.pm_api_url != "" ? var.pm_api_url : format("https://%s:8006/api2/json", var.proxmox_host_ip)

  container_ip = var.container_ip != "" ? var.container_ip : (
    (var.ip_address != "" && lower(var.ip_address) != "dhcp")
    ? try(regex("^([0-9.]+)", var.ip_address)[0], "")
    : ""
  )

  container_cidr = (
    (var.ip_address != "" && lower(var.ip_address) != "dhcp")
    ? var.ip_address
    : (local.container_ip != "" ? format("%s/%s", local.container_ip, var.container_prefix) : "dhcp")
  )

  ssh_host   = var.ssh_host != "" ? var.ssh_host : local.container_ip
  config_dir = abspath("${path.module}/../configuration")
}

resource "proxmox_lxc" "totem_dev" {
  target_node = var.target_node
  vmid        = var.vmid
  hostname    = var.hostname

  ostemplate = var.ostemplate
  # root password is set by terraform_data.root_password (below) so it never lands in state.
  lifecycle {
    ignore_changes = [password]
  }
  start      = true
  onboot     = var.onboot # dev: false (scratch box); prod: true (auto-start on host reboot)

  # Pure-Go build needs no special capabilities, so keep it unprivileged.
  unprivileged = true

  cores  = var.cores
  memory = var.memory
  swap   = var.swap

  rootfs {
    storage = var.rootfs_storage
    size    = var.rootfs_size
  }

  network {
    name   = "eth0"
    bridge = var.bridge
    ip     = local.container_cidr
    gw     = var.gateway
  }

  ssh_public_keys = file(var.ssh_public_key_path)

  connection {
    type    = "ssh"
    host    = local.ssh_host
    user    = "root"
    agent   = true
    timeout = "15m"
  }

  # Install the dev toolchain (Go, Node, Python, sqlite3, build-essential, git).
  provisioner "file" {
    source      = "${local.config_dir}/bootstrap-dev.sh"
    destination = "/tmp/bootstrap-dev.sh"
  }

  provisioner "remote-exec" {
    inline = [
      "chmod +x /tmp/bootstrap-dev.sh",
      "/tmp/bootstrap-dev.sh '${var.go_version}' '${var.node_major}' '${var.timezone}' '${var.public_host}' '${var.db_key}'",
      "rm -f /tmp/bootstrap-dev.sh",
    ]
  }
}

# -----------------------------------------------------------------------------
# Root password, set over SSH instead of via proxmox_lxc.password.
# var.root_password is ephemeral: Terraform never writes it to state or plan.
# Bump var.root_password_version to rotate.
# -----------------------------------------------------------------------------
resource "terraform_data" "root_password" {
  triggers_replace = [proxmox_lxc.totem_dev.id, var.root_password_version]

  connection {
    type    = "ssh"
    host    = local.ssh_host
    user    = "root"
    agent   = true
    timeout = "15m"
  }

  provisioner "file" {
    content     = "root:${var.root_password}"
    destination = "/root/.pw.tmp"
  }

  provisioner "remote-exec" {
    inline = ["chpasswd < /root/.pw.tmp && shred -u /root/.pw.tmp"]
  }
}
