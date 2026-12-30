#!/usr/bin/env python3
"""Render a secret-bearing cloud-init file on the controller host."""
import argparse
import base64
import ipaddress
import json
import os
from pathlib import Path
import re
import subprocess

p = argparse.ArgumentParser()
p.add_argument("--config", required=True)
p.add_argument("--ca", required=True)
p.add_argument("--server", required=True)
p.add_argument("--name", required=True)
p.add_argument("--ip", required=True)
p.add_argument("--arch", choices=("amd64", "arm64"), default="amd64")
p.add_argument("--output", required=True)
a = p.parse_args()
if not a.server.startswith("https://") or not re.fullmatch(r"[a-z0-9][a-z0-9.-]*", a.name):
    p.error("HTTPS server and valid node name required")
if a.ip != "auto":
    ipaddress.ip_address(a.ip)
out = Path(a.output)
if out.exists():
    p.error("output already exists")
ca = Path(a.ca).read_bytes()
deploy = Path(__file__).resolve().parent

def controller(*args):
    return json.loads(subprocess.check_output(["controller", *args, "-f", a.config]))

sha = controller("artifact", "info", "--arch", a.arch)["sha256"]
token = controller("bootstrap-token", "create", "--ttl", "30m")["token"]
files = {
    "/etc/kube-fleet/bootstrap/server": (a.server.rstrip("/").encode(), "0600"),
    "/etc/kube-fleet/bootstrap/arch": (a.arch.encode(), "0600"),
    "/etc/kube-fleet/bootstrap/sha256": (sha.encode(), "0600"),
    "/etc/kube-fleet/bootstrap/name": (a.name.encode(), "0600"),
    "/etc/kube-fleet/bootstrap/ip": (a.ip.encode(), "0600"),
    "/etc/kube-fleet/bootstrap/ca.crt": (ca, "0600"),
    "/etc/kube-fleet/bootstrap/token": (token.encode(), "0600"),
    "/usr/local/sbin/kube-fleet-bootstrap": ((deploy / "bootstrap-agent.sh").read_bytes(), "0700"),
    "/etc/systemd/system/kube-fleet-bootstrap.service": ((deploy / "bootstrap-agent.service").read_bytes(), "0644"),
    "/etc/systemd/system/kube-fleet-agent.service": ((deploy / "agent.service").read_bytes(), "0644"),
}
lines = ["#cloud-config", "write_files:"]
for path, (data, mode) in files.items():
    lines.extend(["  - path: " + json.dumps(path), "    permissions: " + json.dumps(mode),
                  "    encoding: b64", "    content: " + base64.b64encode(data).decode()])
lines.extend(["runcmd:", "  - [systemctl, daemon-reload]",
              "  - [systemctl, enable, --now, --no-block, kube-fleet-bootstrap.service]"])
fd = os.open(out, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
with os.fdopen(fd, "w") as f:
    f.write("\n".join(lines) + "\n")
print("Created", out, "(contains a short-lived bootstrap token)")
