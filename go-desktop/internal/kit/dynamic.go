package kit

import "github.com/egoist/mygo/ui"

// DynamicOn is ui.DynamicOn for a body that shows the model as it is: the key
// remakes it, so what it reads is not meant to follow anything. Undeclared,
// MyGo reports every such read as a mistake. Bindings made inside still follow.
func DynamicOn[K comparable](key func() K, fn func(K)) {
	ui.DynamicOn(key, func(k K) {
		ui.Untrack(func() struct{} {
			fn(k)
			return struct{}{}
		})
	})
}
