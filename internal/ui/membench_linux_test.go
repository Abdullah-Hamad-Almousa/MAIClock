//go:build linux && cgo && !nogioapp

package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"maiclock/internal/ipc"
	"maiclock/internal/model"
)

type procMem struct {
	PID          int
	VmRSSKiB     int64
	VmHWMKiB     int64
	Threads      int64
	RssKiB       int64
	PssKiB       int64
	PssAnonKiB   int64
	PssFileKiB   int64
	PssShmemKiB  int64
	PrivDirtyKiB int64
}

func (m procMem) String() string {
	return fmt.Sprintf("pid=%d RSS=%.2f MB (VmRSS=%.2f MB, VmHWM=%.2f MB) PSS=%.2f MB [Anon=%.2f File=%.2f Shm=%.2f] PrivDirty=%.2f MB Threads=%d",
		m.PID,
		float64(m.RssKiB)/1024.0,
		float64(m.VmRSSKiB)/1024.0,
		float64(m.VmHWMKiB)/1024.0,
		float64(m.PssKiB)/1024.0,
		float64(m.PssAnonKiB)/1024.0,
		float64(m.PssFileKiB)/1024.0,
		float64(m.PssShmemKiB)/1024.0,
		float64(m.PrivDirtyKiB)/1024.0,
		m.Threads,
	)
}

func readProcMem(pid int) (procMem, error) {
	m := procMem{PID: pid}

	statusBytes, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return m, err
	}
	for _, line := range strings.Split(string(statusBytes), "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch k {
		case "VmRSS":
			m.VmRSSKiB = parseKiB(v)
		case "VmHWM":
			m.VmHWMKiB = parseKiB(v)
		case "Threads":
			n, _ := strconv.ParseInt(v, 10, 64)
			m.Threads = n
		}
	}

	smapsBytes, err := os.ReadFile(fmt.Sprintf("/proc/%d/smaps_rollup", pid))
	if err != nil {
		return m, err
	}
	for _, line := range strings.Split(string(smapsBytes), "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch k {
		case "Rss":
			m.RssKiB = parseKiB(v)
		case "Pss":
			m.PssKiB = parseKiB(v)
		case "Pss_Anon":
			m.PssAnonKiB = parseKiB(v)
		case "Pss_File":
			m.PssFileKiB = parseKiB(v)
		case "Pss_Shmem":
			m.PssShmemKiB = parseKiB(v)
		case "Private_Dirty":
			m.PrivDirtyKiB = parseKiB(v)
		}
	}
	return m, nil
}

func parseKiB(s string) int64 {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return 0
	}
	v, _ := strconv.ParseInt(fields[0], 10, 64)
	return v
}

func findChildPIDs(parentPID int) ([]int, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var pids []int
	target := strconv.Itoa(parentPID)
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(ent.Name())
		if err != nil || pid == parentPID {
			continue
		}
		data, err := os.ReadFile(filepath.Join("/proc", ent.Name(), "status"))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "PPid:") {
				ppid := strings.TrimSpace(strings.TrimPrefix(line, "PPid:"))
				if ppid == target {
					pids = append(pids, pid)
				}
				break
			}
		}
	}
	return pids, nil
}

func TestGUIMemoryInProcessHelper(t *testing.T) {
	if os.Getenv("MAICLOCK_BENCH_INPROC_HELPER") != "1" {
		return
	}

	dir := t.TempDir()
	winOpen := true
	st := model.DefaultState()
	tm, _ := model.NewTimer("Bench 5m", 5*time.Minute)
	st.Timers = append(st.Timers, tm)

	srv, err := ipc.NewServer(ipc.ServerConfig{
		Dir: dir,
		Handler: func(cmd string, _ json.RawMessage) (any, error) {
			if cmd == ipc.CmdGetState {
				return ipc.StateSnapshot{
					State:      st,
					Revision:   1,
					ServerNow:  time.Now().UTC(),
					WindowOpen: winOpen,
				}, nil
			}
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	pid := os.Getpid()
	time.Sleep(300 * time.Millisecond)
	before, err := readProcMem(pid)
	if err != nil {
		t.Fatalf("readProcMem before: %v", err)
	}
	fmt.Printf("INPROC_BEFORE %s\n", before)

	for cycle := 1; cycle <= 2; cycle++ {
		winOpen = true
		firstFrame := make(chan struct{})
		done := make(chan error, 1)
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			done <- RunInProcessWindow(ctx, ClientConfig{
				ConfigDir:  dir,
				Version:    "bench",
				OpenWindow: true,
				FirstFrame: firstFrame,
			})
		}()

		select {
		case <-firstFrame:
		case err := <-done:
			cancel()
			t.Fatalf("cycle %d window exited before first frame: %v", cycle, err)
		case <-time.After(10 * time.Second):
			cancel()
			t.Fatalf("cycle %d timeout waiting for first frame", cycle)
		}

		// Let compositor/GPU settle after initial frames.
		time.Sleep(700 * time.Millisecond)
		whileOpen, err := readProcMem(pid)
		if err != nil {
			cancel()
			t.Fatalf("readProcMem open: %v", err)
		}
		fmt.Printf("INPROC_OPEN_%d %s\n", cycle, whileOpen)

		winOpen = false
		srv.Broadcast(ipc.NotificationEvent{Kind: ipc.EventWindowClose, Revision: uint64(cycle)})
		select {
		case err := <-done:
			cancel()
			if err != nil {
				t.Fatalf("cycle %d RunInProcessWindow: %v", cycle, err)
			}
		case <-time.After(5 * time.Second):
			cancel()
			t.Fatalf("cycle %d timeout waiting for window DestroyEvent", cycle)
		}

		time.Sleep(300 * time.Millisecond)
		afterNat, err := readProcMem(pid)
		if err != nil {
			t.Fatalf("readProcMem after natural: %v", err)
		}
		fmt.Printf("INPROC_AFTER_NATURAL_%d %s\n", cycle, afterNat)

		runtime.GC()
		debug.FreeOSMemory()
		time.Sleep(500 * time.Millisecond)
		afterFree, err := readProcMem(pid)
		if err != nil {
			t.Fatalf("readProcMem after FreeOSMemory: %v", err)
		}
		fmt.Printf("INPROC_AFTER_FREEOS_%d %s\n", cycle, afterFree)
	}
}

func TestGUIMemoryComparison(t *testing.T) {
	if os.Getenv("MAICLOCK_BENCH_GUI") != "1" {
		t.Skip("set MAICLOCK_BENCH_GUI=1 to run live GUI memory comparison")
	}

	tmpDir := t.TempDir()
	binPath := filepath.Join(tmpDir, "maiclock")
	buildCmd := exec.Command("go", "build", "-trimpath", "-ldflags", "-s -w", "-o", binPath, "../../cmd/app")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build maiclock binary: %v\n%s", err, out)
	}

	t.Logf("Display env: XDG_SESSION_TYPE=%q WAYLAND_DISPLAY=%q DISPLAY=%q",
		os.Getenv("XDG_SESSION_TYPE"), os.Getenv("WAYLAND_DISPLAY"), os.Getenv("DISPLAY"))

	// Scenario A: Short-lived child GUI process (maiclock --gui).
	cfgDir := filepath.Join(tmpDir, "cfg")
	var daemonOut strings.Builder
	daemonCmd := exec.Command(binPath, "--daemon", "--no-tray", "--config-dir", cfgDir)
	daemonCmd.Stdout = &daemonOut
	daemonCmd.Stderr = &daemonOut
	if err := daemonCmd.Start(); err != nil {
		t.Fatalf("start daemon: %v", err)
	}
	defer func() {
		_ = exec.Command(binPath, "--config-dir", cfgDir, "--quit").Run()
		_ = daemonCmd.Wait()
		if t.Failed() && daemonOut.Len() > 0 {
			t.Logf("Daemon output:\n%s", daemonOut.String())
		}
	}()

	// Wait for IPC readiness.
	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := exec.Command(binPath, "--config-dir", cfgDir, "--status").Run(); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("daemon did not become ready over IPC")
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)

	daemonPID := daemonCmd.Process.Pid
	beforeDaemon, err := readProcMem(daemonPID)
	if err != nil {
		t.Fatalf("read daemon mem before open: %v", err)
	}
	t.Logf("[Child-GUI] Daemon BEFORE open: %s", beforeDaemon)

	for cycle := 1; cycle <= 2; cycle++ {
		if out, err := exec.Command(binPath, "--config-dir", cfgDir, "--show").CombinedOutput(); err != nil {
			t.Fatalf("cycle %d --show failed: %v\n%s", cycle, err, out)
		}

		var childPID int
		waitDeadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(waitDeadline) {
			kids, _ := findChildPIDs(daemonPID)
			if len(kids) > 0 {
				childPID = kids[0]
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		if childPID == 0 {
			t.Fatalf("cycle %d: child GUI process PID not found", cycle)
		}

		// Allow GUI process to map surface, draw initial frames, and stabilize.
		time.Sleep(1200 * time.Millisecond)

		dOpen, err := readProcMem(daemonPID)
		if err != nil {
			t.Fatalf("read daemon mem while open: %v", err)
		}
		cOpen, err := readProcMem(childPID)
		if err != nil {
			t.Fatalf("read child GUI mem while open: %v", err)
		}
		t.Logf("[Child-GUI #%d] Daemon WHILE open: %s", cycle, dOpen)
		t.Logf("[Child-GUI #%d] GUI Child WHILE open: %s", cycle, cOpen)
		t.Logf("[Child-GUI #%d] Combined WHILE open: RSS=%.2f MB PSS=%.2f MB PrivDirty=%.2f MB",
			cycle,
			float64(dOpen.RssKiB+cOpen.RssKiB)/1024.0,
			float64(dOpen.PssKiB+cOpen.PssKiB)/1024.0,
			float64(dOpen.PrivDirtyKiB+cOpen.PrivDirtyKiB)/1024.0,
		)

		if out, err := exec.Command(binPath, "--config-dir", cfgDir, "--hide").CombinedOutput(); err != nil {
			t.Fatalf("cycle %d --hide failed: %v\n%s", cycle, err, out)
		}

		goneDeadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(goneDeadline) {
			kids, _ := findChildPIDs(daemonPID)
			if len(kids) == 0 {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		time.Sleep(500 * time.Millisecond)

		dAfter, err := readProcMem(daemonPID)
		if err != nil {
			t.Fatalf("read daemon mem after close: %v", err)
		}
		t.Logf("[Child-GUI #%d] Daemon AFTER close:  %s", cycle, dAfter)
	}

	// Scenario B: In-process Gio window in a clean test subprocess + debug.FreeOSMemory().
	selfExe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	inprocCmd := exec.Command(selfExe, "-test.v", "-test.run=^TestGUIMemoryInProcessHelper$")
	inprocCmd.Env = append(os.Environ(), "MAICLOCK_BENCH_INPROC_HELPER=1")
	out, err := inprocCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("in-process helper failed: %v\n%s", err, out)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "INPROC_") {
			t.Logf("[In-Process] %s", line)
		}
	}
}

type taskWakeups struct {
	Voluntary    int64
	NonVoluntary int64
	CPUTicks     int64
}

func readTaskWakeups(pid int) (taskWakeups, error) {
	var out taskWakeups
	taskEntries, err := os.ReadDir(fmt.Sprintf("/proc/%d/task", pid))
	if err != nil {
		return out, err
	}
	for _, ent := range taskEntries {
		b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "task", ent.Name(), "status"))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "voluntary_ctxt_switches:") {
				v, _ := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(line, "voluntary_ctxt_switches:")), 10, 64)
				out.Voluntary += v
			} else if strings.HasPrefix(line, "nonvoluntary_ctxt_switches:") {
				v, _ := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(line, "nonvoluntary_ctxt_switches:")), 10, 64)
				out.NonVoluntary += v
			}
		}
	}
	statBytes, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err == nil {
		s := string(statBytes)
		if idx := strings.LastIndex(s, ")"); idx != -1 && idx+2 < len(s) {
			fields := strings.Fields(s[idx+2:])
			if len(fields) > 12 {
				utime, _ := strconv.ParseInt(fields[11], 10, 64)
				stime, _ := strconv.ParseInt(fields[12], 10, 64)
				out.CPUTicks = utime + stime
			}
		}
	}
	return out, nil
}

func TestDaemonWithTrayMemoryAndIdleWakeups(t *testing.T) {
	if os.Getenv("MAICLOCK_BENCH_GUI") != "1" {
		t.Skip("set MAICLOCK_BENCH_GUI=1 to run live daemon tray & wakeup benchmark")
	}

	tmpDir := t.TempDir()
	binPath := filepath.Join(tmpDir, "maiclock")
	buildCmd := exec.Command("go", "build", "-trimpath", "-ldflags", "-s -w", "-o", binPath, "../../cmd/app")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build maiclock binary: %v\n%s", err, out)
	}

	t.Logf("Display env: XDG_SESSION_TYPE=%q WAYLAND_DISPLAY=%q DISPLAY=%q",
		os.Getenv("XDG_SESSION_TYPE"), os.Getenv("WAYLAND_DISPLAY"), os.Getenv("DISPLAY"))

	cfgDir := filepath.Join(tmpDir, "cfg")
	daemonCmd := exec.Command(binPath, "--daemon", "--config-dir", cfgDir)
	if err := daemonCmd.Start(); err != nil {
		t.Fatalf("start daemon: %v", err)
	}
	defer func() {
		_ = exec.Command(binPath, "--config-dir", cfgDir, "--quit").Run()
		_ = daemonCmd.Wait()
	}()

	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := exec.Command(binPath, "--config-dir", cfgDir, "--status").Run(); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("daemon did not become ready over IPC")
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(1200 * time.Millisecond)

	dpid := daemonCmd.Process.Pid
	before, err := readProcMem(dpid)
	if err != nil {
		t.Fatalf("readProcMem before: %v", err)
	}
	t.Logf("[Tray-Daemon] BEFORE open: %s", before)

	// Measure 5s completely idle daemon wakeups.
	w0, err := readTaskWakeups(dpid)
	if err != nil {
		t.Fatalf("readTaskWakeups w0: %v", err)
	}
	time.Sleep(5 * time.Second)
	w1, err := readTaskWakeups(dpid)
	if err != nil {
		t.Fatalf("readTaskWakeups w1: %v", err)
	}
	t.Logf("[Tray-Daemon] 5s idle (window closed, no running items): d_vol=%d d_nonvol=%d d_cputicks=%d",
		w1.Voluntary-w0.Voluntary, w1.NonVoluntary-w0.NonVoluntary, w1.CPUTicks-w0.CPUTicks)
	if dVol := w1.Voluntary - w0.Voluntary; dVol > 5 {
		t.Errorf("idle daemon voluntary context switches over 5s = %d, want <= 5", dVol)
	}

	// Open and close child GUI twice.
	for cycle := 1; cycle <= 2; cycle++ {
		if out, err := exec.Command(binPath, "--config-dir", cfgDir, "--show").CombinedOutput(); err != nil {
			t.Fatalf("cycle %d --show failed: %v\n%s", cycle, err, out)
		}
		var childPID int
		waitDeadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(waitDeadline) {
			kids, _ := findChildPIDs(dpid)
			if len(kids) > 0 {
				childPID = kids[0]
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		if childPID == 0 {
			t.Fatalf("cycle %d: child GUI PID not found", cycle)
		}
		time.Sleep(1200 * time.Millisecond)
		dOpen, err := readProcMem(dpid)
		if err != nil {
			t.Fatalf("readProcMem dOpen: %v", err)
		}
		cOpen, err := readProcMem(childPID)
		if err != nil {
			t.Fatalf("readProcMem cOpen: %v", err)
		}
		t.Logf("[Tray-Daemon #%d] Daemon WHILE open:   %s", cycle, dOpen)
		t.Logf("[Tray-Daemon #%d] GUI Child WHILE open:%s", cycle, cOpen)
		t.Logf("[Tray-Daemon #%d] Combined WHILE open: RSS=%.2f MB PSS=%.2f MB PrivDirty=%.2f MB",
			cycle,
			float64(dOpen.RssKiB+cOpen.RssKiB)/1024.0,
			float64(dOpen.PssKiB+cOpen.PssKiB)/1024.0,
			float64(dOpen.PrivDirtyKiB+cOpen.PrivDirtyKiB)/1024.0,
		)

		if out, err := exec.Command(binPath, "--config-dir", cfgDir, "--hide").CombinedOutput(); err != nil {
			t.Fatalf("cycle %d --hide failed: %v\n%s", cycle, err, out)
		}
		goneDeadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(goneDeadline) {
			kids, _ := findChildPIDs(dpid)
			if len(kids) == 0 {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		time.Sleep(500 * time.Millisecond)
		dAfter, err := readProcMem(dpid)
		if err != nil {
			t.Fatalf("readProcMem dAfter: %v", err)
		}
		t.Logf("[Tray-Daemon #%d] Daemon AFTER close:  %s", cycle, dAfter)
	}

	// Start a 10m background timer with window closed and verify zero polling wakeups.
	if out, err := exec.Command(binPath, "--config-dir", cfgDir, "--start-timer", "10m", "--label", "WakeCheck").CombinedOutput(); err != nil {
		t.Fatalf("--start-timer failed: %v\n%s", err, out)
	}
	time.Sleep(1500 * time.Millisecond)
	tw0, err := readTaskWakeups(dpid)
	if err != nil {
		t.Fatalf("readTaskWakeups tw0: %v", err)
	}
	time.Sleep(5 * time.Second)
	tw1, err := readTaskWakeups(dpid)
	if err != nil {
		t.Fatalf("readTaskWakeups tw1: %v", err)
	}
	t.Logf("[Tray-Daemon] 5s active 10m timer (window closed): d_vol=%d d_nonvol=%d d_cputicks=%d",
		tw1.Voluntary-tw0.Voluntary, tw1.NonVoluntary-tw0.NonVoluntary, tw1.CPUTicks-tw0.CPUTicks)
	if dVol := tw1.Voluntary - tw0.Voluntary; dVol > 5 {
		t.Errorf("background timer daemon voluntary context switches over 5s = %d, want <= 5", dVol)
	}
}

func TestGUIRedrawBehaviorHelper(t *testing.T) {
	if os.Getenv("MAICLOCK_REDRAW_HELPER") != "1" {
		return
	}
	dir := os.Getenv("MAICLOCK_REDRAW_DIR")
	ctrlFile := os.Getenv("MAICLOCK_REDRAW_TABFILE")
	tabCh := make(chan TabID, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Watch control file for requested tab switches from parent test.
	if ctrlFile != "" {
		go func() {
			var last string
			for {
				select {
				case <-ctx.Done():
					return
				case <-time.After(50 * time.Millisecond):
					if b, err := os.ReadFile(ctrlFile); err == nil {
						s := strings.TrimSpace(string(b))
						if s != "" && s != last {
							last = s
							if n, err := strconv.Atoi(s); err == nil {
								tabCh <- TabID(n)
							}
						}
					}
				}
			}
		}()
	}

	startAt := time.Now()
	if err := Run(ctx, ClientConfig{
		ConfigDir:  dir,
		Version:    "redraw-check",
		OpenWindow: true,
		SetTabCh:   tabCh,
		OnFrame: func(tab TabID, next, frameDur time.Duration) {
			fmt.Printf("REDRAW_FRAME %d %s %v %v\n", time.Since(startAt).Milliseconds(), tab.String(), next, frameDur.Round(time.Microsecond))
		},
	}); err != nil {
		t.Fatalf("ui.Run error: %v", err)
	}
}

func TestGUIRedrawBehaviorLive(t *testing.T) {
	if os.Getenv("MAICLOCK_BENCH_GUI") != "1" {
		t.Skip("set MAICLOCK_BENCH_GUI=1 to run live compositor redraw verification")
	}

	t.Logf("Display env: XDG_SESSION_TYPE=%q WAYLAND_DISPLAY=%q DISPLAY=%q",
		os.Getenv("XDG_SESSION_TYPE"), os.Getenv("WAYLAND_DISPLAY"), os.Getenv("DISPLAY"))

	dir := t.TempDir()
	tabFile := filepath.Join(dir, "tab.txt")
	var mu sync.Mutex
	st := model.DefaultState()
	rev := uint64(1)

	srv, err := ipc.NewServer(ipc.ServerConfig{
		Dir: dir,
		Handler: func(cmd string, _ json.RawMessage) (any, error) {
			mu.Lock()
			defer mu.Unlock()
			if cmd == ipc.CmdGetState {
				return ipc.StateSnapshot{
					State:      st,
					Revision:   rev,
					ServerNow:  time.Now().UTC(),
					WindowOpen: true,
				}, nil
			}
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	selfExe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	var outMu sync.Mutex
	var outBuf strings.Builder
	type frameRec struct {
		At       time.Time
		Tab      string
		Interval string
		Dur      string
	}
	var frames []frameRec

	cmd := exec.Command(selfExe, "-test.v", "-test.run=^TestGUIRedrawBehaviorHelper$")
	cmd.Env = append(os.Environ(),
		"MAICLOCK_REDRAW_HELPER=1",
		"MAICLOCK_REDRAW_DIR="+dir,
		"MAICLOCK_REDRAW_TABFILE="+tabFile,
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	cmd.Stderr = &outBuf
	if err := cmd.Start(); err != nil {
		t.Fatalf("start redraw helper: %v", err)
	}

	scanDone := make(chan struct{})
	go func() {
		defer close(scanDone)
		buf := make([]byte, 4096)
		var rem string
		for {
			n, err := stdout.Read(buf)
			if n > 0 {
				rem += string(buf[:n])
				for {
					idx := strings.IndexByte(rem, '\n')
					if idx < 0 {
						break
					}
					line := strings.TrimSpace(rem[:idx])
					rem = rem[idx+1:]
					if strings.HasPrefix(line, "REDRAW_FRAME ") {
						parts := strings.Fields(line)
						if len(parts) >= 5 {
							outMu.Lock()
							frames = append(frames, frameRec{
								At:       time.Now(),
								Tab:      parts[2],
								Interval: parts[3],
								Dur:      parts[4],
							})
							outMu.Unlock()
						}
					}
				}
			}
			if err != nil {
				return
			}
		}
	}()

	// Wait for first frame.
	waitFrames := time.Now().Add(5 * time.Second)
	for {
		outMu.Lock()
		n := len(frames)
		outMu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(waitFrames) {
			_ = cmd.Process.Kill()
			t.Fatal("timeout waiting for initial live frame")
		}
		time.Sleep(25 * time.Millisecond)
	}

	windowCollect := func(d time.Duration) []frameRec {
		start := time.Now()
		time.Sleep(d)
		outMu.Lock()
		defer outMu.Unlock()
		var got []frameRec
		for _, f := range frames {
			if !f.At.Before(start) {
				got = append(got, f)
			}
		}
		return got
	}

	// Phase 1: Idle TabTimer after compositor settle -> expect nextInterval=0s and minimal/zero idle frames.
	time.Sleep(1100 * time.Millisecond)
	idle := windowCollect(2500 * time.Millisecond)
	t.Logf("Phase Idle TabTimer (2.5s): count=%d samples=%v", len(idle), idle)
	for _, f := range idle {
		if f.Interval != "0s" {
			t.Errorf("idle TabTimer scheduled unexpected interval %s", f.Interval)
		}
	}

	// Phase 2: Running timer on TabTimer -> Shell schedules 1s.
	mu.Lock()
	tm, _ := model.NewTimer("RedrawTimer", 5*time.Minute)
	tm.State = model.StateRunning
	tm.EndAt = time.Now().Add(5 * time.Minute)
	st.Timers = []model.Timer{tm}
	rev++
	r1 := rev
	mu.Unlock()
	srv.Broadcast(ipc.NotificationEvent{Kind: ipc.EventStateChanged, Revision: r1})
	time.Sleep(300 * time.Millisecond)
	runTimer := windowCollect(3200 * time.Millisecond)
	t.Logf("Phase Running Timer on TabTimer (3.2s): count=%d samples=%v", len(runTimer), runTimer)
	for _, f := range runTimer {
		if f.Tab == "Timer" && f.Interval != "1s" {
			t.Errorf("running timer scheduled interval %s, want 1s", f.Interval)
		}
	}

	// Phase 3: Switch to TabAlarms with running timer -> Shell schedules 0s (no periodic redraws after pre-armed 1s).
	_ = os.WriteFile(tabFile, []byte(strconv.Itoa(int(TabAlarms))), 0o600)
	time.Sleep(1200 * time.Millisecond)
	alarms := windowCollect(2500 * time.Millisecond)
	t.Logf("Phase TabAlarms with running timer (2.5s after settle): count=%d samples=%v", len(alarms), alarms)
	for _, f := range alarms {
		if f.Interval != "0s" {
			t.Errorf("TabAlarms scheduled unexpected interval %s", f.Interval)
		}
	}
	if len(alarms) > 1 {
		t.Errorf("TabAlarms rendered %d idle frames over 2.5s, want <= 1", len(alarms))
	}

	// Phase 4: Running stopwatch on TabStopwatch -> Shell schedules 100ms.
	mu.Lock()
	sw, _ := model.NewStopwatch("RedrawSW")
	sw.State = model.StateRunning
	sw.StartedAt = time.Now()
	st.Timers = nil
	st.Stopwatches = []model.Stopwatch{sw}
	rev++
	r2 := rev
	mu.Unlock()
	srv.Broadcast(ipc.NotificationEvent{Kind: ipc.EventStateChanged, Revision: r2})
	_ = os.WriteFile(tabFile, []byte(strconv.Itoa(int(TabStopwatch))), 0o600)
	time.Sleep(300 * time.Millisecond)
	runSW := windowCollect(2000 * time.Millisecond)
	t.Logf("Phase Running Stopwatch on TabStopwatch (2.0s): count=%d samples=%v", len(runSW), runSW)
	for _, f := range runSW {
		if f.Tab == "Stopwatch" && f.Interval != "100ms" {
			t.Errorf("running stopwatch scheduled interval %s, want 100ms", f.Interval)
		}
	}

	// Phase 5: Switch to TabWorld with running stopwatch -> Shell schedules 0s.
	_ = os.WriteFile(tabFile, []byte(strconv.Itoa(int(TabWorld))), 0o600)
	time.Sleep(1200 * time.Millisecond)
	world := windowCollect(2500 * time.Millisecond)
	t.Logf("Phase TabWorld with running stopwatch (2.5s after settle): count=%d samples=%v", len(world), world)
	for _, f := range world {
		if f.Interval != "0s" {
			t.Errorf("TabWorld scheduled unexpected interval %s", f.Interval)
		}
	}
	if len(world) > 1 {
		t.Errorf("TabWorld rendered %d idle frames over 2.5s, want <= 1", len(world))
	}

	closeStart := time.Now()
	srv.Broadcast(ipc.NotificationEvent{Kind: ipc.EventWindowClose, Revision: rev + 1})
	if err := cmd.Wait(); err != nil {
		t.Fatalf("redraw helper exited with error: %v\n%s", err, outBuf.String())
	}
	<-scanDone
	t.Logf("Redraw helper clean exit duration: %v", time.Since(closeStart).Round(time.Millisecond))
}
