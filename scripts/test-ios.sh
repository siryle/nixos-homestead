#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../ios"
device=$(xcrun simctl list devices available -j | python3 -c '
import json, re, sys
def ver_key(rt):
    m = re.search(r"iOS-(\d+)-(\d+)", rt)
    return (int(m.group(1)), int(m.group(2))) if m else (0, 0)
phones = [
    (ver_key(runtime), d["name"], d["udid"])
    for runtime, items in json.load(sys.stdin)["devices"].items() if "iOS-" in runtime
    for d in items if d["name"].startswith("iPhone") and d["isAvailable"]
]
if not phones:
    sys.exit("No iPhone simulator is installed")
phones.sort()
print(phones[-1][2])')
xcodebuild test -project HarborDesk.xcodeproj -scheme HarborDesk \
  -destination "platform=iOS Simulator,id=$device" CODE_SIGNING_ALLOWED=NO
