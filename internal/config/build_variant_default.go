//go:build !lean

package config

// buildLean is false in the default build (no tag = full: gse dictionary
// segmenter + embedded tokenizer.json). The -tags lean file sets it true.
const buildLean = false
