package api

import "github.com/audichuang/aghub/go/internal/netcheck"

// Go only: the desktop's network check.
func init() { handle("POST /doctor/network", networkCheck) }

func networkCheck(*request) (any, error) {
	report := netcheck.Diagnose()
	return struct {
		netcheck.Report
		// AdviceCodes are the advice by code, which the window translates.
		AdviceCodes []netcheck.Note `json:"adviceCodes"`
		// Share is what the copy button takes.
		Share string `json:"share"`
	}{report, report.Notes, report.Shareable().Text()}, nil
}
