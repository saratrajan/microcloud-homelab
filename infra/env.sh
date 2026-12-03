# Lab settings. Source this in every terminal you use for the runbook:
#   source infra/env.sh
#
# Everything here is safe to publish. Host-specific values (LAN address,
# NIC name, disk serial) live in infra/local.env, which is gitignored.

_env_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

# LXD bridge with NAT. The host is the gateway and also serves the registry.
export LAB_BRIDGE=lxdbr0
export BRIDGE_IP=10.10.10.1
export BRIDGE_CIDR=10.10.10.1/24
export DHCP_RANGE=10.10.10.50-10.10.10.150

# The one Kubernetes VM. Its address is fixed, outside the DHCP range.
export VM_NAME=k8s
export VM_IP=10.10.10.10
export VM_CPU=4
export VM_MEMORY=12GiB
export VM_DISK=60GiB
export K8S_CHANNEL=1.36-classic/stable

# Addresses the Kubernetes load balancer may hand out (one per Traefik).
export LB_RANGE=10.10.10.200-10.10.10.220

# OCI registry on the host, reachable from the host and from the VM.
export REGISTRY=10.10.10.1:5000

export JUJU_CONTROLLER=lxd-ctl
export K8S_CLOUD=ck8s
export SERVICES="travel-flights travel-hotels"
export DORA_PORT=9099

if [ -f "$_env_dir/local.env" ]; then
  set -a
  . "$_env_dir/local.env"
  set +a
else
  echo "infra/local.env is missing: copy infra/local.env.example and fill it in" >&2
fi
unset _env_dir
