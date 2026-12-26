package keyring

import "github.com/ebitengine/purego"

// DisallowPrompts turns a keychain dialog into an error for this process.
func DisallowPrompts() error {
	if err := load(); err != nil {
		return err
	}
	security, err := purego.Dlopen("/System/Library/Frameworks/Security.framework/Security", purego.RTLD_NOW)
	if err != nil {
		return err
	}
	var allow func(bool) int32
	purego.RegisterLibFunc(&allow, security, "SecKeychainSetUserInteractionAllowed")
	allow(false)
	return nil
}
