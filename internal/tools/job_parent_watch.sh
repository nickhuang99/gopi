# job_parent_watch.sh — the job tree's parent-death binding, as a SHELL WRAPPER.
#
# THIS FILE IS A TEMPLATE, NOT A SCRIPT. Every substitution marker is replaced at
# composition time by job_parent_watch.go (jobParentWatchBody), so the environment
# names have exactly ONE definition — the Go constants — and the wrapper cannot
# drift a character away from the reader the catalog documents (Rules 1b/13/14).
# The composed body is what a job's `bash -c` runs: this watcher first, then the
# job's own command in the SAME shell (so the job's pid stays the pid JobStart
# recorded and JobKill addresses).
#
# THE DEFECT THIS CLOSES (row 01a24850, measured). JobStart spawns
# `bash -c <command>` with childSessionSysProcAttr (Setsid, and DELIBERATELY no
# Pdeathsig), because a job exists to outlive the bash TOOL call that started it.
# Nothing distinguished that requirement from the other one: the job also outlived
# the gopi PROCESS. Measured on this host: a job's `while :; do …; done` was still
# forking 35 days after the gopi that started it was gone, in a cwd the ground
# sweep had already deleted. That specimen's own environment still said
# `GOPI_JOB_DESCENDANT=job-2-1793412783945399194` — it came from THIS channel, and
# row 01a2465d's Pdeathsig fix on the bash channel does not cover it.
#
# WHY A WRAPPER AND NOT A FIELD ON syscall.SysProcAttr. Pdeathsig binds the DIRECT
# child, and this channel needs the whole TREE (a job whose own command runs
# `setsid …` puts its real work in another session — job_kill_reap.go's measured
# shape). The field is also unavailable here for a structural reason:
# childSessionSysProcAttr is shared with the resumed runner, which must survive the
# launcher that started it. A wrapper is not a new mechanism (Rule 35): it is a few
# lines of the same shell that already runs the command, inside the job's own
# session, dying with the job — no resident process, no script dependency, nothing
# to reclaim.
#
# HOW THE DEATH IS OBSERVED, WITHOUT A SIGNAL AND WITHOUT A PID IT DOES NOT HOLD
# (Rule 42). The watcher polls ONE fact: the launcher's /proc entry. The launcher is
# gone when its entry is unreadable, when its state is Z/X (dead, unreaped), or when
# its starttime no longer matches the record taken at spawn — the last one is what
# makes a RECYCLED pid read as dead instead of as a live parent of a stranger
# (pid_max on this host is 4194304; a zombie holds its number until it is reaped).
#
# WHO IS KILLED, and why it is a MARKER SWEEP rather than a group signal. Every
# process the job forks inherits @GOPI_JOB_MARKER_ENV@ (exec keeps the environment,
# and `setsid` does not clear it), so "carries this job's nonce" is an OWNERSHIP
# fact for the whole tree — including a descendant that left the group with its own
# `setsid`, which a group signal cannot reach. It is also the ONE form that can
# address the tree without addressing the watcher itself: the watcher carries the
# marker too, so it is skipped BY PID. A `kill 0`/`kill -<pgid>` here would take the
# watcher out with the first signal and the grace and the sweep would never run —
# measured on this row (the first draft signalled group 0, which killed the watcher
# with its own TERM).
#
# AN EMPTY PARENT PID MEANS NOT ARMED, and that is SAID on the job's stderr rather
# than swallowed: a silently unbound job is the defect, not the fallback (Rule 15).

case "@JOB_PARENT_PID@" in
'' | *[!0-9]*)
	printf '%s\n' "gopi job: parent-death binding NOT armed (the launcher's pid could not be read) — this job will outlive the gopi process that started it" >&2
	;;
*)
	__gopi_watch() {
		__gself=$BASHPID
		# The JOB's own shell, passed in by the caller as its $$. Two dollar-signs
		# rather than PPID because bash does NOT re-set PPID inside a subshell: it
		# would name the LAUNCHER, the one pid whose death means "kill the tree", not
		# the job's own shell, whose exit means "nothing left to guard, retire".
		__gjob=$1
		__gp=$2
		__gs=$3
		__gg=$4
		__gw=$5
		__gl=$6
		# A watcher that is being taken down must not outlive the tree it guards, but
		# it must ALSO survive the TERMs it sends: this installs a no-op handler so a
		# signal aimed at the tree cannot abort the grace period mid-way.
		trap ':' TERM
		while :; do
			sleep "$__gw" 2>/dev/null || sleep 1
			# RETIRE, do not outlive the thing being guarded: a job that exited
			# normally leaves nothing to protect, and a watcher that kept polling
			# would be one `cat` per second for the rest of the launcher's life —
			# the very "invisible resident process" this row exists to remove.
			[ -d "/proc/$__gjob" ] || exit 0
			__gst=$(cat "/proc/$__gp/stat" 2>/dev/null) || break
			# Field 2 (comm) is parenthesised and may itself hold spaces or
			# parentheses, so cut after the LAST ')' — what follows is fields 3.. in
			# order, and starttime is field 22, so EXACTLY NINETEEN fields must be
			# stripped to land on it (an off-by-one reads itrealvalue instead, decides
			# the launcher is gone, and takes down a healthy job tree).
			__gr=${__gst##*) }
			case "${__gr%% *}" in
			Z | X) break ;;
			esac
			__gi=0
			while [ "$__gi" -lt 19 ]; do
				__gr=${__gr#* }
				__gi=$((__gi + 1))
			done
			__gstart=${__gr%% *}
			# A starttime record that is not a number cannot be compared, and an
			# unreadable record is never a verdict (Rule 15): the pid's existence and
			# state above are the whole answer then.
			case "$__gs$__gstart" in
			'' | *[!0-9]*) continue ;;
			esac
			[ "$__gstart" = "$__gs" ] || break
		done
		# The launcher is gone. TERM every process carrying this job's marker (except
		# this watcher), wait the grace, then KILL whoever is left.
		__gopi_marked() {
			for __gd in /proc/[0-9]*; do
				__gpid=${__gd#/proc/}
				[ "$__gpid" = "$__gself" ] && continue
				[ -r "$__gd/environ" ] || continue
				tr '\000' '\n' <"$__gd/environ" 2>/dev/null | grep -qxF "@GOPI_JOB_MARKER_ENV@=$__gl" && echo "$__gpid"
			done
		}
		if [ -z "$__gl" ]; then
			# No marker means no ownership fact, so nothing is signalled: an
			# unaddressed kill is what Rule 42 forbids, and it is reported instead.
			printf '%s\n' "gopi job: launcher is gone but this job carries no lineage marker, so its tree cannot be addressed — nothing was signalled" >&2
			exit 0
		fi
		for __gpid in $(__gopi_marked); do
			kill -TERM "$__gpid" 2>/dev/null
		done
		__gi=0
		while [ "$__gi" -lt "$__gg" ]; do
			sleep 1 2>/dev/null || sleep 1
			__gi=$((__gi + 1))
		done
		for __gpid in $(__gopi_marked); do
			kill -KILL "$__gpid" 2>/dev/null
		done
		exit 0
	}
	__gopi_watch "$$" "@JOB_PARENT_PID@" "@JOB_PARENT_START@" "@JOB_TERM_GRACE_SEC@" "@JOB_SWEEP_SEC@" "@JOB_MARKER@" </dev/null >/dev/null 2>&1 &
	;;
esac
