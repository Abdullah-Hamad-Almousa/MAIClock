package ipc

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"maiclock/internal/model"
)

const (
	// LockFileName is the single-instance lock file placed inside the config directory.
	LockFileName = "maiclock.lock"
	// RuntimeFileName stores the active daemon IPC endpoint and session token.
	RuntimeFileName = "daemon.json"
	// SocketFileName is the default Unix domain socket name inside the config directory.
	SocketFileName = "ipc.sock"

	defaultIOTimeout  = 5 * time.Second
	maxUnixSocketPath = 96 // headroom below macOS/BSD 104-byte sun_path limit
	maxRuntimeBytes   = 64 << 10
	subscriberBufSize = 32
)

// DefaultConfigDir returns <os.UserConfigDir()>/maiclock.
func DefaultConfigDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate user config dir: %w", err)
	}
	return filepath.Join(dir, "maiclock"), nil
}

// Lock represents an exclusive non-blocking single-instance file lock.
type Lock struct {
	mu       sync.Mutex
	file     *os.File
	released bool
}

// AcquireLock acquires an exclusive lock in dir, returning ErrAlreadyRunning if
// another MAIClock daemon already holds it.
func AcquireLock(dir string) (*Lock, error) {
	if dir == "" {
		return nil, fmt.Errorf("%w: config dir is empty", model.ErrInvalid)
	}
	if err := secureDir(dir); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, LockFileName)
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			return nil, fmt.Errorf("%w: lock path %q is not a regular file", ErrInsecureRuntime, path)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		_ = f.Close()
		return nil, err
	}
	if err := secureFile(path); err != nil {
		_ = unlockFile(f)
		_ = f.Close()
		return nil, err
	}

	// Record PID for diagnostics; keep the file in place on Release to avoid the
	// classic Unix flock unlink race between competing daemon startups.
	_ = f.Truncate(0)
	_, _ = f.Seek(0, 0)
	_, _ = fmt.Fprintf(f, "%d\n", os.Getpid())

	return &Lock{file: f}, nil
}

// Release unlocks and closes the lock file. Safe to call multiple times.
func (l *Lock) Release() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.released || l.file == nil {
		return nil
	}
	l.released = true
	err1 := unlockFile(l.file)
	err2 := l.file.Close()
	if err1 != nil {
		return err1
	}
	return err2
}

// RuntimeInfo describes a running daemon's local IPC endpoint and session token.
type RuntimeInfo struct {
	Network string `json:"network"`
	Address string `json:"address"`
	Token   string `json:"token"`
	PID     int    `json:"pid"`
}

// HandlerFunc processes an authenticated IPC command and returns a JSON-marshalable result.
type HandlerFunc func(command string, params json.RawMessage) (any, error)

// ServerConfig configures an IPC Server.
type ServerConfig struct {
	Dir     string
	Network string // optional: "unix" or "tcp"; empty uses platform default
	Handler HandlerFunc
}

type subscriber struct {
	ch   chan []byte
	conn net.Conn
}

// Server listens for authenticated local IPC requests and broadcasts events to subscribers.
type Server struct {
	dir         string
	runtimePath string
	sockPath    string
	info        RuntimeInfo
	handler     HandlerFunc
	ln          net.Listener

	quitOnce sync.Once
	quit     chan struct{}
	wg       sync.WaitGroup

	mu     sync.Mutex
	closed bool
	conns  map[net.Conn]struct{}
	subs   map[*subscriber]struct{}
}

// NewServer starts a secured local IPC server and writes <Dir>/daemon.json.
func NewServer(cfg ServerConfig) (*Server, error) {
	if cfg.Dir == "" {
		return nil, fmt.Errorf("%w: ipc dir is empty", model.ErrInvalid)
	}
	if cfg.Handler == nil {
		return nil, fmt.Errorf("%w: ipc handler is nil", model.ErrInvalid)
	}
	if err := secureDir(cfg.Dir); err != nil {
		return nil, err
	}

	token, err := generateToken()
	if err != nil {
		return nil, err
	}

	network := cfg.Network
	if network == "" {
		if runtime.GOOS == "windows" {
			network = "tcp"
		} else {
			network = "unix"
		}
	}

	var ln net.Listener
	var sockPath string
	switch network {
	case "unix":
		if runtime.GOOS == "windows" {
			return nil, fmt.Errorf("%w: unix socket IPC is unsupported on Windows", model.ErrInvalid)
		}
		sockPath, err = resolveUnixSocketPath(cfg.Dir)
		if err != nil {
			return nil, err
		}
		if err := removeStaleSocket(sockPath); err != nil {
			return nil, err
		}
		ln, err = net.Listen("unix", sockPath)
		if err != nil {
			return nil, fmt.Errorf("listen unix %q: %w", sockPath, err)
		}
		if err := secureFile(sockPath); err != nil {
			_ = ln.Close()
			_ = os.Remove(sockPath)
			return nil, err
		}
	case "tcp":
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, fmt.Errorf("listen tcp loopback: %w", err)
		}
	default:
		return nil, fmt.Errorf("%w: unsupported ipc network %q", model.ErrInvalid, network)
	}

	info := RuntimeInfo{
		Network: network,
		Address: ln.Addr().String(),
		Token:   token,
		PID:     os.Getpid(),
	}
	runtimePath := filepath.Join(cfg.Dir, RuntimeFileName)
	if err := writeRuntimeInfo(runtimePath, info); err != nil {
		_ = ln.Close()
		if sockPath != "" {
			_ = os.Remove(sockPath)
		}
		return nil, err
	}

	s := &Server{
		dir:         cfg.Dir,
		runtimePath: runtimePath,
		sockPath:    sockPath,
		info:        info,
		handler:     cfg.Handler,
		ln:          ln,
		quit:        make(chan struct{}),
		conns:       make(map[net.Conn]struct{}),
		subs:        make(map[*subscriber]struct{}),
	}
	s.wg.Add(1)
	go s.acceptLoop()
	return s, nil
}

// RuntimeInfo returns a copy of the server's endpoint metadata.
func (s *Server) RuntimeInfo() RuntimeInfo {
	return s.info
}

// Broadcast sends ev to every subscribed client without blocking on slow readers.
func (s *Server) Broadcast(ev NotificationEvent) {
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	line := append(b, '\n')

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	for sub := range s.subs {
		select {
		case sub.ch <- line:
		default:
		}
	}
}

// Close stops accepting new connections, closes idle and subscriber connections,
// lets in-flight requests finish writing their responses, and removes runtime
// metadata and any Unix socket file.
func (s *Server) Close() error {
	var closeErr error
	s.quitOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		close(s.quit)
		if err := s.ln.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			closeErr = err
		}
		for conn := range s.conns {
			_ = conn.Close()
		}
		s.mu.Unlock()

		s.wg.Wait()

		_ = os.Remove(s.runtimePath)
		if s.sockPath != "" {
			_ = os.Remove(s.sockPath)
		}
	})
	return closeErr
}

func (s *Server) acceptLoop() {
	defer s.wg.Done()
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			select {
			case <-s.quit:
				return
			default:
			}
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}

		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			_ = conn.Close()
			return
		}
		s.conns[conn] = struct{}{}
		s.mu.Unlock()

		s.wg.Add(1)
		go s.handleConn(conn)
	}
}

func (s *Server) untrackConn(conn net.Conn) {
	s.mu.Lock()
	delete(s.conns, conn)
	s.mu.Unlock()
	_ = conn.Close()
}

func (s *Server) handleConn(conn net.Conn) {
	defer s.wg.Done()
	defer s.untrackConn(conn)

	if err := verifyPeerCreds(conn); err != nil {
		_ = writeJSONLineWithTimeout(conn, Response{
			OK:    false,
			Code:  CodeUnauthorized,
			Error: err.Error(),
		})
		return
	}

	_ = conn.SetReadDeadline(time.Now().Add(defaultIOTimeout))
	line, err := readJSONLine(conn, MaxMessageSize)
	if err != nil {
		code := CodeInvalid
		if errors.Is(err, ErrOversized) {
			_ = writeJSONLineWithTimeout(conn, Response{OK: false, Code: code, Error: err.Error()})
		}
		return
	}

	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		_ = writeJSONLineWithTimeout(conn, Response{
			OK:    false,
			Code:  CodeInvalid,
			Error: fmt.Sprintf("%s: malformed request JSON: %v", model.ErrInvalid, err),
		})
		return
	}

	if subtle.ConstantTimeCompare([]byte(req.Token), []byte(s.info.Token)) != 1 {
		_ = writeJSONLineWithTimeout(conn, Response{
			OK:    false,
			Code:  CodeUnauthorized,
			Error: ErrUnauthorized.Error(),
		})
		return
	}

	if req.Command == CmdSubscribe {
		s.serveSubscriber(conn)
		return
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	delete(s.conns, conn)
	s.mu.Unlock()

	data, herr := s.handler(req.Command, req.Params)
	var resp Response
	if herr != nil {
		code, msg := EncodeError(herr)
		resp = Response{OK: false, Code: code, Error: msg}
	} else {
		resp.OK = true
		if data != nil {
			raw, err := json.Marshal(data)
			if err != nil {
				resp = Response{OK: false, Code: CodeInternal, Error: err.Error()}
			} else {
				resp.Data = raw
			}
		}
	}
	_ = writeJSONLineWithTimeout(conn, resp)
}

func (s *Server) serveSubscriber(conn net.Conn) {
	sub := &subscriber{
		ch:   make(chan []byte, subscriberBufSize),
		conn: conn,
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.subs[sub] = struct{}{}
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.subs, sub)
		s.mu.Unlock()
	}()

	_ = conn.SetDeadline(time.Time{})
	if err := writeJSONLineWithTimeout(conn, Response{OK: true}); err != nil {
		return
	}

	// Detect client disconnects promptly while waiting to push events.
	peerClosed := make(chan struct{})
	go func() {
		defer close(peerClosed)
		var buf [64]byte
		for {
			if _, err := conn.Read(buf[:]); err != nil {
				return
			}
		}
	}()
	defer func() {
		_ = conn.Close()
		<-peerClosed
	}()

	for {
		select {
		case <-s.quit:
			return
		case <-peerClosed:
			return
		case line := <-sub.ch:
			_ = conn.SetWriteDeadline(time.Now().Add(defaultIOTimeout))
			if _, err := conn.Write(line); err != nil {
				return
			}
			_ = conn.SetWriteDeadline(time.Time{})
		}
	}
}

// Client sends authenticated commands and subscribes to events from a running daemon.
type Client struct {
	info    RuntimeInfo
	timeout time.Duration
}

// ReadRuntimeInfo loads and security-checks <dir>/daemon.json.
func ReadRuntimeInfo(dir string) (RuntimeInfo, error) {
	if dir == "" {
		return RuntimeInfo{}, fmt.Errorf("%w: config dir is empty", model.ErrInvalid)
	}
	path := filepath.Join(dir, RuntimeFileName)
	if err := verifyRuntimeFile(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return RuntimeInfo{}, ErrNotRunning
		}
		return RuntimeInfo{}, err
	}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return RuntimeInfo{}, ErrNotRunning
		}
		return RuntimeInfo{}, err
	}
	defer f.Close()

	raw, err := io.ReadAll(io.LimitReader(f, maxRuntimeBytes+1))
	if err != nil {
		return RuntimeInfo{}, err
	}
	if len(raw) > maxRuntimeBytes {
		return RuntimeInfo{}, fmt.Errorf("%w: %q exceeds size limit", ErrInsecureRuntime, path)
	}

	var info RuntimeInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return RuntimeInfo{}, fmt.Errorf("parse %q: %w", path, err)
	}
	if (info.Network != "unix" && info.Network != "tcp") || info.Address == "" || info.Token == "" {
		return RuntimeInfo{}, fmt.Errorf("%w: incomplete runtime metadata in %q", ErrInsecureRuntime, path)
	}
	return info, nil
}

// Dial reads <dir>/daemon.json and returns an authenticated IPC Client.
func Dial(dir string) (*Client, error) {
	info, err := ReadRuntimeInfo(dir)
	if err != nil {
		return nil, err
	}
	return NewClient(info), nil
}

// NewClient constructs a Client directly from known RuntimeInfo.
func NewClient(info RuntimeInfo) *Client {
	return &Client{info: info, timeout: defaultIOTimeout}
}

// Call executes one IPC command and optionally unmarshals Response.Data into out.
func (c *Client) Call(ctx context.Context, cmd string, params any, out any) error {
	if c == nil {
		return ErrNotRunning
	}
	if ctx == nil {
		ctx = context.Background()
	}

	var rawParams json.RawMessage
	if params != nil {
		switch v := params.(type) {
		case json.RawMessage:
			rawParams = v
		default:
			b, err := json.Marshal(params)
			if err != nil {
				return err
			}
			rawParams = b
		}
	}

	conn, err := c.dialConn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	deadline := time.Now().Add(c.timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)

	if err := writeJSONLine(conn, Request{
		Token:   c.info.Token,
		Command: cmd,
		Params:  rawParams,
	}); err != nil {
		return err
	}

	line, err := readJSONLine(conn, MaxMessageSize)
	if err != nil {
		return err
	}
	var resp Response
	if err := json.Unmarshal(line, &resp); err != nil {
		return fmt.Errorf("malformed ipc response: %w", err)
	}
	if !resp.OK {
		return DecodeError(resp.Code, resp.Error)
	}
	if out != nil && len(resp.Data) > 0 {
		if err := json.Unmarshal(resp.Data, out); err != nil {
			return fmt.Errorf("decode ipc response %s: %w", cmd, err)
		}
	}
	return nil
}

// Subscribe opens a persistent event stream from the daemon.
// Canceling ctx or calling the returned close function closes the stream and channel.
func (c *Client) Subscribe(ctx context.Context) (<-chan NotificationEvent, func() error, error) {
	if c == nil {
		return nil, nil, ErrNotRunning
	}
	if ctx == nil {
		ctx = context.Background()
	}

	conn, err := c.dialConn(ctx)
	if err != nil {
		return nil, nil, err
	}

	_ = conn.SetDeadline(time.Now().Add(c.timeout))
	if err := writeJSONLine(conn, Request{
		Token:   c.info.Token,
		Command: CmdSubscribe,
	}); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}

	br := bufio.NewReaderSize(conn, 4096)
	line, err := readLineFromBufio(br, MaxMessageSize)
	if err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	var ack Response
	if err := json.Unmarshal(line, &ack); err != nil {
		_ = conn.Close()
		return nil, nil, fmt.Errorf("malformed subscribe ack: %w", err)
	}
	if !ack.OK {
		_ = conn.Close()
		return nil, nil, DecodeError(ack.Code, ack.Error)
	}
	_ = conn.SetDeadline(time.Time{})

	ch := make(chan NotificationEvent, subscriberBufSize)
	done := make(chan struct{})
	var closeOnce sync.Once
	closeFn := func() error {
		var err error
		closeOnce.Do(func() {
			err = conn.Close()
		})
		return err
	}

	go func() {
		select {
		case <-ctx.Done():
			_ = closeFn()
		case <-done:
		}
	}()

	go func() {
		defer close(done)
		defer close(ch)
		defer closeFn()

		for {
			evLine, err := readLineFromBufio(br, MaxMessageSize)
			if err != nil {
				return
			}
			var ev NotificationEvent
			if err := json.Unmarshal(evLine, &ev); err != nil {
				continue
			}
			select {
			case ch <- ev:
			case <-ctx.Done():
				return
			}
		}
	}()

	return ch, closeFn, nil
}

func (c *Client) dialConn(ctx context.Context) (net.Conn, error) {
	dialer := net.Dialer{Timeout: c.timeout}
	conn, err := dialer.DialContext(ctx, c.info.Network, c.info.Address)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotRunning, err)
	}
	return conn, nil
}

func generateToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate ipc token: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

func resolveUnixSocketPath(dir string) (string, error) {
	primary := filepath.Join(dir, SocketFileName)
	if len(primary) <= maxUnixSocketPath {
		return primary, nil
	}

	h := fnv.New64a()
	_, _ = h.Write([]byte(filepath.Clean(dir)))
	sub := fmt.Sprintf("maiclock-%d", os.Getuid())
	name := fmt.Sprintf("ipc-%016x.sock", h.Sum64())

	base := filepath.Join(os.TempDir(), sub)
	candidate := filepath.Join(base, name)
	if len(candidate) > maxUnixSocketPath {
		base = filepath.Join("/tmp", sub)
		candidate = filepath.Join(base, name)
	}
	if err := secureDir(base); err != nil {
		return "", err
	}
	return candidate, nil
}

func removeStaleSocket(path string) error {
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || fi.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("%w: %q is not a Unix socket", ErrInsecureRuntime, path)
	}
	return os.Remove(path)
}

func writeRuntimeInfo(path string, info RuntimeInfo) (err error) {
	data, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	dir := filepath.Dir(path)
	tmp, err := os.OpenFile(filepath.Join(dir, fmt.Sprintf(".%s.tmp-%d", RuntimeFileName, os.Getpid())), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		tmp, err = os.CreateTemp(dir, "."+RuntimeFileName+".tmp-*")
		if err != nil {
			return err
		}
		_ = os.Chmod(tmp.Name(), 0o600)
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	return secureFile(path)
}

func writeJSONLineWithTimeout(conn net.Conn, v any) error {
	_ = conn.SetWriteDeadline(time.Now().Add(defaultIOTimeout))
	return writeJSONLine(conn, v)
}

func writeJSONLine(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(b)+1 > MaxMessageSize {
		return ErrOversized
	}
	b = append(b, '\n')
	_, err = w.Write(b)
	return err
}

func readJSONLine(r io.Reader, maxBytes int) ([]byte, error) {
	return readLineFromBufio(bufio.NewReaderSize(io.LimitReader(r, int64(maxBytes)+1), 4096), maxBytes)
}

func readLineFromBufio(br *bufio.Reader, maxBytes int) ([]byte, error) {
	var buf []byte
	for {
		frag, err := br.ReadSlice('\n')
		if len(buf)+len(frag) > maxBytes {
			return nil, ErrOversized
		}
		buf = append(buf, frag...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		trimmed := bytes.TrimSpace(buf)
		if len(trimmed) == 0 {
			if err != nil {
				return nil, err
			}
			buf = buf[:0]
			continue
		}
		return trimmed, nil
	}
}
