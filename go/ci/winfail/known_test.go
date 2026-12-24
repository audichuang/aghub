//go:build windows && winfail

package winfail

// deliberate names why this build may differ from Rust under a fault, "" when
// it may not. The rules of every write have already been checked for it.
func deliberate(ref reference, ours, rust outcome, rustBroken []string) string {
	return ""
}

// knownShared names a defect this build has because Rust has it, "" for a new
// one. Each entry is reported with a reproduction, not fixed here.
func knownShared(failure string) string {
	return ""
}
