# sounds

Three small, embedded mono alert clips (`44100 Hz`, mono MP3 at 40 kbps, < 16 KB total), stream-decoded lazily on playback to 16-bit stereo PCM via `github.com/hajimehoshi/go-mp3`:

- `chime.mp3` (~1.1s, 5.8 KB) — Two-tone harmonic bell chime (`C5 -> G5`). Default alert sound.
- `beep.mp3` (~0.85s, 4.5 KB) — Clean digital double-beep (`A5`).
- `pulse.mp3` (~1.2s, 6.2 KB) — Warm rising triad pulse (`E5 -> G5 -> B5`).

## License

All audio clips in this directory are original synthesized waveforms created for MAIClock and dedicated to the public domain (CC0 1.0 Universal / MIT).
