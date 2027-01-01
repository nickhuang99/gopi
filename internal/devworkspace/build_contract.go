package devworkspace

// build_contract.go — THE ONE BUILD-CONTRACT LOOKUP ORDER the clone channel's
// two delivery legs share (Rule 13/14).
//
// THE DEFECT IT CLOSES (measured 2026-12-30, row 01a2c4c5): both legs asked
// the ground's origin first and then FELL BACK to devRepo and rowRepo on a
// miss. A ground cloned from a repository with no `repos` entry (e.g.
// /home/user/work/vc) therefore resolved dev_repo's `make build` (gopi's own
// declaration) and ran it inside THAT ground, blocking the delivery on
// `make: *** No rule to make target 'build'` with the commit stuck in the
// ground.
//
// WHY AN ORIGIN THAT RESOLVES IS THE WHOLE ANSWER: the build runs INSIDE the
// ground, and the ground is a clone of its origin — so the origin repository's
// declaration (an absent entry, or an entry with no build command, is a valid
// "no build contract") is the only declaration that describes that build. Only
// when the ground names NO resolvable origin (not a git checkout, no origin
// remote, or an origin spelling with no local checkout path) do the fallbacks
// apply, in order: the host dev_repo, then the row's own repository.

import (
	"context"
	"strings"

	"github.com/nickhuang99/gopi/internal/config"
)

// ResolveCloneBuildContract returns the build contract (Rule 12 — declared in
// settings, never discovered or defaulted) for a ground's clone-channel
// delivery. ok=false with a nil error means NO build contract: the delivery
// skips the build, it does not fail.
func ResolveCloneBuildContract(ctx context.Context, ground, devRepo, rowRepo string) (config.RepoConfig, bool, error) {
	looked := make([]string, 0, 3)
	originResolved := false
	if display, err := GroundOriginDisplayPath(ctx, ground); err == nil && strings.TrimSpace(display) != "" {
		looked = append(looked, display)
		originResolved = true
	}
	if !originResolved {
		if display, derr := SourceRepoDisplayPath(devRepo); derr == nil && strings.TrimSpace(display) != "" {
			looked = append(looked, display)
		}
		if rowRepo := strings.TrimSpace(rowRepo); rowRepo != "" {
			looked = append(looked, rowRepo)
		}
	}
	for _, repo := range looked {
		rc, ok, err := config.ResolveRepoBuild(repo)
		if err != nil {
			return config.RepoConfig{}, false, err
		}
		if ok {
			return rc, true, nil
		}
	}
	return config.RepoConfig{}, false, nil
}
