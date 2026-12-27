package main

// chat_voice_silence.go — THE SILENCE BOUND: when does `/voice` close its own
// microphone? (task 01a20cad)
//
// THE DEFECT. `/voice` records in windows and keeps listening for as long as it
// is left on. An operator who forgets the mode is billed for every window the
// engine transcribes: measured on this project, ONE session of 118.5 minutes of
// billed audio and a median of 2.7 minutes per session. The mode printed a
// silence row per quiet window and nothing else — a note, never an exit — so a
// forgotten console recorded an empty room until somebody came back.
//
// THE RULE THIS FILE IMPLEMENTS, in one sentence: count the audio seconds of
// CONSECUTIVE silent recording windows, and when the run reaches the configured
// bound (config.DefaultVoiceSilenceExitSeconds, 45 s) leave the mode exactly as
// Esc does — keeping everything already transcribed.
//
// WHY THE JUDGEMENT IS LOCAL ENERGY AND NOT THE ENGINE'S ANSWER. The engine is a
// cloud call (billed) and a local model (seconds of CPU); asking it "was that
// silence?" costs the very thing the bound exists to save, and it is already the
// answer this mode spends the window on. The recorder has the window's raw
// PCM16 in hand in both production shapes (voiceChatRecorderLocal.Round records
// it, voiceChatRecorderStaged.transcribe receives it), so the verdict is computed
// from bytes already captured: pure local arithmetic, zero new dependencies,
// no network, no VAD package (Rule 35).
//
// THE DOUBLE INSURANCE, and why both halves are needed. The counter is cleared by
// EITHER evidence of speech:
//
//  1. the engine returned a TRANSCRIPT for the window (text is the ground truth
//     that a person was audible, whatever the meter says about the room), or
//  2. the window's RMS is ABOVE the window's own adaptive threshold.
//
// Either alone is wrong. Energy alone misjudges a whisper in a noisy room as
// speech forever, and it misjudges a loud fan as a person forever (both rooms
// then never exit — the defect stays). Text alone would let an engine that
// answers "" for every window (a muted capture, a broken engine returning no
// error) leave the microphone open until the process dies. Together, a window has
// to look AND transcribe like silence to be counted, and — the direction the
// brief insists on — EITHER one clears the run: 宁可保守，绝不掐断讲话.

import (
	"encoding/binary"
	"math"

	"github.com/nickhuang99/gopi/internal/config"
)

const (
	// voiceSilenceNoiseFloorFactor is how far a window's RMS must rise above the
	// room's own measured floor before it counts as speech. THREE is chosen for
	// the direction of its error: with a factor of 2 a quiet breath or a chair
	// creak in a very quiet room can out-vote the noise floor, and with a factor
	// of 10 a soft-spoken sentence in a noisy room is judged silence. At 3 the
	// verdict errs toward "this might be speech" in both rooms, which costs one
	// more window before an abandoned console is closed (6 s against a 45 s
	// bound) and never costs a speaker their sentence.
	voiceSilenceNoiseFloorFactor = 3.0

	// voiceSilenceThresholdFloorDBFS is the ABSOLUTE floor of the adaptive
	// threshold, in dBFS: no window is called silent on a threshold quieter than
	// this, however quiet the room measures.
	//
	// WHY IT IS NEEDED AT ALL. The baseline is a RUNNING MINIMUM (see
	// chatVoiceSilenceVAD.observe), so a room whose quietest window is digital
	// silence (all-zero samples — a muted input, a device that reports zeros
	// while it buffers) drives the floor toward 0 and 0×3 = 0, which would call
	// every window of a loud conversation silent. The floor is what makes the
	// knob's arithmetic safe at the bottom end. -50 dBFS is 103 PCM16 counts:
	// below the self-noise of the recorders this codebase drives, above zero.
	voiceSilenceThresholdFloorDBFS = -50.0

	// voiceSilenceCalibrationWindows is the 基线采样时长: how many leading
	// windows are folded into the noise floor BEFORE the adaptive part of the
	// threshold is trusted. Until that many windows have been seen the threshold
	// is the absolute floor alone.
	//
	// WHY A COUNT AND NOT A DURATION: the loop has no clock of its own — a window
	// is however much audio the recorder handed over — so a duration would have
	// to be re-derived from the bytes at every call. Two windows is 12 s of an
	// ordinary 6 s cadence: long enough that a first window which happens to
	// catch a spoken word does not define the room, short enough that an
	// abandoned console is not left recording while the floor settles.
	voiceSilenceCalibrationWindows = 2

	// voiceFloorAdaptiveBlockMS is the block the WINDOW SPLIT's adaptive noise
	// measurement is taken in: the same 128 ms block voiceCapturePeakWindowMS
	// names for the trailing-silence peak (Rule 14 — one width), so "how loud is
	// the room" is read on the same grain on both sides of the cut rule.
	voiceFloorAdaptiveBlockMS = 128
)

// voiceWindowSplitFloorDBFS is the ONE formula both the `/voice` silence bound
// and the window-split cut rule use to answer "is this audio silence?", given
// the noise floor measured from a window of audio.
//
// THE FORMULA (task 01a20cad's chatVoiceSilenceVAD, reused rather than
// re-derived — artifacts/vad-research/report.md §5 方案 2): the room's noise is
// the QUIETEST thing seen, and speech is voiceSilenceNoiseFloorFactor (3) times
// that; the result never falls below voiceSilenceThresholdFloorDBFS (-50 dBFS),
// which is what makes the arithmetic safe in a digitally silent room (0×3 = 0).
//
// `noiseAmplitude` is in PCM16 counts (the unit voiceWindowPCMEnergy reports and
// voicePCM16AmplitudeAtDBFS derives). `settled` is false until enough audio has
// been folded in to have a floor at all (voiceSilenceCalibrationWindows blocks):
// until then the ABSOLUTE floor alone decides — the conservative cold start, so
// the first windows of a session are never judged against an unmeasured room.
//
// IT IS ONE FUNCTION (Rule 14): chatVoiceSilenceVAD.thresholdAmplitude calls it
// with its running minimum, voiceWindowPlan.floor calls it with the window's own
// noise block measurement, and the two cannot drift into two opinions of what
// counts as silence.
func voiceAdaptiveSilenceFloor(noiseAmplitude float64, settled bool) float64 {
	abs := voicePCM16AmplitudeAtDBFS(voiceSilenceThresholdFloorDBFS)
	if !settled {
		return abs
	}
	if adaptive := noiseAmplitude * voiceSilenceNoiseFloorFactor; adaptive > abs {
		return adaptive
	}
	return abs
}

// voiceChatWindowEnergy is what a recorder reports about the window it just
// produced: how loud it was, and how much audio it carried.
//
// BOTH FIELDS ARE NEEDED AND NEITHER MAY BE DERIVED AT THE CALL SITE. Seconds is
// the audio the window ACTUALLY held (a staged window is extended past its bound
// while it looks for a pause, so "6 s" is wrong for exactly the windows that
// matter most); RMSAmplitude is the PCM16 root-mean-square of that audio, in the
// same unit the shared silence floor (voiceCaptureSilenceFloor.amplitude) is
// stated in, so the two comparisons in this package cannot disagree about what a
// sample value means.
type voiceChatWindowEnergy struct {
	// RMSAmplitude is the root-mean-square of the window's samples, in PCM16
	// counts (0..32768).
	RMSAmplitude float64
	// Seconds is the duration of the audio in the window.
	Seconds float64
}

// voiceChatEnergyReporter is the OPTIONAL half of the recorder seam that reports
// the energy of the round it just completed.
//
// IT IS OPTIONAL FOR THE SAME REASON voiceWindowReporter IS: a recorder built
// before this seam (a test double, a future implementation) has no audio to
// measure, and forcing it to invent an energy value would be inventing a fact. A
// recorder that does NOT implement it is treated as "cannot be judged silent" —
// the counter simply never advances, which is the safe direction (no exit, no
// cut) and is STATED here rather than left to be discovered.
type voiceChatEnergyReporter interface {
	// LastWindowEnergy reports the energy of the LAST window the round produced.
	// The bool is false when the round had no audio to measure (an error, a
	// recorder that has not recorded yet).
	LastWindowEnergy() (voiceChatWindowEnergy, bool)
}

// voiceWindowPCMEnergy computes the RMS amplitude of raw PCM16 little-endian
// audio. It is the ONE arithmetic of "how loud was this window" (Rule 14), used
// by both production recorders, so the loop's judgement cannot see two different
// meters depending on which recorder the run was built over.
//
// A PARTIAL TRAILING SAMPLE IS IGNORED (the loop reads while sample + 2 bytes):
// a recorder that hands over an odd byte count has emitted a truncated sample,
// and reading it as a value would be reading half a waveform as a whole one.
//
// AN EMPTY BUFFER REPORTS false, not 0: "no audio" and "digital silence" are two
// different facts, and a caller that turned the first into the second would count
// a failed window as silence and close the microphone over a device failure. (The
// recorders already treat "no audio at all" as an error — but the meter must not
// depend on a neighbour's discipline.)
func voiceWindowPCMEnergy(pcm []byte) (float64, bool) {
	samples := len(pcm) / voiceCaptureBytesPerSample
	if samples == 0 {
		return 0, false
	}
	var sum float64
	for i := 0; i < samples; i++ {
		s := float64(int16(binary.LittleEndian.Uint16(pcm[i*voiceCaptureBytesPerSample:])))
		sum += s * s
	}
	return math.Sqrt(sum / float64(samples)), true
}

// voiceCaptureSecondsOfPCM is how much audio a byte buffer carries, in seconds,
// at the pinned capture geometry. It exists so a recorder reports the duration of
// what it actually captured instead of the bound it was asked for.
func voiceCaptureSecondsOfPCM(pcm []byte) float64 {
	samples := len(pcm) / voiceCaptureBytesPerSample
	return float64(samples) / float64(voiceCaptureSampleRate)
}

// chatVoiceSilenceVAD is the silence accumulator for ONE entry of the mode: the
// room's noise floor, the threshold derived from it, and the run of consecutive
// silent audio the mode has heard.
//
// IT IS PER-ENTRY, not per-session: the floor it learns belongs to the room and
// the microphone of THIS entry, and carrying it across an exit and a later entry
// would apply yesterday's quiet room to today's cafe. enter() builds a new one.
//
// IT IS NOT SAFE FOR CONCURRENT USE — and it does not need to be. The loop that
// owns it is ONE goroutine per entry, and a later entry's loop has its own. The
// mode's leaving paths (Esc, the stop word, the toggle) do not touch it: they
// stop the loop, and the accumulator dies with it.
type chatVoiceSilenceVAD struct {
	// limitSeconds is the bound the run is measured against.
	limitSeconds int
	// limitSource is the channel that decided limitSeconds (a settings key, or
	// "default") — kept so the exit row can say WHY the bound is what it is
	// without re-reading configuration (Rule 2: one reader).
	limitSource string
	// thresholdFloor is the absolute threshold floor in PCM16 counts, derived
	// once from voiceSilenceThresholdFloorDBFS.
	thresholdFloor float64
	// floorAmplitude is the quietest window RMS seen so far, in PCM16 counts —
	// the room's noise floor as measured by the windows themselves. It only ever
	// DECREASES (see observe), so the threshold can only ever get QUIETER, which
	// is the direction that cannot cut a speaker off.
	floorAmplitude float64
	// windows counts the windows folded into the floor.
	windows int
	// silentSeconds is the run of consecutive silent audio, in seconds.
	silentSeconds float64
	// silentWindows is how many windows that run spans (reported, never judged).
	silentWindows int
}

// newChatVoiceSilenceVAD builds the accumulator from the ONE configuration
// reader (config.ResolveVoiceSilenceExitSeconds). A bound that resolves to
// nothing usable is the default: the resolver already refuses and reports an
// out-of-range value, so this constructor has no second opinion to add.
func newChatVoiceSilenceVAD() *chatVoiceSilenceVAD {
	seconds, source := config.ResolveVoiceSilenceExitSeconds()
	return newChatVoiceSilenceVADWithLimit(seconds, source)
}

// newChatVoiceSilenceVADWithLimit is the same construction with the bound stated
// by the caller. It exists for the cases that must drive the RULE rather than the
// configuration (the red proof of the bound, the failure of the run to fire under
// it), and it is the only shape a test uses — a case that edited the settings
// document to change a threshold would be asserting on this machine's profile.
func newChatVoiceSilenceVADWithLimit(limitSeconds int, source string) *chatVoiceSilenceVAD {
	if limitSeconds <= 0 {
		limitSeconds = config.DefaultVoiceSilenceExitSeconds
		source = "default"
	}
	return &chatVoiceSilenceVAD{
		limitSeconds:   limitSeconds,
		limitSource:    source,
		thresholdFloor: voicePCM16AmplitudeAtDBFS(voiceSilenceThresholdFloorDBFS),
	}
}

// thresholdAmplitude is the RMS below which a window is called silent: the
// absolute floor, raised by the measured noise floor once enough windows have
// been folded in to have one.
//
// THE MAXIMUM OF THE TWO, never the product alone: in a quiet room the measured
// floor is a handful of counts and 3× it is still below the absolute floor, so
// the absolute floor decides; in a noisy room the product decides, which is the
// whole point of adapting (a fixed threshold either never fires there, leaving
// the original defect live, or fires on the room's own noise during speech).
func (v *chatVoiceSilenceVAD) thresholdAmplitude() float64 {
	return voiceAdaptiveSilenceFloor(v.floorAmplitude, v.windows >= voiceSilenceCalibrationWindows)
}

// observe folds ONE window into the accumulator and answers whether the mode
// must leave now.
//
// `heard` is the caller's OTHER evidence (a non-empty transcript): when it is
// true the run is cleared no matter what the meter says, because a transcript is
// a person. When the window carries no energy report (a recorder that cannot
// measure), the run is also cleared — an unmeasurable window is not evidence of
// silence (Rule 15: an unknown is never read as the convenient answer).
//
// The floor is updated FIRST, and only with windows this function is allowed to
// believe: the running minimum includes every window that arrives with audio,
// including speech, because a running minimum is unaffected by a higher value —
// so speech cannot raise the floor, and the quietest moment of the session (the
// pause between two sentences) is what defines the room. That is precisely what
// makes the floor adaptive without ever asking the operator to record a room
// sample first.
func (v *chatVoiceSilenceVAD) observe(energy voiceChatWindowEnergy, ok, heard bool) (exit bool, silent bool) {
	if !ok || energy.Seconds <= 0 {
		v.clear()
		return false, false
	}
	if v.floorAmplitude == 0 || energy.RMSAmplitude < v.floorAmplitude {
		v.floorAmplitude = energy.RMSAmplitude
	}
	v.windows++
	if heard || energy.RMSAmplitude >= v.thresholdAmplitude() {
		// SPEECH, BY EITHER HALF OF THE DOUBLE INSURANCE.
		v.clear()
		return false, false
	}
	v.silentSeconds += energy.Seconds
	v.silentWindows++
	if v.silentSeconds >= float64(v.limitSeconds) {
		return true, true
	}
	return false, true
}

// clear restarts the run: a window that carried speech (or could not be judged)
// leaves the mode exactly as far from leaving as it was on the first window.
func (v *chatVoiceSilenceVAD) clear() {
	v.silentSeconds = 0
	v.silentWindows = 0
}

// exitReason is the reason string the leaving note is attributed to. It is a
// constant of the mode's vocabulary (chatVoiceLeftBySilence) and not a sentence
// built here: the note's pairing rules belong to chat_voice.go and
// chat_voice_note.go, and a second spelling of "who left" in this file is how
// the two surfaces would come to disagree.
func (v *chatVoiceSilenceVAD) exitReason() string { return chatVoiceLeftBySilence }

// newSilenceVAD builds this entry's accumulator, through the mode's seam when a
// case installed one. The seam exists for the same reason resolveOpts and
// depsMissing do: the RULE (a bound is reached, the mode leaves, the note says
// so) must be drivable without editing this machine's settings document or
// waiting 45 seconds of wall clock, and a case that did either would be asserting
// on a profile rather than on the code.
func (m *voiceChatMode) newSilenceVAD() *chatVoiceSilenceVAD {
	if m.silenceVAD != nil {
		return m.silenceVAD()
	}
	return newChatVoiceSilenceVAD()
}

// observeSilenceWindow is the loop's ONE call: it asks the recorder what the
// window it just returned carried, folds it into this entry's accumulator with
// the transcript as the second half of the double insurance, and reports whether
// the mode must leave.
//
// A recorder with no energy seam answers ok=false, which CLEARS the run — the
// conservative reading (see voiceChatEnergyReporter).
func (m *voiceChatMode) observeSilenceWindow(vad *chatVoiceSilenceVAD, text string) bool {
	rep, ok := m.recorder.(voiceChatEnergyReporter)
	if !ok {
		vad.clear()
		return false
	}
	energy, have := rep.LastWindowEnergy()
	exit, _ := vad.observe(energy, have, text != "")
	return exit
}
