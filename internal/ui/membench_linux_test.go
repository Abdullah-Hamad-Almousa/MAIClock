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
	daemonCmd := exec.Command(binPath, "--daemon", "--no-tray", "--config-dir", cfgDir)
	if err := daemonCmd.Start(); err != nil {
		t.Fatalf("start daemon: %v", err)
	}
	defer func() {
		_ = exec.Command(binPath, "--config-dir", cfgDir, "--quit").Run()
		_ = daemonCmd.Wait()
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
