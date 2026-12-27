#!/bin/sh
set -eu
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
OUT_WEB="$ROOT/web/backend/bin/nx_netload"
OUT_ANDROID="$ROOT/android/app/src/main/assets/nx_netload"
zig cc -target aarch64-linux-musl -mcpu=cortex_a55 -O3 -s -Wall -Wextra \
  -Wl,--dynamic-linker=/lib/ld-musl-aarch64.so.1 \
  -o "$OUT_WEB" "$ROOT/tools/nx_netload/nx_netload.c" -lpthread -ldl
cp "$OUT_WEB" "$OUT_ANDROID"
ls -lh "$OUT_WEB" "$OUT_ANDROID"
