//go:build !windows && !darwin

package git

func systemProxy() SystemProxy { return SystemProxy{} }
