//go:build linux

package tools

// job_parent_watch_bound_linux.go — the LINUX half of "can this target bind a
// job's tree to the launcher's death?" (row 01a24850).
//
// The binding is read out of /proc: the watcher polls the launcher's
// stat (state + starttime), and its final sweep selects descendants by their
// exec-time environment. Both facts exist here and nowhere else this tree builds
// for, so the answer is stated per GOOS rather than assumed (`go doc` a field is
// not a platform fact — see the sibling files).
func jobParentWatchBound() (bool, string) { return true, "" }
