// Command make_versions builds distributable MAIClock release packages into
// ~/Desktop/versions (or -out) for Linux (tarball, deb, rpm, arch, AppImage,
// Flatpak across amd64/arm64/riscv64), Windows (portable zip and separate
// amd64/arm64 NSIS installers), and macOS.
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
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

type options struct {
	version            string
	outDir             string
	linuxArches        string
	linuxFormats       string
	winArches          string
	winFormats         string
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
	size    int64
	note    string
}

var semverFourPartRe = regexp.MustCompile(`^v?(\d+)(?:\.(\d+))?(?:\.(\d+))?(?:\.(\d+))?`)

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
	flags.StringVar(&opts.version, "version", "0.1.0", "release version embedded into binaries and package names")
	flags.StringVar(&opts.outDir, "out", defaultOut, "output directory for packaged builds")
	flags.StringVar(&opts.linuxArches, "linux-arches", "amd64,arm64,riscv64", "comma-separated Linux architectures to build (amd64,arm64,riscv64)")
	flags.StringVar(&opts.linuxFormats, "linux-formats", "tarball,deb,rpm,arch,appimage,flatpak", "comma-separated Linux formats (tarball,deb,rpm,arch,appimage,flatpak)")
	flags.StringVar(&opts.winArches, "windows-arches", "amd64,arm64", "comma-separated Windows architectures to build (amd64,arm64)")
	flags.StringVar(&opts.winFormats, "windows-formats", "zip,installer", "comma-separated Windows formats (zip,installer)")
	flags.BoolVar(&opts.winConsole, "windows-console", false, "keep console subsystem on Windows instead of -H windowsgui")
	flags.BoolVar(&opts.darwinHeadlessStub, "darwin-headless-stub", false, "on non-macOS hosts, also emit CGO_ENABLED=0 darwin headless CLI stub archives")
	if err := flags.Parse(args); err != nil {
		return err
	}

	opts.version = strings.TrimSpace(opts.version)
	if opts.version == "" {
		return errors.New("-version must not be empty")
	}
	if strings.ContainsAny(opts.version, `/\`) {
		return errors.New("-version must not contain path separators")
	}

	linuxArches := splitCSV(opts.linuxArches)
	for _, a := range linuxArches {
		if a != "amd64" && a != "arm64" && a != "riscv64" {
			return fmt.Errorf("unsupported Linux arch %q (expected amd64, arm64, or riscv64)", a)
		}
	}
	linuxFormats := splitCSV(opts.linuxFormats)
	linuxFmtSet := map[string]bool{}
	for _, f := range linuxFormats {
		switch f {
		case "tarball", "deb", "rpm", "arch", "appimage", "flatpak":
			linuxFmtSet[f] = true
		default:
			return fmt.Errorf("unsupported Linux format %q", f)
		}
	}

	winArches := splitCSV(opts.winArches)
	for _, a := range winArches {
		if a != "amd64" && a != "arm64" {
			return fmt.Errorf("unsupported Windows arch %q (expected amd64 or arm64)", a)
		}
	}
	winFormats := splitCSV(opts.winFormats)
	winFmtSet := map[string]bool{}
	for _, f := range winFormats {
		switch f {
		case "zip", "installer":
			winFmtSet[f] = true
		default:
			return fmt.Errorf("unsupported Windows format %q", f)
		}
	}

	repoRoot, err := findRepoRoot()
	if err != nil {
		return err
	}
	goBin := findGoBinary()

	if err := os.MkdirAll(opts.outDir, 0o755); err != nil {
		return fmt.Errorf("create output dir %s: %w", opts.outDir, err)
	}

	if err := ensurePackagingTools(repoRoot, goBin, linuxFmtSet, winFmtSet, len(linuxArches) > 0, len(winArches) > 0); err != nil {
		return err
	}

	var produced []artifact
	var tarInspection string

	if len(linuxArches) > 0 && len(linuxFormats) > 0 {
		if runtime.GOOS == "linux" {
			linuxArts, inspection, err := buildLinuxArtifacts(repoRoot, goBin, opts, linuxArches, linuxFmtSet)
			if err != nil {
				return fmt.Errorf("linux packages: %w", err)
			}
			produced = append(produced, linuxArts...)
			tarInspection = inspection
		} else {
			fmt.Printf("[SKIP] Linux GUI packages: require building on Linux with CGO_ENABLED=1 (host is %s)\n", runtime.GOOS)
		}
	}

	if len(winArches) > 0 && len(winFormats) > 0 {
		winArts, err := buildWindowsArtifacts(repoRoot, goBin, opts, winArches, winFmtSet)
		if err != nil {
			return fmt.Errorf("windows packages: %w", err)
		}
		produced = append(produced, winArts...)
	}

	macArts, err := buildMacOSBundles(repoRoot, goBin, opts)
	if err != nil {
		return fmt.Errorf("macos bundle: %w", err)
	}
	produced = append(produced, macArts...)

	for i := range produced {
		info, err := os.Stat(filepath.Join(opts.outDir, produced[i].relPath))
		if err != nil {
			return fmt.Errorf("stat artifact %s: %w", produced[i].relPath, err)
		}
		produced[i].size = info.Size()
	}

	sumPath, err := writeChecksums(opts.outDir, produced)
	if err != nil {
		return fmt.Errorf("write checksums: %w", err)
	}

	fmt.Printf("\nOutput directory: %s\n", opts.outDir)
	for _, item := range produced {
		fmt.Printf("  - %-54s %10s  (%s)\n", item.relPath, formatBytes(item.size), item.note)
	}
	fmt.Printf("  - %s\n", filepath.Base(sumPath))

	if tarInspection != "" {
		fmt.Printf("\nLinux tar.gz layout (%s):\n%s", runtime.GOARCH, tarInspection)
	}
	return nil
}

func ensurePackagingTools(repoRoot, goBin string, linuxFmts, winFmts map[string]bool, hasLinux, hasWin bool) error {
	script := filepath.Join(repoRoot, "scripts", "ensure-packaging-tools.sh")
	if _, err := os.Stat(script); err != nil {
		return nil
	}

	var toolFlags []string
	if hasLinux && runtime.GOOS == "linux" {
		if linuxFmts["deb"] || linuxFmts["rpm"] || linuxFmts["arch"] {
			toolFlags = append(toolFlags, "--nfpm")
		}
		if linuxFmts["appimage"] {
			toolFlags = append(toolFlags, "--appimage")
		}
	}
	if hasWin {
		toolFlags = append(toolFlags, "--winres")
		if winFmts["installer"] {
			toolFlags = append(toolFlags, "--nsis")
		}
	}
	if len(toolFlags) == 0 {
		return nil
	}

	cmd := exec.Command("bash", append([]string{script}, toolFlags...)...)
	cmd.Dir = repoRoot
	cmd.Env = setEnv(os.Environ(), map[string]string{"GO": goBin})
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ensure-packaging-tools.sh failed: %w", err)
	}
	return nil
}

func buildLinuxArtifacts(repoRoot, goBin string, opts options, arches []string, fmts map[string]bool) ([]artifact, string, error) {
	var produced []artifact
	var hostInspection string
	copiedPKGBUILD := false
	copiedFlatpakYML := false

	for _, arch := range arches {
		binPath, cleanupBin, err := compileLinuxGUI(repoRoot, goBin, opts.version, arch)
		if err != nil {
			return nil, "", fmt.Errorf("linux/%s build: %w", arch, err)
		}

		pkgArch := linuxPkgArch(arch)
		statusTag := "verified on host"
		if arch != runtime.GOARCH {
			statusTag = "cross-built, runtime-untested"
		}

		if fmts["tarball"] {
			art, insp, err := buildLinuxTarball(repoRoot, opts, arch, binPath, statusTag)
			if err != nil {
				cleanupBin()
				return nil, "", fmt.Errorf("linux/%s tarball: %w", arch, err)
			}
			produced = append(produced, art)
			if arch == runtime.GOARCH {
				hostInspection = insp
			}
		}

		if fmts["deb"] {
			relOut := filepath.Join("linux", "deb", fmt.Sprintf("maiclock_%s_%s.deb", opts.version, arch))
			if err := runNFPM(repoRoot, "deb", opts.version, arch, binPath, filepath.Join(opts.outDir, relOut)); err != nil {
				cleanupBin()
				return nil, "", fmt.Errorf("linux/%s deb: %w", arch, err)
			}
			produced = append(produced, artifact{
				relPath: relOut,
				note:    fmt.Sprintf("Debian/Ubuntu %s .deb (CGO_ENABLED=1 GUI, %s)", arch, statusTag),
			})
		}

		if fmts["rpm"] {
			relOut := filepath.Join("linux", "rpm", fmt.Sprintf("maiclock-%s-1.%s.rpm", opts.version, pkgArch))
			if err := runNFPM(repoRoot, "rpm", opts.version, arch, binPath, filepath.Join(opts.outDir, relOut)); err != nil {
				cleanupBin()
				return nil, "", fmt.Errorf("linux/%s rpm: %w", arch, err)
			}
			produced = append(produced, artifact{
				relPath: relOut,
				note:    fmt.Sprintf("Fedora/RHEL/openSUSE %s .rpm (CGO_ENABLED=1 GUI, %s)", pkgArch, statusTag),
			})
		}

		if fmts["arch"] {
			relOut := filepath.Join("linux", "arch", fmt.Sprintf("maiclock-%s-1-%s.pkg.tar.zst", opts.version, pkgArch))
			if err := runNFPM(repoRoot, "archlinux", opts.version, arch, binPath, filepath.Join(opts.outDir, relOut)); err != nil {
				cleanupBin()
				return nil, "", fmt.Errorf("linux/%s arch: %w", arch, err)
			}
			produced = append(produced, artifact{
				relPath: relOut,
				note:    fmt.Sprintf("Arch Linux %s .pkg.tar.zst (CGO_ENABLED=1 GUI, %s)", pkgArch, statusTag),
			})
			if !copiedPKGBUILD {
				pkgbuildRel := filepath.Join("linux", "arch", "PKGBUILD")
				if err := copyFileWithReplace(
					filepath.Join(repoRoot, "packaging", "linux", "arch", "PKGBUILD"),
					filepath.Join(opts.outDir, pkgbuildRel),
					0o644,
					"pkgver=0.1.0",
					"pkgver="+opts.version,
				); err != nil {
					cleanupBin()
					return nil, "", fmt.Errorf("copy PKGBUILD: %w", err)
				}
				produced = append(produced, artifact{
					relPath: pkgbuildRel,
					note:    "Arch Linux source PKGBUILD (x86_64, aarch64, riscv64)",
				})
				copiedPKGBUILD = true
			}
		}

		if fmts["appimage"] {
			relOut := filepath.Join("linux", "appimage", fmt.Sprintf("MAIClock-%s-%s.AppImage", opts.version, pkgArch))
			script := filepath.Join(repoRoot, "packaging", "linux", "appimage", "build-appimage.sh")
			if err := runHelperScript(repoRoot, script, "--bin", binPath, "--arch", pkgArch, "--version", opts.version, "--out", filepath.Join(opts.outDir, relOut)); err != nil {
				cleanupBin()
				return nil, "", fmt.Errorf("linux/%s appimage: %w", arch, err)
			}
			produced = append(produced, artifact{
				relPath: relOut,
				note:    fmt.Sprintf("AppImage %s (CGO_ENABLED=1 GUI, %s)", pkgArch, statusTag),
			})
		}

		if fmts["flatpak"] {
			relOut := filepath.Join("linux", "flatpak", fmt.Sprintf("io.maiclock.app-%s-%s.flatpak", opts.version, pkgArch))
			script := filepath.Join(repoRoot, "packaging", "linux", "flatpak", "build-flatpak.sh")
			if err := runHelperScript(repoRoot, script, "--bin", binPath, "--arch", pkgArch, "--version", opts.version, "--out", filepath.Join(opts.outDir, relOut)); err != nil {
				cleanupBin()
				return nil, "", fmt.Errorf("linux/%s flatpak: %w", arch, err)
			}
			note := fmt.Sprintf("Flatpak %s bundle (org.freedesktop.Platform//25.08, %s)", pkgArch, statusTag)
			if arch == "riscv64" {
				note = "Flatpak riscv64 bundle (cross-built; Flathub runtime availability depends on distro/repo)"
			}
			produced = append(produced, artifact{
				relPath: relOut,
				note:    note,
			})
			if !copiedFlatpakYML {
				ymlRel := filepath.Join("linux", "flatpak", "io.maiclock.app.yml")
				if err := copyFileWithReplace(
					filepath.Join(repoRoot, "packaging", "linux", "flatpak", "io.maiclock.app.yml"),
					filepath.Join(opts.outDir, ymlRel),
					0o644,
					"internal/app.version=0.1.0",
					"internal/app.version="+opts.version,
				); err != nil {
					cleanupBin()
					return nil, "", fmt.Errorf("copy Flatpak manifest: %w", err)
				}
				produced = append(produced, artifact{
					relPath: ymlRel,
					note:    "Flatpak declarative manifest (io.maiclock.app)",
				})
				copiedFlatpakYML = true
			}
		}

		cleanupBin()
	}

	return produced, hostInspection, nil
}

func compileLinuxGUI(repoRoot, goBin, version, arch string) (string, func(), error) {
	baseEnv := os.Environ()
	overrides := map[string]string{
		"CGO_ENABLED": "1",
		"GOOS":        "linux",
		"GOARCH":      arch,
	}

	if arch == runtime.GOARCH {
		sysrootScript := filepath.Join(repoRoot, "scripts", "ensure-gio-sysroot.sh")
		if _, err := os.Stat(sysrootScript); err == nil {
			cmd := exec.Command("bash", sysrootScript)
			cmd.Dir = repoRoot
			if out, err := cmd.CombinedOutput(); err != nil {
				return "", nil, fmt.Errorf("ensure-gio-sysroot.sh failed: %w\n%s", err, string(out))
			}
			sysrootBin := filepath.Join(repoRoot, ".cache", "gio-sysroot", "bin")
			if info, err := os.Stat(sysrootBin); err == nil && info.IsDir() {
				baseEnv = withPrependedPath(baseEnv, sysrootBin)
			}
		}
	} else {
		crossScript := filepath.Join(repoRoot, "scripts", "ensure-linux-cross.sh")
		cmd := exec.Command("bash", crossScript, arch)
		cmd.Dir = repoRoot
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return "", nil, fmt.Errorf("ensure-linux-cross.sh %s failed: %w", arch, err)
		}
		crossBin := filepath.Join(repoRoot, ".cache", "gio-sysroot-"+arch, "bin")
		baseEnv = withPrependedPath(baseEnv, crossBin)
		overrides["CC"] = filepath.Join(crossBin, "cc-wrap")
		overrides["CXX"] = filepath.Join(crossBin, "cxx-wrap")
	}

	tmpDir, err := os.MkdirTemp("", fmt.Sprintf("maiclock-linux-%s-*", arch))
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(tmpDir) }

	binOut := filepath.Join(tmpDir, "maiclock")
	ldflags := fmt.Sprintf("-s -w -X maiclock/internal/app.version=%s", version)
	if err := runGoBuild(repoRoot, goBin, setEnv(baseEnv, overrides), ldflags, binOut); err != nil {
		cleanup()
		return "", nil, err
	}
	return binOut, cleanup, nil
}

func buildLinuxTarball(repoRoot string, opts options, arch, binOut, statusTag string) (artifact, string, error) {
	rootName := fmt.Sprintf("maiclock-%s-linux-%s", opts.version, arch)
	entries := []archiveEntry{
		{srcPath: binOut, archivePath: filepath.Join(rootName, "bin", "maiclock"), mode: 0o755},
		{srcPath: filepath.Join(repoRoot, "packaging", "linux", "install.sh"), archivePath: filepath.Join(rootName, "packaging", "linux", "install.sh"), mode: 0o755},
		{srcPath: filepath.Join(repoRoot, "packaging", "linux", "maiclock.desktop"), archivePath: filepath.Join(rootName, "packaging", "linux", "maiclock.desktop"), mode: 0o644},
		{srcPath: filepath.Join(repoRoot, "packaging", "linux", "maiclock.svg"), archivePath: filepath.Join(rootName, "packaging", "linux", "maiclock.svg"), mode: 0o644},
		{srcPath: filepath.Join(repoRoot, "packaging", "linux", "io.maiclock.app.metainfo.xml"), archivePath: filepath.Join(rootName, "packaging", "linux", "io.maiclock.app.metainfo.xml"), mode: 0o644},
		{srcPath: filepath.Join(repoRoot, "packaging", "linux", "README.md"), archivePath: filepath.Join(rootName, "packaging", "linux", "README.md"), mode: 0o644},
		{srcPath: filepath.Join(repoRoot, "assets", "icons", "tray.png"), archivePath: filepath.Join(rootName, "assets", "icons", "tray.png"), mode: 0o644},
		{srcPath: filepath.Join(repoRoot, "README.md"), archivePath: filepath.Join(rootName, "README.md"), mode: 0o644},
	}

	relOut := filepath.Join("linux", "tarball", rootName+".tar.gz")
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
		note:    fmt.Sprintf("Linux %s CGO_ENABLED=1 GUI + install.sh tarball (%s)", arch, statusTag),
	}, b.String(), nil
}

func runNFPM(repoRoot, packager, version, arch, binPath, outPath string) error {
	nfpmBin := findToolBinary(repoRoot, "nfpm")
	if nfpmBin == "" {
		return errors.New("nfpm binary not found (run scripts/ensure-packaging-tools.sh --nfpm)")
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	tmpOut := outPath + ".tmp"
	_ = os.Remove(tmpOut)
	cmd := exec.Command(
		nfpmBin,
		"pkg",
		"--packager", packager,
		"--config", filepath.Join(repoRoot, "packaging", "linux", "nfpm.yaml"),
		"--target", tmpOut,
	)
	cmd.Dir = repoRoot
	cmd.Env = setEnv(os.Environ(), map[string]string{
		"VERSION":   version,
		"NFPM_ARCH": arch,
		"BIN_PATH":  binPath,
	})
	if out, err := cmd.CombinedOutput(); err != nil {
		_ = os.Remove(tmpOut)
		return fmt.Errorf("nfpm %s failed: %w\n%s", packager, err, string(out))
	}
	return os.Rename(tmpOut, outPath)
}

func runHelperScript(repoRoot, script string, args ...string) error {
	cmd := exec.Command("bash", append([]string{script}, args...)...)
	cmd.Dir = repoRoot
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s failed: %w\n%s", filepath.Base(script), err, string(out))
	}
	return nil
}

func linuxPkgArch(goArch string) string {
	switch goArch {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	default:
		return goArch
	}
}

func buildWindowsArtifacts(repoRoot, goBin string, opts options, arches []string, fmts map[string]bool) ([]artifact, error) {
	var produced []artifact
	for _, arch := range arches {
		tmpDir, err := os.MkdirTemp("", fmt.Sprintf("maiclock-win-%s-*", arch))
		if err != nil {
			return nil, err
		}

		embeddedSyso, cleanupSyso, err := maybeBuildWindowsSyso(repoRoot, arch, opts.version)
		if err != nil {
			_ = os.RemoveAll(tmpDir)
			return nil, err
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
		buildErr := runGoBuild(repoRoot, goBin, buildEnv, ldflags, exeOut)
		if cleanupSyso != nil {
			cleanupSyso()
		}
		if buildErr != nil {
			_ = os.RemoveAll(tmpDir)
			return nil, buildErr
		}

		subsystem := "-H windowsgui (no console popup)"
		if opts.winConsole {
			subsystem = "console subsystem"
		}
		rsrcNote := "without Win32 .syso icon/manifest"
		if embeddedSyso {
			rsrcNote = "with embedded Win32 .syso icon/manifest/versioninfo"
		}

		if fmts["zip"] {
			rootName := fmt.Sprintf("maiclock-%s-windows-%s", opts.version, arch)
			entries := []archiveEntry{
				{srcPath: exeOut, archivePath: filepath.Join(rootName, "maiclock.exe"), mode: 0o755},
				{srcPath: filepath.Join(repoRoot, "packaging", "windows", "README.md"), archivePath: filepath.Join(rootName, "WINDOWS_README.md"), mode: 0o644},
				{srcPath: filepath.Join(repoRoot, "README.md"), archivePath: filepath.Join(rootName, "README.md"), mode: 0o644},
			}
			relOut := filepath.Join("windows", rootName+".zip")
			if err := writeZip(filepath.Join(opts.outDir, relOut), entries); err != nil {
				_ = os.RemoveAll(tmpDir)
				return nil, err
			}
			produced = append(produced, artifact{
				relPath: relOut,
				note:    fmt.Sprintf("Windows %s portable ZIP (%s, %s, cross-built/runtime-untested)", arch, subsystem, rsrcNote),
			})
		}

		if fmts["installer"] {
			relOut := filepath.Join("windows", fmt.Sprintf("maiclock-%s-windows-%s-setup.exe", opts.version, arch))
			outPath := filepath.Join(opts.outDir, relOut)
			if err := runMakeNSIS(repoRoot, opts.version, arch, exeOut, outPath); err != nil {
				_ = os.RemoveAll(tmpDir)
				return nil, fmt.Errorf("windows/%s installer: %w", arch, err)
			}
			produced = append(produced, artifact{
				relPath: relOut,
				note:    fmt.Sprintf("Windows %s NSIS installer (%s, %s, cross-built/runtime-untested)", arch, subsystem, rsrcNote),
			})
		}

		_ = os.RemoveAll(tmpDir)
	}
	return produced, nil
}

func runMakeNSIS(repoRoot, version, arch, exePath, outPath string) error {
	makensisBin := findToolBinary(repoRoot, "makensis")
	if makensisBin == "" {
		return errors.New("makensis binary not found (run scripts/ensure-packaging-tools.sh --nsis)")
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	tmpOut := outPath + ".tmp"
	_ = os.Remove(tmpOut)
	viVer := normalizeWindowsVersion(version)
	cmd := exec.Command(
		makensisBin,
		"-DAPP_VERSION="+version,
		"-DAPP_VI_VERSION="+viVer,
		"-DAPP_ARCH="+arch,
		"-DEXE_PATH="+exePath,
		"-DOUT_FILE="+tmpOut,
		"-DREPO_ROOT="+repoRoot,
		filepath.Join(repoRoot, "packaging", "windows", "installer.nsi"),
	)
	cmd.Dir = repoRoot
	if out, err := cmd.CombinedOutput(); err != nil {
		_ = os.Remove(tmpOut)
		return fmt.Errorf("makensis failed: %w\n%s", err, string(out))
	}
	return os.Rename(tmpOut, outPath)
}

func normalizeWindowsVersion(version string) string {
	m := semverFourPartRe.FindStringSubmatch(strings.TrimSpace(version))
	if m == nil {
		return "0.0.0.0"
	}
	parts := [4]string{"0", "0", "0", "0"}
	for i := 0; i < 4; i++ {
		if m[i+1] != "" {
			parts[i] = m[i+1]
		}
	}
	return strings.Join(parts[:], ".")
}

func maybeBuildWindowsSyso(repoRoot, arch, version string) (bool, func(), error) {
	sysoPath := filepath.Join(repoRoot, "cmd", "app", fmt.Sprintf("rsrc_windows_%s.syso", arch))
	if _, err := os.Stat(sysoPath); err == nil {
		return true, nil, nil
	}

	winDir := filepath.Join(repoRoot, "packaging", "windows")
	if goWinres := findToolBinary(repoRoot, "go-winres"); goWinres != "" {
		args := []string{
			"make",
			"--in", filepath.Join(winDir, "winres.json"),
			"--arch", arch,
			"--out", filepath.Join(repoRoot, "cmd", "app", "rsrc"),
		}
		if viVer := normalizeWindowsVersion(version); viVer != "0.0.0.0" {
			args = append(args, "--file-version", version, "--product-version", version)
		}
		cmd := exec.Command(goWinres, args...)
		cmd.Dir = repoRoot
		if out, err := cmd.CombinedOutput(); err != nil {
			return false, nil, fmt.Errorf("go-winres failed: %w\n%s", err, string(out))
		}
		return true, func() { _ = os.Remove(sysoPath) }, nil
	}

	if rsrcBin := findToolBinary(repoRoot, "rsrc"); rsrcBin != "" {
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

func findToolBinary(repoRoot, name string) string {
	cached := filepath.Join(repoRoot, ".cache", "tools", "bin", name)
	if info, err := os.Stat(cached); err == nil && !info.IsDir() {
		return cached
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return ""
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

func copyFileWithReplace(srcPath, dstPath string, mode fs.FileMode, oldStr, newStr string) error {
	data, err := os.ReadFile(srcPath)
	if err != nil {
		return err
	}
	if oldStr != "" && newStr != "" && oldStr != newStr {
		data = []byte(strings.ReplaceAll(string(data), oldStr, newStr))
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dstPath, data, mode)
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
	sorted := make([]artifact, len(items))
	copy(sorted, items)
	sort.Slice(sorted, func(i, j int) bool {
		return filepath.ToSlash(sorted[i].relPath) < filepath.ToSlash(sorted[j].relPath)
	})

	var lines []string
	for _, item := range sorted {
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

func formatBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.2f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	default:
		return strconv.FormatInt(n, 10) + " B"
	}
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
