package main

import (
	"os/exec"
	"runtime"
)

// shutdownNow powers the machine off right away (unsaved work is lost).
// Only ever called on the loser's own PC, when that player enabled
// hardcore mode and confirmed it in the menu.
func shutdownNow() error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("shutdown", "/s", "/f", "/t", "0")
	case "darwin":
		cmd = exec.Command("osascript", "-e", `tell application "System Events" to shut down`)
	default: // linux & co: systemd, ignoring inhibitors (no "are you sure" from the DE)
		cmd = exec.Command("systemctl", "poweroff", "-i")
		if err := cmd.Run(); err == nil {
			return nil
		}
		cmd = exec.Command("loginctl", "poweroff", "-i")
	}
	return cmd.Run()
}
