#!/usr/bin/env bash
# SDK の linux/wakeword/build.sh を変えずに WebAssembly を作るための、コンパイラの代わり。
# 使い方: CC="compiler.sh" CXX="compiler.sh" build.sh。MODE は build.sh(このフォルダ)が決める。
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
case " $* " in
*" -dumpmachine "*)
    echo wasm32-musl ;;                     # Emscripten の C ライブラリは musl
*" -shared "*)                              # 最後の結合
    objects=() out= next=
    for a in "$@"; do
        [ -z "$next" ] || { out=$a; next=; continue; }
        case $a in -o) next=1 ;; *.o) objects+=("$a") ;; esac
    done
    emcc -O2 -I"$WW/include" "$here/wake.c" "${objects[@]}" -o "$WASM_OUT" \
        -sMODULARIZE -sEXPORT_NAME=loadWake -sSINGLE_FILE -sENVIRONMENT=web,node -sALLOW_MEMORY_GROWTH \
        -sEXPORTED_FUNCTIONS=_wake_new,_wake_feed,_wake_score,_wake_reset,_malloc,_free \
        -sEXPORTED_RUNTIME_METHODS=HEAP16
    : > "$out" ;;
*"ww_run.c "*)                              # 確認用のコマンドは要らない
    for out; do [ "${prev:-}" != -o ] || : > "$out"; prev=$out; done ;;
*"hey_muse_pte.S "*)                        # モデルの埋め込みは ELF 用なので、C の配列にする
    for a; do [ "${prev:-}" != -o ] || out=$a; prev=$a; done
    { echo '#include <stdint.h>'; echo '_Alignas(16) const uint8_t hey_muse_pte[] = {'
      od -An -v -tu1 "$WW/models/hey_muse.pte" | sed 's/  *\([0-9]\)/\1/; s/  */,/g; s/$/,/'
      echo '}; const uint32_t hey_muse_pte_length = sizeof(hey_muse_pte);'
      # 埋め込みの前後を指す名前。wake.c がモデルを直接渡すので、結合のためだけに置く
      echo 'const uint8_t _binary_hey_muse_pte_start[1], _binary_hey_muse_pte_end[1];'; } > "$out.c"
    emcc -O2 -c "$out.c" -o "$out" ;;
*" -std=c++17 "*) exec em++ "$@" ;;
*) exec emcc "$@" ;;
esac
