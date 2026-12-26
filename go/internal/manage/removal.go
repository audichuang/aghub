package manage

// Removal is what a planned removal found and did.
type Removal struct {
	Paths    []string // the files it removes; MCP removal rewrites one, so none
	Executed bool
	Absent   bool // there was nothing to remove
}

// RemovalView is the wire shape of a removal.
type RemovalView struct {
	Success      bool     `json:"success"`
	DryRun       bool     `json:"dry_run"`
	Executed     bool     `json:"executed"`
	NeedsConfirm bool     `json:"needs_confirm"`
	Paths        []string `json:"paths"`
	Skipped      []string `json:"skipped"`
	DeletedPath  *string  `json:"deleted_path"`
	Outcome      string   `json:"outcome"`
	Type         string   `json:"type"`
	Name         string   `json:"name"`
}

// View answers with the caller's intent: dryRun is what was asked, not what
// happened.
func (r Removal) View(dryRun bool, kind, name string) RemovalView {
	v := RemovalView{
		Success: true, DryRun: dryRun, Executed: r.Executed,
		Paths: append([]string{}, r.Paths...), Skipped: []string{},
		Outcome: "absent", Type: kind, Name: name,
	}
	switch {
	case r.Executed:
		v.Outcome = "removed"
		if len(r.Paths) > 0 {
			v.DeletedPath = &r.Paths[0]
		}
	case !r.Absent && dryRun:
		v.Outcome = "preview"
	}
	return v
}
