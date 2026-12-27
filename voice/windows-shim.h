// Windows の C ライブラリには aligned_alloc がない。検出器が求めるのは 16 バイト境界で、
// 64 ビットの Windows では malloc がそれを満たす。
#pragma once
#include <stdlib.h>
#ifdef __cplusplus
namespace std { inline void *aligned_alloc(size_t align, size_t size) { return align <= 16 ? malloc(size) : nullptr; } }
#endif
static inline void *aligned_alloc(size_t align, size_t size) { return align <= 16 ? malloc(size) : NULL; }
