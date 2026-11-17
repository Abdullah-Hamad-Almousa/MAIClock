//go:build unix

package ipc

import (
	"errors"
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func lockFile(f *os.File) error {
	err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EAGAIN) {
		return ErrAlreadyRunning
	}
	return err
}

func unlockFile(f *os.File) error {
	return unix.Flock(int(f.Fd()), unix.LOCK_UN)
}

func secureDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("%w: %q is not a real directory", ErrInsecureRuntime, dir)
	}
	if err := checkOwner(fi, dir); err != nil {
		return err
	}
	if fi.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("%w: chmod %q: %v", ErrInsecureRuntime, dir, err)
		}
	}
	return nil
}

func secureFile(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: %q is a symlink", ErrInsecureRuntime, path)
	}
	if err := checkOwner(fi, path); err != nil {
		return err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("%w: chmod %q: %v", ErrInsecureRuntime, path, err)
	}
	return nil
}

func verifyRuntimeFile(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return fmt.Errorf("%w: %q is not a regular file", ErrInsecureRuntime, path)
	}
	if err := checkOwner(fi, path); err != nil {
		return err
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%w: %q has mode %04o (expected user-only)", ErrInsecureRuntime, path, fi.Mode().Perm())
	}
	return nil
}

func checkOwner(fi os.FileInfo, path string) error {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("%w: cannot inspect ownership of %q", ErrInsecureRuntime, path)
	}
	if st.Uid != uint32(os.Getuid()) {
		return fmt.Errorf("%w: %q owned by uid %d (expected %d)", ErrInsecureRuntime, path, st.Uid, os.Getuid())
	}
	return nil
}
