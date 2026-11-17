//go:build windows

package autostart

import (
	"errors"
	"fmt"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const (
	windowsRunKeyPath = `Software\Microsoft\Windows\CurrentVersion\Run`
	windowsValueName  = "MAIClock"
)

// WindowsManager manages HKCU\Software\Microsoft\Windows\CurrentVersion\Run\MAIClock.
type WindowsManager struct {
	configDir string
}

// DefaultManager returns the Windows per-user Run registry autostart manager.
func DefaultManager() Manager {
	return &WindowsManager{}
}

// Capability reports Windows Run-key autostart support and verification status.
func (m *WindowsManager) Capability() Capability {
	return Capability{
		Supported: true,
		Method:    "windows_registry_run",
		Note:      `Writes HKCU\Software\Microsoft\Windows\CurrentVersion\Run\MAIClock (--daemon); Windows runtime behavior is not verified from Linux builds.`,
	}
}

// Apply writes or removes the MAIClock value in HKCU\...\Run.
func (m *WindowsManager) Apply(enabled bool, exePath string) error {
	if !enabled {
		k, err := registry.OpenKey(registry.CURRENT_USER, windowsRunKeyPath, registry.SET_VALUE)
		if err != nil {
			if errors.Is(err, registry.ErrNotExist) {
				return nil
			}
			return fmt.Errorf("open Run key: %w", err)
		}
		defer k.Close()
		if err := k.DeleteValue(windowsValueName); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return fmt.Errorf("delete Run value: %w", err)
		}
		return nil
	}

	exe, err := ResolveExecutable(exePath)
	if err != nil {
		return err
	}
	cmd := FormatWindowsRunCommand(exe, strings.TrimSpace(m.configDir))
	k, _, err := registry.CreateKey(registry.CURRENT_USER, windowsRunKeyPath, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("create Run key: %w", err)
	}
	defer k.Close()
	if err := k.SetStringValue(windowsValueName, cmd); err != nil {
		return fmt.Errorf("set Run value: %w", err)
	}
	return nil
}
