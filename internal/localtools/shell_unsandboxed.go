//go:build !darwin

package localtools

func protectedShell(string, ShellProtection) (string, []string, error) {
	return shellPath, nil, nil
}
