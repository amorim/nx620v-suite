#!/bin/sh
set -eu
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
OUT_WEB="$ROOT/nx-router/assets/bin/nx_netload"
OUT_ANDROID="$ROOT/android/app/src/main/assets/nx_netload"

# Must produce a dynamically linked ELF64 AArch64 musl executable (NEEDED: libc.so)
# so dlopen("libssl.so.1.1") works on the NX620v.
if command -v gcc >/dev/null 2>&1 && command -v patchelf >/dev/null 2>&1; then
  TMP_BIN="/tmp/nx_netload.dyn"
  gcc -no-pie -Os -s -Wall -Wextra -Werror=format-security \
    -fno-asynchronous-unwind-tables -ffunction-sections -fdata-sections \
    -Wl,--gc-sections -Wl,-z,max-page-size=4096 -Wl,--dynamic-linker=/lib/ld-musl-aarch64.so.1 \
    -o "$TMP_BIN" "$ROOT/tools/nx_netload/nx_netload.c" -lpthread -ldl -lm
  patchelf --replace-needed libc.musl-aarch64.so.1 libc.so "$TMP_BIN"
  strip "$TMP_BIN"
  cp "$TMP_BIN" "$OUT_WEB"
  rm -f "$TMP_BIN"
else
  zig cc -target aarch64-linux-musl -mcpu=cortex_a55 -O3 -s -Wall -Wextra \
    -Wl,--dynamic-linker=/lib/ld-musl-aarch64.so.1 \
    -o "$OUT_WEB" "$ROOT/tools/nx_netload/nx_netload.c" -lpthread -ldl
fi
cp "$OUT_WEB" "$OUT_ANDROID"
ls -lh "$OUT_WEB" "$OUT_ANDROID"
