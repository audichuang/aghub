//go:build !windows

package kit

// Only Windows replaces an app's colors.
func systemContrast() *contrastColors { return nil }
