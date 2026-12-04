package devworkspace

// upstream_hop_test.go — the minimal repro for the SECOND HOP (upstream_hop.go),
// built on a REAL fixture: two bare repositories and one clone, driven through
// the production AttemptDelivery.
//
//	root/public.git   the PUBLIC destination (what github.com is, for real)
//	root/export.git   the delivery target a ground pushes to (the local export
//	                  repository), which declares branch.master.remote=upstream
//	root/ground       the run's workspace, a clone of export.git with one commit
//
// THE RED PROOF: with upstream_hop.go's call removed from AttemptDelivery, the
// first hop still lands in export.git and this test FAILS — public.git carries no
// master at all. That is the measured production defect (2026-12-01: export
// repository master a5b9731d, public master f97dbfaf, both rows closed completed).

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// hopFixture is the three-repository shape, built once per test.
type hopFixture struct {
	root   string
	public string
	export string
	ground string
}

// gitIn runs one git command in dir and fails the test with its output when it
// does not exit 0 — a fixture that cannot be built must not be mistaken for a
// delivery that refused (Rule 15).
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	// A fixture commit needs an identity, and the operator's global one must not
	// decide whether this test runs.
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
		"GIT_COMMITTER_NAME=fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid",
		"GIT_CONFIG_NOSYSTEM=1", "HOME="+dir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s (in %s) failed: %v\n%s", strings.Join(args, " "), dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newHopFixture materialises the shape. publicUpstreamURL is the value the export
// repository's `upstream` remote carries, so a test that wants a REFUSAL can point
// it at a repository that is not there.
func newHopFixture(t *testing.T, publicUpstreamURL string) hopFixture {
	t.Helper()
	root := t.TempDir()
	f := hopFixture{
		root:   root,
		public: filepath.Join(root, "public.git"),
		export: filepath.Join(root, "export.git"),
		ground: filepath.Join(root, "ground"),
	}
	gitIn(t, root, "init", "--bare", "-b", DefaultBranch, f.public)
	gitIn(t, root, "init", "--bare", "-b", DefaultBranch, f.export)

	// ONE commit in the export repository, so the ground's clone has a base to
	// stand on and its own commit is the only thing it owes.
	seed := filepath.Join(root, "seed")
	gitIn(t, root, "clone", f.export, seed)
	writeFile(t, filepath.Join(seed, "base.txt"), "base\n")
	gitIn(t, seed, "add", "base.txt")
	gitIn(t, seed, "commit", "-m", "base")
	gitIn(t, seed, "push", "origin", "HEAD:refs/heads/"+DefaultBranch)

	// THE DECLARATION UNDER TEST: the export repository says where its OWN master
	// goes. This is the fact nothing in the channel used to read.
	gitIn(t, f.export, "config", "remote.upstream.url", publicUpstreamURL)
	gitIn(t, f.export, "config", "branch."+DefaultBranch+".remote", "upstream")
	gitIn(t, f.export, "config", "branch."+DefaultBranch+".merge", refsHeadsPrefix+DefaultBranch)

	gitIn(t, root, "clone", f.export, f.ground)
	writeFile(t, filepath.Join(f.ground, "run.txt"), "this run's work\n")
	gitIn(t, f.ground, "add", "run.txt")
	gitIn(t, f.ground, "commit", "-m", "this run's work")
	return f
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// refTip answers a repository's ref tip, or "" when the ref is absent.
func refTip(t *testing.T, dir, ref string) string {
	t.Helper()
	cmd := exec.Command("git", "rev-parse", "--verify", "--quiet", ref)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// deliveryConfig is the smallest Config AttemptDelivery accepts: a declared build
// that succeeds, the fixture export repository as the delivery target, and no
// recorded worktree (the anchor gate then asks nothing).
func deliveryConfig(f hopFixture, log *strings.Builder) Config {
	return Config{
		TaskID:       "upstream-hop-fixture",
		DevRepo:      f.export,
		Root:         f.root,
		Build:        "true",
		DeliveredTip: "",
		Log:          log,
	}
}

// TestUpstreamHopCarriesTheDeliveryToTheDeclaredUpstream is THE repro: one
// AttemptDelivery must leave the run's commit in BOTH the export repository and
// the upstream that repository declares.
func TestUpstreamHopCarriesTheDeliveryToTheDeclaredUpstream(t *testing.T) {
	f := newHopFixture(t, "")
	// The upstream URL is the public bare repository's path; the fixture's own
	// path is only known after creation, so it is set here.
	gitIn(t, f.export, "config", "remote.upstream.url", f.public)

	var log strings.Builder
	res, blk, err := AttemptDelivery(context.Background(), deliveryConfig(f, &log), f.ground)
	if err != nil {
		t.Fatalf("AttemptDelivery returned an error: %v\nlog:\n%s", err, log.String())
	}
	if blk != nil {
		t.Fatalf("AttemptDelivery was blocked (%s): %s\nlog:\n%s", blk.Kind, blk.Report(), log.String())
	}
	if !res.Pushed {
		t.Fatalf("the attempt did not report a push\nlog:\n%s", log.String())
	}
	want := refTip(t, f.ground, gitHeadRef)
	if want == "" {
		t.Fatal("the fixture ground has no readable HEAD")
	}
	// THE FIRST HOP, stated separately so a failure below cannot be misread as it.
	if got := refTip(t, f.export, refsHeadsPrefix+DefaultBranch); got != want {
		t.Fatalf("the first hop did not land: export %s%s is %q, the ground's HEAD is %q",
			refsHeadsPrefix, DefaultBranch, got, want)
	}
	// THE SECOND HOP — the assertion that is RED without upstream_hop.go.
	if got := refTip(t, f.public, refsHeadsPrefix+DefaultBranch); got != want {
		t.Fatalf("the SECOND hop did not happen: the upstream %s carries %s%s=%q, and this run's commit is %q\n"+
			"the export repository declared branch.%s.remote=upstream, so a delivery that stops there "+
			"reports success while the public ref never moves\nlog:\n%s",
			f.public, refsHeadsPrefix, DefaultBranch, got, want, DefaultBranch, log.String())
	}
}

// TestUpstreamHopRefusalIsANonDeliveryBlocker pins the OTHER half: when the
// upstream cannot take the ref, AttemptDelivery must NOT report a delivery. It
// answers a *Blocker of the upstream kind, and that kind is deliberately outside
// the three conclusion kinds (`empty` / `delivered` / `inherited`) every caller
// special-cases — so the row takes the generic BLOCKED arm and keeps
// tools.DeliveryDidNotLandReasonPref, i.e. it stays OPEN.
func TestUpstreamHopRefusalIsANonDeliveryBlocker(t *testing.T) {
	f := newHopFixture(t, "")
	// A remote that RESOLVES as a URL but is not a repository: the hop is
	// attempted and git refuses it, which is the shape a public destination that
	// rejects the push has.
	gitIn(t, f.export, "config", "remote.upstream.url", filepath.Join(f.root, "not-a-repository.git"))

	var log strings.Builder
	res, blk, err := AttemptDelivery(context.Background(), deliveryConfig(f, &log), f.ground)
	if err != nil {
		t.Fatalf("a refused second hop must be a BLOCKER, not an error: %v\nlog:\n%s", err, log.String())
	}
	if blk == nil {
		t.Fatalf("the attempt reported success although the declared upstream took nothing\nlog:\n%s", log.String())
	}
	if blk.Kind != BlockerKindUpstream {
		t.Fatalf("the refusal wore kind %q; the second hop's refusal is %q", blk.Kind, BlockerKindUpstream)
	}
	if !res.Pushed {
		t.Fatal("the first hop DID land, and the result must still say so")
	}
	// THE ROUTING FACT, asserted rather than assumed: the three kinds a caller
	// reads as a conclusion are the only ones that must not carry the ledger's
	// non-delivery prefix, and the upstream kind is none of them.
	for _, conclusion := range []BlockerKind{BlockerKindEmpty, BlockerKindAlreadyDelivered, BlockerKindInheritedDelivery} {
		if blk.Kind == conclusion {
			t.Fatalf("the upstream refusal was classified as %q — a caller would close the row as a conclusion "+
				"while the public ref had not moved", conclusion)
		}
	}
	if report := blk.Report(); !strings.HasPrefix(report, CloneChannelPrefix) {
		t.Fatalf("the report must open with the channel's prefix, got %q", report)
	} else if strings.Count(report, CloneChannelPrefix) != 1 {
		t.Fatalf("the report carries the prefix %d times (a stutter): %q",
			strings.Count(report, CloneChannelPrefix), report)
	}
	if !strings.Contains(blk.Words, "not-a-repository.git") {
		t.Fatalf("the blocker's words must quote git's own refusal naming the destination; got %q", blk.Words)
	}
}

// TestUpstreamLocalCheckoutSpellings pins the ABSTENTION half (Rule 15): the hop
// only asks a destination this process can run git in, and every other spelling
// abstains with its own sentence instead of being guessed at. The measured shape
// on this host is the second row — `dev_repo` is `peer:/path` (a peer over ssh),
// so the delivery target cannot be asked about its own upstream from here and the
// hop says exactly that.
func TestUpstreamLocalCheckoutSpellings(t *testing.T) {
	cases := []struct {
		name   string
		target string
		want   string
	}{
		{"absolute local path", "/home/user/work/github/gopi", "/home/user/work/github/gopi"},
		{"file url", "file:///home/user/export.git", "/home/user/export.git"},
		{"ssh alias spelling — NOT local, abstains", "peer:/home/user/work/gopi", ""},
		{"ssh url — NOT local, abstains", "ssh://git@github.com/owner/repo.git", ""},
		{"https url — NOT local, abstains", "https://github.com/owner/repo.git", ""},
		{"github scp spelling — NOT local, abstains", "git@github.com:owner/repo.git", ""},
		{"bare relative path — NOT measurable", "some/dir", ""},
		{"empty", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := upstreamLocalCheckout(c.target); got != c.want {
				t.Fatalf("upstreamLocalCheckout(%q) = %q, want %q", c.target, got, c.want)
			}
		})
	}
}

// TestUpstreamHopIsIdempotent pins the SECOND call: the hop is asked from every
// arm of AttemptDelivery (including the conclusion arms), so a delivery that is
// already at BOTH ends must cost one `ls-remote` and report NO blocker. Without
// that half, a repeat attempt on a fully delivered row would push a no-op and
// then fail its own verification — the exact shape that turned a resolved row
// back into a refusal on the first hop (row 01a1a647).
func TestUpstreamHopIsIdempotent(t *testing.T) {
	f := newHopFixture(t, "")
	gitIn(t, f.export, "config", "remote.upstream.url", f.public)
	// The upstream ALREADY carries this run's commit — someone published it, or a
	// previous attempt of this row did.
	gitIn(t, f.ground, "push", f.public, "HEAD:refs/heads/"+DefaultBranch)

	var log strings.Builder
	res, blk, err := AttemptDelivery(context.Background(), deliveryConfig(f, &log), f.ground)
	if err != nil {
		t.Fatalf("AttemptDelivery returned an error: %v\nlog:\n%s", err, log.String())
	}
	if blk != nil {
		t.Fatalf("a delivery already at both ends must not be blocked (%s): %s\nlog:\n%s",
			blk.Kind, blk.Report(), log.String())
	}
	if !res.Pushed {
		t.Fatalf("the first hop still had to run and land\nlog:\n%s", log.String())
	}
	if !strings.Contains(log.String(), "already carries") {
		t.Fatalf("the hop must SAY it found the upstream already carrying the commit; log:\n%s", log.String())
	}
}

// TestUpstreamHopDivergedIsABlockerNotARetry pins the third answer: the delivery
// target's own base has LANDED in the export repository and the upstream holds
// commits that base lacks. Pushing is refused by git (non-fast-forward), and no
// retry inside the ground can change that — the repair is to align the export
// repository with its upstream. It must therefore be a blocker with its own
// sentence, and the row must not close `completed`.
//
// This is the MEASURED production shape on this host 2026-12-01: the export
// repository's master (a5b9731d) is an ancestor of the public ref (f97dbfaf), so
// the hop cannot fast-forward it and there is nothing to gain by pushing.
func TestUpstreamHopDivergedIsABlockerNotARetry(t *testing.T) {
	f := newHopFixture(t, "")
	gitIn(t, f.export, "config", "remote.upstream.url", f.public)
	// The upstream moves AHEAD on its own: a commit the export repository has
	// never seen.
	other := filepath.Join(f.root, "other")
	gitIn(t, f.root, "clone", f.public, other)
	writeFile(t, filepath.Join(other, "elsewhere.txt"), "someone else's work\n")
	gitIn(t, other, "add", "elsewhere.txt")
	gitIn(t, other, "commit", "-m", "elsewhere")
	gitIn(t, other, "push", "origin", "HEAD:refs/heads/"+DefaultBranch)

	var log strings.Builder
	res, blk, err := AttemptDelivery(context.Background(), deliveryConfig(f, &log), f.ground)
	if err != nil {
		t.Fatalf("a diverged upstream is a blocker, not an error: %v\nlog:\n%s", err, log.String())
	}
	if blk == nil {
		t.Fatalf("the attempt reported success although the upstream cannot take the commit\nlog:\n%s", log.String())
	}
	if blk.Kind != BlockerKindUpstream {
		t.Fatalf("the diverged refusal wore kind %q; want %q", blk.Kind, BlockerKindUpstream)
	}
	// git's OWN refusal, verbatim: the reader is told why by the tool that
	// decided it, not by a sentence this leg re-typed (a reworded failure is one
	// the reader has to re-derive). The bracketed `[rejected]` line is what the
	// decisive-line extractor keys on.
	report := blk.Report()
	if !strings.Contains(report, "the delivery target's own upstream did not take the commit") {
		t.Fatalf("the report must open with this kind's own sentence; got %q", report)
	}
	if !strings.Contains(blk.Words, "failed to push some refs") {
		t.Fatalf("the blocker must carry git's own refusal; got %q", blk.Words)
	}
	if !res.Pushed {
		t.Fatal("the first hop DID land, and the result must still say so")
	}
}
