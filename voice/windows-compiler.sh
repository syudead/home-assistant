#!/usr/bin/env bash
# SDK の linux/wakeword/build.sh を変えずに Windows 用の検出器を作るための、コンパイラの代わり。
# 使い方: CC=<これ> CXX=<これ> STRIP=true DLL=<出力先> build.sh。mingw-w64 が要る。
set -euo pipefail
tool=x86_64-w64-mingw32
shim=$(dirname "$0")/windows-shim.h
case " $* " in
*" -dumpmachine "*) echo $tool ;;
*" -shared "*)                          # 最後の結合
    objects=() out= prev=
    for a; do
        [ "$prev" != -o ] || out=$a
        case $a in *.o) objects+=("$a") ;; esac
        prev=$a
    done
    $tool-g++ -shared -static -s -o "$DLL" "${objects[@]}" -lwinpthread
    : > "$out" ;;
*"ww_run.c "*)                          # 確認用のコマンドは要らない
    prev=; for a; do [ "$prev" != -o ] || : > "$a"; prev=$a; done ;;
*"hey_muse_pte.S "*) exec $tool-gcc "$@" ;;
*" -std=c++17 "*) exec $tool-g++ -include "$shim" "$@" ;;
*) exec $tool-gcc -include "$shim" "$@" ;;
esac
