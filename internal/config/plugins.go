package config

import (
	"os"
	"path/filepath"
	"strings"
)

// pluginsRepoGoModName is the entry that identifies the module root while the
// versioned-tree anchor climbs (the same discriminator the repo's own test
// helpers use, named once here — Rule 1b).
const pluginsRepoGoModName = "go.mod"

// plugins.go — the ONE definition of where a profile's PLUGIN TREE lives, and
// of the environment variable that overrides the web-search scripts directory.
//
// WHY IT IS HERE (Rule 2/13/14). The web-search scripts path used to be spelled
// only inside internal/tools, as a chain of bare literals
// (`filepath.Join(gd, "plugins", "websearch", "scripts")`) with an env name
// declared in that same file. Two consumers need the SAME answer and only one
// could name it:
//
//   - internal/tools resolves the path a RUN reads;
//   - the sandbox initializer (internal/sandbox) must materialise the same path
//     in a sandbox profile, or `GOPI_HOME=<sandbox> gopi web search x` resolves
//     a directory nobody created — the measured "dead inside a sandbox" defect.
//
// A second join with retyped literals is exactly the drift Rule 13 closes, so
// the leaves, the env name and the join live here, in a leaf-adjacent package
// both consumers already import (internal/sandbox imports internal/config for
// the profile join; internal/tools imports it for the gopi data root).
//
// THE CHANNELS. The scripts directory is resolved with ONE precedence:
//
//	$GOPI_WEBSEARCH_SCRIPTS_DIR (deployment override / hermetic tests)
//	> <module root>/plugins/websearch/scripts (the VERSIONED tree, when this
//	  process can prove it is standing in a checkout of this module)
//	> <gopi data root>/plugins/websearch/scripts (the profile)
//
// and the THIRD channel is a join of the plugin-tree root — which is the
// directory a sandbox LINKS (see internal/sandbox): the sandbox materialises
// <profile>/plugins as a read-only link to the operator's real tree, so the
// default arm resolves inside a sandbox exactly where it resolves outside one.
//
// WHY THE VERSIONED TREE IS SECOND (the defect this arm closes, measured
// 2026-11-30). The repo has carried plugins/websearch/scripts/*.py all along and
// nothing connected it to the profile copy the tool read, so editing a script in
// the checkout changed nothing on the next run — and the failure mode was
// "looks like it works": the stale copy reported an anti-bot wall as
// unavailable/empty. The fix is NOT an install step (Rule 35: a mirror is a
// second copy nobody owns, with no defined moment of deployment); it is the
// resolution itself preferring the tree the binary was built in. An INSTALLED
// gopi (go install → $GOBIN, cwd anywhere) has no such tree and falls through to
// the profile, which stays a legal host — the caller says which arm answered
// (WebSearchScriptsDirResolved), so the fallback is never silent.

// WebSearchScriptsDirEnvName is the environment variable that overrides the
// web-search plugin scripts directory (deployment override / hermetic tests).
// ONE spelling (Rule 1b): the catalog (settings.go), the resolver below and the
// help text all name it through this constant.
const WebSearchScriptsDirEnvName = "GOPI_WEBSEARCH_SCRIPTS_DIR"

// The plugin tree's shape, as directory leaves: <gopi data root>/<plugins>/
// <websearch>/<scripts>. Named (Rule 1a/1b) because the sandbox links the
// `plugins` level while the tool reads down to `scripts` — the two halves must
// agree on every leaf between them, and they are the same leaves for both.
const (
	// PluginsDirName is the plugin-tree root inside a profile
	// (<gopi data root>/plugins).
	PluginsDirName = "plugins"
	// WebSearchPluginDirName is the web-search plugin's own directory under the
	// tree root.
	WebSearchPluginDirName = "websearch"
	// WebSearchScriptsDirName is the directory holding the plugin's python3
	// scripts inside the plugin's directory.
	WebSearchScriptsDirName = "scripts"
)

// PluginsRootIn is THE spelling of the plugin-tree join under an explicit gopi
// data root: <gopiDir>/plugins. The sandbox initializer materialises exactly
// this path inside the profile, and it is the same join the default
// WebSearchScriptsDir arm descends through — one function, so the creator and
// the reader cannot disagree (Rule 2/14, the shape ProfilePathIn established
// for the sessions/raw/logs entries).
func PluginsRootIn(gopiDir string) string {
	return filepath.Join(gopiDir, PluginsDirName)
}

// WebSearchScriptsDirIn is THE spelling of the web-search scripts join under an
// explicit gopi data root: <gopiDir>/plugins/websearch/scripts — the path the
// default arm of WebSearchScriptsDir resolves. A caller that already holds a
// root (the sandbox initializer, the tests that drive this chain) names the
// directory through this function rather than re-joining the leaves.
func WebSearchScriptsDirIn(gopiDir string) string {
	return filepath.Join(PluginsRootIn(gopiDir), WebSearchPluginDirName, WebSearchScriptsDirName)
}

// WebSearchScriptsDir resolves the directory the web-search plugin scripts are
// run from, in the CURRENT process — see WebSearchScriptsDirResolved for the
// precedence (env override > the versioned tree of this checkout > the profile's
// own plugin tree). The profile arm is <gopi data root>/plugins/websearch/scripts,
// which is <GOPI_HOME>/.gopi/plugins/websearch/scripts when GOPI_HOME is set —
// the path a sandbox materialises.
//
// It never fails and never falls back silently to a path the caller cannot see:
// the gopi-data-root failure arm names the unresolved root explicitly and stays
// inside it, so the caller reports a path it actually asked for (Rule 15: a
// missing directory surfaces as a NAMED path in the caller's message, not as a
// silent substitution).
//
// This is the ONE reader of WebSearchScriptsDirEnvName in the process
// environment (Rule 2).
func WebSearchScriptsDir() string {
	dir, _ := WebSearchScriptsDirResolved()
	return dir
}

// The three arms of the ONE resolution, named so a caller can SAY which one
// answered instead of inferring it from the path's shape (Rule 1b/15). The
// vocabulary is exported because the tool's failure message and its tests must
// agree on the spelling.
const (
	// WebSearchScriptsDirSourceEnv is the deployment/test override.
	WebSearchScriptsDirSourceEnv = "env"
	// WebSearchScriptsDirSourceRepo is the VERSIONED tree — <module root>/
	// plugins/websearch/scripts, found by climbing from the running binary or
	// the working directory to the module root.
	WebSearchScriptsDirSourceRepo = "repo"
	// WebSearchScriptsDirSourceProfile is the profile's own tree, which is what
	// an installed gopi (go install → $GOBIN, cwd anywhere) resolves.
	WebSearchScriptsDirSourceProfile = "profile"
)

// WebSearchScriptsDirResolved answers WHICH DIRECTORY and WHICH ARM. WebSearchScriptsDir
// is the directory alone; this is the pair, because "the tool read the stale
// deployed copy" is a fact about the ARM, invisible in the path.
func WebSearchScriptsDirResolved() (string, string) {
	if v := strings.TrimSpace(os.Getenv(WebSearchScriptsDirEnvName)); v != "" {
		return v, WebSearchScriptsDirSourceEnv
	}
	if dir := repoScriptsDirAnchor(); dir != "" {
		return dir, WebSearchScriptsDirSourceRepo
	}
	gd, err := GopiDir()
	if err != nil {
		return filepath.Join(ProfileDirName, PluginsDirName, WebSearchPluginDirName, WebSearchScriptsDirName), WebSearchScriptsDirSourceProfile
	}
	return WebSearchScriptsDirIn(gd), WebSearchScriptsDirSourceProfile
}

// pluginsRepoModulePath is the module this repository declares. The climb below
// stops only at a go.mod naming THIS module, so a tree that merely happens to
// be a Go module (a caller's own project) never answers for gopi's plugin
// scripts — the anchor must identify the tree, not any tree.
const pluginsRepoModulePath = "module " + moduleImportPath

// moduleImportPath is the module path gopi's go.mod declares.
const moduleImportPath = "github.com/nickhuang99/gopi"

// repoScriptsDirAnchor is the SEAM over the versioned-tree lookup. It is a var
// for one reason: the profile arm is unreachable on a checkout (the repo arm
// always wins there), so a test that must pin "an installed gopi falls through
// to the profile" replaces this — the alternative, deleting the repo arm inside
// a test, is not a thing Go allows.
//
// It is NOT configuration: no environment variable, settings key or flag
// reaches it (Rule 35 — a knob would be a second channel for a question whose
// answer is a fact about the binary's location).
var repoScriptsDirAnchor = RepoWebSearchScriptsDir

// RepoWebSearchScriptsDir resolves the VERSIONED tree's web-search scripts
// directory — <module root>/plugins/websearch/scripts — from where THIS PROCESS
// actually is, and answers "" when it cannot find one.
//
// WHY TWO ANCHORS (Rule 35's second question: why not solve it in-process — this
// IS in-process; there is no install step, no mirror, no daemon):
//
//   - os.Executable() first: a worktree build (<root>/bin/gopi, which is how
//     every development host runs) resolves to ITS OWN root, so the scripts the
//     binary was built beside are the scripts it runs. This is the arm that ends
//     the drift — a repo edit is live on the next invocation, with no copy.
//   - os.Getwd() second: a `go test` binary is built into the module cache, far
//     outside the tree, so the executable arm finds no go.mod and the working
//     directory (the package being tested) decides instead.
//
// "" is a REAL ANSWER, not a failure to report: an installed gopi (`go install`
// → $GOBIN, cwd anywhere) has no tree, and the profile arm is then the correct
// resolution. The caller names which arm answered (WebSearchScriptsDirResolved),
// which is what keeps the fallback from being silent.
func RepoWebSearchScriptsDir() string {
	if exe, err := os.Executable(); err == nil {
		if dir := repoWebSearchScriptsDirFrom(exe); dir != "" {
			return dir
		}
	}
	if wd, err := os.Getwd(); err == nil {
		if dir := repoWebSearchScriptsDirFrom(wd); dir != "" {
			return dir
		}
	}
	return ""
}

// repoWebSearchScriptsDirFrom climbs from start (a file or a directory) to the
// nearest ancestor holding a go.mod for THIS module and answers that module
// root's scripts directory — only when the directory is really there. A
// directory that does not exist is not a tree to prefer: preferring it would
// replace "the tool read the stale copy" with "the tool read nothing".
func repoWebSearchScriptsDirFrom(start string) string {
	dir := start
	if fi, err := os.Stat(dir); err == nil && !fi.IsDir() {
		dir = filepath.Dir(dir)
	}
	for {
		if moduleRootAt(dir) {
			candidate := filepath.Join(dir, PluginsDirName, WebSearchPluginDirName, WebSearchScriptsDirName)
			if fi, err := os.Stat(candidate); err == nil && fi.IsDir() {
				return candidate
			}
			return ""
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// moduleRootAt reports whether dir holds a go.mod declaring this module.
func moduleRootAt(dir string) bool {
	body, err := os.ReadFile(filepath.Join(dir, pluginsRepoGoModName))
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(body), "\n") {
		if strings.TrimSpace(line) == pluginsRepoModulePath {
			return true
		}
	}
	return false
}
