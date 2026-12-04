from pathlib import Path
import json
import re

root = Path(__file__).resolve().parents[1]
for folder in (root, root / "packaging/omarchy"):
    m = json.loads((folder / "manifest.json").read_text())
    assert type(m["schemaVersion"]) is int and m["schemaVersion"] == 1
    assert re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._-]*", m["id"])
    assert not m["id"].startswith("omarchy.") and ".." not in m["id"]
    assert m["kinds"] == ["bar-widget"]
    assert m["barWidget"]["defaultSection"] in ("left", "center", "right")
    path = Path(m["entryPoints"]["barWidget"])
    assert not path.is_absolute() and ".." not in str(path)
    assert (folder / path).is_file() and not (folder / path).is_symlink()
    assert m["version"] == (root / "VERSION").read_text().strip()
print("Plugin manifests structurally valid")
