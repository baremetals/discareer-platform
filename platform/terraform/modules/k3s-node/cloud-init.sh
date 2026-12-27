#!/usr/bin/env bash
set -euo pipefail

export DEBIAN_FRONTEND=noninteractive
apt-get update -y
apt-get install -y curl ca-certificates iptables-persistent

# OCI Ubuntu images ship with default iptables REJECT rules that block 80/443/6443
# even when OCI NSGs allow them. Insert ACCEPT rules before REJECT and persist.
for port in 80 443 6443 10250; do
  iptables -C INPUT -p tcp --dport "${port}" -j ACCEPT 2>/dev/null || \
    iptables -I INPUT 6 -p tcp --dport "${port}" -j ACCEPT
done
# Allow k3s pod (10.42.0.0/16) & service (10.43.0.0/16) traffic + Flannel VXLAN (8472/udp)
iptables -C INPUT -s 10.42.0.0/16 -j ACCEPT 2>/dev/null || iptables -I INPUT 6 -s 10.42.0.0/16 -j ACCEPT
iptables -C INPUT -s 10.43.0.0/16 -j ACCEPT 2>/dev/null || iptables -I INPUT 6 -s 10.43.0.0/16 -j ACCEPT
iptables -C INPUT -p udp --dport 8472 -j ACCEPT 2>/dev/null || iptables -I INPUT 6 -p udp --dport 8472 -j ACCEPT
netfilter-persistent save

# Discover public IPv4 for k3s API TLS SAN (lets remote kubectl validate TLS cleanly)
PUBLIC_IP=$(curl -4 -fsSL https://api.ipify.org)

# Install CNCF-certified k3s without Traefik (Envoy Gateway owns ports 80/443)
curl -sfL https://get.k3s.io | INSTALL_K3S_EXEC="server \
  --disable traefik \
  --write-kubeconfig-mode 644 \
  --node-name discareer-dev-k3s-1 \
  --tls-san ${PUBLIC_IP}" sh -

# Install Helm for platform controllers (Envoy Gateway, ESO)
curl -fsSL https://raw.githubusercontent.com/helm/helm/main/scripts/get-helm-3 | bash