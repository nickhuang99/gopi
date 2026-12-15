package shot

// sysport_rlimit_field.go — THE ONE normaliser between a target's `struct rlimit`
// field width and this package's uint64 reading. NO BUILD TAG, on purpose.
//
// WHY A TAG CANNOT DO THIS JOB. The file this replaces was tagged `!windows` and
// returned `lim.Cur` straight into a uint64 signature. The field's TYPE alone has
// two answers inside one platform family — MEASURED on go1.24.0 with
// `GOOS=<target> go doc syscall.Rlimit`:
//
//	uint64   linux android darwin ios netbsd openbsd solaris illumos aix wasip1
//	int64    freebsd dragonfly
//
// and no build tag can express a field type. So the widening lives in a plain
// generic every target compiles, and the reading in sysport_rlimit_as.go is ONE
// source line on both widths instead of two copies kept in step by hand — the
// same reasoning, and the same shape, as internal/scratch/platform_rlimit.go's
// rlimitValue. The two packages declare it separately because scratch's is
// unexported and speaks scratch's policy unit; a shared exported generic would
// make internal/scratch a dependency of the capture package for one conversion,
// which is a bigger cost than ten cross-referenced lines (Rule 35).

// rlimitFieldValue widens one `struct rlimit` field to uint64.
//
// The two conversions, and why each is the identity an operator expects:
//
//	uint64 field → itself, EXCEPT the infinity the kernel reports. Linux and
//	    Solaris use a NEGATIVE infinity (measured: RLIM_INFINITY = -0x1 and
//	    -0x3), so a field holding it reads back as the all-ones uint64; that IS
//	    rlimitInfinity (launch.go) and is returned unchanged, so "unlimited"
//	    stays recognizable to addressSpaceTooSmall.
//	int64 field → its bit pattern. The only int64 fields are freebsd's and
//	    dragonfly's, where RLIM_INFINITY = 0x7fffffffffffffff (measured): a
//	    LONG_MAX larger than any byte count this package will ever hold, so it
//	    must not be mistaken for a finite ceiling and the raw value is what the
//	    pre-split code compared. A finite limit is a positive byte count, so the
//	    widening is exact.
//
// WHAT IT MUST NOT DO: saturate, clamp or "repair" a value. A finite value that
// changed shape here would move the answer addressSpaceClamped gives, and a
// clamp read as tighter or looser than the kernel declared is the silent change
// Rule 15 forbids.
func rlimitFieldValue[T uint64 | int64](field T) uint64 {
	return uint64(field)
}
