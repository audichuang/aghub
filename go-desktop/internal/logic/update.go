package logic

import "math"

// DownloadPercent is nil while the length is unknown.
func DownloadPercent(downloaded, length float64) *int {
	if !(length > 0) {
		return nil
	}
	percent := int(min(100, max(0, math.Floor(downloaded/length*100+0.5))))
	return &percent
}

// CanStartUpdateWork reports whether a check or a download may start in the
// phase: idle, checking, up-to-date, available, downloading, installed, error.
func CanStartUpdateWork(phase string) bool {
	switch phase {
	case "idle", "up-to-date", "available", "error":
		return true
	}
	return false
}
