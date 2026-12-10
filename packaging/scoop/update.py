"""Point bucket/twinfm.json at a release: update.py <tag> <SHA256SUMS>.

Run by the release job, so `scoop update twinfm` finds a new version as
soon as it is published.
"""
import json
import re
import sys

tag, sums = sys.argv[1], sys.argv[2]
exe = f"twinfm-{tag}-windows-amd64.exe"
m = re.search(r"^([0-9a-fA-F]{64})\s+\*?" + re.escape(exe) + r"$", open(sums).read(), re.M)
if not m:
    sys.exit(f"{exe} not in {sums}")
path = "bucket/twinfm.json"
man = json.load(open(path, encoding="utf-8"))
man["version"] = tag.removeprefix("v")
arch = man["architecture"]["64bit"]
arch["url"] = f"https://github.com/Gadzhik/twinfm/releases/download/{tag}/{exe}#/twinfm.exe"
arch["hash"] = m.group(1).lower()
with open(path, "w", encoding="utf-8", newline="\n") as f:
    json.dump(man, f, indent=4, ensure_ascii=False)
    f.write("\n")
