package main

// cli_voice_deepseek.go — the DeepSeek voice engine arm (ASR batch + the TTS
// verb's request side): the FALLBACK transcription engine for operators who
// hold a DeepSeek API key and no Volcengine account.
//
// WHAT IT IS, AND WHAT IT DELIBERATELY IS NOT.
//
//	ASR  POST {base}/v1/tools/asr  — multipart upload of a 16-bit PCM WAV or an
//	     Ogg Opus file; ONE answer at the end (no partials, no streaming). The
//	     transcript is the same `text` every other engine returns.
//	TTS  POST {base}/v1/tools/tts  — JSON {"text","voice_id","format"} → the
//	     audio bytes; the `gopi tool voice_output` verb wraps this call.
//
// THE CREDENTIAL IS NOT A SECOND KEY. DeepSeek voice reuses the `api_key` gopi
// already resolves for the model endpoint (deepseek.ResolveClaudeAPIKey:
// ANTHROPIC_AUTH_TOKEN > DEEPSEEK_API_KEY > settings.json api_key). The
// operator's decision (2026-12-19) is one account, one key.
//
// THE BOUNDARY IS PART OF THE CONTRACT (devdoc/deepseek-voice-api.md): the ASR
// endpoint is batch-only, so realtime "text while you speak" stays on the
// streaming engines — a TTS call cannot fill that gap. voiceRealtimeHasInterim
// already answers false for this engine, and voiceReportRealtimeNoInterim
// prints the honest sentence naming the engine that DOES stream.
//
// TRANSCODING. The ASR endpoint accepts only 16-bit PCM WAV or Ogg Opus; mp3 is
// refused by the vendor with HTTP 400 (measured 2026-12-19). MP3 is the one
// container an operator most often has on disk (a phone recording, a voice
// memo), so the arm transcodes it with ffmpeg when ffmpeg is on PATH — the
// SAME external-binary trade the local engine makes for llama-funasr-cli
// (Rule 35: an existing binary, invoked, never installed here). No ffmpeg →
// a refusal that names the tool and the two accepted containers, never a
// silent upload.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/nickhuang99/gopi/internal/config"
	"github.com/nickhuang99/gopi/internal/deepseek"
	"github.com/nickhuang99/gopi/internal/deepseekvoice"
	"github.com/nickhuang99/gopi/internal/scratch"
)

// The engine's operator-facing label (the HTTP contract's /health and
// /transcribe rows). Its own value, like every other engine's, so a client can
// tell which engine transcribed from the response alone.
const voiceDeepseekEngineLabel = "deepseek"

// Flags and constants the arm reads. Named once (Rule 1b/13).
const (
	// voiceFlagDeepseekBaseURL is the endpoint ROOT override for BOTH DeepSeek
	// voice endpoints — the CLI rung of the three-channel knob whose env and
	// settings rungs are config.AudioDeepseekBaseURLEnv / the deepseek block.
	voiceFlagDeepseekBaseURL = config.AudioDeepseekBaseURLFlag
	// voiceFlagDeepseekAPIKey is the CLI rung of the audio engine's own key.
	voiceFlagDeepseekAPIKey = config.AudioDeepseekAPIKeyFlag
	// voiceDeepseekFFmpegBin is the transcoder the mp3 path invokes.
	voiceDeepseekFFmpegBin = "ffmpeg"
	// voiceDeepseekTranscodeRateHz is the sampled rate the vendor accepts as
	// 16-bit PCM WAV (24000Hz is also what its TTS emits).
	voiceDeepseekTranscodeRateHz = 24000
	// voiceDeepseekTranscodePattern is the scratch file name prefix.
	voiceDeepseekTranscodePattern = "deepseek-voice-*.wav"
	// voiceDeepseekStopTimeoutSec bounds the ffmpeg transcode.
	voiceDeepseekStopTimeoutSec = 120
)

// voiceDeepseekBaseURL resolves the endpoint root with the CLI flag on top of
// config.ResolveAudioDeepseek (settings block + env), and the package default
// as the floor — flag > env > settings > built-in default (Rule 2: one
// resolution for the notice and the wire).
func voiceDeepseekBaseURL(opts *voiceOptions) string {
	base := ""
	if cfg, err := config.FromSettingsFile(config.ResolveSettingsPath()); err == nil && cfg != nil {
		base = config.ResolveAudioDeepseek(cfg).BaseURL
	}
	if opts != nil {
		if v := strings.TrimSpace(opts.deepseekBaseURL); v != "" {
			base = v
		}
	}
	return deepseekvoice.BaseURLOf(base)
}

// voiceDeepseekCredential resolves the DeepSeek voice engine's API key and the
// SOURCE label a notice may print (never the value). Precedence (Rule 2, one
// resolution): flag --deepseek-api-key > $GOPI_AUDIO_DEEPSEEK_API_KEY >
// settings audio_engine_param.deepseek.api_key > the model endpoint's key
// (ANTHROPIC_AUTH_TOKEN > DEEPSEEK_API_KEY > settings api_key, through
// deepseek.ResolveClaudeAPIKeyWithSource). A placeholder on any rung is refused
// before the request, naming the channel it came from.
func voiceDeepseekCredential(opts *voiceOptions) (string, string, error) {
	if opts != nil {
		if v := strings.TrimSpace(opts.deepseekAPIKey); v != "" {
			where := "--" + config.AudioDeepseekAPIKeyFlag
			if err := deepseek.RefusePlaceholderCredential(where, v); err != nil {
				return "", "", fmt.Errorf("deepseek voice: %w", err)
			}
			return v, where, nil
		}
	}
	cfg, err := config.FromSettingsFile(config.ResolveSettingsPath())
	if err != nil {
		return "", "", fmt.Errorf("deepseek voice: read settings: %w", err)
	}
	if p, src := config.ResolveAudioDeepseekWithSource(cfg); strings.TrimSpace(p.APIKey) != "" {
		if err := deepseek.RefusePlaceholderCredential(src, p.APIKey); err != nil {
			return "", "", fmt.Errorf("deepseek voice: %w", err)
		}
		return p.APIKey, src, nil
	}
	mcfg, err := deepseek.LoadConfig(deepseek.SettingsPath())
	if err != nil {
		return "", "", fmt.Errorf("deepseek voice: read settings: %w", err)
	}
	key, src, kerr := deepseek.ResolveClaudeAPIKeyWithSource(mcfg)
	if kerr != nil {
		return "", "", fmt.Errorf("deepseek voice needs a DeepSeek API key (set %s, audio_engine_param.deepseek.api_key, or the model endpoint's key): %w", config.AudioDeepseekAPIKeyEnv, kerr)
	}
	return key, src, nil
}

// voiceDeepseekAPIKey keeps the value-only call shape for the request arms; the
// source is what the notice prints.
func voiceDeepseekAPIKey() (string, error) {
	key, _, err := voiceDeepseekCredential(nil)
	return key, err
}

// voiceDeepseekPrivacyNotice is the line every DeepSeek upload announces —
// the same disclosure contract the Volcengine cloud arms keep: WHAT leaves
// (the audio), WHERE it goes (the resolved endpoint), and HOW to get back
// (--engine local). It prints the credential's SOURCE (channel name or path)
// and never a key value.
func voiceDeepseekPrivacyNotice(opts *voiceOptions) string {
	cred := "unresolvable"
	if _, src, err := voiceDeepseekCredential(opts); err == nil {
		cred = "from " + src
	}
	return fmt.Sprintf(
		"[voice] PRIVACY — engine %s UPLOADS the audio to %s%s; the recording leaves this machine. credential: %s. %s",
		config.AudioEngineDeepseek,
		voiceDeepseekBaseURL(opts),
		deepseekvoice.ASRPath,
		cred,
		voiceBackToLocalHint())
}

func voiceReportDeepseekPrivacy(opts *voiceOptions) {
	fmt.Fprintf(os.Stderr, "%s\n", voiceDeepseekPrivacyNotice(opts))
}

// voiceDeepseekDepsReady answers "can this arm run?" BEFORE any audio moves:
// a resolvable API key is the one dependency (there are no weights, no
// runtime, no resource id).
func voiceDeepseekDepsReady(opts *voiceOptions) string {
	if _, _, err := voiceDeepseekCredential(opts); err != nil {
		return err.Error()
	}
	return ""
}

// transcribeFileDeepseek runs the DeepSeek ASR arm over one audio file. Same
// signature and error discipline as transcribeFileDoubao so every caller stays
// engine-blind.
func transcribeFileDeepseek(opts *voiceOptions, audioPath string) (string, time.Duration, error) {
	key, _, err := voiceDeepseekCredential(opts)
	if err != nil {
		return "", 0, err
	}
	upload, cleanup, err := voiceDeepseekUploadable(audioPath)
	if err != nil {
		return "", 0, err
	}
	defer cleanup()

	start := time.Now()
	res, err := deepseekvoice.Transcribe(context.Background(), deepseekvoice.Options{
		APIKey:    key,
		BaseURL:   voiceDeepseekBaseURL(opts),
		AudioFile: upload,
	})
	if err != nil {
		return "", 0, voiceDeepseekError(err)
	}
	elapsed := time.Since(start)
	text := strings.TrimSpace(res.Text)
	if text == "" {
		return "", elapsed, voiceNoTranscriptVerdict(voiceEngineLabel(opts), nil)
	}
	return text, elapsed, nil
}

// voiceDeepseekError wraps a client failure in the operator-facing line the
// other arms use; the vendor's own message (APIError already quotes status +
// request_id + body) stays verbatim.
func voiceDeepseekError(err error) error {
	return fmt.Errorf("deepseek voice: %w", err)
}

// voiceDeepseekUploadable returns a path the ASR endpoint accepts, plus the
// cleanup to run when it is a transcoded temporary. WAV and Ogg are sent as
// they are; anything else is transcoded to 16-bit PCM WAV with ffmpeg when it
// is on PATH, and refused BY NAME when it is not (Rule 15: never upload a
// container the vendor is known to refuse).
func voiceDeepseekUploadable(path string) (string, func(), error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", nil, fmt.Errorf("deepseek voice: read %s: %w", path, err)
	}
	container := deepseekvoice.SniffContainer(raw)
	if deepseekvoice.ContainerAccepted(container) {
		return path, func() {}, nil
	}
	bin, lookErr := exec.LookPath(voiceDeepseekFFmpegBin)
	if lookErr != nil {
		return "", nil, fmt.Errorf(
			"deepseek voice: %s is %s (magic sniff), and the ASR endpoint accepts only 16-bit PCM WAV or Ogg Opus — "+
				"transcode it first (or install %s, which this arm uses when present) with: %s -i %s -ar %d -ac 1 -c:a pcm_s16le out.wav",
			filepath.Base(path), container, voiceDeepseekFFmpegBin, voiceDeepseekFFmpegBin, path, voiceDeepseekTranscodeRateHz)
	}
	f, err := scratch.CreateTemp("", voiceDeepseekTranscodePattern)
	if err != nil {
		return "", nil, fmt.Errorf("deepseek voice: stage transcoded audio: %w", err)
	}
	out := f.Name()
	if cerr := f.Close(); cerr != nil {
		return "", nil, fmt.Errorf("deepseek voice: close staged transcode %s: %w", out, cerr)
	}
	ctx, cancel := context.WithTimeout(context.Background(), voiceDeepseekStopTimeoutSec*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-v", "error", "-y", "-i", path,
		"-ar", fmt.Sprintf("%d", voiceDeepseekTranscodeRateHz), "-ac", "1", "-c:a", "pcm_s16le", out)
	if outBytes, cerr := cmd.CombinedOutput(); cerr != nil {
		if rmErr := os.Remove(out); rmErr != nil && !os.IsNotExist(rmErr) {
			fmt.Fprintf(os.Stderr, "[voice] could not remove the staged transcode %s: %v\n", out, rmErr)
		}
		return "", nil, fmt.Errorf("deepseek voice: transcode %s with %s: %w: %s",
			filepath.Base(path), voiceDeepseekFFmpegBin, cerr, strings.TrimSpace(string(outBytes)))
	}
	cleanup := func() {
		if rmErr := os.Remove(out); rmErr != nil && !os.IsNotExist(rmErr) {
			fmt.Fprintf(os.Stderr, "[voice] could not remove the staged transcode %s: %v\n", out, rmErr)
		}
	}
	return out, cleanup, nil
}

// ── gopi tool voice_output (TTS) ────────────────────────────────────────────

const (
	// voiceOutputCLIVerb is the leaf word under `gopi tool` (Rule 1b).
	// voiceOutputFlagVoice / Format / Out / TextFile are the verb's four flags.
	voiceOutputFlagOut      = "out"
	voiceOutputFlagVoice    = "voice"
	voiceOutputFlagFormat   = "format"
	voiceOutputFlagTextFile = "text-file"
	// voiceOutputDefaultOut is used when --out is omitted: the speech is a
	// file artifact, so a default name in the CURRENT directory is honest
	// about being a file the operator asked for by running the verb.
	voiceOutputDefaultOut = "speech.wav"
	// voiceOutputExitUsage / voiceOutputExitError mirror the canvas verb's two
	// failure statuses: misuse (2) and a failed synthesis/write (1).
	voiceOutputExitUsage = 2
	voiceOutputExitError = 1
)

// voiceOutputUsage is the page `gopi tool voice_output -h` prints. The voice
// ids and formats are rendered from the package's own lists, so the page
// cannot promise a value the request refuses.
var voiceOutputUsage = "usage: gopi tool voice_output <text> | --text-file FILE --out speech.wav\n" +
	"  synthesizes speech with the DeepSeek TTS endpoint (POST " + deepseekvoice.TTSPath + ")\n" +
	"  and writes the audio to a file.\n" +
	"\n" +
	"  --out PATH        output audio file (default " + voiceOutputDefaultOut + ")\n" +
	"  --voice ID        voice id: " + strings.Join(deepseekvoice.TTSVoices, " | ") + " (default " + deepseekvoice.DefaultVoiceID + ")\n" +
	"  --format FMT      wav | pcm (default " + deepseekvoice.DefaultFormat + "; pcm is headerless 24kHz mono s16le)\n" +
	"  --text-file FILE  read the text to speak from FILE instead of the operand\n" +
	"  -h, --help        this page\n" +
	"\n" +
	"  The credential is the DeepSeek api_key already configured for the model\n" +
	"  endpoint (ANTHROPIC_AUTH_TOKEN / DEEPSEEK_API_KEY / settings.json api_key);\n" +
	"  no second key. Endpoint root: settings audio_engine_param.deepseek.base_url,\n" +
	"  $" + config.AudioDeepseekBaseURLEnv + ", or --" + voiceFlagDeepseekBaseURL + ".\n" +
	"  Key: settings audio_engine_param.deepseek.api_key, $" + config.AudioDeepseekAPIKeyEnv + ",\n" +
	"  or --" + voiceFlagDeepseekAPIKey + " (outrank the model endpoint's key).\n" +
	"  Limits: " + fmt.Sprintf("%d", deepseekvoice.MaxTTSTextRunes) + " characters per call.\n"

// isVoiceOutputSubcommand reports whether argv begins with the voice_output
// word — the leaf predicate the `tool` group forwards to (same shape as every
// other leaf: the group hands back the word in front of the tail).
func isVoiceOutputSubcommand(args []string) bool {
	if len(args) == 0 || args[0] != CliVerbVoiceOutput {
		return false
	}
	os.Exit(runVoiceOutputSubcommand(args[1:]))
	return true
}

// runVoiceOutputSubcommand parses the operands, synthesizes, writes the file.
// It returns the exit status instead of exiting itself so isVoiceOutput is the
// ONE place that calls Exit (the canvas verb's pattern).
func runVoiceOutputSubcommand(args []string) int {
	text := ""
	textFile := ""
	out := ""
	voiceID := ""
	format := ""
	baseURL := ""
	apiKey := ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-h" || a == "--help":
			fmt.Print(voiceOutputUsage)
			return 0
		case a == "--"+voiceOutputFlagOut || a == "--"+voiceOutputFlagVoice ||
			a == "--"+voiceOutputFlagFormat || a == "--"+voiceOutputFlagTextFile ||
			a == "--"+voiceFlagDeepseekBaseURL || a == "--"+voiceFlagDeepseekAPIKey:
			if i+1 >= len(args) {
				fmt.Fprintf(os.Stderr, "gopi tool voice_output: %s needs a value\n\n%s\n", a, voiceOutputUsage)
				return voiceOutputExitUsage
			}
			v := args[i+1]
			i++
			switch a {
			case "--" + voiceOutputFlagOut:
				out = strings.TrimSpace(v)
			case "--" + voiceOutputFlagVoice:
				voiceID = strings.TrimSpace(v)
			case "--" + voiceOutputFlagFormat:
				format = strings.TrimSpace(v)
			case "--" + voiceOutputFlagTextFile:
				textFile = strings.TrimSpace(v)
			case "--" + voiceFlagDeepseekBaseURL:
				baseURL = strings.TrimSpace(v)
			case "--" + voiceFlagDeepseekAPIKey:
				apiKey = strings.TrimSpace(v)
			}
		case strings.HasPrefix(a, "-") && a != "-":
			fmt.Fprintf(os.Stderr, "gopi tool voice_output: unknown flag %q\n\n%s\n", a, voiceOutputUsage)
			return voiceOutputExitUsage
		default:
			if text != "" {
				fmt.Fprintf(os.Stderr, "gopi tool voice_output: takes ONE text operand (or --%s), got %q and %q\n", voiceOutputFlagTextFile, text, a)
				return voiceOutputExitUsage
			}
			text = a
		}
	}
	if textFile != "" {
		if text != "" {
			fmt.Fprintf(os.Stderr, "gopi tool voice_output: give either a text operand or --%s, not both\n", voiceOutputFlagTextFile)
			return voiceOutputExitUsage
		}
		raw, err := os.ReadFile(textFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "gopi tool voice_output: read %s: %v\n", textFile, err)
			return voiceOutputExitError
		}
		text = string(raw)
	}
	if strings.TrimSpace(text) == "" {
		fmt.Fprintf(os.Stderr, "gopi tool voice_output: no text to speak\n\n%s\n", voiceOutputUsage)
		return voiceOutputExitUsage
	}
	if out == "" {
		out = voiceOutputDefaultOut
	}
	if voiceID != "" && !voiceOutputAllowed(voiceID, deepseekvoice.TTSVoices) {
		fmt.Fprintf(os.Stderr, "gopi tool voice_output: unknown voice %q — want one of %s\n", voiceID, strings.Join(deepseekvoice.TTSVoices, ", "))
		return voiceOutputExitUsage
	}
	if format != "" && !voiceOutputAllowed(format, deepseekvoice.TTSFormats) {
		fmt.Fprintf(os.Stderr, "gopi tool voice_output: unknown format %q — want one of %s\n", format, strings.Join(deepseekvoice.TTSFormats, ", "))
		return voiceOutputExitUsage
	}

	key, credSrc, err := voiceDeepseekCredential(&voiceOptions{deepseekAPIKey: apiKey})
	if err != nil {
		fmt.Fprintf(os.Stderr, "gopi tool voice_output: %v\n", err)
		return voiceOutputExitError
	}
	resolvedBase := baseURL
	if resolvedBase == "" {
		resolvedBase = voiceDeepseekBaseURL(&voiceOptions{})
	}
	fmt.Fprintf(os.Stderr, "[voice] PRIVACY — engine %s SAVES synthesized speech locally; the TEXT is sent to %s%s. credential: from %s\n",
		config.AudioEngineDeepseek, deepseekvoice.BaseURLOf(resolvedBase), deepseekvoice.TTSPath, credSrc)

	speech, err := deepseekvoice.Speak(context.Background(), deepseekvoice.TTSOptions{
		APIKey:  key,
		BaseURL: resolvedBase,
		Text:    text,
		VoiceID: voiceID,
		Format:  format,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "gopi tool voice_output: %v\n", err)
		return voiceOutputExitError
	}
	if err := os.WriteFile(out, speech.Audio, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "gopi tool voice_output: write %s: %v\n", out, err)
		return voiceOutputExitError
	}
	fmt.Fprintf(os.Stderr, "[voice] wrote %d bytes of %s audio (%s, voice %s, %.2fs) to %s\n",
		len(speech.Audio), speech.Format, speech.ContentType, speech.VoiceID, speech.Elapsed.Seconds(), out)
	fmt.Println(out)
	return 0
}

// voiceOutputAllowed reports whether v is one of the accepted values.
func voiceOutputAllowed(v string, allowed []string) bool {
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}
