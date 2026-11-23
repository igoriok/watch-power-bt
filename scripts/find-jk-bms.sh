#!/usr/bin/env bash
# Scans for BLE devices and prints the MAC address and name of those that look like a JK BMS:
# the name starts with "JK" or the device advertises the 0xffe0 service.
#
# Usage: find-jk-bms.sh [scan-seconds]   (default 15)
set -euo pipefail

duration="${1:-15}"
service="0000ffe0-0000-1000-8000-00805f9b34fb"

echo "Scanning for ${duration}s..." >&2

bluetoothctl --timeout "$duration" scan on > /dev/null

found=0

while read -r _ mac name; do

	info="$(bluetoothctl info "$mac" 2>/dev/null || true)"

	if [[ "${name^^}" == JK* ]] || grep -qi "$service" <<< "$info"; then
		echo "$mac $name"
		found=1
	fi
done < <(bluetoothctl devices)

if [[ "$found" -eq 0 ]]; then
	echo "No JK BMS found. Disconnect the phone app and try again." >&2
	exit 1
fi
