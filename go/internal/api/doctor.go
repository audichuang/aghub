package api

import "github.com/audichuang/aghub/go/internal/netcheck"

// Go only: the desktop's network check.
func init() { handle("POST /doctor/network", networkCheck) }

func networkCheck(*request) (any, error) {
	report := netcheck.Diagnose()
	return struct {
		netcheck.Report
		// Share is what the copy button takes.
		Share string `json:"share"`
	}{report, report.Shareable().Text()}, nil
}
