package server

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/audichuang/aghub/go/internal/inference"
	"github.com/audichuang/aghub/go/internal/paths"
)

// LegacyInferenceHint is what to tell a user whose inference providers are still
// in the folder the Tauri app named by its identifier, "" when none are. A
// message, never a move: other aghub programs write the shared database and
// nothing here can hold them off. It names the files and changes nothing.
func LegacyInferenceHint(appDataDir string) string {
	data := paths.DataDir()
	if data == "" {
		return ""
	}
	if appDataDir == "" {
		appDataDir = paths.AppDataDir()
	}
	old := paths.Join(data, "com.akrc.aghub")
	if filepath.Clean(old) == filepath.Clean(appDataDir) {
		return ""
	}
	legacy := paths.Join(old, inference.FileName)
	if _, err := os.Stat(legacy); err != nil {
		return ""
	}
	return fmt.Sprintf("inference providers added before this upgrade are in %s, but aghub "+
		"now reads %s on every surface, so that list starts out empty. To "+
		"bring the old one over by hand: quit every aghub process (this app, "+
		"aghub-api, aghub-cli), back up the destination first if it already "+
		"exists — it holds anything added since the upgrade, and copying over "+
		"it discards that — then copy the file across. Finally RENAME the old "+
		"file aside (any name works); this notice keys on its existence, so "+
		"until then it repeats every boot and following it a second time would "+
		"put the pre-upgrade list back over whatever you have added since. "+
		"aghub deliberately does not move it for you.",
		legacy, paths.Join(appDataDir, inference.FileName))
}
