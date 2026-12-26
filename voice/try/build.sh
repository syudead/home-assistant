#!/usr/bin/env bash
# ブラウザで動く「Hey Muse」の検出器 wake.js を作る。Emscripten が要る。
# 使い方: build.sh <SDK のフォルダ> <出力先のフォルダ>
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd) sdk=$(realpath "$1") out=$(realpath "$2")
export WW=$sdk/esp32/components/muse_wakeword WASM_OUT=$out/wake.js
CC="$here/compiler.sh" CXX="$here/compiler.sh" STRIP=true bash "$sdk/linux/wakeword/build.sh" --out "$out/work"
rm -rf "$out/work"
