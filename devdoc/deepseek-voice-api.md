<!-- doc-class: normative -->
# DeepSeek voice API — ASR (batch) + TTS, the fallback engine

Measured 2026-12-19 (this host) against the live DeepSeek API with the
operator's `api_key` from `/home/user/.gopi/settings.json`.

## What was measured

| call | request | answer |
|---|---|---|
| TTS | `POST https://api.deepseek.com/v1/tools/tts` JSON `{"text":"…","voice_id":"stella"}` | 200, 0.77–1.3 s, 170924 B `audio/wav` (PCM 16-bit mono 24000 Hz) for one Chinese sentence |
| ASR (WAV) | `POST https://api.deepseek.com/v1/tools/asr` multipart `file=` (24 kHz 16-bit mono WAV) | 200, 0.7–0.9 s, `{"request_id","text":"…","duration_ms":3560}` |
| ASR (Ogg Opus) | as above, `audio/ogg` (`OggS` magic) | 200, same transcript |
| ASR (mp3) | as above, `audio/mpeg` | **400** `Unsupported audio format: expected 16-bit PCM WAV or Ogg Opus, mono or stereo` |

Auth for both: `Authorization: Bearer <DEEPSEEK_API_KEY>` — the SAME key gopi
already resolves for the model endpoint (`deepseek.ResolveClaudeAPIKey`:
`ANTHROPIC_AUTH_TOKEN` > `DEEPSEEK_API_KEY` > settings.json `api_key`). There is
NO second key. The `deepseek` block in `audio_engine_param` carries only
`base_url` (the endpoint root; default `https://api.deepseek.com`).

## Limits (published by the API, confirmed on the 400 above)

- ASR: ≤ 8 MiB upload, ≤ 120 s audio, 50 concurrent, no language parameter, **no
  streaming** (whole upload → whole answer). Accepts only 16-bit PCM WAV or Ogg
  Opus; mp3 is refused.
- TTS: ≤ 10000 characters / 64 KiB / 30 min audio; `voice_id` `stella` (default)
  or `tide`; `format` `wav` (default) or `pcm`; `filter_markdown` defaults true;
  no speaking-rate control. Pricing 3 元/万字符 (TTS), 0.78 元/小时 (ASR).

## Where it lives in gopi

- Engine value `deepseek` (`internal/config/audio_engine_param.go`,
  `AudioEngineDeepseek`): selected by `--engine deepseek`, `$GOPI_AUDIO_ENGINE`,
  or settings `"audio_engine": "deepseek"`. It is NEVER the default (default
  stays `recording`, Volcengine 豆包).
- `cmd/agent/cli_voice_deepseek.go`:
  - `transcribeFileDeepseek` — reads the audio file, sniffs the container by
    MAGIC (`deepseekvoice.SniffContainer`), sends WAV/Ogg as is, transcodes
    anything else (mp3, flac, …) to 24 kHz mono 16-bit PCM WAV with `ffmpeg`
    when ffmpeg is on PATH, and refuses BY NAME (naming `ffmpeg` and the two
    accepted containers) when it is not. There is no silent upload of a
    container the vendor is known to refuse.
  - `voiceDeepseekDepsReady` / `voiceDeepseekPrivacyNotice` — the pre-flight
    key check and the upload disclosure (same sentences the other cloud arms
    print).
- `internal/deepseekvoice/` — the HTTP client (stdlib only, no new dependency):
  `Transcribe` (multipart) and `Speak` (JSON → audio bytes), plus the
  container sniff and the published limits as constants.
- `gopi tool voice_output <text> | --text-file FILE --out speech.wav
  [--voice stella|tide] [--format wav|pcm]` — the TTS verb
  (`cmd/agent/cli_voice_deepseek.go`, `isVoiceOutputSubcommand`). It writes the
  audio to `--out` (default `speech.wav`) and prints the written path on stdout.

## The gap this does NOT close (state it to the operator)

DeepSeek ASR is **batch only** — no partials, no streaming. So realtime
"text while you speak" (`--realtime`, `gopi chat` `/voice` live editing line)
is NOT covered by this engine; `voiceRealtimeHasInterim` returns false for it
and `voiceReportRealtimeNoInterim` prints the honest sentence naming
`--engine streaming`. TTS cannot fill that gap either: synthesizing speech says
nothing about recognizing it while it is spoken.

## Configuration (three channels, CONFIG.md row present)

| channel | value |
|---|---|
| flag | `--engine deepseek` (`voice_input`), `--deepseek-base-url URL` |
| env | `GOPI_AUDIO_ENGINE=deepseek`, `GOPI_AUDIO_DEEPSEEK_BASE_URL` |
| settings | `"audio_engine": "deepseek"`, `audio_engine_param.deepseek.base_url` |
| default | `https://api.deepseek.com`; engine default stays `recording` |

## Verification

- Unit: `internal/deepseekvoice` mock-HTTP tests (multipart shape, auth header,
  JSON payload, 400 APIError, limits, container sniff; `go test
  ./internal/deepseekvoice -count=1` → ok).
- Real run (this host, 2026-12-19): `gopi tool voice_output "你好，我是DeepSeek。今天天气不错。"
  --out dsv-tts.wav` → 170924 B WAV; then `gopi tool voice_input dsv-tts.wav
  --engine deepseek` → the same sentence back; Ogg Opus accepted; mp3
  transcoded with ffmpeg accepted; with ffmpeg removed from PATH mp3 → exit 1
  with the named refusal.
