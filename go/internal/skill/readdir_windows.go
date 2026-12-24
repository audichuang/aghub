package skill

import "syscall"

// findable fails as Rust's read_dir does, which lists through the pattern
// dir\*. A file named " " stats as its parent directory (Win32 trims the name),
// yet the pattern keeps it, so Rust refuses the folder where a listing by
// handle would walk the parent again.
func findable(dir string) error {
	pattern, err := syscall.UTF16PtrFromString(dir + `\*`)
	if err != nil {
		return err
	}
	var data syscall.Win32finddata
	h, err := syscall.FindFirstFile(pattern, &data)
	if err != nil {
		return err
	}
	return syscall.FindClose(h)
}
