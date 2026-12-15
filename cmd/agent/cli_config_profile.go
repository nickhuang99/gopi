package main

// cli_config_profile.go — the `gopi config profile` sub-verb: which settings
// PROFILE is in force, and how to change it.
//
// WHY IT EXISTS (this epic): one host runs gopi in two situations whose
// settings documents are not interchangeable — home-dev (the daily loop, whose
// repos table declares gopi's own build) and demo (going out, a minimal
// document). The switch was a manual `ln -sf` that nothing could report on, so
// `gopi config show` printed the settings PATH and could not answer "which
// profile is that". The mechanism itself lives in internal/config/profile.go
// (one symlink, one atomic rename, no daemon and no script — Rule 35); this file
// is the surface: report, switch, and refuse.
//
// TWO FACTS THIS VERB KEEPS APART (Rule 15):
//
//	① what the HOST has on disk — the default settings path, and the profile
//	   document it resolves to. That is what a switch changes.
//	② what THIS PROCESS would read — the default path, or a different one via
//	   `--settings`/GOPI_SETTINGS. A switch rewrites ① and cannot rewrite ②,
//	   so a report that stopped at ① would tell an operator the switch applied
//	   while their own next command still read the old document.

import (
	"fmt"
	"os"
	"strings"

	"github.com/nickhuang99/gopi/internal/config"
)

// configProfileUsage is the `gopi config profile -h` page.
const configProfileUsage = `gopi config profile — report or switch the settings PROFILE in force.

Usage:
  gopi config profile                 Report the profile in force and its source.
  gopi config profile <name>          Make <name> the profile in force.
  gopi config profile -h              This text.

A profile is a document <gopi-dir>/profiles/<name>.json, and the profile in
force is the one the DEFAULT settings path links to:

  ~/.gopi/settings.json -> profiles/home-dev.json

The switch is ONE atomic symlink replacement (staged beside the link, then
renamed onto it), so there is no moment in which the path is missing and a
failure leaves the previous link intact. It is IDEMPOTENT: selecting the
profile already in force writes nothing and says so.

Exit codes:
  0  the profile was reported, or the switch is in force (already-active counts)
  1  the switch was refused: unknown profile name, no profiles directory, or a
     REGULAR file where the link should be (replacing it would destroy the
     document — the refusal prints the mv that migrates it), or the report could
     not be measured

The switch writes the DEFAULT settings path only. If this process reads a
different document (--settings / GOPI_SETTINGS), the note says so: that path is
one process's choice, never the host's.
`

// runConfigProfile dispatches `gopi config profile`.
func runConfigProfile(args []string) {
	flags := args
	for i := 0; i < len(flags); i++ {
		switch flags[i] {
		case "-h", "--help":
			fmt.Print(configProfileUsage)
			return
		}
	}
	name := ""
	switch len(flags) {
	case 0:
	case 1:
		name = strings.TrimSpace(flags[0])
		if name == "" {
			fmt.Fprintf(os.Stderr, "gopi config profile: empty profile name\n\n%s", configProfileUsage)
			os.Exit(1)
		}
		if strings.HasPrefix(name, "-") {
			fmt.Fprintf(os.Stderr, "gopi config profile: unknown flag %q (see gopi config profile -h)\n", name)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "gopi config profile: want at most ONE profile name, got %d (%s)\n\n%s",
			len(flags), strings.Join(flags, " "), configProfileUsage)
		os.Exit(1)
	}

	if name == "" {
		reportProfileInForce()
		return
	}
	switchProfileAndReport(name)
}

// profileReportChannel names the channel that decided the path THIS process
// reads: GOPI_SETTINGS when it is set to something other than the default path,
// the default otherwise. `--settings` needs no separate rung here — it is
// hoisted into GOPI_SETTINGS before any subcommand dispatch
// (config.BootstrapEnvFromArgs), so the two spellings arrive as one fact.
func profileReportChannel() config.SettingsPathChannel {
	def := config.DefaultSettingsPath()
	if p := strings.TrimSpace(os.Getenv(config.SettingsEnv)); p != "" && p != def {
		return config.SettingsPathChannelEnv
	}
	return config.SettingsPathChannelDefault
}

// profileReportLine renders one profile's identity in the SAME shape whether it
// was merely read or just switched, so `gopi config profile` and
// `gopi config profile <name>` cannot describe one state two ways.
func profileReportLine(st config.SettingsProfileStatus) {
	fmt.Printf("  %-22s %s%s\n", "profile", profileNameOrNone(st), profileSourceSuffix(st))
	fmt.Printf("  %-22s %s\n", "profiles dir", reportValue(st.ProfilesDir))
	fmt.Printf("  %-22s %s\n", "settings file", reportValue(st.SettingsPath))
	fmt.Printf("  %-22s %s\n", "settings source", string(st.Channel))
	if len(st.Available) == 0 {
		fmt.Printf("  %-22s %s\n", "available", "(none — no profile document exists yet; create "+"profiles/<name>"+config.ProfileDocExt+")")
		return
	}
	fmt.Printf("  %-22s %s\n", "available", strings.Join(st.Available, ", "))
}

// profileNameOrNone answers the only question this verb exists for.
func profileNameOrNone(st config.SettingsProfileStatus) string {
	if st.Name != "" {
		return st.Name
	}
	switch {
	case st.SettingsPath == "":
		return fmt.Sprintf(config.SettingsProfileAbsent, "(no path resolvable)")
	case st.IsSymlink:
		return fmt.Sprintf(config.SettingsProfileNoneOtherLink, st.SettingsPath, st.LinkTarget)
	default:
		return fmt.Sprintf(config.SettingsProfileNoneRegularFile, st.SettingsPath)
	}
}

// profileSourceSuffix names the link that makes the name true — the "path
// source" half of the answer: the symlink and its target. An empty answer means
// the path is not a link, which profileNameOrNone has already spelled out.
func profileSourceSuffix(st config.SettingsProfileStatus) string {
	if st.IsSymlink {
		return " (symlink -> " + st.LinkTarget + ")"
	}
	return ""
}

// profileProcessNote breaks the silence about fact ② (see this file's header):
// when this process would read a DIFFERENT document than the one a switch
// rewrote, the operator is told, in the same report, which file their next
// command actually loads.
func profileProcessNote(st config.SettingsProfileStatus) {
	if st.Channel == config.SettingsPathChannelDefault {
		return
	}
	fmt.Println()
	fmt.Printf(config.SettingsProfileOtherChannelNote+"\n", st.SettingsPath, string(st.Channel), config.DefaultSettingsPath())
}

// reportProfileInForce prints the read-only answer.
func reportProfileInForce() {
	def := config.DefaultSettingsPath()
	path := config.ResolveSettingsPath()
	channel := profileReportChannel()
	fmt.Println("gopi settings profile in force")
	fmt.Println()
	st, err := config.ReadProfileStatus(path, channel)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gopi config profile: %v\n", err)
		os.Exit(1)
	}
	profileReportLine(st)
	// The HOST half: when this process reads a non-default document, the
	// default path is still the one a switch would rewrite, so its own state is
	// reported beside the process's.
	if channel != config.SettingsPathChannelDefault && def != "" {
		hostSt, herr := config.ReadProfileStatus(def, config.SettingsPathChannelDefault)
		if herr != nil {
			fmt.Fprintf(os.Stderr, "gopi config profile: %v\n", herr)
			os.Exit(1)
		}
		fmt.Println()
		fmt.Println("host default settings path (what a switch would rewrite):")
		profileReportLine(hostSt)
	}
	profileProcessNote(st)
}

// switchProfileAndReport performs the switch and reports what actually happened
// — including the already-active case, which is a success that writes nothing.
func switchProfileAndReport(name string) {
	st, changed, err := config.SwitchProfile(name)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gopi config profile: %v\n", err)
		os.Exit(1)
	}
	if changed {
		fmt.Printf("settings profile switched to %q\n", st.Name)
	} else {
		fmt.Printf("settings profile %q was ALREADY in force — nothing written\n", st.Name)
	}
	fmt.Println()
	profileReportLine(st)
	// The switch always writes the default path, so the note here is about THIS
	// process: it is how an operator learns that the shell exporting
	// GOPI_SETTINGS elsewhere still overrides the switch.
	if p := strings.TrimSpace(os.Getenv(config.SettingsEnv)); p != "" && p != config.DefaultSettingsPath() {
		fmt.Println()
		fmt.Printf(config.SettingsProfileOtherChannelNote+"\n", p, string(config.SettingsPathChannelEnv), config.DefaultSettingsPath())
	}
}
