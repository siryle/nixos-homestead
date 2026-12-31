#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../ios"
device=$(xcrun simctl list devices available -j | python3 -c '
import json,sys
phones=[d for runtime,items in json.load(sys.stdin)["devices"].items() if "iOS-" in runtime
        for d in items if d["name"].startswith("iPhone") and d["isAvailable"]]
if not phones: sys.exit("No iPhone simulator is installed")
print(phones[-1]["udid"])')
xcodebuild test -project HarborDesk.xcodeproj -scheme HarborDesk \
  -destination "platform=iOS Simulator,id=$device" CODE_SIGNING_ALLOWED=NO
