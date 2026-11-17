package audio

import (
	"errors"
	"io"
	"sync"

	"github.com/ebitengine/oto/v3"
)

type otoBackend struct {
	initOnce sync.Once
	ctx      *oto.Context
	initErr  error
}

var defaultBackend = &otoBackend{}

// DefaultBackend returns the process-wide singleton oto/v3 audio backend.
// oto.NewContext can be created at most once per process and has no Close method.
func DefaultBackend() Backend {
	return defaultBackend
}

func (b *otoBackend) Init() error {
	b.initOnce.Do(func() {
		ctx, ready, err := oto.NewContext(&oto.NewContextOptions{
			SampleRate:      SampleRate,
			ChannelCount:    ChannelCount,
			Format:          oto.FormatSignedInt16LE,
			ApplicationName: "MAIClock",
		})
		if err != nil {
			b.initErr = err
			return
		}
		<-ready
		if err := ctx.Err(); err != nil {
			b.initErr = err
			return
		}
		b.ctx = ctx
	})
	if b.initErr != nil {
		return b.initErr
	}
	// Ensure a reused singleton context (e.g., if suspended by a previous Player)
	// is active when a new Player initializes.
	return b.ctx.Resume()
}

func (b *otoBackend) NewPlayer(r io.Reader) (StreamPlayer, error) {
	if b.ctx == nil {
		if b.initErr != nil {
			return nil, b.initErr
		}
		return nil, errors.New("audio: oto backend not initialized")
	}
	return b.ctx.NewPlayer(r), nil
}

func (b *otoBackend) Suspend() error {
	if b.ctx == nil {
		return nil
	}
	return b.ctx.Suspend()
}

func (b *otoBackend) Resume() error {
	if b.ctx == nil {
		if b.initErr != nil {
			return b.initErr
		}
		return errors.New("audio: oto backend not initialized")
	}
	return b.ctx.Resume()
}

func (b *otoBackend) Err() error {
	if b.ctx == nil {
		return b.initErr
	}
	return b.ctx.Err()
}
