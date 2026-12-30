package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"maiclock/internal/model"
	"maiclock/internal/scheduler"
)

func TestLockLifecycle(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "cfg")
	l1, err := AcquireLock(dir)
	if err != nil {
		t.Fatalf("AcquireLock(1) error = %v", err)
	}

	if _, err := AcquireLock(dir); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("AcquireLock(2) error = %v, want ErrAlreadyRunning", err)
	}

	if err := l1.Release(); err != nil {
		t.Fatalf("Release() error = %v", err)
	}
	// Idempotent second release.
	if err := l1.Release(); err != nil {
		t.Fatalf("second Release() error = %v", err)
	}

	l2, err := AcquireLock(dir)
	if err != nil {
		t.Fatalf("AcquireLock(3) after release error = %v", err)
	}
	if err := l2.Release(); err != nil {
		t.Fatalf("l2.Release() error = %v", err)
	}
}

func TestServerClientRoundTripAndErrorMapping(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	srv, err := NewServer(ServerConfig{
		Dir: dir,
		Handler: func(cmd string, params json.RawMessage) (any, error) {
			switch cmd {
			case CmdPing:
				return map[string]string{"pong": "ok"}, nil
			case "echo":
				var in IDParams
				if err := DecodeParams(params, &in); err != nil {
					return nil, err
				}
				return in, nil
			case "err_limit":
				return nil, fmt.Errorf("%w: max 10", model.ErrLimit)
			case "err_not_found":
				return nil, fmt.Errorf("%w: timer abc", scheduler.ErrNotFound)
			case "err_state":
				return nil, fmt.Errorf("%w: already running", scheduler.ErrState)
			default:
				return nil, fmt.Errorf("%w: unknown command %q", model.ErrInvalid, cmd)
			}
		},
	})
	if err != nil {
		t.Fatalf("NewServer error = %v", err)
	}
	defer srv.Close()

	c, err := Dial(dir)
	if err != nil {
		t.Fatalf("Dial error = %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	var pong map[string]string
	if err := c.Call(ctx, CmdPing, nil, &pong); err != nil {
		t.Fatalf("ping error = %v", err)
	}
	if pong["pong"] != "ok" {
		t.Fatalf("pong = %v, want ok", pong)
	}

	var echoed IDParams
	if err := c.Call(ctx, "echo", IDParams{ID: "t1"}, &echoed); err != nil {
		t.Fatalf("echo error = %v", err)
	}
	if echoed.ID != "t1" {
		t.Fatalf("echoed.ID = %q, want t1", echoed.ID)
	}

	cases := []struct {
		cmd  string
		want error
	}{
		{"err_limit", model.ErrLimit},
		{"err_not_found", scheduler.ErrNotFound},
		{"err_state", scheduler.ErrState},
		{"unknown", model.ErrInvalid},
	}
	for _, tc := range cases {
		if err := c.Call(ctx, tc.cmd, nil, nil); !errors.Is(err, tc.want) {
			t.Errorf("Call(%q) error = %v, want errors.Is(%v)", tc.cmd, err, tc.want)
		}
	}

	if err := srv.Close(); err != nil {
		t.Fatalf("srv.Close error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, RuntimeFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("daemon.json still exists after Close: %v", err)
	}
	if srv.sockPath != "" {
		if _, err := os.Stat(srv.sockPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("socket file still exists after Close: %v", err)
		}
	}
	if err := c.Call(ctx, CmdPing, nil, nil); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("Call after Close error = %v, want ErrNotRunning", err)
	}
}

func TestUnauthorizedTokenAndOversizedRequest(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	srv, err := NewServer(ServerConfig{
		Dir: dir,
		Handler: func(string, json.RawMessage) (any, error) {
			t.Fatal("handler should not be called for unauthorized or oversized request")
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("NewServer error = %v", err)
	}
	defer srv.Close()

	info := srv.RuntimeInfo()
	badClient := NewClient(RuntimeInfo{
		Network: info.Network,
		Address: info.Address,
		Token:   "0000000000000000000000000000000000000000000000000000000000000000",
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if err := badClient.Call(ctx, CmdPing, nil, nil); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("bad token Call error = %v, want ErrUnauthorized", err)
	}
	if _, _, err := badClient.Subscribe(ctx); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("bad token Subscribe error = %v, want ErrUnauthorized", err)
	}

	// Send raw oversized line over the socket.
	conn, err := net.DialTimeout(info.Network, info.Address, 2*time.Second)
	if err != nil {
		t.Fatalf("net.Dial error = %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))

	oversized := strings.Repeat("a", MaxMessageSize+128) + "\n"
	_, _ = conn.Write([]byte(oversized))
	line, err := readJSONLine(conn, MaxMessageSize)
	if err != nil {
		t.Fatalf("read oversized response error = %v", err)
	}
	var resp Response
	if err := json.Unmarshal(line, &resp); err != nil {
		t.Fatalf("unmarshal oversized response: %v", err)
	}
	if resp.OK || resp.Code != CodeInvalid {
		t.Fatalf("oversized response = %+v, want OK=false Code=%q", resp, CodeInvalid)
	}
}

func TestLongUnixSocketPathFallback(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("unix sockets not used on Windows")
	}

	deep := filepath.Join(t.TempDir(), strings.Repeat("nested-dir-", 10), "maiclock")
	srv, err := NewServer(ServerConfig{
		Dir: deep,
		Handler: func(cmd string, _ json.RawMessage) (any, error) {
			return map[string]string{"cmd": cmd}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewServer with deep dir error = %v", err)
	}
	defer srv.Close()

	if len(srv.sockPath) > maxUnixSocketPath {
		t.Fatalf("sockPath length = %d (> %d): %q", len(srv.sockPath), maxUnixSocketPath, srv.sockPath)
	}

	c, err := Dial(deep)
	if err != nil {
		t.Fatalf("Dial error = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var out map[string]string
	if err := c.Call(ctx, CmdPing, nil, &out); err != nil {
		t.Fatalf("Call over fallback unix socket error = %v", err)
	}
	if out["cmd"] != CmdPing {
		t.Fatalf("out = %v, want cmd=%q", out, CmdPing)
	}
}

func TestRuntimeFileSecurityChecksUnix(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits checked on Unix")
	}

	dir := t.TempDir()
	srv, err := NewServer(ServerConfig{
		Dir:     dir,
		Handler: func(string, json.RawMessage) (any, error) { return nil, nil },
	})
	if err != nil {
		t.Fatalf("NewServer error = %v", err)
	}
	defer srv.Close()

	rtPath := filepath.Join(dir, RuntimeFileName)
	if err := os.Chmod(rtPath, 0o644); err != nil {
		t.Fatalf("chmod error = %v", err)
	}
	if _, err := Dial(dir); !errors.Is(err, ErrInsecureRuntime) {
		t.Fatalf("Dial with 0644 daemon.json error = %v, want ErrInsecureRuntime", err)
	}

	// Restore 0600, replace with symlink and verify symlink rejection.
	_ = os.Remove(rtPath)
	target := filepath.Join(dir, "other.json")
	if err := os.WriteFile(target, []byte("{}"), 0o600); err != nil {
		t.Fatalf("write target error = %v", err)
	}
	if err := os.Symlink(target, rtPath); err != nil {
		t.Fatalf("symlink error = %v", err)
	}
	if _, err := Dial(dir); !errors.Is(err, ErrInsecureRuntime) {
		t.Fatalf("Dial with symlink daemon.json error = %v, want ErrInsecureRuntime", err)
	}
}

func TestUnixPeerCredsSameUID(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" && runtime.GOOS != "freebsd" && runtime.GOOS != "darwin" {
		t.Skip("Unix peer credentials test runs only on Linux, FreeBSD, and macOS")
	}

	dir := t.TempDir()
	srv, err := NewServer(ServerConfig{
		Dir:     dir,
		Network: "unix",
		Handler: func(string, json.RawMessage) (any, error) {
			return map[string]bool{"ok": true}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewServer error = %v", err)
	}
	defer srv.Close()

	c, err := Dial(dir)
	if err != nil {
		t.Fatalf("Dial error = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var out map[string]bool
	if err := c.Call(ctx, CmdPing, nil, &out); err != nil {
		t.Fatalf("same-UID peercred Call failed: %v", err)
	}
	if !out["ok"] {
		t.Fatalf("out = %v, want ok=true", out)
	}
}

func TestSubscribeAndBroadcast(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	srv, err := NewServer(ServerConfig{
		Dir:     dir,
		Network: "tcp",
		Handler: func(string, json.RawMessage) (any, error) { return nil, nil },
	})
	if err != nil {
		t.Fatalf("NewServer error = %v", err)
	}
	defer srv.Close()

	c, err := Dial(dir)
	if err != nil {
		t.Fatalf("Dial error = %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	ch, closeSub, err := c.Subscribe(ctx)
	if err != nil {
		t.Fatalf("Subscribe error = %v", err)
	}
	defer closeSub()

	// Send multiple events in quick succession to ensure persistent buffering
	// delivers every event cleanly.
	srv.Broadcast(NotificationEvent{Kind: EventStateChanged, Revision: 1})
	srv.Broadcast(NotificationEvent{Kind: EventDeadline, Revision: 2, DeadlineKind: scheduler.TimerFinished, ItemID: "tm1"})
	srv.Broadcast(NotificationEvent{Kind: EventWindowFocus, Revision: 2})

	var got []NotificationEvent
	for len(got) < 3 {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("subscription channel closed early after %d events", len(got))
			}
			got = append(got, ev)
		case <-ctx.Done():
			t.Fatalf("timed out waiting for events (got %d)", len(got))
		}
	}

	if got[0].Kind != EventStateChanged || got[0].Revision != 1 {
		t.Errorf("ev[0] = %+v, want state_changed rev=1", got[0])
	}
	if got[1].Kind != EventDeadline || got[1].ItemID != "tm1" || got[1].DeadlineKind != scheduler.TimerFinished {
		t.Errorf("ev[1] = %+v, want deadline timer_finished tm1", got[1])
	}
	if got[2].Kind != EventWindowFocus {
		t.Errorf("ev[2] = %+v, want window_focus", got[2])
	}

	_ = closeSub()
	select {
	case _, ok := <-ch:
		if ok {
			// Might receive nothing, wait for close.
		}
	case <-time.After(2 * time.Second):
		t.Fatal("subscription channel did not close after closeSub")
	}
}

func TestServerCloseWaitsForInFlightHandlerResponse(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	closeDone := make(chan error, 1)
	var srv *Server
	var err error
	srv, err = NewServer(ServerConfig{
		Dir: dir,
		Handler: func(cmd string, _ json.RawMessage) (any, error) {
			if cmd != CmdQuit {
				return nil, fmt.Errorf("%w: unexpected command %q", model.ErrInvalid, cmd)
			}
			go func() {
				closeDone <- srv.Close()
			}()
			deadline := time.Now().Add(time.Second)
			for {
				srv.mu.Lock()
				closed := srv.closed
				srv.mu.Unlock()
				if closed {
					break
				}
				if time.Now().After(deadline) {
					return nil, errors.New("timed out waiting for server Close to begin")
				}
				time.Sleep(time.Millisecond)
			}
			return map[string]bool{"quitting": true}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewServer error = %v", err)
	}
	defer srv.Close()

	c, err := Dial(dir)
	if err != nil {
		t.Fatalf("Dial error = %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	var out map[string]bool
	if err := c.Call(ctx, CmdQuit, nil, &out); err != nil {
		t.Fatalf("Call(CmdQuit) error = %v", err)
	}
	if !out["quitting"] {
		t.Fatalf("out = %+v, want quitting=true", out)
	}

	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("srv.Close error = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("srv.Close did not finish after CmdQuit response")
	}
}
