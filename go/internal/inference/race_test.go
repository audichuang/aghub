package inference

import (
	"sync"
	"testing"
)

// Opening one new data directory from several connections at once must not fail
// on the migrations or on the switch to WAL.
func TestConcurrentFirstOpen(t *testing.T) {
	for range 20 {
		store := Store{Dir: t.TempDir()}
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				db, err := store.open()
				if err != nil {
					t.Error(err)
					return
				}
				db.Close()
			})
		}
		wg.Wait()
		if t.Failed() {
			return
		}
	}
}
