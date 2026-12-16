//go:build lean

package config

// buildLean is true in the -tags lean build: gopi -h states the lean semantics
// (no CJK dictionary segmenter, no exact token count). The build tag is the ONE
// source of truth (Rule 13/14) — this constant mirrors it into the rendered help.
const buildLean = true
