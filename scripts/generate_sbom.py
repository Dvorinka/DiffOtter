#!/usr/bin/env python3
"""Generate a deterministic CycloneDX 1.5 SBOM for Go and web dependencies."""
import datetime
import json
import pathlib
import subprocess
import sys

out_path = pathlib.Path(sys.argv[1] if len(sys.argv) > 1 else ".cache/diffotter-sbom.cdx.json")
version = sys.argv[2] if len(sys.argv) > 2 else "2.1.0"
out_path.parent.mkdir(parents=True, exist_ok=True)

mods = []
raw = subprocess.check_output(["go", "list", "-m", "-json", "all"], text=True)
dec = json.JSONDecoder()
i = 0
while i < len(raw):
    while i < len(raw) and raw[i].isspace():
        i += 1
    if i >= len(raw):
        break
    obj, i = dec.raw_decode(raw, i)
    if not obj.get("Main"):
        ver = obj.get("Version", "")
        mods.append({
            "type": "library",
            "name": obj["Path"],
            "version": ver,
            "purl": f"pkg:golang/{obj['Path']}@{ver}" if ver else f"pkg:golang/{obj['Path']}",
        })

pkg = json.loads(pathlib.Path("web/package.json").read_text())
for section in ("dependencies", "devDependencies"):
    for name, spec in pkg.get(section, {}).items():
        ver = spec.lstrip("^~")
        mods.append({
            "type": "library",
            "name": name,
            "version": ver,
            "purl": f"pkg:npm/{name}@{ver}",
        })

doc = {
    "bomFormat": "CycloneDX",
    "specVersion": "1.5",
    "version": 1,
    "metadata": {
        "timestamp": datetime.datetime.now(datetime.timezone.utc).isoformat(),
        "component": {"type": "application", "name": "diffotter", "version": version},
    },
    "components": sorted(mods, key=lambda c: c["purl"]),
}
out_path.write_text(json.dumps(doc, indent=2) + "\n")
print(f"sbom: wrote {len(mods)} components to {out_path}")
