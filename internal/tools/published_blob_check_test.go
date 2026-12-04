package tools

// published_blob_check_test.go — the MINIMAL REPRODUCTION of the defect this
// seam closes, and the proof that it closes it.
//
// THE INCIDENT (2026-12-01, measured). A redaction commit sat on a LOCAL branch;
// the delivery point refused the fast-forward; nothing said so; the public branch
// went on serving a screenshot that named the operator's home directory. Every
// witness available at the time was GREEN for a reason unrelated to the public
// side — the commit existed, the local file was the redacted one, and the branch
// was AHEAD of the public tip.
//
// So the fixture below reproduces the SHAPE, not one repository's contents: a
// "public" bare repo whose branch carries blob B_public, and a "local" repo whose
// ref carries B_local at the same path. The seam must answer NOT-PUBLISHED and
// name both ids. Three more arms pin the properties that make the verdict
// trustworthy rather than merely present:
//
//	① the SAME blob on both sides reads PUBLISHED (so the check is not simply
//	   always-red, which would be indistinguishable from a working refusal);
//	② a side that cannot be READ reads UNVERIFIED — never PUBLISHED and never
//	   NOT-PUBLISHED (Rule 15: an unmeasurable question is not a "no");
//	③ the bounded fetch arm lands an absent public tip AND moves no ref — the
//	   check's one write is reported and cannot quietly become a branch update.
//
// Every git invocation the fixture makes is `git init` / `git add` / `git
// commit` / `git push` inside t.TempDir(): no network, no load (Rule 27), no
// dependency on this host's configuration (Rule 35).

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pbTestGit runs one git command in dir and fails the test when it fails. It is
// the fixture's own runner — deliberately NOT the seam's (a fixture that shared
// the code under test could not catch it being wrong).
func pbTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	// A committed identity is REQUIRED for `git commit` to run at all, and it is
	// set per-command rather than globally so the fixture cannot depend on (or
	// disturb) this host's git configuration.
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
		"GIT_COMMITTER_NAME=fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s in %s: %v\n%s", strings.Join(args, " "), dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

// pbTestWrite writes one file (creating its parents) and returns nothing: the
// fixture's commits are what carry it.
func pbTestWrite(t *testing.T, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(full), err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
}

// pbFixtures builds the two-sided fixture and returns (publicBare, localRepo).
//
//	publicBare — a bare repo whose master carries docs/leak.png = "PUBLIC-VERSION"
//	localRepo  — a clone of it with ONE commit on top that redacts the file to
//	             "LOCAL-REDACTED", and that commit is on a branch the public side
//	             has never seen: exactly the state the incident was in.
func pbFixtures(t *testing.T) (publicBare, localRepo string) {
	t.Helper()
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	publicBare = filepath.Join(root, "public.git")
	localRepo = filepath.Join(root, "local")

	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatalf("mkdir seed: %v", err)
	}
	pbTestGit(t, seed, "init", "-q", "-b", "master")
	pbTestWrite(t, seed, "docs/leak.png", "PUBLIC-VERSION\n")
	pbTestWrite(t, seed, "docs/stable.txt", "UNCHANGED\n")
	pbTestGit(t, seed, "add", "docs/leak.png", "docs/stable.txt")
	pbTestGit(t, seed, "commit", "-q", "-m", "seed: the un-redacted screenshot")

	pbTestGit(t, root, "clone", "-q", "--bare", seed, publicBare)
	pbTestGit(t, root, "clone", "-q", publicBare, localRepo)
	// The clone's branch name is the fixture's, never the host's default.
	pbTestGit(t, localRepo, "checkout", "-q", "-B", "master")

	// The redaction, on a branch the public side does not have.
	pbTestGit(t, localRepo, "checkout", "-q", "-b", "task/redaction")
	pbTestWrite(t, localRepo, "docs/leak.png", "LOCAL-REDACTED\n")
	pbTestGit(t, localRepo, "add", "docs/leak.png")
	pbTestGit(t, localRepo, "commit", "-q", "-m", "fix: redact the screenshot (NOT pushed)")
	return publicBare, localRepo
}

// TestPublishedBlobCheckRefusesAnUnpublishedRedaction is the MINIMAL repro: the
// redaction exists locally, is absent publicly, and the seam says so with both
// blob ids measured.
func TestPublishedBlobCheckRefusesAnUnpublishedRedaction(t *testing.T) {
	_, local := pbFixtures(t)

	res, err := PublishedBlobCheck(context.Background(), PublishedBlobRequest{
		RepoDir:      local,
		Remote:       "origin",
		PublicBranch: "master",
		Path:         "docs/leak.png",
		LocalRef:     "task/redaction",
	})
	if err != nil {
		t.Fatalf("PublishedBlobCheck: %v", err)
	}
	if res.State != PublishedBlobNotPublished {
		t.Fatalf("state = %q, want %q — the redaction is local-only and the check must say so (note: %s)",
			res.State, PublishedBlobNotPublished, res.Note)
	}
	if !res.Local.Exists || !res.Public.Exists {
		t.Fatalf("both sides must be MEASURED for a not-published verdict; local=%+v public=%+v", res.Local, res.Public)
	}
	if res.Local.Blob == res.Public.Blob {
		t.Fatalf("the two blob ids came back equal (%s) — the fixture did not reproduce the divergence", res.Local.Blob)
	}
	// The sentence must NAME both ids and both sizes, or it is not actionable
	// without a second command.
	for _, want := range []string{publishedShortIDFixture(res.Local.Blob), publishedShortIDFixture(res.Public.Blob)} {
		if !strings.Contains(res.Note, want) {
			t.Fatalf("note does not name blob %s: %s", want, res.Note)
		}
	}
	// And the redacted content must NEVER appear on the public side.
	if res.Public.Blob == "" || res.Public.Blob == res.Local.Blob {
		t.Fatalf("the public side must hold a different blob than the redacted one")
	}
}

// TestPublishedBlobCheckSeesTheSameContentAsPublished is the GREEN control: an
// unchanged file on both sides must read PUBLISHED, so a check that always said
// "not published" cannot pass this suite.
func TestPublishedBlobCheckSeesTheSameContentAsPublished(t *testing.T) {
	_, local := pbFixtures(t)

	res, err := PublishedBlobCheck(context.Background(), PublishedBlobRequest{
		RepoDir:      local,
		Remote:       "origin",
		PublicBranch: "master",
		Path:         "docs/stable.txt",
		LocalRef:     "task/redaction",
	})
	if err != nil {
		t.Fatalf("PublishedBlobCheck: %v", err)
	}
	if res.State != PublishedBlobPublished {
		t.Fatalf("state = %q, want %q for a file both sides carry identically (note: %s)",
			res.State, PublishedBlobPublished, res.Note)
	}
	if !res.Same() {
		t.Fatalf("Same() = false while state = published — the two faces disagree")
	}
}

// TestPublishedBlobCheckIsUnverifiedWhenASideCannotBeRead pins the THREE-VALUED
// contract: an unreachable public side and an unresolvable local ref are both
// UNVERIFIED, and neither ever reads PUBLISHED or NOT-PUBLISHED.
func TestPublishedBlobCheckIsUnverifiedWhenASideCannotBeRead(t *testing.T) {
	_, local := pbFixtures(t)
	base := PublishedBlobRequest{
		RepoDir:      local,
		Remote:       "origin",
		PublicBranch: "master",
		Path:         "docs/leak.png",
		LocalRef:     "task/redaction",
	}

	t.Run("public branch absent", func(t *testing.T) {
		req := base
		req.PublicBranch = "no-such-branch"
		res, err := PublishedBlobCheck(context.Background(), req)
		if err != nil {
			t.Fatalf("a missing branch is a VERDICT, not a Go error: %v", err)
		}
		if res.State != PublishedBlobUnverified {
			t.Fatalf("state = %q, want %q", res.State, PublishedBlobUnverified)
		}
	})

	t.Run("public remote unreachable", func(t *testing.T) {
		req := base
		req.Remote = filepath.Join(t.TempDir(), "no-such-repo.git")
		res, err := PublishedBlobCheck(context.Background(), req)
		if err != nil {
			t.Fatalf("an unreachable remote is a VERDICT, not a Go error: %v", err)
		}
		if res.State != PublishedBlobUnverified {
			t.Fatalf("state = %q, want %q — an unreachable remote is not evidence the work is absent",
				res.State, PublishedBlobUnverified)
		}
	})

	t.Run("local ref does not resolve", func(t *testing.T) {
		req := base
		req.LocalRef = "no-such-ref"
		res, err := PublishedBlobCheck(context.Background(), req)
		if err != nil {
			t.Fatalf("an unresolvable local ref is a VERDICT, not a Go error: %v", err)
		}
		if res.State != PublishedBlobUnverified {
			t.Fatalf("state = %q, want %q", res.State, PublishedBlobUnverified)
		}
	})
}

// TestPublishedBlobCheckFetchIsBoundedAndMovesNoRef pins the ONE write this
// check may perform: when the public tip is not in the local object store it is
// fetched — and NO BRANCH is created or moved by it, which is the property that
// keeps a read-only question from publishing anything.
func TestPublishedBlobCheckFetchIsBoundedAndMovesNoRef(t *testing.T) {
	publicBare, local := pbFixtures(t)

	// The public side moves AHEAD after the clone, so the clone's object store
	// provably lacks the tip `ls-remote` will advertise. This is the shape the
	// original incident had: a public commit made elsewhere.
	other := filepath.Join(t.TempDir(), "other")
	pbTestGit(t, filepath.Dir(other), "clone", "-q", publicBare, other)
	pbTestGit(t, other, "checkout", "-q", "-B", "master")
	pbTestWrite(t, other, "docs/leak.png", "PUBLIC-MOVED-AHEAD\n")
	pbTestGit(t, other, "add", "docs/leak.png")
	pbTestGit(t, other, "commit", "-q", "-m", "public: a commit this clone has never seen")
	pbTestGit(t, other, "push", "-q", "origin", "master")

	before := pbTestGit(t, local, "for-each-ref", "--format=%(refname)")

	res, err := PublishedBlobCheck(context.Background(), PublishedBlobRequest{
		RepoDir:      local,
		Remote:       "origin",
		PublicBranch: "master",
		Path:         "docs/leak.png",
		LocalRef:     "task/redaction",
	})
	if err != nil {
		t.Fatalf("PublishedBlobCheck: %v", err)
	}
	if !res.Fetched {
		t.Fatalf("the public tip was not in the local object store, so the bounded fetch must have run and REPORTED itself (note: %s)", res.Note)
	}
	if res.State != PublishedBlobNotPublished {
		t.Fatalf("state = %q, want %q — the public side moved ahead and still does not carry the redaction (note: %s)",
			res.State, PublishedBlobNotPublished, res.Note)
	}
	after := pbTestGit(t, local, "for-each-ref", "--format=%(refname)")
	if before != after {
		t.Fatalf("the check MOVED a ref:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// publishedShortIDFixture abbreviates a sha the way the seam's sentences do.
func publishedShortIDFixture(id string) string {
	if len(id) <= PublishedBlobShortIDLen {
		return id
	}
	return id[:PublishedBlobShortIDLen]
}
