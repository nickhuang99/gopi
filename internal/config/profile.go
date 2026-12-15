package config

// profile.go — NAMED SETTINGS PROFILES, switched by re-pointing ONE symlink.
//
// THE NEED (this epic): one host runs gopi in two situations whose settings
// documents are not interchangeable — home-dev (the daily loop: the repos table
// declares gopi's own build, so a merged branch is rebuilt) and demo (going out:
// a minimal document that declares no per-repo build contract at all). Before
// this file the switch was a manual `ln -sf` an operator had to remember, and
// nothing in the product could ANSWER "which settings document is in force, and
// why" — `gopi config show` printed the path but could not name the profile.
//
// THE SHAPE, decided once: a profile is a FILE,
//
//	<gopi-dir>/profiles/<name>.json
//
// and the document in force is the DEFAULT settings path
// (<gopi-dir>/settings.json), a SYMLINK to one of them. Nothing else is
// introduced: no daemon, no cron, no watcher, no wrapper script (Rule 35) — the
// switch is one atomic symlink replacement performed by the CLI verb
// `gopi config profile <name>`, and the state lives entirely in the
// filesystem, where `ls -l ~/.gopi/settings.json` already answers it.
//
// WHY THE DEFAULT PATH AND NOT ResolveSettingsPath(): the symlink is a fact
// about the HOST, while GOPI_SETTINGS/--settings are facts about ONE PROCESS.
// A switch that wrote wherever the current process happened to point would
// mutate a path that may be a scratch fixture or another profile's document.
// So the switch always writes the default path, and the caller is TOLD when the
// path its own process reads is a different one (SettingsProfileStatus.Channel
// + SettingsProfileOtherChannelNote) rather than being left with a switch that
// silently did not apply.
//
// WHAT IT REFUSES, and why silence would be worse: a regular file at the
// default path is somebody's real document (this host's live settings.json
// holds the operator's key). Replacing it with a link would destroy it, so that
// case is a REFUSAL naming the migration recipe — never a backup-and-clobber.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	// ProfilesDirName is the directory under the gopi data root holding the
	// named profiles. ONE named constant (Rule 1/14): the creator, the lister,
	// the switcher and `gopi config show` must spell it identically or one of
	// them reads a directory nobody writes.
	ProfilesDirName = "profiles"

	// ProfileDocExt is a profile document's suffix: <name><ProfileDocExt>.
	ProfileDocExt = ".json"

	// profileLinkTempPrefix is the staging name of an atomic link replacement,
	// created beside the link (same directory ⇒ same filesystem ⇒ rename(2) is
	// atomic) and renamed onto it. A dot prefix keeps it out of a directory
	// listing and `AvailableProfiles` ignores anything without ProfileDocExt.
	profileLinkTempPrefix = ".settings-profile-link-"
)

// The two profiles this host runs. They are named constants (Rule 1) because
// the refusal text, the report and every test must mean the same two words;
// the SET of profiles is nevertheless discovered from the directory, so a third
// name added later needs no code change (see AvailableProfiles).
const (
	ProfileHomeDev = "home-dev"
	ProfileDemo    = "demo"
)

// CanonicalProfiles is the suggested set printed when no profile exists yet —
// guidance for a host that has never been provisioned, never a whitelist: a
// profile present on disk is switchable whether or not it is named here.
var CanonicalProfiles = []string{ProfileHomeDev, ProfileDemo}

// SettingsPathChannel is the channel that decided which settings document is in
// force — Rule 2's ranked chain, named (Rule 1) so the report and the refusal
// that quotes it cannot drift apart. It exists here rather than in cli_config.go
// because the profile status carries it (one type, two surfaces).
type SettingsPathChannel string

const (
	// SettingsPathChannelFlag — a `--settings PATH` on argv (highest).
	SettingsPathChannelFlag SettingsPathChannel = "flag"
	// SettingsPathChannelEnv — $GOPI_SETTINGS (the process-wide override).
	SettingsPathChannelEnv SettingsPathChannel = "GOPI_SETTINGS"
	// SettingsPathChannelDefault — the default path, <gopi-dir>/settings.json.
	SettingsPathChannelDefault SettingsPathChannel = "default"
)

// SettingsProfileStatus is the ANSWER to "which settings profile is in force".
// Every field is measured, never inferred: Name is non-empty only when the
// document in force is a symlink INTO the profiles directory, so an operator
// who hand-linked a document elsewhere reads as "unmanaged" rather than as a
// profile named after a filename.
type SettingsProfileStatus struct {
	// SettingsPath is the settings document path in force.
	SettingsPath string
	// Channel is the channel that decided SettingsPath (Rule 2's ranked chain).
	Channel SettingsPathChannel
	// ProfilesDir is where named profiles live for this host.
	ProfilesDir string
	// IsSymlink reports whether SettingsPath is a symlink at all.
	IsSymlink bool
	// LinkTarget is the link's target as stored (empty when not a link).
	LinkTarget string
	// Name is the profile this document resolves to; empty means unmanaged.
	Name string
	// Available lists the profile names present on disk, sorted.
	Available []string
}

// The refusal and report templates. Every one is a named constant (Rule 1)
// because the CLI, the tests and the documentation quote the same sentence.
const (
	// SettingsProfileUnknownFmt refuses a name that has no document.
	SettingsProfileUnknownFmt = "no settings profile named %q in %s (available: %s) — a profile is a file %s; create it there or pass one of the available names"

	// SettingsProfileDirAbsentFmt refuses a switch on a host with no profiles
	// directory: there is nothing to switch to, and creating an empty one would
	// be a silent no-op dressed as success.
	SettingsProfileDirAbsentFmt = "no settings profiles directory at %s — nothing to switch to; create %s there first (the documented pair is %s)"

	// SettingsProfileRegularFileFmt refuses to replace a real document with a
	// link. It carries the migration recipe because the caller is one command
	// away from doing the right thing, and it names BOTH files so the operator
	// can see what would have been lost.
	SettingsProfileRegularFileFmt = "%s is a regular file, not a profile symlink — switching to %q would REPLACE it and destroy its contents, so nothing was written. Move it into the profiles directory first: mv %s %s, then re-run `gopi config profile %s`"

	// SettingsProfileBadNameFmt refuses a name that is not a single path
	// element: a name with a separator would escape the profiles directory and
	// turn a profile switch into an arbitrary-file write.
	SettingsProfileBadNameFmt = "%q is not a valid profile name (letters, digits, '-', '_' and '.', never a path separator) — available: %s"

	// SettingsProfileAvailableUnknown stands where a profile listing would go when
	// the directory could not be read. It keeps the name refusal honest: "this
	// host has no profiles" and "the profiles directory could not be read" are
	// different facts, and printing the canonical pair would state the first while
	// the second is true (Rule 15).
	SettingsProfileAvailableUnknown = "(unavailable — the profiles directory could not be read)"

	// SettingsProfileOtherChannelNote is appended by the CLI when this process
	// reads a settings document that is NOT the default path: the switch took
	// effect on disk, but THIS process would not read it. Rule 15 — a switch
	// that silently does not apply is the defect this sentence prevents.
	SettingsProfileOtherChannelNote = "note: this process reads %s (channel: %s), so the switch above does not change what THIS process loads — unset that channel or point it at %s"

	// SettingsProfileNoneRegularFile / SettingsProfileNoneOtherLink are the
	// two "no profile" shapes the report distinguishes.
	SettingsProfileNoneRegularFile = "(none — %s is a regular file, not a profile link)"
	SettingsProfileNoneOtherLink   = "(none — %s links to %s, which is not a profile document)"
	SettingsProfileAbsent          = "(none — %s does not exist; built-in defaults are in force)"
)

// ProfilesDir returns the directory named profiles live in
// (<gopi-dir>/profiles).
func ProfilesDir() (string, error) {
	gd, err := GopiDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(gd, ProfilesDirName), nil
}

// ProfileDocPath returns the document path of one profile, refusing a name that
// is not a single path element (see SettingsProfileBadNameFmt).
func ProfileDocPath(name string) (string, error) {
	dir, err := ProfilesDir()
	if err != nil {
		return "", err
	}
	name = strings.TrimSpace(name)
	if !validProfileName(name) {
		// The enumeration is a CONVENIENCE inside a refusal, but its failure is
		// not silent (Rule 15): an unreadable profiles directory would otherwise
		// present the canonical defaults as if they were the ones on disk. THREE
		// readers are served at once and none is dropped — the operator sees where
		// the list would go (SettingsProfileAvailableUnknown), the sentence says in
		// words that the list could not be listed, and a caller still reaches the
		// cause through %w (Rule 16).
		avail, aerr := AvailableProfiles()
		listed := strings.Join(profileNamesOrCanonical(avail), ", ")
		if aerr != nil {
			msg := fmt.Sprintf(SettingsProfileBadNameFmt, name, SettingsProfileAvailableUnknown)
			return "", fmt.Errorf("%s (the available profiles could not be listed: %w)", msg, aerr)
		}
		return "", fmt.Errorf(SettingsProfileBadNameFmt, name, listed)
	}
	return filepath.Join(dir, name+ProfileDocExt), nil
}

// validProfileName reports whether name is one safe path element: non-empty,
// no separator, no "..", and no leading dot (a dotfile is not a profile).
func validProfileName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	if strings.HasPrefix(name, ".") {
		return false
	}
	if strings.ContainsAny(name, `/\`) {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '-', r == '_', r == '.':
		default:
			return false
		}
	}
	return true
}

// AvailableProfiles lists the profile names present on disk, sorted. A missing
// directory is NOT an error — it is the un-provisioned host, reported as an
// empty list (and named by SettingsProfileDirAbsentFmt where a switch was
// attempted). A directory that exists but cannot be read IS an error: "I could
// not look" must never read as "there are none" (Rule 15).
func AvailableProfiles() ([]string, error) {
	dir, err := ProfilesDir()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("config: list the settings profiles in %s: %w", dir, err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		base := e.Name()
		if !strings.HasSuffix(base, ProfileDocExt) {
			continue
		}
		name := strings.TrimSuffix(base, ProfileDocExt)
		if !validProfileName(name) {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

// ReadProfileStatus measures which profile settingsPath is. channel is passed
// in (never re-resolved here) because the caller already knows the channel it
// used — `gopi config show` may be answering for a --settings flag, whose
// channel this function could not name by looking at the environment (Rule 2:
// one reader per channel).
func ReadProfileStatus(settingsPath string, channel SettingsPathChannel) (SettingsProfileStatus, error) {
	st := SettingsProfileStatus{SettingsPath: settingsPath, Channel: channel}
	dir, err := ProfilesDir()
	if err != nil {
		return st, err
	}
	st.ProfilesDir = dir
	avail, err := AvailableProfiles()
	if err != nil {
		return st, err
	}
	st.Available = avail
	if settingsPath == "" {
		return st, nil
	}
	fi, lerr := os.Lstat(settingsPath)
	switch {
	case lerr == nil && fi.Mode()&os.ModeSymlink != 0:
		st.IsSymlink = true
		target, rerr := os.Readlink(settingsPath)
		if rerr != nil {
			return st, fmt.Errorf("config: read the settings symlink %s: %w", settingsPath, rerr)
		}
		st.LinkTarget = target
		st.Name = profileNameForTarget(dir, settingsPath, target)
	case lerr == nil:
		// A regular file (or a directory — reported the same way: not a
		// profile link, so no profile name can be claimed for it).
	case errors.Is(lerr, fs.ErrNotExist):
		// Absent = defaults in force. Not an error.
	default:
		return st, fmt.Errorf("config: inspect the settings path %s: %w", settingsPath, lerr)
	}
	return st, nil
}

// profileNameForTarget answers "is this link target INSIDE the profiles
// directory, and which name does it carry". A relative target is resolved
// against the link's own directory, the way the kernel would.
func profileNameForTarget(profilesDir, settingsPath, target string) string {
	t := target
	if !filepath.IsAbs(t) {
		t = filepath.Join(filepath.Dir(settingsPath), t)
	}
	t = filepath.Clean(t)
	if filepath.Dir(t) != filepath.Clean(profilesDir) {
		return ""
	}
	base := filepath.Base(t)
	if !strings.HasSuffix(base, ProfileDocExt) {
		return ""
	}
	name := strings.TrimSuffix(base, ProfileDocExt)
	if !validProfileName(name) {
		return ""
	}
	return name
}

// SwitchProfile makes name the profile in force, by atomically re-pointing the
// DEFAULT settings path at its document. It is IDEMPOTENT: switching to the
// profile already in force writes nothing and reports changed=false — a
// repeated switch (a shell profile, a habit, a script) must be a no-op, never a
// churn of the document the operator is reading.
//
// The bool return says whether the link was actually rewritten, so a caller can
// print "already active" instead of claiming a change it did not make (Rule 15:
// a report must not overstate what happened).
func SwitchProfile(name string) (SettingsProfileStatus, bool, error) {
	dir, err := ProfilesDir()
	if err != nil {
		return SettingsProfileStatus{}, false, err
	}
	avail, err := AvailableProfiles()
	if err != nil {
		return SettingsProfileStatus{}, false, err
	}
	if len(avail) == 0 {
		return SettingsProfileStatus{}, false, fmt.Errorf(SettingsProfileDirAbsentFmt,
			dir, "profiles/<name>"+ProfileDocExt, strings.Join(CanonicalProfiles, ", "))
	}
	doc, err := ProfileDocPath(name)
	if err != nil {
		return SettingsProfileStatus{}, false, err
	}
	docInfo, serr := os.Stat(doc)
	switch {
	case serr == nil && docInfo.IsDir():
		return SettingsProfileStatus{}, false, fmt.Errorf("config: the settings profile %q is a DIRECTORY (%s), not a document — nothing was switched", name, doc)
	case serr == nil:
		// A real document: switchable.
	case errors.Is(serr, fs.ErrNotExist):
		return SettingsProfileStatus{}, false, fmt.Errorf(SettingsProfileUnknownFmt,
			name, dir, strings.Join(profileNamesOrCanonical(avail), ", "), filepath.Join(dir, "<name>"+ProfileDocExt))
	default:
		return SettingsProfileStatus{}, false, fmt.Errorf("config: inspect the settings profile %s: %w", doc, serr)
	}

	link := DefaultSettingsPath()
	if link == "" {
		return SettingsProfileStatus{}, false, errors.New("config: cannot resolve the default settings path (no home directory) — nothing was switched")
	}
	if fi, lerr := os.Lstat(link); lerr == nil {
		if fi.Mode()&os.ModeSymlink == 0 {
			return SettingsProfileStatus{}, false, fmt.Errorf(SettingsProfileRegularFileFmt, link, name, link, doc, name)
		}
		cur, rerr := os.Readlink(link)
		if rerr != nil {
			return SettingsProfileStatus{}, false, fmt.Errorf("config: read the settings symlink %s: %w", link, rerr)
		}
		curPath := cur
		if !filepath.IsAbs(curPath) {
			curPath = filepath.Join(filepath.Dir(link), curPath)
		}
		if filepath.Clean(curPath) == filepath.Clean(doc) {
			// ALREADY ACTIVE: no write at all — the whole idempotence contract.
			st, serr := ReadProfileStatus(link, SettingsPathChannelDefault)
			return st, false, serr
		}
	} else if !errors.Is(lerr, fs.ErrNotExist) {
		return SettingsProfileStatus{}, false, fmt.Errorf("config: inspect the settings path %s: %w", link, lerr)
	}

	// Atomic replacement: stage the new link beside the old one and rename it
	// onto the path. rename(2) swaps the NODE, so the window in which no link
	// exists is zero and a crash before the rename leaves the old link intact.
	tmp := filepath.Join(filepath.Dir(link), profileLinkTempPrefix+filepath.Base(doc))
	if rerr := os.Remove(tmp); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
		return SettingsProfileStatus{}, false, fmt.Errorf("config: clear the staged profile link %s: %w", tmp, rerr)
	}
	if serr := os.Symlink(doc, tmp); serr != nil {
		return SettingsProfileStatus{}, false, fmt.Errorf("config: create the profile link %s -> %s: %w", tmp, doc, serr)
	}
	if rerr := os.Rename(tmp, link); rerr != nil {
		if cleanup := os.Remove(tmp); cleanup != nil && !errors.Is(cleanup, fs.ErrNotExist) {
			return SettingsProfileStatus{}, false, fmt.Errorf("config: install the profile link %s: %w (and the staged link %s could not be removed: %w)", link, rerr, tmp, cleanup)
		}
		return SettingsProfileStatus{}, false, fmt.Errorf("config: install the profile link %s: %w", link, rerr)
	}
	st, serr := ReadProfileStatus(link, SettingsPathChannelDefault)
	return st, true, serr
}

// profileNamesOrCanonical falls back to the documented pair when the host has
// no profiles at all, so a refusal never prints an empty list.
func profileNamesOrCanonical(avail []string) []string {
	if len(avail) > 0 {
		return avail
	}
	return CanonicalProfiles
}

// RepoBuildCommandGopi is gopi's OWN build declaration, quoted verbatim from
// PROJECT.md Rule 12 (one definition, Rule 14: the provisioning of this host's
// profiles and the tests that assert the declaration both reference it).
const RepoBuildCommandGopi = "CGO_ENABLED=0 go build -o bin/gopi ./cmd/agent/"

// RepoBuildTimeoutSecGopi is the ceiling PROJECT.md Rule 12 declares beside it.
const RepoBuildTimeoutSecGopi = 600
