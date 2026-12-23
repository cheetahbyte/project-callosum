//go:build !darwin

package localtools

// No deny-by-path sandbox is currently supplied on this platform. The shell
// still has a restricted inherited environment and the agent-shell marker.
func protectedShell(string, ShellProtection) (string, []string, error) {
	return shellPath, nil, nil
}
