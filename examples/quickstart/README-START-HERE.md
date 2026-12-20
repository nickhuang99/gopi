# gopi quickstart bundle — start here

This bundle carries everything you need to run gopi on Linux:

```
gopi-v0.5.10/
├── gopi                  the static binary (v0.5.10)
├── gopi.sha256           its checksum
├── settings.json         settings template — put your DeepSeek API key in it
├── GOPI.md               optional personal-rules template
└── README-START-HERE.md  this page
```

## Install — 3 steps

1. Unpack and check the binary:

   ```bash
   tar -xzf gopi_v0.5.10_quickstart_linux_amd64.tar.gz
   cd gopi-v0.5.10
   sha256sum -c gopi.sha256
   ./gopi --version
   ```

2. Put the settings file in place and fill in your key:

   ```bash
   mkdir -p ~/.gopi
   cp settings.json ~/.gopi/settings.json
   $EDITOR ~/.gopi/settings.json      # replace PUT-YOUR-OWN-DEEPSEEK-KEY-HERE with your key
   ```

   Get a key at <https://platform.deepseek.com/> → **API keys** → **Create API key**.

3. Optional personal rules file, then check:

   ```bash
   cp GOPI.md ~/.gopi/GOPI.md         # optional — edit or skip
   ./gopi config show                 # shows the config in force and which channel set each value
   ```

**Where the settings file lives.** Linux: `~/.gopi/settings.json`. Setting `GOPI_HOME=/some/dir`
moves the whole profile to `/some/dir/.gopi/`. On Windows use WSL (the Linux binary runs
there); macOS has no published binary — build from source. You can also put `./gopi` on your
PATH (`mv ./gopi ~/.local/bin/gopi`) so `gopi` works from anywhere.

## Use — 3 steps

1. Start a chat (tools are ON by default):

   ```bash
   ./gopi chat
   ```

   There is also a one-shot mode: `./gopi chat --once -p "your question"`.

2. Type a sentence and press Enter. Leave with `/quit` or Ctrl+D.

3. Voice, if you want it:

   - `/voice` — start dictation; speak; press **Esc** to stop, then **Enter** to send the line.
   - `/tts` — spoken replies are ON by default for DeepSeek models; `/tts off` turns it off
     for the session, `/tts status` shows the current state.

Full documentation: <https://github.com/nickhuang99/gopi> · CONFIG.md · README.md.
