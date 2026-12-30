#!/usr/bin/env python3
"""Build a single-layer OCI image archive from a static Linux binary.

No Docker daemon or external registry required; the resulting tar can be
loaded directly into containerd with `ctr -n k8s.io images import`.
"""
import hashlib
import io
import json
import os
import sys
import tarfile
import time


def blob(data: bytes) -> tuple[dict, bytes]:
    digest = "sha256:" + hashlib.sha256(data).hexdigest()
    return digest, data


def main() -> None:
    if len(sys.argv) < 4:
        raise SystemExit("usage: oci_pack.py <binary> <image_ref> <output.tar> [ENV=VALUE ...]")
    binary, ref, out = sys.argv[1], sys.argv[2], sys.argv[3]
    envs = sys.argv[4:]
    if not os.path.isfile(binary):
        raise SystemExit("binary not found: " + binary)

    with open(binary, "rb") as f:
        payload = f.read()

    layer_buf = io.BytesIO()
    with tarfile.open(fileobj=layer_buf, mode="w") as tf:
        info = tarfile.TarInfo("app")
        info.size = len(payload)
        info.mode = 0o755
        info.mtime = 0
        tf.addfile(info, io.BytesIO(payload))
    layer_uncompressed = layer_buf.getvalue()
    layer_gz_buf = io.BytesIO()
    with tarfile.open(fileobj=layer_gz_buf, mode="w:gz") as tf:
        info = tarfile.TarInfo("app")
        info.size = len(payload)
        info.mode = 0o755
        info.mtime = 0
        tf.addfile(info, io.BytesIO(payload))
    layer_compressed = layer_gz_buf.getvalue()

    diff_id = "sha256:" + hashlib.sha256(layer_uncompressed).hexdigest()
    config = {
        "created": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "architecture": "amd64",
        "os": "linux",
        "config": {
            "Entrypoint": ["/app"],
            "Env": envs,
            "WorkingDir": "/",
        },
        "rootfs": {"type": "layers", "diff_ids": [diff_id]},
    }
    config_bytes = json.dumps(config, separators=(",", ":")).encode()
    config_digest, config_blob = blob(config_bytes)
    layer_digest, layer_blob = blob(layer_compressed)

    manifest = {
        "schemaVersion": 2,
        "mediaType": "application/vnd.oci.image.manifest.v1+json",
        "config": {
            "mediaType": "application/vnd.oci.image.config.v1+json",
            "digest": config_digest,
            "size": len(config_blob),
        },
        "layers": [
            {
                "mediaType": "application/vnd.oci.image.layer.v1.tar+gzip",
                "digest": layer_digest,
                "size": len(layer_blob),
            }
        ],
    }
    manifest_bytes = json.dumps(manifest, separators=(",", ":")).encode()
    manifest_digest, manifest_blob = blob(manifest_bytes)

    index = {
        "schemaVersion": 2,
        "manifests": [
            {
                "mediaType": "application/vnd.oci.image.manifest.v1+json",
                "digest": manifest_digest,
                "size": len(manifest_blob),
                "annotations": {"org.opencontainers.image.ref.name": ref},
            }
        ],
    }
    with tarfile.open(out, "w") as tf:
        for name, data in [
            ("oci-layout", b'{"imageLayoutVersion":"1.0.0"}'),
            ("index.json", json.dumps(index, separators=(",", ":")).encode()),
            ("blobs/" + config_digest.replace("sha256:", ""), config_blob),
            ("blobs/" + layer_digest.replace("sha256:", ""), layer_blob),
            ("blobs/" + manifest_digest.replace("sha256:", ""), manifest_blob),
        ]:
            info = tarfile.TarInfo(name)
            info.size = len(data)
            info.mode = 0o644
            info.mtime = 0
            tf.addfile(info, io.BytesIO(data))
    print(f"built {out} ref={ref} digest={manifest_digest} size={os.path.getsize(out)}")


if __name__ == "__main__":
    main()
