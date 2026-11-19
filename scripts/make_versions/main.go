// Command make_versions builds distributable MAIClock test bundles into
// ~/Desktop/versions (or -out) for Linux, Windows 11, and macOS.
package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

type options struct {
	version            string
	outDir             string
	winArches          string
	winConsole         bool
	darwinHeadlessStub bool
}

type archiveEntry struct {
	srcPath     string
	archivePath string
	mode        int64
}

type artifact struct {
	relPath string
	note    string
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "make_versions: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	defaultOut, err := defaultVersionsDir()
	if err != nil {
		return err
	}

	var opts options
	flags := flag.NewFlagSet("make_versions", flag.ContinueOnError)
	flags.StringVar(&opts.version, "version", "0.1.0", "release version embedded into binaries and archive names")
	flags.StringVar(&opts.outDir, "out", defaultOut, "output directory for packaged builds")
	flags.StringVar(&opts.winArches, "windows-arches", "amd64,arm64", "comma-separated Windows architectures to build")
	flags.BoolVar(&opts.winConsole, "windows-console", false, "keep console subsystem on Windows instead of -H windowsgui")
	flags.BoolVar(&opts.darwinHeadlessStub, "darwin-headless-stub", false, "on non-macOS hosts, also emit CGO_ENABLED=0 darwin headless CLI stub archives")
	if err := flags.Parse(args); err != nil {
		return err
	}

	opts.version = strings.TrimSpace(opts.version)
	if opts.version == "" {
		return errors.New("-version must not be empty")
	}

	repoRoot, err := findRepoRoot()
	if err != nil {
		return err
	}
	goBin := findGoBinary()

	if err := os.MkdirAll(opts.outDir, 0o755); err != nil {
		return fmt.Errorf("create output dir %s: %w", opts.outDir, err)
	}

	var produced []artifact
	var tarInspection string

	if runtime.GOOS == "linux" {
		art, entries, err := buildLinuxBundle(repoRoot, goBin, opts)
		if err != nil {
			return fmt.Errorf("linux bundle: %w", err)
		}
		produced = append(produced, art)
		tarInspection = entries
	} else {
		fmt.Printf("[SKIP] Linux GUI bundle: requires building on Linux with CGO_ENABLED=1 (host is %s)\n", runtime.GOOS)
	}

	for _, arch := range splitCSV(opts.winArches) {
		art, err := buildWindowsBundle(repoRoot, goBin, opts, arch)
		if err != nil {
			return fmt.Errorf("windows/%s bundle: %w", arch, err)
		}
		produced = append(produced, art)
	}

	macArts, err := buildMacOSBundles(repoRoot, goBin, opts)
	if err != nil {
		return fmt.Errorf("macos bundle: %w", err)
	}
	produced = append(produced, macArts...)

	sumPath, err := writeChecksums(opts.outDir, produced)
	if err != nil {
		return fmt.Errorf("write checksums: %w", err)
	}

	fmt.Printf("\nOutput directory: %s\n", opts.outDir)
	for _, item := range produced {
		fmt.Printf("  - %-48s (%s)\n", item.relPath, item.note)
	}
	fmt.Printf("  - %s\n", filepath.Base(sumPath))

	if tarInspection != "" {
		fmt.Printf("\nLinux tar.gz layout:\n%s", tarInspection)
	}
	return nil
}

func defaultVersionsDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, "Desktop", "versions"), nil
}

func findRepoRoot() (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	dir := wd
	for {
		goMod := filepath.Join(dir, "go.mod")
		if data, err := os.ReadFile(goMod); err == nil && strings.Contains(string(data), "module maiclock") {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("could not locate maiclock go.mod from %s", wd)
		}
		dir = parent
	}
}

func findGoBinary() string {
	if goroot := runtime.GOROOT(); goroot != "" {
		candidate := filepath.Join(goroot, "bin", "go")
		if runtime.GOOS == "windows" {
			candidate += ".exe"
		}
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return "go"
}

func buildLinuxBundle(repoRoot, goBin string, opts options) (artifact, string, error) {
	arch := runtime.GOARCH
	env := os.Environ()
	sysrootScript := filepath.Join(repoRoot, "scripts", "ensure-gio-sysroot.sh")
	if _, err := os.Stat(sysrootScript); err == nil {
		cmd := exec.Command("bash", sysrootScript)
		cmd.Dir = repoRoot
		if out, err := cmd.CombinedOutput(); err != nil {
			return artifact{}, "", fmt.Errorf("ensure-gio-sysroot.sh failed: %w\n%s", err, string(out))
		}
		sysrootBin := filepath.Join(repoRoot, ".cache", "gio-sysroot", "bin")
		if info, err := os.Stat(sysrootBin); err == nil && info.IsDir() {
			env = withPrependedPath(env, sysrootBin)
		}
	}

	tmpDir, err := os.MkdirTemp("", "maiclock-linux-pkg-*")
	if err != nil {
		return artifact{}, "", err
	}
	defer os.RemoveAll(tmpDir)

	binOut := filepath.Join(tmpDir, "maiclock")
	ldflags := fmt.Sprintf("-s -w -X maiclock/internal/app.version=%s", opts.version)
	buildEnv := setEnv(env, map[string]string{
		"CGO_ENABLED": "1",
		"GOOS":        "linux",
		"GOARCH":      arch,
	})
	if err := runGoBuild(repoRoot, goBin, buildEnv, ldflags, binOut); err != nil {
		return artifact{}, "", err
	}

	rootName := fmt.Sprintf("maiclock-%s-linux-%s", opts.version, arch)
	entries := []archiveEntry{
		{srcPath: binOut, archivePath: filepath.Join(rootName, "bin", "maiclock"), mode: 0o755},
		{srcPath: filepath.Join(repoRoot, "packaging", "linux", "install.sh"), archivePath: filepath.Join(rootName, "packaging", "linux", "install.sh"), mode: 0o755},
		{srcPath: filepath.Join(repoRoot, "packaging", "linux", "maiclock.desktop"), archivePath: filepath.Join(rootName, "packaging", "linux", "maiclock.desktop"), mode: 0o644},
		{srcPath: filepath.Join(repoRoot, "packaging", "linux", "maiclock.svg"), archivePath: filepath.Join(rootName, "packaging", "linux", "maiclock.svg"), mode: 0o644},
		{srcPath: filepath.Join(repoRoot, "packaging", "linux", "README.md"), archivePath: filepath.Join(rootName, "packaging", "linux", "README.md"), mode: 0o644},
		{srcPath: filepath.Join(repoRoot, "assets", "icons", "tray.png"), archivePath: filepath.Join(rootName, "assets", "icons", "tray.png"), mode: 0o644},
		{srcPath: filepath.Join(repoRoot, "README.md"), archivePath: filepath.Join(rootName, "README.md"), mode: 0o644},
	}

	relOut := filepath.Join("linux", rootName+".tar.gz")
	outPath := filepath.Join(opts.outDir, relOut)
	if err := writeTarGz(outPath, entries); err != nil {
		return artifact{}, "", err
	}

	var b strings.Builder
	for _, e := range entries {
		info, err := os.Stat(e.srcPath)
		if err != nil {
			return artifact{}, "", err
		}
		fmt.Fprintf(&b, "  %04o  %9d  %s\n", e.mode, info.Size(), filepath.ToSlash(e.archivePath))
	}

	return artifact{
		relPath: relOut,
		note:    fmt.Sprintf("Linux %s CGO_ENABLED=1 GUI + install.sh bundle", arch),
	}, b.String(), nil
}

func buildWindowsBundle(repoRoot, goBin string, opts options, arch string) (artifact, error) {
	tmpDir, err := os.MkdirTemp("", "maiclock-win-pkg-*")
	if err != nil {
		return artifact{}, err
	}
	defer os.RemoveAll(tmpDir)

	embeddedSyso, cleanupSyso, err := maybeBuildWindowsSyso(repoRoot, arch)
	if err != nil {
		return artifact{}, err
	}
	if cleanupSyso != nil {
		defer cleanupSyso()
	}

	exeOut := filepath.Join(tmpDir, "maiclock.exe")
	ldflags := fmt.Sprintf("-s -w -X maiclock/internal/app.version=%s", opts.version)
	if !opts.winConsole {
		ldflags = "-H windowsgui " + ldflags
	}
	buildEnv := setEnv(os.Environ(), map[string]string{
		"CGO_ENABLED": "0",
		"GOOS":        "windows",
		"GOARCH":      arch,
	})
	if err := runGoBuild(repoRoot, goBin, buildEnv, ldflags, exeOut); err != nil {
		return artifact{}, err
	}

	rootName := fmt.Sprintf("maiclock-%s-windows-%s", opts.version, arch)
	entries := []archiveEntry{
		{srcPath: exeOut, archivePath: filepath.Join(rootName, "maiclock.exe"), mode: 0o755},
		{srcPath: filepath.Join(repoRoot, "packaging", "windows", "README.md"), archivePath: filepath.Join(rootName, "WINDOWS_README.md"), mode: 0o644},
		{srcPath: filepath.Join(repoRoot, "README.md"), archivePath: filepath.Join(rootName, "README.md"), mode: 0o644},
	}

	relOut := filepath.Join("windows", rootName+".zip")
	outPath := filepath.Join(opts.outDir, relOut)
	if err := writeZip(outPath, entries); err != nil {
		return artifact{}, err
	}

	subsystem := "-H windowsgui (no console popup)"
	if opts.winConsole {
		subsystem = "console subsystem"
	}
	rsrcNote := "without Win32 .syso icon/manifest (run on Windows with rsrc/windres for .syso)"
	if embeddedSyso {
		rsrcNote = "with embedded Win32 .syso icon/manifest"
	}

	return artifact{
		relPath: relOut,
		note:    fmt.Sprintf("Win11 %s CGO_ENABLED=0 GUI, %s, %s [runtime-untested]", arch, subsystem, rsrcNote),
	}, nil
}

func maybeBuildWindowsSyso(repoRoot, arch string) (bool, func(), error) {
	sysoPath := filepath.Join(repoRoot, "cmd", "app", fmt.Sprintf("rsrc_windows_%s.syso", arch))
	if _, err := os.Stat(sysoPath); err == nil {
		return true, nil, nil
	}

	winDir := filepath.Join(repoRoot, "packaging", "windows")
	if rsrcBin, err := exec.LookPath("rsrc"); err == nil {
		cmd := exec.Command(
			rsrcBin,
			"-manifest", filepath.Join(winDir, "maiclock.manifest"),
			"-ico", filepath.Join(winDir, "maiclock.ico"),
			"-arch", arch,
			"-o", sysoPath,
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			return false, nil, fmt.Errorf("rsrc failed: %w\n%s", err, string(out))
		}
		return true, func() { _ = os.Remove(sysoPath) }, nil
	}

	if arch == "amd64" {
		for _, candidate := range []string{"windres", "x86_64-w64-mingw32-windres"} {
			if windresBin, err := exec.LookPath(candidate); err == nil {
				cmd := exec.Command(windresBin, "-i", "maiclock.rc", "-o", sysoPath, "-O", "coff")
				cmd.Dir = winDir
				if out, err := cmd.CombinedOutput(); err != nil {
					return false, nil, fmt.Errorf("%s failed: %w\n%s", candidate, err, string(out))
				}
				return true, func() { _ = os.Remove(sysoPath) }, nil
			}
		}
	}

	return false, nil, nil
}

func buildMacOSBundles(repoRoot, goBin string, opts options) ([]artifact, error) {
	if runtime.GOOS == "darwin" {
		macDir := filepath.Join(opts.outDir, "macos")
		if err := os.MkdirAll(macDir, 0o755); err != nil {
			return nil, err
		}
		script := filepath.Join(repoRoot, "packaging", "macos", "build-app.sh")
		cmd := exec.Command("bash", script)
		cmd.Dir = repoRoot
		cmd.Env = setEnv(os.Environ(), map[string]string{
			"VERSION": opts.version,
			"OUT_DIR": macDir,
			"GO":      goBin,
		})
		if out, err := cmd.CombinedOutput(); err != nil {
			return nil, fmt.Errorf("build-app.sh failed: %w\n%s", err, string(out))
		}

		appPath := filepath.Join(macDir, "MAIClock.app")
		relOut := filepath.Join("macos", fmt.Sprintf("maiclock-%s-macos-%s.zip", opts.version, runtime.GOARCH))
		if err := zipDirectory(filepath.Join(opts.outDir, relOut), appPath, "MAIClock.app"); err != nil {
			return nil, err
		}
		return []artifact{{
			relPath: relOut,
			note:    fmt.Sprintf("macOS %s CGO_ENABLED=1 MAIClock.app bundle (ad-hoc signed)", runtime.GOARCH),
		}}, nil
	}

	macDir := filepath.Join(opts.outDir, "macos")
	if err := os.MkdirAll(macDir, 0o755); err != nil {
		return nil, err
	}

	noteRel := filepath.Join("macos", "MACOS_BUILD_REQUIRED.txt")
	noteBody := fmt.Sprintf(`MAIClock macOS build notice (generated on %s/%s)
================================================================

A working macOS desktop GUI/tray MAIClock.app CANNOT be compiled on %s
because both gioui.org/app and fyne.io/systray require CGO_ENABLED=1 linked
against Apple macOS frameworks (AppKit, Cocoa, Metal, QuartzCore, Foundation).

Cross-compiling GOOS=darwin with CGO_ENABLED=0 produces headless CLI/IPC stubs
only (internal/ui/window_nocgo.go and internal/tray/backend_nocgo_darwin.go).

To create the real macOS bundle on a Mac (with Xcode Command Line Tools):
  go run ./scripts/make_versions -version %s
  # or directly:
  VERSION=%s ./packaging/macos/build-app.sh

Packaging files ready in the repository:
  - packaging/macos/Info.plist (CFBundleIdentifier: io.maiclock.app, LSUIElement: true)
  - packaging/macos/maiclock.png
  - packaging/macos/build-app.sh
  - packaging/macos/README.md
`, runtime.GOOS, runtime.GOARCH, runtime.GOOS, opts.version, opts.version)

	if err := os.WriteFile(filepath.Join(opts.outDir, noteRel), []byte(noteBody), 0o644); err != nil {
		return nil, err
	}

	results := []artifact{{
		relPath: noteRel,
		note:    fmt.Sprintf("macOS GUI requires native macOS host + CGO_ENABLED=1 (not buildable on %s)", runtime.GOOS),
	}}

	if opts.darwinHeadlessStub {
		for _, arch := range []string{"arm64", "amd64"} {
			tmpDir, err := os.MkdirTemp("", "maiclock-darwin-stub-*")
			if err != nil {
				return nil, err
			}
			binOut := filepath.Join(tmpDir, "maiclock")
			ldflags := fmt.Sprintf("-s -w -X maiclock/internal/app.version=%s", opts.version)
			buildEnv := setEnv(os.Environ(), map[string]string{
				"CGO_ENABLED": "0",
				"GOOS":        "darwin",
				"GOARCH":      arch,
			})
			err = runGoBuild(repoRoot, goBin, buildEnv, ldflags, binOut)
			if err != nil {
				_ = os.RemoveAll(tmpDir)
				return nil, err
			}
			rootName := fmt.Sprintf("maiclock-%s-darwin-%s-headless-stub", opts.version, arch)
			relOut := filepath.Join("macos", rootName+".tar.gz")
			entries := []archiveEntry{
				{srcPath: binOut, archivePath: filepath.Join(rootName, "maiclock"), mode: 0o755},
				{srcPath: filepath.Join(repoRoot, "packaging", "macos", "README.md"), archivePath: filepath.Join(rootName, "MACOS_README.md"), mode: 0o644},
			}
			err = writeTarGz(filepath.Join(opts.outDir, relOut), entries)
			_ = os.RemoveAll(tmpDir)
			if err != nil {
				return nil, err
			}
			results = append(results, artifact{
				relPath: relOut,
				note:    fmt.Sprintf("darwin/%s CGO_ENABLED=0 HEADLESS STUB ONLY (no GUI/tray)", arch),
			})
		}
	}

	return results, nil
}

func runGoBuild(repoRoot, goBin string, env []string, ldflags, outPath string) error {
	cmd := exec.Command(goBin, "build", "-trimpath", "-ldflags", ldflags, "-o", outPath, "./cmd/app")
	cmd.Dir = repoRoot
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("go build failed: %w\n%s", err, string(out))
	}
	return nil
}

func writeTarGz(outPath string, entries []archiveEntry) error {
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()

	gw := gzip.NewWriter(f)
	defer gw.Close()
	tw := tar.NewWriter(gw)
	defer tw.Close()

	seenDirs := map[string]bool{}
	fixedTime := time.Now().UTC().Truncate(time.Second)

	for _, e := range entries {
		arcPath := filepath.ToSlash(e.archivePath)
		if err := ensureTarDirs(tw, pathDirList(arcPath), seenDirs, fixedTime); err != nil {
			return err
		}
		if err := addFileToTar(tw, e.srcPath, arcPath, e.mode, fixedTime); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if err := gw.Close(); err != nil {
		return err
	}
	return f.Close()
}

func pathDirList(arcPath string) []string {
	parts := strings.Split(arcPath, "/")
	var dirs []string
	for i := 1; i < len(parts); i++ {
		dirs = append(dirs, strings.Join(parts[:i], "/"))
	}
	return dirs
}

func ensureTarDirs(tw *tar.Writer, dirs []string, seen map[string]bool, modTime time.Time) error {
	for _, d := range dirs {
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		hdr := &tar.Header{
			Name:     d + "/",
			Mode:     0o755,
			Typeflag: tar.TypeDir,
			ModTime:  modTime,
			Format:   tar.FormatPAX,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
	}
	return nil
}

func addFileToTar(tw *tar.Writer, srcPath, arcPath string, mode int64, modTime time.Time) error {
	info, err := os.Stat(srcPath)
	if err != nil {
		return err
	}
	hdr := &tar.Header{
		Name:     arcPath,
		Mode:     mode,
		Size:     info.Size(),
		Typeflag: tar.TypeReg,
		ModTime:  modTime,
		Format:   tar.FormatPAX,
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()
	_, err = io.Copy(tw, src)
	return err
}

func writeZip(outPath string, entries []archiveEntry) error {
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()

	zw := zip.NewWriter(f)
	defer zw.Close()

	modTime := time.Now().UTC().Truncate(time.Second)
	for _, e := range entries {
		info, err := os.Stat(e.srcPath)
		if err != nil {
			return err
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(e.archivePath)
		hdr.Method = zip.Deflate
		hdr.Modified = modTime
		hdr.SetMode(fs.FileMode(e.mode))

		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		src, err := os.Open(e.srcPath)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(w, src)
		closeErr := src.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return f.Close()
}

func zipDirectory(outPath, srcDir, rootPrefix string) error {
	var entries []archiveEntry
	err := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		mode := int64(0o644)
		if info.Mode()&0o111 != 0 {
			mode = 0o755
		}
		entries = append(entries, archiveEntry{
			srcPath:     path,
			archivePath: filepath.Join(rootPrefix, rel),
			mode:        mode,
		})
		return nil
	})
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].archivePath < entries[j].archivePath
	})
	return writeZip(outPath, entries)
}

func writeChecksums(outDir string, items []artifact) (string, error) {
	var lines []string
	for _, item := range items {
		fullPath := filepath.Join(outDir, item.relPath)
		sum, err := sha256File(fullPath)
		if err != nil {
			return "", err
		}
		lines = append(lines, fmt.Sprintf("%s  %s", sum, filepath.ToSlash(item.relPath)))
	}
	sumPath := filepath.Join(outDir, "SHA256SUMS.txt")
	content := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(sumPath, []byte(content), 0o644); err != nil {
		return "", err
	}
	return sumPath, nil
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func setEnv(base []string, overrides map[string]string) []string {
	out := make([]string, 0, len(base)+len(overrides))
	for _, kv := range base {
		k, _, ok := strings.Cut(kv, "=")
		if ok {
			if _, replaced := overrides[k]; replaced {
				continue
			}
		}
		out = append(out, kv)
	}
	for k, v := range overrides {
		out = append(out, k+"="+v)
	}
	return out
}

func withPrependedPath(env []string, dir string) []string {
	for i, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			out := make([]string, len(env))
			copy(out, env)
			out[i] = "PATH=" + dir + string(os.PathListSeparator) + strings.TrimPrefix(kv, "PATH=")
			return out
		}
	}
	return append(env, "PATH="+dir)
}

func splitCSV(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}
