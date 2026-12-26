// Package audio plays embedded alert sounds lazily with bounded idle CPU.
//
// Embedded MP3 assets from package assets are opened on demand and stream-decoded
// via github.com/hajimehoshi/go-mp3 (v0.3.4) into github.com/ebitengine/oto/v3
// (v3.5.1). go-mp3 always decodes to 16-bit signed little-endian stereo PCM even
// when the source MP3 is mono, so the oto context is configured for 44,100 Hz,
// 2 channels, oto.FormatSignedInt16LE.
//
// # Verified oto/v3 lifecycle constraints
//
//   - Single process-wide context: oto.NewContext may succeed at most once per
//     process (enforced by a package global in oto). oto.Context has no Close
//     method and cannot be closed or recreated.
//   - Lazy init and idle suspend: Player does not initialize oto on New or on
//     silent/zero-volume plays. It initializes the singleton oto context only
//     on the first audible Play, and calls Suspend after IdleSuspendDelay to
//     pause the audio driver loop when idle (Resume is called on next Play).
//   - Player cleanup: (*oto.Player).Close is a deprecated no-op in oto v3.4+.
//     Player retains each active StreamPlayer until completion or Stop, calls
//     Reset (which removes it from oto's internal mixer and waits for any
//     in-flight source read), closes the underlying fs.File, and drops references
//     so oto's runtime.AddCleanup finalizer can return buffers to its pool.
//
// # Verified platform dependencies and limitations
//
// All targets build with CGO_ENABLED=0:
//   - Linux / BSD: Uses PulseAudio/PipeWire via pure-Go github.com/jfreymuth/pulse,
//     falling back to ALSA by dynamically loading libasound.so.2 at runtime
//     (no ALSA development headers needed at build time). PulseAudio-less pure
//     ALSA systems and BSD targets are not verified on this host.
//   - macOS: Dynamically loads AudioToolbox.framework via ebitengine/purego. Not
//     verified on macOS hardware from this Linux host.
//   - Windows: Uses WASAPI via COM, falling back to WinMM (winmm.dll). If no
//     output device is present, oto/v3 silently uses an internal nullContext
//     draining at real-time speed without reporting an error. Not verified on
//     Windows hardware from this Linux host.
package audio

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"sync"
	"time"

	"github.com/hajimehoshi/go-mp3"

	"maiclock/assets"
)

const (
	// SampleRate is the expected sample rate (Hz) for all built-in sounds.
	SampleRate = 44100

	// ChannelCount is the stereo channel count produced by go-mp3.
	ChannelCount = 2

	// DefaultIdleSuspendDelay is how long the audio backend stays active after
	// playback ends before Suspend is called.
	DefaultIdleSuspendDelay = 2 * time.Second

	// DefaultLoopGap is the default pause between repetitions when playing a
	// looping alert sound until the user stops it.
	DefaultLoopGap = time.Second

	defaultPollInterval   = 25 * time.Millisecond
	maxFallbackSoundBytes = 4 << 20 // safety cap if a custom fs.File is not io.Seeker
)

// Built-in sound identifiers.
const (
	SoundChime     = "chime"
	SoundBeep      = "beep"
	SoundPulse     = "pulse"
	SoundSilent    = "silent"
	DefaultSoundID = SoundChime
)

var (
	// ErrUnknownSound is returned when a sound identifier does not match a built-in sound.
	ErrUnknownSound = errors.New("audio: unknown sound id")
	// ErrInvalidVolume is returned when volume is outside [0, 100].
	ErrInvalidVolume = errors.New("audio: volume outside 0-100")
	// ErrClosed is returned when operations are invoked on a closed Player.
	ErrClosed = errors.New("audio: player closed")
)

// SoundInfo describes a built-in alert sound choice.
type SoundInfo struct {
	ID   string
	Name string
	Path string // path inside assets.FS(); empty for SoundSilent
}

var builtInCatalog = []SoundInfo{
	{ID: SoundChime, Name: "Chime", Path: "sounds/chime.mp3"},
	{ID: SoundBeep, Name: "Beep", Path: "sounds/beep.mp3"},
	{ID: SoundPulse, Name: "Pulse", Path: "sounds/pulse.mp3"},
}

// BuiltInSounds returns a copy of the available audible built-in alert sounds.
func BuiltInSounds() []SoundInfo {
	out := make([]SoundInfo, len(builtInCatalog))
	copy(out, builtInCatalog)
	return out
}

// ResolveSoundID resolves id ("" maps to DefaultSoundID, "silent" disables audio).
func ResolveSoundID(id string) (SoundInfo, error) {
	if id == "" {
		id = DefaultSoundID
	}
	if id == SoundSilent {
		return SoundInfo{ID: SoundSilent, Name: "Silent"}, nil
	}
	for _, s := range builtInCatalog {
		if s.ID == id {
			return s, nil
		}
	}
	return SoundInfo{}, fmt.Errorf("%w: %q", ErrUnknownSound, id)
}

// StreamPlayer is the minimal playback handle implemented by *oto.Player.
type StreamPlayer interface {
	Play()
	SetVolume(volume float64)
	IsPlaying() bool
	Reset()
	Err() error
}

// Backend abstracts oto.Context initialization, player creation, and idle suspension.
type Backend interface {
	Init() error
	NewPlayer(r io.Reader) (StreamPlayer, error)
	Suspend() error
	Resume() error
	Err() error
}

// Config configures a Player. Zero-value fields use sensible defaults.
type Config struct {
	// FS provides embedded sound files. Nil defaults to assets.FS().
	FS fs.FS

	// Backend overrides the audio output backend. Nil uses the process-wide
	// singleton oto/v3 backend.
	Backend Backend

	// IdleSuspendDelay controls how long after playback stops before the backend
	// is suspended. Zero uses DefaultIdleSuspendDelay; negative disables auto-suspend.
	IdleSuspendDelay time.Duration
}

type playback struct {
	soundPath string
	volume    float64
	loop      bool
	loopGap   time.Duration

	sp       StreamPlayer
	closer   io.Closer
	stopOnce sync.Once
	stopCh   chan struct{}
	doneCh   chan struct{}
	err      error
}

func (pb *playback) requestStop() {
	pb.stopOnce.Do(func() {
		close(pb.stopCh)
	})
}

// Player decodes and plays MAIClock's built-in alert sounds lazily.
type Player struct {
	fs           fs.FS
	backend      Backend
	idleDelay    time.Duration
	pollInterval time.Duration

	opMu sync.Mutex // serializes lifecycle transitions and backend Init/Suspend/Resume

	stateMu     sync.Mutex
	closed      bool
	initialized bool
	suspended   bool
	active      *playback
	idleGen     uint64
	idleTimer   *time.Timer
}

// New constructs a Player without opening audio files or initializing the
// audio backend. Call Close when finished to stop playback and suspend the backend.
func New(cfg Config) *Player {
	fsys := cfg.FS
	if fsys == nil {
		fsys = assets.FS()
	}
	backend := cfg.Backend
	if backend == nil {
		backend = DefaultBackend()
	}
	delay := cfg.IdleSuspendDelay
	if delay == 0 {
		delay = DefaultIdleSuspendDelay
	}
	return &Player{
		fs:           fsys,
		backend:      backend,
		idleDelay:    delay,
		pollInterval: defaultPollInterval,
	}
}

// Play starts playing soundID at volume (0-100) asynchronously once.
// Calling Play while a previous sound is playing stops and replaces it.
// Volume 0 or SoundSilent stops any active sound without initializing the audio backend.
func (p *Player) Play(soundID string, volume int) error {
	_, err := p.startPlayback(soundID, volume, false, 0)
	return err
}

// PlayLoop starts playing soundID at volume (0-100) repeatedly with a pause of
// gap between iterations until Stop, Suspend, Close, or another Play/PlayLoop
// call replaces it. Volume 0 or SoundSilent stops any active sound without
// initializing the audio backend.
func (p *Player) PlayLoop(soundID string, volume int, gap time.Duration) error {
	if gap < 0 {
		gap = 0
	}
	_, err := p.startPlayback(soundID, volume, true, gap)
	return err
}

// PlayAndWait plays soundID at volume (0-100) and waits until playback completes,
// Stop or Close is called, or ctx is canceled.
func (p *Player) PlayAndWait(ctx context.Context, soundID string, volume int) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	pb, err := p.startPlayback(soundID, volume, false, 0)
	if err != nil {
		return err
	}
	if pb == nil {
		return nil
	}

	select {
	case <-pb.doneCh:
		return pb.err
	case <-ctx.Done():
		p.stopIfActive(pb)
		return ctx.Err()
	}
}

// Stop halts any active playback immediately and arms the idle suspend timer.
func (p *Player) Stop() {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	p.stopActiveLocked(true)
}

// Suspend stops any active playback and immediately suspends the backend if initialized.
func (p *Player) Suspend() error {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	p.stopActiveLocked(false)

	p.stateMu.Lock()
	p.idleGen++
	p.stopIdleTimerLocked()
	needSuspend := !p.closed && p.initialized && !p.suspended
	p.stateMu.Unlock()

	if !needSuspend {
		return nil
	}
	if err := p.backend.Suspend(); err != nil {
		return fmt.Errorf("audio: suspend backend: %w", err)
	}

	p.stateMu.Lock()
	p.suspended = true
	p.stateMu.Unlock()
	return nil
}

// Close stops any active playback, cancels pending timers, suspends the backend
// if active, and rejects subsequent Play calls with ErrClosed.
func (p *Player) Close() error {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	p.stopActiveLocked(false)

	p.stateMu.Lock()
	if p.closed {
		p.stateMu.Unlock()
		return nil
	}
	p.closed = true
	p.idleGen++
	p.stopIdleTimerLocked()
	needSuspend := p.initialized && !p.suspended
	p.stateMu.Unlock()

	if !needSuspend {
		return nil
	}
	if err := p.backend.Suspend(); err != nil {
		return fmt.Errorf("audio: suspend backend: %w", err)
	}

	p.stateMu.Lock()
	p.suspended = true
	p.stateMu.Unlock()
	return nil
}

// IsPlaying reports whether a sound is currently active.
func (p *Player) IsPlaying() bool {
	p.stateMu.Lock()
	defer p.stateMu.Unlock()
	return p.active != nil
}

// IsBackendInitialized reports whether Backend.Init has succeeded on this Player.
func (p *Player) IsBackendInitialized() bool {
	p.stateMu.Lock()
	defer p.stateMu.Unlock()
	return p.initialized
}

// IsBackendSuspended reports whether the backend is currently suspended.
func (p *Player) IsBackendSuspended() bool {
	p.stateMu.Lock()
	defer p.stateMu.Unlock()
	return p.suspended
}

func (p *Player) startPlayback(soundID string, volume int, loop bool, loopGap time.Duration) (*playback, error) {
	if volume < 0 || volume > 100 {
		return nil, fmt.Errorf("%w: %d", ErrInvalidVolume, volume)
	}
	info, err := ResolveSoundID(soundID)
	if err != nil {
		return nil, err
	}

	p.opMu.Lock()
	defer p.opMu.Unlock()

	p.stateMu.Lock()
	p.idleGen++
	p.stopIdleTimerLocked()
	closed := p.closed
	p.stateMu.Unlock()
	if closed {
		return nil, ErrClosed
	}

	// Stop any previous playback cleanly before opening or starting the next one.
	p.stopActiveLocked(false)

	if volume == 0 || info.ID == SoundSilent {
		p.stateMu.Lock()
		if !p.closed && p.initialized && !p.suspended {
			p.armIdleLocked()
		}
		p.stateMu.Unlock()
		return nil, nil
	}

	dec, closer, err := openMP3Decoder(p.fs, info.Path)
	if err != nil {
		p.armIdleIfNeeded()
		return nil, err
	}

	if err := p.ensureBackendReadyLocked(); err != nil {
		if closer != nil {
			_ = closer.Close()
		}
		return nil, err
	}

	if err := p.backend.Err(); err != nil {
		if closer != nil {
			_ = closer.Close()
		}
		p.armIdleIfNeeded()
		return nil, fmt.Errorf("audio: backend error: %w", err)
	}

	sp, err := p.backend.NewPlayer(dec)
	if err != nil {
		if closer != nil {
			_ = closer.Close()
		}
		p.armIdleIfNeeded()
		return nil, fmt.Errorf("audio: create player: %w", err)
	}

	pb := &playback{
		soundPath: info.Path,
		volume:    float64(volume) / 100.0,
		loop:      loop,
		loopGap:   loopGap,
		sp:        sp,
		closer:    closer,
		stopCh:    make(chan struct{}),
		doneCh:    make(chan struct{}),
	}

	sp.SetVolume(pb.volume)
	sp.Play()

	p.stateMu.Lock()
	p.active = pb
	p.stateMu.Unlock()

	go p.monitor(pb)
	return pb, nil
}

func (p *Player) ensureBackendReadyLocked() error {
	p.stateMu.Lock()
	inited := p.initialized
	susp := p.suspended
	p.stateMu.Unlock()

	if !inited {
		if err := p.backend.Init(); err != nil {
			return fmt.Errorf("audio: init backend: %w", err)
		}
		p.stateMu.Lock()
		p.initialized = true
		p.suspended = false
		p.stateMu.Unlock()
		return nil
	}

	if susp {
		if err := p.backend.Resume(); err != nil {
			return fmt.Errorf("audio: resume backend: %w", err)
		}
		p.stateMu.Lock()
		p.suspended = false
		p.stateMu.Unlock()
	}
	return nil
}

// stopActiveLocked detaches and stops any active playback and waits for its
// monitor goroutine to call sp.Reset and close its source file.
// Caller must hold p.opMu.
func (p *Player) stopActiveLocked(armIdle bool) {
	p.stateMu.Lock()
	p.idleGen++
	p.stopIdleTimerLocked()
	prev := p.active
	p.active = nil
	p.stateMu.Unlock()

	if prev != nil {
		prev.requestStop()
		<-prev.doneCh
	}

	if armIdle {
		p.armIdleIfNeeded()
	}
}

func (p *Player) stopIfActive(pb *playback) {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	p.stateMu.Lock()
	isCurrent := p.active == pb
	if isCurrent {
		p.active = nil
	}
	p.stateMu.Unlock()

	if isCurrent {
		pb.requestStop()
	}
	<-pb.doneCh

	if isCurrent {
		p.armIdleIfNeeded()
	}
}

func (p *Player) armIdleIfNeeded() {
	p.stateMu.Lock()
	if !p.closed && p.initialized && !p.suspended {
		p.armIdleLocked()
	}
	p.stateMu.Unlock()
}

func (p *Player) stopIdleTimerLocked() {
	if p.idleTimer != nil {
		p.idleTimer.Stop()
		p.idleTimer = nil
	}
}

func (p *Player) armIdleLocked() {
	if p.idleDelay <= 0 {
		return
	}
	p.idleGen++
	gen := p.idleGen
	p.stopIdleTimerLocked()
	p.idleTimer = time.AfterFunc(p.idleDelay, func() {
		p.onIdleTimer(gen)
	})
}

func (p *Player) onIdleTimer(gen uint64) {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	p.stateMu.Lock()
	if p.closed || p.idleGen != gen || p.active != nil || !p.initialized || p.suspended {
		p.stateMu.Unlock()
		return
	}
	p.idleTimer = nil
	p.stateMu.Unlock()

	if err := p.backend.Suspend(); err != nil {
		return
	}

	p.stateMu.Lock()
	if p.idleGen == gen {
		p.suspended = true
	}
	p.stateMu.Unlock()
}

func (p *Player) monitor(pb *playback) {
	defer close(pb.doneCh)

	interval := p.pollInterval
	if interval <= 0 {
		interval = defaultPollInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	var playErr error
outer:
	for {
		stopped := false
		for {
			if err := pb.sp.Err(); err != nil {
				playErr = fmt.Errorf("audio: stream error: %w", err)
				break
			}
			if err := p.backend.Err(); err != nil {
				playErr = fmt.Errorf("audio: backend error: %w", err)
				break
			}
			if !pb.sp.IsPlaying() {
				break
			}
			select {
			case <-pb.stopCh:
				stopped = true
				break
			case <-ticker.C:
			}
			if stopped {
				break
			}
		}

		if playErr == nil {
			if err := pb.sp.Err(); err != nil {
				playErr = fmt.Errorf("audio: stream error: %w", err)
			}
		}

		// Reset stops source reads cleanly before we close the underlying file.
		pb.sp.Reset()
		pb.sp = nil
		if pb.closer != nil {
			_ = pb.closer.Close()
			pb.closer = nil
		}

		if stopped || playErr != nil || !pb.loop {
			break outer
		}

		select {
		case <-pb.stopCh:
			break outer
		default:
		}

		if pb.loopGap > 0 {
			timer := time.NewTimer(pb.loopGap)
			select {
			case <-pb.stopCh:
				timer.Stop()
				break outer
			case <-timer.C:
			}
		}

		p.stateMu.Lock()
		keepLooping := p.active == pb && !p.closed && !p.suspended
		p.stateMu.Unlock()
		if !keepLooping {
			break outer
		}

		if err := p.backend.Err(); err != nil {
			playErr = fmt.Errorf("audio: backend error: %w", err)
			break outer
		}

		dec, closer, err := openMP3Decoder(p.fs, pb.soundPath)
		if err != nil {
			playErr = err
			break outer
		}
		sp, err := p.backend.NewPlayer(dec)
		if err != nil {
			if closer != nil {
				_ = closer.Close()
			}
			playErr = fmt.Errorf("audio: create player: %w", err)
			break outer
		}
		pb.sp = sp
		pb.closer = closer
		sp.SetVolume(pb.volume)
		sp.Play()
	}

	pb.err = playErr

	p.stateMu.Lock()
	if p.active == pb {
		p.active = nil
		if !p.closed && p.initialized && !p.suspended {
			p.armIdleLocked()
		}
	}
	p.stateMu.Unlock()
}

func openMP3Decoder(fsys fs.FS, path string) (*mp3.Decoder, io.Closer, error) {
	f, err := fsys.Open(path)
	if err != nil {
		return nil, nil, fmt.Errorf("audio: open %q: %w", path, err)
	}

	var reader io.Reader
	var closer io.Closer
	if rs, ok := f.(io.ReadSeeker); ok {
		reader = rs
		closer = f
	} else {
		data, rerr := io.ReadAll(io.LimitReader(f, maxFallbackSoundBytes+1))
		_ = f.Close()
		if rerr != nil {
			return nil, nil, fmt.Errorf("audio: read %q: %w", path, rerr)
		}
		if len(data) > maxFallbackSoundBytes {
			return nil, nil, fmt.Errorf("audio: %q exceeds %d bytes", path, maxFallbackSoundBytes)
		}
		reader = bytes.NewReader(data)
	}

	dec, err := mp3.NewDecoder(reader)
	if err != nil {
		if closer != nil {
			_ = closer.Close()
		}
		return nil, nil, fmt.Errorf("audio: decode %q: %w", path, err)
	}
	if dec.SampleRate() != SampleRate {
		if closer != nil {
			_ = closer.Close()
		}
		return nil, nil, fmt.Errorf("audio: %q has sample rate %d Hz, want %d Hz", path, dec.SampleRate(), SampleRate)
	}
	return dec, closer, nil
}
