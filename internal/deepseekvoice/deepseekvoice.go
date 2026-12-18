// Package deepseekvoice is the DeepSeek official voice API client — speech to
// text (POST /v1/tools/asr, ONE batch upload per recording) and text to speech
// (POST /v1/tools/tts).
//
// WHY IT EXISTS. gopi's voice surface had one vendor (Volcengine / 豆包): the
// recording engine, the two streaming engines and the local Fun-ASR-Nano
// runtime. An operator who registered only a DeepSeek API key — and the same
// key already configured for the model endpoint — got no speech-to-text at all.
// This package is the FALLBACK engine: it reuses that one key (Authorization:
// Bearer <api_key>) and needs no second credential, no weights and no runtime.
//
// THE BOUNDARY IS PART OF THE CONTRACT, not an omission. The ASR endpoint is
// batch-only — one upload, one answer at the end — so there is no interim text
// while the operator speaks; realtime display stays on the streaming engines
// (and a TTS call cannot substitute for it). The TTS endpoint has a WebSocket
// streaming shape upstream, but this package implements the HTTP one only: the
// CLI writes a whole file, and a streaming TTS client is not what a fallback
// needs.
//
// NO NEW DEPENDENCY (PROJECT.md Rule 35): standard library only.
package deepseekvoice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DefaultBaseURL is the DeepSeek API root. Both voice endpoints derive from it
// ({base}/v1/tools/asr, {base}/v1/tools/tts); the model endpoint's base_url is
// NOT reused because it usually carries an "/anthropic" suffix that belongs to
// a different API surface.
const DefaultBaseURL = "https://api.deepseek.com"

// Endpoint paths, relative to the base URL (Rule 1b: one spelling).
const (
	ASRPath = "/v1/tools/asr"
	TTSPath = "/v1/tools/tts"
)

// Limits published by the API (measured 2026-12-19, devdoc/deepseek-voice-api.md).
const (
	// MaxASRBytes is the ASR upload limit (8 MiB).
	MaxASRBytes = 8 << 20
	// MaxASRSeconds is the ASR duration limit (120 s).
	MaxASRSeconds = 120
	// MaxTTSTextRunes is the TTS text limit (10000 characters).
	MaxTTSTextRunes = 10000
)

// TTS voices accepted by the endpoint (the server names exactly these two in
// its own 400 for an unknown voice_id).
const (
	VoiceStella = "stella"
	VoiceTide   = "tide"
)

// TTS output formats. "wav" carries a RIFF header; "pcm" is headerless
// 24 kHz mono signed 16-bit little-endian.
const (
	FormatWAV = "wav"
	FormatPCM = "pcm"
)

// TTSVoices lists the accepted voice ids, in the order the help prints them.
var TTSVoices = []string{VoiceStella, VoiceTide}

// TTSFormats lists the accepted output formats.
var TTSFormats = []string{FormatWAV, FormatPCM}

// DefaultVoiceID is the endpoint's default voice.
const DefaultVoiceID = VoiceStella

// DefaultFormat is the endpoint's default output format.
const DefaultFormat = FormatWAV

// Audio containers the ASR endpoint accepts: a 16-bit PCM WAV or an Ogg Opus
// stream. Anything else (mp3 measured 400) must be transcoded before upload.
const (
	ContainerWAV   = "wav"
	ContainerOgg   = "ogg"
	ContainerMP3   = "mp3"
	ContainerFLAC  = "flac"
	ContainerOther = "other"
)

const (
	// defaults for the HTTP client: a whole recording is uploaded and the
	// service answers once, so the timeout is generous but bounded.
	defaultHTTPTimeout = 120 * time.Second
)

// Options is one transcription request.
type Options struct {
	// APIKey is required; Authorization: Bearer <APIKey>.
	APIKey string
	// BaseURL overrides DefaultBaseURL when non-empty.
	BaseURL string
	// AudioFile is the path of the audio to upload.
	AudioFile string
	// HTTPClient overrides the package client when non-nil (tests, custom TLS).
	HTTPClient *http.Client
}

// Result is what the ASR endpoint answered.
type Result struct {
	RequestID  string `json:"request_id"`
	Text       string `json:"text"`
	DurationMS int    `json:"duration_ms"`
	// Elapsed is the client-side round trip of the HTTP request.
	Elapsed time.Duration `json:"-"`
}

// TTSOptions is one synthesis request.
type TTSOptions struct {
	APIKey     string
	BaseURL    string
	Text       string
	VoiceID    string
	Format     string
	HTTPClient *http.Client
}

// Speech is what the TTS endpoint answered.
type Speech struct {
	Audio       []byte
	ContentType string
	VoiceID     string
	Format      string
	Elapsed     time.Duration
}

// APIError is a non-2xx answer carrying the vendor's own explanation.
type APIError struct {
	Operation  string // "asr" or "tts"
	StatusCode int
	Status     string
	Body       string
	RequestID  string
}

func (e *APIError) Error() string {
	req := ""
	if e.RequestID != "" {
		req = fmt.Sprintf(" (request_id %s)", e.RequestID)
	}
	body := strings.TrimSpace(e.Body)
	if len(body) > apiErrorBodyLimit {
		body = body[:apiErrorBodyLimit] + "…"
	}
	return fmt.Sprintf("deepseek %s: HTTP %d %s%s: %s", e.Operation, e.StatusCode, e.Status, req, body)
}

// apiErrorBodyLimit bounds how much of the vendor's error body a message
// quotes (Rule 1: a named limit, not an inline literal).
const apiErrorBodyLimit = 400

// ErrEmptyAudio is returned when Transcribe is called with no AudioFile.
var ErrEmptyAudio = errors.New("deepseek asr: no audio file given")

// BaseURLOf resolves an explicit base URL over the default and trims a
// trailing slash so the endpoint path joins cleanly.
func BaseURLOf(explicit string) string {
	b := strings.TrimSpace(explicit)
	if b == "" {
		b = DefaultBaseURL
	}
	return strings.TrimRight(b, "/")
}

// SniffContainer classifies the audio bytes by MAGIC, never by file name (the
// same rule the local decoder's contract states): a WAV renamed .mp3 is still a
// WAV, and an mp3 renamed .wav is still refused.
func SniffContainer(data []byte) string {
	if len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WAVE" {
		return ContainerWAV
	}
	// Ogg: "OggS" ... the stream carries an "OpusHead" identification header;
	// the page header alone is enough of a container signature to send it, and
	// the service decides whether the codec inside is Opus.
	if len(data) >= 4 && string(data[0:4]) == "OggS" {
		return ContainerOgg
	}
	if len(data) >= 3 && string(data[0:3]) == "ID3" {
		return ContainerMP3
	}
	if len(data) >= 2 && data[0] == 0xFF && data[1]&0xE0 == 0xE0 {
		return ContainerMP3
	}
	if len(data) >= 4 && string(data[0:4]) == "fLaC" {
		return ContainerFLAC
	}
	return ContainerOther
}

// ContainerAccepted reports whether the ASR endpoint takes this container as
// is.
func ContainerAccepted(c string) bool { return c == ContainerWAV || c == ContainerOgg }

// Transcribe uploads one audio file and returns the transcript.
func Transcribe(ctx context.Context, opts Options) (*Result, error) {
	key := strings.TrimSpace(opts.APIKey)
	if key == "" {
		return nil, fmt.Errorf("deepseek asr: an API key is required (Authorization: Bearer <api_key>)")
	}
	if strings.TrimSpace(opts.AudioFile) == "" {
		return nil, ErrEmptyAudio
	}
	raw, err := os.ReadFile(opts.AudioFile)
	if err != nil {
		return nil, fmt.Errorf("deepseek asr: read %s: %w", opts.AudioFile, err)
	}
	if len(raw) > MaxASRBytes {
		return nil, fmt.Errorf("deepseek asr: %s is %d bytes, over the %d-byte upload limit",
			filepath.Base(opts.AudioFile), len(raw), MaxASRBytes)
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", filepath.Base(opts.AudioFile))
	if err != nil {
		return nil, fmt.Errorf("deepseek asr: build multipart: %w", err)
	}
	if _, werr := part.Write(raw); werr != nil {
		return nil, fmt.Errorf("deepseek asr: write audio part: %w", werr)
	}
	if cerr := mw.Close(); cerr != nil {
		return nil, fmt.Errorf("deepseek asr: close multipart: %w", cerr)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, BaseURLOf(opts.BaseURL)+ASRPath, &body)
	if err != nil {
		return nil, fmt.Errorf("deepseek asr: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", mw.FormDataContentType())

	started := time.Now()
	resp, err := clientOf(opts.HTTPClient).Do(req)
	elapsed := time.Since(started)
	if err != nil {
		return nil, fmt.Errorf("deepseek asr: %w", err)
	}
	defer func() { _ = resp.Body.Close() }() //stylegate:ignore close on the response body already fully read below; nothing to propagate
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("deepseek asr: read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &APIError{Operation: "asr", StatusCode: resp.StatusCode, Status: resp.Status, Body: string(respBody)}
	}
	var out Result
	if err := json.Unmarshal(respBody, &out); err != nil {
		return nil, fmt.Errorf("deepseek asr: decode response: %w (body: %.200s)", err, respBody)
	}
	out.Elapsed = elapsed
	return &out, nil
}

// Speak synthesizes text and returns the audio bytes.
func Speak(ctx context.Context, opts TTSOptions) (*Speech, error) {
	key := strings.TrimSpace(opts.APIKey)
	if key == "" {
		return nil, fmt.Errorf("deepseek tts: an API key is required (Authorization: Bearer <api_key>)")
	}
	text := strings.TrimSpace(opts.Text)
	if text == "" {
		return nil, fmt.Errorf("deepseek tts: the text is empty")
	}
	if n := len([]rune(text)); n > MaxTTSTextRunes {
		return nil, fmt.Errorf("deepseek tts: the text is %d characters, over the %d-character limit", n, MaxTTSTextRunes)
	}
	voice := strings.TrimSpace(opts.VoiceID)
	if voice == "" {
		voice = DefaultVoiceID
	}
	format := strings.TrimSpace(opts.Format)
	if format == "" {
		format = DefaultFormat
	}
	payload, err := json.Marshal(map[string]string{
		"text":     text,
		"voice_id": voice,
		"format":   format,
	})
	if err != nil {
		return nil, fmt.Errorf("deepseek tts: encode request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, BaseURLOf(opts.BaseURL)+TTSPath, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("deepseek tts: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")

	started := time.Now()
	resp, err := clientOf(opts.HTTPClient).Do(req)
	elapsed := time.Since(started)
	if err != nil {
		return nil, fmt.Errorf("deepseek tts: %w", err)
	}
	defer func() { _ = resp.Body.Close() }() //stylegate:ignore close on the response body already fully read below; nothing to propagate
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxTTSPayloadBytes))
	if err != nil {
		return nil, fmt.Errorf("deepseek tts: read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &APIError{Operation: "tts", StatusCode: resp.StatusCode, Status: resp.Status, Body: string(respBody)}
	}
	return &Speech{
		Audio:       respBody,
		ContentType: resp.Header.Get("Content-Type"),
		VoiceID:     voice,
		Format:      format,
		Elapsed:     elapsed,
	}, nil
}

// maxResponseBytes caps the JSON answer of the ASR endpoint (a transcript of a
// 120 s recording is a few KiB; a cap keeps a broken proxy from reading the
// world into memory).
const maxResponseBytes = 4 << 20

// maxTTSPayloadBytes caps a synthesized audio answer (30 minutes at 24 kHz
// 16-bit mono is ~86 MB; 128 MB leaves room and still bounds memory).
const maxTTSPayloadBytes = 128 << 20

func clientOf(c *http.Client) *http.Client {
	if c != nil {
		return c
	}
	return &http.Client{Timeout: defaultHTTPTimeout}
}
