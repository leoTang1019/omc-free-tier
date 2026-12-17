#!/usr/bin/env bash
# Download and verify the Zig toolchain used to link the static AI Studio C++
# runtime libraries on every build target.
set -euo pipefail

destination="${1:?usage: install-zig.sh <destination>}"
zig_version="0.17.0"
zig_archive="${RUNNER_TEMP:-/tmp}/zig-${zig_version}.tar.xz"
zig_sha256="1cbe9df9f27e6b78d14ccbca43b6703a404ef79ef1c463de901d7f088d4e2026"

downloaded=0
for base in \
  "https://zigmirror.com" \
  "https://zig.bcr.ist" \
  "https://zig.chainsafe.dev" \
  "https://ziglang.org/download/${zig_version}"; do
  if curl -fsSL --connect-timeout 10 --speed-time 15 --speed-limit 200000 \
    "${base}/zig-x86_64-linux-${zig_version}.tar.xz" -o "${zig_archive}"; then
    if echo "${zig_sha256}  ${zig_archive}" | sha256sum -c -; then
      downloaded=1
      break
    fi
  fi
  rm -f "${zig_archive}"
done
if [[ "${downloaded}" != "1" ]]; then
  curl -fsSL "https://ziglang.org/download/${zig_version}/zig-x86_64-linux-${zig_version}.tar.xz" -o "${zig_archive}"
fi
echo "${zig_sha256}  ${zig_archive}" | sha256sum -c -
mkdir -p "${destination}"
tar -xJf "${zig_archive}" -C "${destination}" --strip-components=1
echo "Installed Zig ${zig_version} in ${destination}"
