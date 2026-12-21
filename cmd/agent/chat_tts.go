package main

// chat_tts.go — the `/tts [on|off|status]` command: speak the model's final
// REPLY text aloud through the DeepSeek TTS endpoint (`internal/deepseekvoice`).
//
// WHAT IT IS. A REPL-native slash command (like `/thinking` and `/voice`)
// flipping ONE per-session boolean: whether the console reads a turn's FINAL
// reply text aloud after the turn completes. It is ON by default for a DeepSeek
// model (config.ChatTtsEnabled: settings chat_tts / env GOPI_CHAT_TTS /
// --no-tts), flips at runtime, and is never written back to settings.json — it
// is a view decision for the rest of this session, not a configuration edit.
// A non-DeepSeek model starts OFF and prints NO refusal line at startup.
//
// WHAT IT SPEAKS, AND WHAT IT NEVER SPEAKS. The text handed to the synthesiser
// is the turn's `result` — the final answer `Agent.Chat` / `Agent.ChatOps`
// return (`res.content`) — and nothing else. The reasoning stream is a separate
// channel (Agent.OnThinking) that never reaches this function, tool calls and
// tool results are not in `result`, and the console's own notices are printed
// through WriteNotice, never spoken. The speak seam takes ONE string so a test
// can assert exactly what was handed to it.
//
// WHEN IT IS ACTIVE. Only when the current model engine is DeepSeek — the
// existing provider helper `pricing.ProviderOfModel` decides that, the same
// rule the stats COST box uses. A non-DeepSeek model starts OFF silently (no
// refusal line at startup, no line at turn end); an explicit `/tts on` on a
// non-DeepSeek model still answers with the one-line reason naming the model
// (Rule 15: an explicit request that cannot be honoured is answered, never
// silently dropped).
//
// WHY IT SKIPS WHILE `/voice` IS RECORDING. The microphone would capture the
// playback and transcribe it back into the editing line. So a turn that ends
// while the voice mode is ON skips the speech and says so in one line.
//
// WHAT IT REUSES, DELIBERATELY. The synthesis is `deepseekvoice.Speak` (the
// SAME call `gopi tool voice_output` wraps, with the SAME key resolver
// `voiceDeepseekAPIKey` and base URL resolver `voiceDeepseekBaseURL`); the
// playback is the host's own `aplay` / `paplay` (an existing binary invoked,
// never installed here — Rule 35). A missing player is a named refusal, never
// a silent no-op.

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nickhuang99/gopi/internal/agent"
	"github.com/nickhuang99/gopi/internal/config"
	"github.com/nickhuang99/gopi/internal/deepseekvoice"
	"github.com/nickhuang99/gopi/internal/pricing"
	"github.com/nickhuang99/gopi/internal/scratch"
)

// The command's vocabulary (Rule 1): the slash word, its argument words, and the
// state words it reports. The usage block, the refusal sentence and the tests
// read these SAME constants, so a rename cannot leave the help documenting a
// word the switch no longer accepts.
const (
	// chatTtsCommandName is the slash word that owns this file.
	chatTtsCommandName = "tts"
	// chatTtsOnWord / chatTtsOffWord / chatTtsStatusWord are the accepted
	// arguments, in the same grammar `/voice` uses (on/off/status).
	chatTtsOnWord     = "on"
	chatTtsOffWord    = "off"
	chatTtsStatusWord = "status"
	// chatTtsStateOn / chatTtsStateOff are the two words the command REPORTS.
	chatTtsStateOn  = "on"
	chatTtsStateOff = "off"
)

// Playback and synthesis limits (Rule 1: named constants, never literals).
const (
	// chatTtsPlayerAplay / chatTtsPlayerPaplay are the two system players this
	// feature looks for, in order. The first found is used.
	chatTtsPlayerAplay  = "aplay"
	chatTtsPlayerPaplay = "paplay"
	// chatTtsAplayQuietFlag suppresses aplay's stderr progress table; paplay
	// takes none.
	chatTtsAplayQuietFlag = "-q"
	// chatTtsScratchClass is the runtime scratch class the synthesized WAV is
	// staged in (removed when the playback returns).
	chatTtsScratchClass = "chat-tts"
	// chatTtsScratchPattern is the staging directory name pattern.
	chatTtsScratchPattern = "tts-*"
	// chatTtsWavName is the staged audio file's name inside that directory.
	chatTtsWavName = "speech.wav"
	// chatTtsFilePerm is the staged WAV's file mode.
	chatTtsFilePerm = 0o600
	// chatTtsSynthesizeTimeout bounds ONE synthesis request: a hung endpoint
	// must not hold the REPL forever after a reply. It bounds the TTS call ONLY
	// — playback gets its own, longer allowance derived from the audio's own
	// length (chatTtsPlaybackTimeout), because a reply whose audio lasts more
	// than 60 s would otherwise be killed mid-playback (`tts player aplay:
	// signal: killed`).
	chatTtsSynthesizeTimeout = 60 * time.Second
	// chatTtsPlaybackAllowanceNumer / chatTtsPlaybackAllowanceDenom scale the
	// audio's own duration into the playback allowance: 12/10 = 1.2x, so a
	// player that opens/decodes slightly slower than real time is never cut.
	chatTtsPlaybackAllowanceNumer = 12
	chatTtsPlaybackAllowanceDenom = 10
	// chatTtsPlaybackMargin is the fixed slack added to the derived playback
	// allowance (player startup, device open).
	chatTtsPlaybackMargin = 30 * time.Second
	// chatTtsPlaybackFallbackTimeout is the playback allowance when the audio's
	// length cannot be derived at all (not a readable WAV and no usable byte
	// count): the same generous bound the old single ctx gave, never zero.
	chatTtsPlaybackFallbackTimeout = 60 * time.Second
	// chatTtsDefaultWAVByteRate is the endpoint's measured audio byte rate
	// (24000 Hz, 16-bit mono = 48000 B/s), used only when the WAV header carries
	// no usable byte rate of its own.
	chatTtsDefaultWAVByteRate = 24000 * 2
	// chatTtsWAVHeaderMinBytes is the smallest RIFF/WAVE header this parser
	// reads (RIFF + size + WAVE + one chunk header).
	chatTtsWAVHeaderMinBytes = 12
	// chatTtsWAVChunkHeaderBytes is one chunk's id (4) + size (4).
	chatTtsWAVChunkHeaderBytes = 8
	// chatTtsWAVStreamingSize is the "unknown length" size the endpoint writes
	// into the data chunk (0xFFFFFFFF): it is not a byte count.
	chatTtsWAVStreamingSize = 0xFFFFFFFF
	// chatTtsWAVFmtChunkMinBytes is a usable `fmt ` chunk (16 bytes for PCM).
	chatTtsWAVFmtChunkMinBytes = 16
	// chatTtsTruncationMarker is appended to the notice when a reply longer
	// than the endpoint's limit was cut to fit.
	chatTtsTruncationMarker = " (truncated to the TTS text limit)"
)

// The one-line notice templates. Each names the state it just set or the reason
// it refused, so a reader is never left guessing.
const (
	chatTtsOnNote         = "[gopi] tts: " + chatTtsStateOn + " — the final reply of each turn is spoken aloud (this session only).\n"
	chatTtsOffNote        = "[gopi] tts: " + chatTtsStateOff + " — replies are not spoken (this session only).\n"
	chatTtsQueryFmt       = "[gopi] tts: %s — `/tts on` speaks replies, `/tts off` stops (this session only).\n"
	chatTtsBadArgFmt      = "`/%s` takes no argument, `%s`, `%s` or `%s` — %q is not one of them\n"
	chatTtsNoAgent        = "`/%s` flips the reply speech of a running chat, and this carrier holds no agent to flip — use it inside `gopi chat`"
	chatTtsUnsupportedFmt = "[gopi] tts: OFF — the current model engine %q is not DeepSeek, so speaking replies is unsupported here\n"
	chatTtsVoiceBusyNote  = "[gopi] tts: reply not spoken — /voice is recording (so the microphone cannot pick up the playback)\n"
	chatTtsSpeakFailFmt   = "[gopi] tts: reply not spoken: %v\n"
	chatTtsTruncatedFmt   = "[gopi] tts: reply is %d characters, over the %d limit" + chatTtsTruncationMarker + "\n"
	chatTtsNoPlayerFmt    = "no system audio player found on PATH (looked for %s, %s) — install one or silence /tts"
)

// chatTtsUsage is `/help tts`, `/tts help` and the shared table's entry — ONE
// definition. A raw string literal on purpose (help_width_test.go measures a
// help constant that is a string literal; composing it from constants would
// take it out of the 88-column gate silently).
const chatTtsUsage = `Usage: /tts [on|off|status]

Speak the model's FINAL REPLY aloud through the DeepSeek TTS endpoint and the
system audio player (aplay or paplay). On by default for a DeepSeek model on
an interactive gopi chat; an unattended run (gopi chat --once) starts OFF, and
any non-DeepSeek model is off by default (and silent). The toggle is per
session only and is never written back to settings.json.

  on      turn it on (refused, with a reason, on a non-DeepSeek model)
  off     turn it off
  status  report the state without changing it (bare /tts toggles)

Only the final reply text is spoken: never the reasoning ([thinking]) stream,
never tool calls or tool results, and never the console's own notices. A turn
that ends while /voice is recording is skipped with a one-line notice, so the
microphone cannot capture its own playback.

Active only when the current model engine is DeepSeek (the provider inferred
from the model name). The text is sent to the DeepSeek TTS endpoint using the
already configured api_key; a reply longer than the endpoint limit is cut to
it and the cut is reported.

For off FOR GOOD, set settings chat_tts: false or GOPI_CHAT_TTS=0; the
gopi chat --no-tts flag turns it off for one run.`

// chatTtsMode is the session's TTS state. ONE per REPL session, like
// voiceChatMode, because the switch must survive the `/tts` line that set it.
type chatTtsMode struct {
	mu sync.Mutex
	on bool
	// speak is the synthesis+playback seam. Nil means the production
	// implementation (chatTtsSpeakDefault); tests substitute a recorder.
	speak func(ctx context.Context, text string) error
	// voiceActive reports whether `/voice` is currently recording. Nil means
	// "never recording" (a carrier without a voice mode).
	voiceActive func() bool
}

// chatTtsSpeakSeam is the package-level speak seam a test installs before
// driving runChatWithInput; nil means newChatTtsMode leaves the mode's own
// speak nil (the production synthesis+playback path).
var chatTtsSpeakSeam func(ctx context.Context, text string) error

// newChatTtsMode builds the mode for one session. It starts ON when the
// configuration default is ON (config.ChatTtsEnabled), the model is DeepSeek
// AND the run is attended (an interactive `gopi chat`); an UNATTENDED run
// (`gopi chat --once`, any provided-input face — sess.unattended) starts OFF
// whatever the model: nobody is at the console to hear it, and the speech call
// would spend the TTS endpoint + a system player on a run whose answer a script
// consumes. Otherwise it starts OFF. A non-DeepSeek model starts OFF WITHOUT a
// refusal line: the switch is simply unavailable there.
func newChatTtsMode(voiceActive func() bool, model string, unattended bool) *chatTtsMode {
	m := &chatTtsMode{voiceActive: voiceActive, speak: chatTtsSpeakSeam}
	on, _ := config.ChatTtsEnabled()
	if on && !unattended && chatTtsEngineSupported(model) {
		m.on = true
	}
	return m
}

// enabled reports the switch.
func (m *chatTtsMode) enabled() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.on
}

// set flips the switch and returns the new state.
func (m *chatTtsMode) set(on bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.on = on
	return m.on
}

// speakFn returns the synthesis seam, defaulting to the production one.
func (m *chatTtsMode) speakFn() func(ctx context.Context, text string) error {
	if m != nil && m.speak != nil {
		return m.speak
	}
	return chatTtsSpeakDefault
}

// chatTtsArg returns everything the line carried after the command word.
func chatTtsArg(line string) string {
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), chatSlashTrigger+chatTtsCommandName))
}

// chatTtsEngineSupported reports whether model is a DeepSeek engine, using the
// existing provider helper (pricing.ProviderOfModel — the same family rule the
// stats COST box reads). An empty or non-DeepSeek model is unsupported.
func chatTtsEngineSupported(model string) bool {
	return pricing.ProviderOfModel(strings.ToLower(strings.TrimSpace(model))) == pricing.DeepSeek
}

// chatTtsEngineReason returns "" when the model is DeepSeek, else the one-line
// reason the switch is OFF.
func chatTtsEngineReason(model string) string {
	if chatTtsEngineSupported(model) {
		return ""
	}
	return fmt.Sprintf(chatTtsUnsupportedFmt, strings.TrimSpace(model))
}

// chatTtsStateWord renders the switch as the word the console reports.
func chatTtsStateWord(on bool) string {
	if on {
		return chatTtsStateOn
	}
	return chatTtsStateOff
}

// chatTtsHandleLine answers `/tts [on|off|status]` on the REPL.
func chatTtsHandleLine(input *chatInput, ag *agent.Agent, mode *chatTtsMode, line string) {
	if mode == nil {
		return
	}
	arg := strings.ToLower(chatTtsArg(line))
	if ag == nil {
		fmt.Fprintf(input.errWriter(), chatTtsNoAgent+"\n", chatTtsCommandName)
		return
	}
	if commandHelpRequested([]string{arg}) {
		input.WriteNotice(chatTtsUsage + "\n")
		return
	}
	switch arg {
	case "":
		// Toggle. Turning ON on a non-DeepSeek model is refused and leaves the
		// switch OFF with the reason.
		if mode.enabled() {
			mode.set(false)
			input.WriteNotice(chatTtsOffNote)
			return
		}
		if reason := chatTtsEngineReason(ag.Model); reason != "" {
			mode.set(false)
			input.WriteNotice(reason)
			return
		}
		mode.set(true)
		input.WriteNotice(chatTtsOnNote)
		return
	case chatTtsStatusWord:
		state := chatTtsStateWord(mode.enabled())
		input.WriteNotice(fmt.Sprintf(chatTtsQueryFmt, state))
		return
	case chatTtsOnWord:
		if reason := chatTtsEngineReason(ag.Model); reason != "" {
			mode.set(false)
			input.WriteNotice(reason)
			return
		}
		mode.set(true)
		input.WriteNotice(chatTtsOnNote)
		return
	case chatTtsOffWord:
		mode.set(false)
		input.WriteNotice(chatTtsOffNote)
		return
	}
	fmt.Fprintf(input.errWriter(), chatTtsBadArgFmt,
		chatTtsCommandName, chatTtsOnWord, chatTtsOffWord, chatTtsStatusWord, arg)
}

// slashTtsCommand is the shared table's `/tts`: it answers the help request and
// refuses the switch on a carrier that holds no live agent, naming the carrier
// that does (the same shape as slashThinkingCommand).
func slashTtsCommand(args []string, _ CommandContext) (string, error) {
	if commandHelpRequested(args) {
		return chatTtsUsage, nil
	}
	return "", fmt.Errorf(chatTtsNoAgent, chatTtsCommandName)
}

// SpeakReply is the turn-end hook: when the switch is on, the model is DeepSeek
// and /voice is not recording, it speaks text — the turn's FINAL reply — and
// reports every non-speech outcome in one line through the console.
//
// It never runs when the switch is off: OFF is silent by contract.
func (m *chatTtsMode) SpeakReply(input *chatInput, model, text string) {
	if m == nil || !m.enabled() {
		return
	}
	if strings.TrimSpace(text) == "" {
		return
	}
	if m.voiceActive != nil && m.voiceActive() {
		input.WriteNotice(chatTtsVoiceBusyNote)
		return
	}
	if !chatTtsEngineSupported(model) {
		// Non-DeepSeek: the switch is silently off (never a refusal line at
		// turn end; the default is OFF there and the operator asked for
		// nothing).
		m.set(false)
		return
	}
	if n := len([]rune(text)); n > deepseekvoice.MaxTTSTextRunes {
		text = string([]rune(text)[:deepseekvoice.MaxTTSTextRunes])
		input.WriteNotice(fmt.Sprintf(chatTtsTruncatedFmt, n, deepseekvoice.MaxTTSTextRunes))
	}
	// No wall-clock deadline here: the OLD code wrapped synthesis AND playback
	// in one 60 s ctx, which killed `aplay` mid-sentence for any reply whose
	// audio ran past 60 s. Each phase now carries its own bound inside
	// chatTtsSpeakDefault — synthesis 60 s (chatTtsSynthesizeTimeout), playback
	// derived from the audio's own length (chatTtsPlaybackTimeout). The context
	// handed down is cancellation-only, so a session shutdown still stops both.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := m.speakFn()(ctx, text); err != nil {
		input.WriteNotice(fmt.Sprintf(chatTtsSpeakFailFmt, err))
	}
}

// chatTtsLookPath is a variable so a test can drive the missing-player path
// without mutating PATH for the whole process (Rule 17).
var chatTtsLookPath = exec.LookPath

// chatTtsResolvePlayer picks the first system player on PATH. A missing one is
// an explicit error naming both candidates.
func chatTtsResolvePlayer() (string, error) {
	for _, name := range []string{chatTtsPlayerAplay, chatTtsPlayerPaplay} {
		if path, err := chatTtsLookPath(name); err == nil && path != "" {
			return path, nil
		}
	}
	return "", fmt.Errorf(chatTtsNoPlayerFmt, chatTtsPlayerAplay, chatTtsPlayerPaplay)
}

// chatTtsRunPlayer is the player-invocation seam: it runs the system player
// against the staged WAV under the playback deadline it is handed. A variable
// so a test can observe the deadline the player is given (the regression the
// 60 s ctx caused was invisible to a seam that ignored the deadline).
var chatTtsRunPlayer = func(ctx context.Context, player string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, player, args...).CombinedOutput()
}

// chatTtsAudioDuration derives a WAV's playback length from its own bytes: the
// `fmt ` chunk carries the byte rate and the `data` chunk the PCM byte count.
// The endpoint streams a data chunk whose size field is 0xFFFFFFFF (unknown
// length), so when the declared size is unusable the ACTUAL bytes received are
// the audio and are converted at the header's byte rate. A non-WAV or headerless
// buffer falls back to the measured endpoint byte rate over the whole buffer.
func chatTtsAudioDuration(audio []byte) time.Duration {
	if len(audio) < chatTtsWAVHeaderMinBytes || string(audio[0:4]) != "RIFF" || string(audio[8:12]) != "WAVE" {
		return time.Duration(float64(len(audio)) / float64(chatTtsDefaultWAVByteRate) * float64(time.Second))
	}
	byteRate := uint32(0)
	dataBytes := -1
	off := chatTtsWAVHeaderMinBytes
	for off+chatTtsWAVChunkHeaderBytes <= len(audio) {
		id := string(audio[off : off+4])
		size := int(binary.LittleEndian.Uint32(audio[off+4 : off+8]))
		body := off + chatTtsWAVChunkHeaderBytes
		switch id {
		case "fmt ":
			if size >= chatTtsWAVFmtChunkMinBytes && body+chatTtsWAVFmtChunkMinBytes <= len(audio) {
				byteRate = binary.LittleEndian.Uint32(audio[body+8 : body+12])
			}
		case "data":
			if size > 0 && size != chatTtsWAVStreamingSize && body+size <= len(audio) {
				dataBytes = size
			} else {
				dataBytes = len(audio) - body
			}
		}
		if size <= 0 || size == chatTtsWAVStreamingSize {
			break
		}
		// Chunks are word-aligned (a pad byte follows an odd size).
		off = body + size + (size & 1)
		if dataBytes >= 0 {
			break
		}
	}
	if dataBytes < 0 {
		dataBytes = len(audio)
	}
	if byteRate == 0 {
		byteRate = chatTtsDefaultWAVByteRate
	}
	return time.Duration(float64(dataBytes) / float64(byteRate) * float64(time.Second))
}

// chatTtsPlaybackTimeout derives the playback allowance for one synthesized
// audio buffer: 1.2× its own length plus a fixed margin, clamped to the
// operator's ceiling (config.ChatTtsMaxSeconds — the three-channel knob
// chat_tts_max_seconds). A length that cannot be derived falls back to a fixed
// generous bound, never to zero.
func chatTtsPlaybackTimeout(audio []byte) time.Duration {
	limit := time.Duration(config.ChatTtsMaxSeconds().Seconds) * time.Second
	derived := chatTtsPlaybackFallbackTimeout
	if d := chatTtsAudioDuration(audio); d > 0 {
		derived = d*chatTtsPlaybackAllowanceNumer/chatTtsPlaybackAllowanceDenom + chatTtsPlaybackMargin
	}
	if limit > 0 && derived > limit {
		derived = limit
	}
	return derived
}

// chatTtsSynthesize is the synthesis seam (deepseekvoice.Speak), a variable so a
// test can answer the TTS call in-process without a network round trip.
var chatTtsSynthesize = func(ctx context.Context, key, base, text string) (*deepseekvoice.Speech, error) {
	return deepseekvoice.Speak(ctx, deepseekvoice.TTSOptions{
		APIKey:  key,
		BaseURL: base,
		Text:    text,
		Format:  deepseekvoice.FormatWAV,
	})
}

// chatTtsSpeakDefault is the production synthesis + playback: resolve the
// player FIRST (so a missing player is reported before any network call), call
// deepseekvoice.Speak, stage the WAV in the scratch tree, and invoke the player.
func chatTtsSpeakDefault(ctx context.Context, text string) error {
	player, err := chatTtsResolvePlayer()
	if err != nil {
		return err
	}
	key, err := voiceDeepseekAPIKey()
	if err != nil {
		return err
	}
	base := voiceDeepseekBaseURL(&voiceOptions{})
	// SYNTHESIS gets its own bound (chatTtsSynthesizeTimeout). Playback gets a
	// SEPARATE, audio-length-derived allowance below — the single 60 s ctx this
	// replaces killed aplay on any reply whose audio ran past 60 s.
	synthCtx, cancelSynth := context.WithTimeout(ctx, chatTtsSynthesizeTimeout)
	speech, err := chatTtsSynthesize(synthCtx, key, base, text)
	cancelSynth()
	if err != nil {
		return err
	}
	dir, err := scratch.MkdirTemp(chatTtsScratchClass, chatTtsScratchPattern)
	if err != nil {
		return fmt.Errorf("tts: stage audio: %w", err)
	}
	defer os.RemoveAll(dir) //stylegate:ignore best-effort cleanup of the staging directory this call created
	path := filepath.Join(dir, chatTtsWavName)
	if err := os.WriteFile(path, speech.Audio, chatTtsFilePerm); err != nil {
		return fmt.Errorf("tts: write %s: %w", path, err)
	}
	args := []string{path}
	if filepath.Base(player) == chatTtsPlayerAplay {
		args = []string{chatTtsAplayQuietFlag, path}
	}
	playCtx, cancelPlay := context.WithTimeout(ctx, chatTtsPlaybackTimeout(speech.Audio))
	defer cancelPlay()
	out, err := chatTtsRunPlayer(playCtx, player, args...)
	if err != nil {
		return fmt.Errorf("tts player %s: %w: %s", filepath.Base(player), err, strings.TrimSpace(string(out)))
	}
	return nil
}
