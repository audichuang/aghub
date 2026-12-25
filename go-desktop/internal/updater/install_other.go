//go:build !darwin && !windows

package updater

import "errors"

func CleanUp() {}

func install(string) error { return errors.ErrUnsupported }

func installed() bool { return true }
