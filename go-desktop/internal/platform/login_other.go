//go:build !windows

package platform

func repairLogin() error { return nil }

func loginEntry() bool { return false }

func setLoginEntry(bool) error { return nil }
