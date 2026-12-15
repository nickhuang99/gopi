//go:build windows

package cgroupscope

import (
	"fmt"
	"runtime"
)

// access_windows.go — the WINDOWS HALF of Writable()'s permission probe, and it
// is a NAMED DEGRADATION (the shape internal/sigsource/install_other.go
// established), not a fabricated verdict.
//
// WHAT WINDOWS WOULD NEED: access(2) has no direct equivalent; the question "may
// I create a child here?" is answered by trying it (CreateDirectory on the
// candidate sub-cgroup) or by reading a DACL, and neither is a binding this tree
// has. THIS HOST HAS NO WINDOWS to pin the answer against, so no probe is
// invented.
//
// WHY THE DEGRADATION IS ACCEPTABLE, and this is the part that matters: on
// Windows the cgroup filesystem does not exist at all — /sys/fs/cgroup is a
// Linux kernel interface with no counterpart — so EVERY other leg of this
// package's probe already refuses first (SelfRel reads /proc/self/cgroup,
// escapeTarget builds a path under /sys/fs/cgroup, and neither is there). The
// permission question this function answers is therefore never reached on a host
// that cannot answer it anyway. It refuses by NAME instead of answering "yes",
// so a Future reader cannot mistake the Windows path for a working escape.
//
// THE COST, stated so it is not discovered later: on Windows a caller of
// Writable() is told the probe is unsupported rather than being told "writable"
// or "not writable"; nothing in this tree consumes that answer on Windows,
// because the availability probe refuses one step earlier.
func accessProbe(path string) error {
	return fmt.Errorf(
		"cgroupscope: no access(2) permission probe for %s/%s — this platform has no access(2) binding, "+
			"so whether this process may write to %q cannot be measured here",
		runtime.GOOS, runtime.GOARCH, path)
}
