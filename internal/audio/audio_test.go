package audio

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hajimehoshi/go-mp3"

	"maiclock/assets"
)

func TestSoundCatalog(t *testing.T) {
	t.Parallel()

	sounds := BuiltInSounds()
	if len(sounds) != 3 {
		t.Fatalf("len(BuiltInSounds()) = %d, want 3", len(sounds))
	}
	sounds[0].Name = "mutated"
	if BuiltInSounds()[0].Name != "Chime" {
		t.Fatal("BuiltInSounds returned aliased slice")
	}

	def, err := ResolveSoundID("")
	if err != nil || def.ID != SoundChime {
		t.Fatalf("ResolveSoundID(\"\") = (%+v, %v), want chime", def, err)
	}
	silent, err := ResolveSoundID(SoundSilent)
	if err != nil || silent.ID != SoundSilent || silent.Path != "" {
		t.Fatalf("ResolveSoundID(silent) = (%+v, %v)", silent, err)
	}
	if _, err := ResolveSoundID("nonexistent"); !errors.Is(err, ErrUnknownSound) {
		t.Fatalf("ResolveSoundID(unknown) err = %v, want ErrUnknownSound", err)
	}
}

func TestEmbeddedMP3AssetsDecode(t *testing.T) {
	t.Parallel()

	fsys := assets.FS()
	for _, info := range BuiltInSounds() {
		t.Run(info.ID, func(t *testing.T) {
			t.Parallel()

			f, err := fsys.Open(info.Path)
			if err != nil {
				t.Fatalf("open %q: %v", info.Path, err)
			}
			defer f.Close()

			dec, err := mp3.NewDecoder(f)
			if err != nil {
				t.Fatalf("mp3.NewDecoder(%q): %v", info.Path, err)
			}
			if dec.SampleRate() != SampleRate {
				t.Fatalf("SampleRate = %d, want %d", dec.SampleRate(), SampleRate)
			}

			// go-mp3 outputs 16-bit signed LE stereo PCM = 4 bytes per frame.
			const bytesPerSec = SampleRate * ChannelCount * 2
			length := dec.Length()
			if length < int64(bytesPerSec/2) || length > int64(5*bytesPerSec/2) {
				t.Fatalf("Length = %d bytes, outside expected [0.5s, 2.5s] range", length)
			}

			pcm, err := io.ReadAll(dec)
			if err != nil {
				t.Fatalf("ReadAll decoded PCM: %v", err)
			}
			if len(pcm) == 0 {
				t.Fatal("decoded PCM is empty")
			}

			var peak int16
			for i := 0; i+1 < len(pcm); i += 2 {
				sample := int16(binary.LittleEndian.Uint16(pcm[i : i+2]))
				if sample < 0 {
					sample = -sample
				}
				if sample > peak {
					peak = sample
				}
			}
			if peak < 500 {
				t.Fatalf("peak PCM sample amplitude = %d, expected audible signal", peak)
			}
		})
	}
}

// --- fake backend & FS helpers ---

type fakeEvent string

type fakeStreamPlayer struct {
	mu      sync.Mutex
	r       io.Reader
	playing bool
	volume  float64
	err     error
	backend *fakeBackend
}

func (sp *fakeStreamPlayer) Play() {
	sp.mu.Lock()
	sp.playing = true
	sp.mu.Unlock()
}

func (sp *fakeStreamPlayer) SetVolume(v float64) {
	sp.mu.Lock()
	sp.volume = v
	sp.mu.Unlock()
}

func (sp *fakeStreamPlayer) IsPlaying() bool {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.playing
}

func (sp *fakeStreamPlayer) Reset() {
	sp.mu.Lock()
	sp.playing = false
	sp.mu.Unlock()
	sp.backend.record("reset")
}

func (sp *fakeStreamPlayer) Err() error {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.err
}

func (sp *fakeStreamPlayer) finish() {
	sp.mu.Lock()
	sp.playing = false
	sp.mu.Unlock()
}

type fakeBackend struct {
	mu         sync.Mutex
	initErr    error
	newErr     error
	suspendErr error
	resumeErr  error
	ctxErr     error

	initCalls    int
	suspendCalls int
	resumeCalls  int
	suspended    bool
	events       []fakeEvent
	players      []*fakeStreamPlayer
	autoFinish   bool
}

func (b *fakeBackend) record(ev fakeEvent) {
	b.mu.Lock()
	b.events = append(b.events, ev)
	b.mu.Unlock()
}

func (b *fakeBackend) Init() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.initCalls++
	b.events = append(b.events, "init")
	return b.initErr
}

func (b *fakeBackend) NewPlayer(r io.Reader) (StreamPlayer, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.newErr != nil {
		return nil, b.newErr
	}
	sp := &fakeStreamPlayer{
		r:       r,
		volume:  1.0,
		backend: b,
	}
	if !b.autoFinish {
		sp.playing = false // Play() sets playing=true unless autoFinish overrides below
	}
	b.players = append(b.players, sp)
	if b.autoFinish {
		return &instantStreamPlayer{inner: sp}, nil
	}
	return sp, nil
}

func (b *fakeBackend) Suspend() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.suspendCalls++
	b.events = append(b.events, "suspend")
	if b.suspendErr != nil {
		return b.suspendErr
	}
	b.suspended = true
	return nil
}

func (b *fakeBackend) Resume() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.resumeCalls++
	b.events = append(b.events, "resume")
	if b.resumeErr != nil {
		return b.resumeErr
	}
	b.suspended = false
	return nil
}

func (b *fakeBackend) Err() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.ctxErr
}

func (b *fakeBackend) lastPlayer() *fakeStreamPlayer {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.players) == 0 {
		return nil
	}
	return b.players[len(b.players)-1]
}

// instantStreamPlayer finishes immediately on the first IsPlaying poll.
type instantStreamPlayer struct {
	inner *fakeStreamPlayer
}

func (i *instantStreamPlayer) Play()               { i.inner.Play() }
func (i *instantStreamPlayer) SetVolume(v float64) { i.inner.SetVolume(v) }
func (i *instantStreamPlayer) IsPlaying() bool     { return false }
func (i *instantStreamPlayer) Reset()              { i.inner.Reset() }
func (i *instantStreamPlayer) Err() error          { return i.inner.Err() }

type trackingFS struct {
	base    fs.FS
	backend *fakeBackend
	opens   atomic.Int32
	closes  atomic.Int32
	nonSeek bool
}

type trackingFile struct {
	fs.File
	fsys   *trackingFS
	closed atomic.Bool
}

func (f *trackingFile) Close() error {
	if f.closed.CompareAndSwap(false, true) {
		f.fsys.closes.Add(1)
		if f.fsys.backend != nil {
			f.fsys.backend.record("file_close")
		}
	}
	return f.File.Close()
}

type trackingSeekFile struct {
	*trackingFile
	rs io.ReadSeeker
}

func (f *trackingSeekFile) Seek(offset int64, whence int) (int64, error) {
	return f.rs.Seek(offset, whence)
}

type nonSeekingFile struct {
	inner io.ReadCloser
	info  fs.FileInfo
}

func (f *nonSeekingFile) Read(p []byte) (int, error) { return f.inner.Read(p) }
func (f *nonSeekingFile) Close() error               { return f.inner.Close() }
func (f *nonSeekingFile) Stat() (fs.FileInfo, error) { return f.info, nil }

func (t *trackingFS) Open(name string) (fs.File, error) {
	f, err := t.base.Open(name)
	if err != nil {
		return nil, err
	}
	t.opens.Add(1)
	if t.nonSeek {
		info, _ := f.Stat()
		data, rerr := io.ReadAll(f)
		_ = f.Close()
		if rerr != nil {
			return nil, rerr
		}
		t.closes.Add(1)
		return &nonSeekingFile{inner: io.NopCloser(bytes.NewReader(data)), info: info}, nil
	}
	tf := &trackingFile{File: f, fsys: t}
	if rs, ok := f.(io.ReadSeeker); ok {
		return &trackingSeekFile{trackingFile: tf, rs: rs}, nil
	}
	return tf, nil
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("condition timed out")
}

func TestLazyInitAndSilentNoOp(t *testing.T) {
	t.Parallel()

	fb := &fakeBackend{}
	tfs := &trackingFS{base: assets.FS(), backend: fb}
	p := New(Config{FS: tfs, Backend: fb, IdleSuspendDelay: 20 * time.Millisecond})
	p.pollInterval = 2 * time.Millisecond
	defer func() { _ = p.Close() }()

	if p.IsBackendInitialized() || fb.initCalls != 0 {
		t.Fatal("backend initialized eagerly on New")
	}

	if err := p.Play(SoundChime, -1); !errors.Is(err, ErrInvalidVolume) {
		t.Fatalf("Play(-1) err = %v, want ErrInvalidVolume", err)
	}
	if err := p.Play(SoundChime, 101); !errors.Is(err, ErrInvalidVolume) {
		t.Fatalf("Play(101) err = %v, want ErrInvalidVolume", err)
	}
	if err := p.Play("bad_id", 80); !errors.Is(err, ErrUnknownSound) {
		t.Fatalf("Play(unknown) err = %v, want ErrUnknownSound", err)
	}
	if err := p.Play(SoundChime, 0); err != nil {
		t.Fatalf("Play(vol=0) err = %v", err)
	}
	if err := p.Play(SoundSilent, 90); err != nil {
		t.Fatalf("Play(silent) err = %v", err)
	}

	if fb.initCalls != 0 || tfs.opens.Load() != 0 || p.IsBackendInitialized() {
		t.Fatalf("lazy invariant broken: initCalls=%d opens=%d inited=%v", fb.initCalls, tfs.opens.Load(), p.IsBackendInitialized())
	}

	if err := p.Close(); err != nil {
		t.Fatalf("Close err = %v", err)
	}
	if err := p.Play(SoundSilent, 0); !errors.Is(err, ErrClosed) {
		t.Fatalf("Play after Close err = %v, want ErrClosed", err)
	}
}

func TestPlayLifecycleAndResetBeforeFileClose(t *testing.T) {
	t.Parallel()

	fb := &fakeBackend{}
	tfs := &trackingFS{base: assets.FS(), backend: fb}
	p := New(Config{FS: tfs, Backend: fb, IdleSuspendDelay: -1})
	p.pollInterval = 2 * time.Millisecond
	defer func() { _ = p.Close() }()

	if err := p.Play("", 70); err != nil {
		t.Fatalf("Play err = %v", err)
	}
	if !p.IsPlaying() {
		t.Fatal("expected IsPlaying() = true")
	}
	sp := fb.lastPlayer()
	if sp == nil || sp.volume != 0.70 {
		t.Fatalf("volume = %v, want 0.70", sp)
	}
	// Sound is actively playing; file must still be open so oto can read from it.
	if tfs.opens.Load() != 1 || tfs.closes.Load() != 0 {
		t.Fatalf("opens=%d closes=%d while playing, want 1/0", tfs.opens.Load(), tfs.closes.Load())
	}

	sp.finish()
	waitUntil(t, time.Second, func() bool { return !p.IsPlaying() })

	if tfs.closes.Load() != 1 {
		t.Fatalf("closes=%d after finish, want 1", tfs.closes.Load())
	}

	fb.mu.Lock()
	events := append([]fakeEvent(nil), fb.events...)
	fb.mu.Unlock()
	// Verify reset occurs before file_close.
	resetIdx, closeIdx := -1, -1
	for i, ev := range events {
		if ev == "reset" && resetIdx == -1 {
			resetIdx = i
		}
		if ev == "file_close" && closeIdx == -1 {
			closeIdx = i
		}
	}
	if resetIdx == -1 || closeIdx == -1 || resetIdx > closeIdx {
		t.Fatalf("expected reset before file_close, events=%v", events)
	}
}

func TestNonSeekingFileFallback(t *testing.T) {
	t.Parallel()

	fb := &fakeBackend{autoFinish: true}
	tfs := &trackingFS{base: assets.FS(), backend: fb, nonSeek: true}
	p := New(Config{FS: tfs, Backend: fb, IdleSuspendDelay: -1})
	p.pollInterval = time.Millisecond
	defer func() { _ = p.Close() }()

	if err := p.PlayAndWait(context.Background(), SoundPulse, 50); err != nil {
		t.Fatalf("PlayAndWait non-seeker err = %v", err)
	}
	if tfs.closes.Load() != 1 {
		t.Fatalf("closes=%d, want 1", tfs.closes.Load())
	}
}

func TestReplacePlayingSound(t *testing.T) {
	t.Parallel()

	fb := &fakeBackend{}
	tfs := &trackingFS{base: assets.FS(), backend: fb}
	p := New(Config{FS: tfs, Backend: fb, IdleSuspendDelay: -1})
	p.pollInterval = 2 * time.Millisecond
	defer func() { _ = p.Close() }()

	if err := p.Play(SoundChime, 60); err != nil {
		t.Fatalf("first Play err = %v", err)
	}
	first := fb.lastPlayer()

	if err := p.Play(SoundBeep, 85); err != nil {
		t.Fatalf("second Play err = %v", err)
	}
	second := fb.lastPlayer()

	if first == second {
		t.Fatal("expected new StreamPlayer for second Play")
	}
	if first.IsPlaying() {
		t.Fatal("first player still marked playing after replacement")
	}
	if tfs.closes.Load() != 1 {
		t.Fatalf("first file not closed cleanly: closes=%d", tfs.closes.Load())
	}

	second.finish()
	waitUntil(t, time.Second, func() bool { return !p.IsPlaying() })
	if fb.initCalls != 1 {
		t.Fatalf("initCalls = %d, want 1", fb.initCalls)
	}
}

func TestIdleSuspendAndAutoResume(t *testing.T) {
	t.Parallel()

	fb := &fakeBackend{autoFinish: true}
	p := New(Config{FS: assets.FS(), Backend: fb, IdleSuspendDelay: 25 * time.Millisecond})
	p.pollInterval = time.Millisecond
	defer func() { _ = p.Close() }()

	if err := p.PlayAndWait(context.Background(), SoundChime, 75); err != nil {
		t.Fatalf("PlayAndWait err = %v", err)
	}

	waitUntil(t, time.Second, func() bool { return p.IsBackendSuspended() })

	fb.mu.Lock()
	suspBefore := fb.suspendCalls
	fb.mu.Unlock()
	if suspBefore != 1 {
		t.Fatalf("suspendCalls = %d, want 1", suspBefore)
	}

	if err := p.PlayAndWait(context.Background(), SoundBeep, 50); err != nil {
		t.Fatalf("second PlayAndWait err = %v", err)
	}

	fb.mu.Lock()
	inits, resumes := fb.initCalls, fb.resumeCalls
	fb.mu.Unlock()
	if inits != 1 || resumes != 1 {
		t.Fatalf("initCalls=%d resumeCalls=%d, want 1/1", inits, resumes)
	}
}

func TestSuspendCloseAndErrors(t *testing.T) {
	t.Parallel()

	t.Run("InitError", func(t *testing.T) {
		t.Parallel()
		sentinel := errors.New("no audio server")
		fb := &fakeBackend{initErr: sentinel}
		tfs := &trackingFS{base: assets.FS(), backend: fb}
		p := New(Config{FS: tfs, Backend: fb})
		defer func() { _ = p.Close() }()

		err := p.Play(SoundChime, 80)
		if !errors.Is(err, sentinel) {
			t.Fatalf("Play err = %v, want %v", err, sentinel)
		}
		if p.IsBackendInitialized() {
			t.Fatal("backend should not report initialized after Init failure")
		}
		if tfs.closes.Load() != 1 {
			t.Fatalf("source file leaked on Init failure (closes=%d)", tfs.closes.Load())
		}
	})

	t.Run("StreamErrorAndCancel", func(t *testing.T) {
		t.Parallel()
		fb := &fakeBackend{}
		p := New(Config{FS: assets.FS(), Backend: fb, IdleSuspendDelay: -1})
		p.pollInterval = 2 * time.Millisecond
		defer func() { _ = p.Close() }()

		ctx, cancel := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() {
			errCh <- p.PlayAndWait(ctx, SoundPulse, 70)
		}()

		waitUntil(t, time.Second, func() bool { return p.IsPlaying() })
		cancel()

		if err := <-errCh; !errors.Is(err, context.Canceled) {
			t.Fatalf("PlayAndWait cancel err = %v, want context.Canceled", err)
		}
		if p.IsPlaying() {
			t.Fatal("player still playing after context cancel")
		}

		// Now verify stream error propagation.
		streamErr := errors.New("broken stream")
		go func() {
			errCh <- p.PlayAndWait(context.Background(), SoundChime, 70)
		}()
		waitUntil(t, time.Second, func() bool { return p.IsPlaying() })
		sp := fb.lastPlayer()
		sp.mu.Lock()
		sp.err = streamErr
		sp.mu.Unlock()

		if err := <-errCh; !errors.Is(err, streamErr) {
			t.Fatalf("PlayAndWait stream err = %v, want %v", err, streamErr)
		}
	})

	t.Run("ExplicitSuspendAndCloseIdempotent", func(t *testing.T) {
		t.Parallel()
		fb := &fakeBackend{}
		p := New(Config{FS: assets.FS(), Backend: fb, IdleSuspendDelay: time.Hour})
		p.pollInterval = 2 * time.Millisecond

		if err := p.Suspend(); err != nil {
			t.Fatalf("Suspend before init err = %v", err)
		}
		if fb.suspendCalls != 0 {
			t.Fatalf("Suspend before init should be no-op, got %d", fb.suspendCalls)
		}

		if err := p.Play(SoundChime, 80); err != nil {
			t.Fatalf("Play err = %v", err)
		}
		if err := p.Suspend(); err != nil {
			t.Fatalf("Suspend err = %v", err)
		}
		if !p.IsBackendSuspended() || p.IsPlaying() {
			t.Fatal("expected suspended and stopped after Suspend()")
		}
		if err := p.Close(); err != nil {
			t.Fatalf("Close err = %v", err)
		}
		if err := p.Close(); err != nil {
			t.Fatalf("second Close err = %v", err)
		}
		if fb.suspendCalls != 1 {
			t.Fatalf("suspendCalls = %d, want 1", fb.suspendCalls)
		}
	})
}

func TestConcurrentPlayerOperations(t *testing.T) {
	t.Parallel()

	fb := &fakeBackend{autoFinish: true}
	p := New(Config{FS: assets.FS(), Backend: fb, IdleSuspendDelay: 10 * time.Millisecond})
	p.pollInterval = time.Millisecond

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			sounds := []string{SoundChime, SoundBeep, SoundPulse, SoundSilent}
			for j := range 5 {
				id := sounds[(idx+j)%len(sounds)]
				_ = p.Play(id, 40)
				if j%2 == 0 {
					p.Stop()
				}
				time.Sleep(2 * time.Millisecond)
			}
		}(i)
	}
	wg.Wait()

	if err := p.Close(); err != nil {
		t.Fatalf("Close err = %v", err)
	}
	if err := p.Play(SoundChime, 50); !errors.Is(err, ErrClosed) {
		t.Fatalf("Play after Close err = %v, want ErrClosed", err)
	}
}

func TestPlayLoopRepeatsUntilStopped(t *testing.T) {
	t.Parallel()

	fb := &fakeBackend{autoFinish: true}
	tfs := &trackingFS{base: assets.FS(), backend: fb}
	p := New(Config{FS: tfs, Backend: fb, IdleSuspendDelay: 25 * time.Millisecond})
	p.pollInterval = 2 * time.Millisecond
	defer func() { _ = p.Close() }()

	if err := p.PlayLoop(SoundChime, 75, 15*time.Millisecond); err != nil {
		t.Fatalf("PlayLoop err = %v", err)
	}

	waitUntil(t, time.Second, func() bool {
		fb.mu.Lock()
		n := len(fb.players)
		fb.mu.Unlock()
		return n >= 3
	})

	if !p.IsPlaying() {
		t.Fatal("expected IsPlaying() to stay true across loop gaps")
	}

	p.Stop()
	if p.IsPlaying() {
		t.Fatal("expected IsPlaying() = false immediately after Stop()")
	}

	fb.mu.Lock()
	countAtStop := len(fb.players)
	fb.mu.Unlock()
	time.Sleep(50 * time.Millisecond)
	fb.mu.Lock()
	countLater := len(fb.players)
	fb.mu.Unlock()
	if countLater != countAtStop {
		t.Fatalf("PlayLoop kept creating players after Stop: before=%d after=%d", countAtStop, countLater)
	}

	waitUntil(t, time.Second, func() bool { return p.IsBackendSuspended() })
}

func TestOtoIntegration(t *testing.T) {
	if os.Getenv("MAICLOCK_TEST_AUDIO") != "1" {
		t.Skip("set MAICLOCK_TEST_AUDIO=1 to run real audio device integration test")
	}

	b := DefaultBackend()
	if err := b.Init(); err != nil {
		t.Fatalf("DefaultBackend().Init() failed: %v", err)
	}

	f, err := assets.FS().Open("sounds/chime.mp3")
	if err != nil {
		t.Fatalf("open chime.mp3: %v", err)
	}
	defer f.Close()

	dec, err := mp3.NewDecoder(f)
	if err != nil {
		t.Fatalf("mp3.NewDecoder: %v", err)
	}
	sp, err := b.NewPlayer(dec)
	if err != nil {
		t.Fatalf("NewPlayer: %v", err)
	}

	// Keep tests silent unless MAICLOCK_TEST_AUDIO=1 is explicitly set.
	audible := os.Getenv("MAICLOCK_TEST_AUDIO") == "1"
	if audible {
		sp.SetVolume(0.7)
	} else {
		sp.SetVolume(0)
	}

	sp.Play()
	time.Sleep(50 * time.Millisecond)
	if err := sp.Err(); err != nil {
		t.Fatalf("stream Err: %v", err)
	}
	sp.Reset()

	if err := b.Suspend(); err != nil {
		t.Fatalf("Suspend: %v", err)
	}
	if err := b.Resume(); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if audible {
		p := New(Config{Backend: b, IdleSuspendDelay: 30 * time.Millisecond})
		defer func() { _ = p.Close() }()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := p.PlayAndWait(ctx, SoundChime, 70); err != nil {
			t.Fatalf("audible PlayAndWait: %v", err)
		}
	}
	if err := b.Suspend(); err != nil {
		t.Fatalf("final Suspend: %v", err)
	}
	if err := b.Err(); err != nil {
		t.Fatalf("backend Err: %v", err)
	}
}
