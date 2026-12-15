package tools

// task_status_event_who_self.go — HOW A GOPI PROCESS THAT IS NOT AN AGENT RUN
// NAMES ITSELF.
//
// THE DEFECT THIS FILE CLOSES (measured 2026-12-01 on this host). The ledger
// wrote a row's `failed` event as `who=operator` while the SAME detail carried
// `pid=160382` — a live `gopi worker` main process. `taskStatusEventWho` had
// exactly ONE discriminator (the agent-session handle, exported only by an agent
// run), so a worker process — the machine that actually killed the row — had no
// way to say who it was and fell into the slot whose own comment reads "the
// operator's own terminal". 1171 rows in this profile carry that false subject.
//
// THE FIX IS AN EXPORT, NOT A GUESS. A process holds two facts about itself that
// nobody else can forge for it: its pid and the kernel's start-time field (stat
// field 22). `ExportTaskProcessIdentity` writes both into the environment at the
// moment the worker face starts, and the reader accepts the value ONLY when its
// pid is the READER's own — an INHERITED value names an ancestor, so it is a
// fact about someone else and is rejected rather than repeated (a child that is
// an agent session does not need it: it exports its own session handle).
//
// WHY NOT argv/PPID: a process-tree guess is wrong the moment a wrapper changes
// shape, which is exactly how `operator` survived a year of worker writes. The
// kernel's own numbers are the ones the rest of this program already trusts for
// liveness (procname.StartTicks is the identity triple's field).
//
// CONSTANTS (Rules 1b/13/14): the variable name, the prefix, the two field
// labels and the separator each have ONE definition site here, and the writer,
// the parser and the tests reference them by name.

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/nickhuang99/gopi/internal/config"
	"github.com/nickhuang99/gopi/internal/procname"
)

const (
	// TaskStatusEventWhoSelfPrefix opens a self-named identity. The suffix is
	// the pid/start pair below; the word before the colon says WHICH face of
	// gopi named itself, so a reader can tell a worker round's write from any
	// future face without a second variable.
	TaskStatusEventWhoSelfPrefix = "worker:"

	// TaskStatusEventWhoSelfPidLabel heads the pid field inside the identity.
	TaskStatusEventWhoSelfPidLabel = "pid="

	// TaskStatusEventWhoSelfStartLabel heads the kernel start-time field
	// (procname's stat field 22) — the incarnation, so a REUSED pid is never
	// mistaken for the same process.
	TaskStatusEventWhoSelfStartLabel = "start="

	// TaskStatusEventWhoSelfFieldSeparator separates the two fields.
	TaskStatusEventWhoSelfFieldSeparator = ","

	// TaskStatusEventWhoSelfExportDate is the day a gopi process began naming
	// itself for the ledger. A record written BEFORE it that reads
	// `who=operator` predates the export, which is the only claim this program
	// may make about it (see TaskStatusEventWhoHistoricOperatorNote).
	TaskStatusEventWhoSelfExportDate = "2026-12-01"

	// TaskShowWhoNoteLabel is the `task show` label of the sentence that
	// explains a HISTORICAL `who=operator`. It is its own face beside
	// `transition:` and `trans.event:` because it qualifies the identity the
	// record carries — it is not part of the transition fact itself, and a
	// reader must be able to turn it off by not reading it.
	TaskShowWhoNoteLabel = "trans.who:"
)

// TaskStatusEventWhoHistoricOperatorNote is the read-side account of a
// `who=operator` recorded before this program could name its own processes.
//
// IT IS NOT A REWRITE. Append-only is the hard constraint (Rule 35): the ledger
// bytes stay exactly as they were written, and this sentence rides the RENDER.
// (The rejected alternative — rewriting the 1171 historical rows to `unknown` —
// would destroy the very record a later reader needs to tell "written before the
// export existed" from "written by something that had no name".)
//
// It says what is TRUE and nothing more: that word was the ABSENCE of a name,
// not a statement about the operator. A reader who acts on a row marked
// `failed` needs to know whether a person judged it — this sentence is the
// answer, and the answer is "the ledger does not know".
const TaskStatusEventWhoHistoricOperatorNote = "who=" + TaskStatusEventWhoOperator +
	" was written before " + TaskStatusEventWhoSelfExportDate +
	", when a gopi process that was not an agent run had no way to name itself: that word means \"an unnamed gopi process\", and it is NOT evidence the operator acted"

// TaskProcessIdentityValue renders the identity a process exports for itself.
// One definition site for the spelling the parser accepts (Rule 1b).
func TaskProcessIdentityValue(pid int, startTicks string) string {
	return TaskStatusEventWhoSelfPrefix + TaskStatusEventWhoSelfPidLabel +
		strconv.Itoa(pid) + TaskStatusEventWhoSelfFieldSeparator +
		TaskStatusEventWhoSelfStartLabel + strings.TrimSpace(startTicks)
}

// ExportTaskProcessIdentity names THIS process for the ledger: it reads its own
// pid and kernel start-time field and exports them under
// TaskProcessIdentityEnv. A worker face calls this once, at startup, before its
// first round can write any status.
//
// (false, error) is a REPORTED outcome, never swallowed by the caller (Rule 15):
// a process that cannot read its own /proc row runs with no self-identity, and
// the records it writes then say `unknown` — which is honest, but the operator
// is owed the reason it could not do better.
func ExportTaskProcessIdentity() error {
	pid := os.Getpid()
	ticks, ok := procname.StartTicks(procname.ProcRootDefault, strconv.Itoa(pid))
	if !ok {
		return fmt.Errorf("own start-time field is unreadable under %s — this process can not name itself, so the status events it writes will record %q",
			procname.ProcRootDefault, TaskStatusEventWhoUnknown)
	}
	return os.Setenv(TaskProcessIdentityEnv, TaskProcessIdentityValue(pid, ticks))
}

// taskStatusEventWhoSelfIdentity returns the identity THIS process exported for
// itself, or "" when there is none this process may claim.
//
// THE PID CHECK IS THE WHOLE POINT: an inherited value names an ANCESTOR, and
// repeating it would attribute a child's write to its parent — the same class of
// defect as attributing it to the operator. A value that does not name this
// process is refused BY NAME (Rule 15): nothing here is silent, because a
// refused identity is the difference between "nobody named this write" and "a
// name exists but belongs to someone else".
func taskStatusEventWhoSelfIdentity() string {
	raw := strings.TrimSpace(os.Getenv(TaskProcessIdentityEnv))
	if raw == "" {
		return ""
	}
	pid, ticks, err := taskProcessIdentityParse(raw)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[gopi] %s carries %q, which is not an identity this program can read (%v) — the status record names %q rather than a guess\n",
			TaskProcessIdentityEnv, raw, err, TaskStatusEventWhoUnknown)
		return ""
	}
	if pid != os.Getpid() {
		fmt.Fprintf(os.Stderr, "[gopi] %s carries the identity of pid %d, not of this process (pid %d) — an INHERITED identity names an ancestor, so the status record names %q rather than someone else\n",
			TaskProcessIdentityEnv, pid, os.Getpid(), TaskStatusEventWhoUnknown)
		return ""
	}
	return TaskStatusEventWhoSelfPrefix + TaskStatusEventWhoSelfPidLabel + strconv.Itoa(pid) +
		TaskStatusEventWhoSelfFieldSeparator + TaskStatusEventWhoSelfStartLabel + ticks
}

// taskProcessIdentityParse reads the exported spelling back. It accepts only the
// exact shape TaskProcessIdentityValue writes, so a hand-typed lookalike cannot
// become an identity (Rule 15: an unreadable value is reported, never half-read).
func taskProcessIdentityParse(raw string) (pid int, startTicks string, err error) {
	rest, ok := strings.CutPrefix(raw, TaskStatusEventWhoSelfPrefix)
	if !ok {
		return 0, "", fmt.Errorf("it does not start with %q", TaskStatusEventWhoSelfPrefix)
	}
	pidField, startField, ok := strings.Cut(rest, TaskStatusEventWhoSelfFieldSeparator)
	if !ok {
		return 0, "", fmt.Errorf("it carries no %q field", TaskStatusEventWhoSelfStartLabel)
	}
	pidRaw, ok := strings.CutPrefix(pidField, TaskStatusEventWhoSelfPidLabel)
	if !ok {
		return 0, "", fmt.Errorf("it carries no %q field", TaskStatusEventWhoSelfPidLabel)
	}
	start, ok := strings.CutPrefix(startField, TaskStatusEventWhoSelfStartLabel)
	if !ok || strings.TrimSpace(start) == "" {
		return 0, "", fmt.Errorf("it carries no %q field", TaskStatusEventWhoSelfStartLabel)
	}
	parsed, perr := strconv.Atoi(strings.TrimSpace(pidRaw))
	if perr != nil || parsed <= 0 {
		return 0, "", fmt.Errorf("its %q field is not a pid: %q", TaskStatusEventWhoSelfPidLabel, pidRaw)
	}
	return parsed, strings.TrimSpace(start), nil
}

// taskStatusEventWhoNote returns the sentence that qualifies a HISTORICAL
// `who=operator` on the record `body`, or "" when the record needs no
// qualification.
//
// The who slot is the record's FIRST field (the grammar
// `who=<identity> <from> → <to> why=<grounds>`, TaskStatusEventWhoLabel): read
// it, and speak ONLY when it is exactly the old operator word. A record written
// today under a declared operator identity is a person's own act and needs no
// note — the note is about a word that used to be printed BECAUSE nothing was
// known, which is a fact about the past, not about the word.
func taskStatusEventWhoNote(body string) string {
	who := taskStatusEventWhoSlot(body)
	if who != TaskStatusEventWhoOperator {
		return ""
	}
	return TaskStatusEventWhoHistoricOperatorNote
}

// taskStatusEventWhoSlot extracts the identity a record body names, or "" when
// the body is not a record. One reader of the opening grammar, so the note and
// any later qualifier cannot disagree about which field they are looking at.
func taskStatusEventWhoSlot(body string) string {
	if !taskStatusEventIsTransitionDetail(body) {
		return ""
	}
	rest := strings.TrimPrefix(body, TaskStatusEventWhoLabel)
	if idx := strings.Index(rest, TaskStatusEventFieldSeparator); idx >= 0 {
		return rest[:idx]
	}
	return rest
}

// TaskStatusEventWhoOperatorDeclared reports whether THIS process carries the
// operator's declaration (config.HumanTerminalEnv). It is the one channel that
// lets a gopi process honestly claim to be the operator's own terminal, and it
// is deliberately per-invocation: an inherited declaration would let any
// descendant speak for the operator (see internal/config's note on the name).
func TaskStatusEventWhoOperatorDeclared() bool {
	return config.EnvBool(config.HumanTerminalEnv)
}
