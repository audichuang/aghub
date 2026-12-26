package platform

import (
	"testing"

	"golang.org/x/sys/windows/registry"
)

// Against the real registry, under a name nothing else uses.
func TestLoginEntry(t *testing.T) {
	old := name
	name = "aghub-go-test"
	t.Cleanup(func() {
		if err := setLoginEntry(false); err != nil {
			t.Error(err)
		}
		name = old
	})
	set := func(path string, write func(registry.Key) error) {
		t.Helper()
		k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE)
		if err == nil {
			defer k.Close()
			err = write(k)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	run := func(command string) {
		t.Helper()
		set(runKey, func(k registry.Key) error { return k.SetStringValue(name, command) })
	}
	mine, err := loginCommand()
	if err != nil {
		t.Fatal(err)
	}
	if loginEntry() {
		t.Error("on before it is set")
	}
	if err := setLoginEntry(true); err != nil || !loginEntry() {
		t.Errorf("not on: %v", err)
	}
	// Off in Task Manager, until the user asks for it here again.
	set(approvedKey, func(k registry.Key) error { return k.SetBinaryValue(name, []byte{3, 0, 0, 0}) })
	if loginEntry() {
		t.Error("on although Task Manager has it off")
	}
	if err := setLoginEntry(true); err != nil || !loginEntry() {
		t.Errorf("not on again: %v", err)
	}
	// As the Tauri build writes it, unquoted.
	const gone = `C:\Program Files\aghub-gone\aghub.exe --minimized`
	const there = `C:\Windows\notepad.exe --minimized`
	for command, want := range map[string]string{gone: mine, there: there} {
		run(command)
		if err := repairLogin(); err != nil {
			t.Fatal(err)
		}
		if got, err := runCommand(); err != nil || got != want {
			t.Errorf("%s became %q, %v", command, got, err)
		}
	}
	if err := setLoginEntry(false); err != nil || loginEntry() {
		t.Errorf("still on: %v", err)
	}
	if err := repairLogin(); err != nil || loginEntry() {
		t.Errorf("turned on by itself: %v", err)
	}
}
