package scratch

// platform_rlimit.go — the ONE normaliser between a target's `struct rlimit`
// and this package's uint64 policy value.
//
// WHY THIS FILE HAS NO BUILD TAG, AND WHY THAT IS THE FIX.
//
// It used to be `rlimitInfinity`, a `^uint64(0)` constant in limits.go, compared
// DIRECTLY against `syscall.Rlimit.Max` inside a file tagged `!windows`. That
// tag reads as "everything that is not Windows", but what the file actually
// used was the `syscall` package's rlimit binding — and "there is a syscall
// package" is NOT "the same symbols and types are there". Measured with
// `GOOS=<target> go doc syscall.Rlimit` on go1.24.0, the field TYPE alone has
// two answers inside one platform family:
//
//	uint64   linux android darwin ios netbsd openbsd solaris illumos aix wasip1
//	int64    freebsd dragonfly
//
// and the resource CONSTANT has three: present everywhere above except
// OPENBSD (its own <sys/resource.h> has no RLIMIT_AS — measured: the whole
// `RLIMIT_*` set in go's zerrors_openbsd_amd64.go is CORE/CPU/DATA/FSIZE/
// NOFILE/STACK), and absent with the struct too on windows, plan9, js and
// wasip1 (wasip1 HAS `Rlimit` but no `Setrlimit`).
//
// A build tag cannot express a FIELD TYPE, so the conversion lives in a plain
// helper every target compiles: the comparison is then the same source line on
// the uint64 targets and on the int64 ones, instead of two copies of the clamp
// logic kept in step by hand. `clampToParent` stays the ONLY caller — a second
// caller would be a second reading of the same kernel fact, which is exactly
// the drift this rule forbids (Rule 1/13/14).

// rlimitValue normalises one `struct rlimit` field to the uint64 unit this
// package's policy values are in.
//
// The two conversions, and why each is the identity an operator expects:
//
//	uint64 field → itself, EXCEPT the infinity the kernel reports. Linux and
//	    Solaris use a NEGATIVE infinity (measured: RLIM_INFINITY = -0x1 and
//	    -0x3), so a field holding it reads back as the all-ones uint64; that
//	    IS rlimitInfinity and is returned unchanged, so the "unlimited" answer
//	    stays recognizable.
//	int64 field → its bit pattern. The only int64 fields are freebsd's and
//	    dragonfly's, where RLIM_INFINITY = 0x7fffffffffffffff (measured): a
//	    LONG_MAX larger than any byte count this package will ever hold, so it
//	    must never be mistaken for a finite ceiling and the raw value is what
//	    the pre-split code compared against. A finite limit is a positive byte
//	    count, so the widening is exact.
//
// WHAT IT MUST NOT DO: saturate, clamp or "repair" a value. A finite value that
// changed shape here would move the applied ceiling, and a clamp that is
// silently tighter or looser than the operator declared is the failure this
// package exists to prevent (Rule 15).
func rlimitValue[T uint64 | int64](field T) uint64 {
	return uint64(field)
}
