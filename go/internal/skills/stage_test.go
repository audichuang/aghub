package skills

import (
	"path/filepath"
	"testing"
)

// A panic stands in for kill -9: nothing after the copy runs.
func TestInterruptedCopyLeavesNoMaster(t *testing.T) {
	_, root := scoped(t)
	source, master := filepath.Join(root, "source"), filepath.Join(root, ".aghub", "big")
	writeFile(t, filepath.Join(source, "SKILL.md"), "---\nname: big\ndescription: d\n---\n")
	writeFile(t, filepath.Join(source, "note.md"), "note")

	halfway := func(stage string) error {
		writeFile(t, filepath.Join(stage, "note.md"), "no")
		panic("killed")
	}
	func() {
		defer func() { _ = recover() }()
		_, _ = installUniversal(halfway, master, nil, true)
	}()
	if present(master) {
		t.Fatal("an interrupted copy left a Master")
	}
	if left, err := storeSkills(filepath.Dir(master)); err != nil || len(left) != 0 {
		t.Fatalf("the staging folder is listed as a skill: %v %v", left, err)
	}

	report, err := installUniversal(copyOf(source), master, nil, true)
	if err != nil || !report.createdMaster || contentOf(filepath.Join(master, "note.md")) != "note" {
		t.Fatalf("retry: %+v %v", report, err)
	}
}

// StopBeforeMaster ends a run with a panic just before its Master is in place.
func StopBeforeMaster(on bool) {
	beforeMaster = func(string) {}
	if on {
		beforeMaster = func(string) { panic("killed") }
	}
}
