package keyring

import (
	"bytes"
	"cmp"
	"fmt"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// The file-keychain API, as the security-framework crate calls it: a generic
// password in the user's default keychain, keyed by service and account.

const (
	errSecItemNotFound = -25300
	utf8Encoding       = 0x08000100
)

var (
	secKeychainCopyDomainDefault           func(domain int32, keychain *uintptr) int32
	secKeychainFindGenericPassword         func(keychain uintptr, serviceLen uint32, service string, accountLen uint32, account string, length *uint32, data *unsafe.Pointer, item *uintptr) int32
	secKeychainAddGenericPassword          func(keychain uintptr, serviceLen uint32, service string, accountLen uint32, account string, length uint32, data *byte, item *uintptr) int32
	secKeychainItemModifyAttributesAndData func(item, attributes uintptr, length uint32, data *byte) int32
	secKeychainItemDelete                  func(item uintptr) int32
	secKeychainItemFreeContent             func(attributes uintptr, data unsafe.Pointer) int32
	secCopyErrorMessageString              func(status int32, reserved uintptr) uintptr
	cfStringGetCString                     func(s uintptr, buffer *byte, size int, encoding uint32) bool
	cfRelease                              func(object uintptr)
)

// Loaded on first use, so commands without keys never pay for the frameworks.
var load = sync.OnceValue(func() error {
	security, err := purego.Dlopen("/System/Library/Frameworks/Security.framework/Security", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return err
	}
	foundation, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return err
	}
	for name, fn := range map[string]any{
		"SecKeychainCopyDomainDefault":           &secKeychainCopyDomainDefault,
		"SecKeychainFindGenericPassword":         &secKeychainFindGenericPassword,
		"SecKeychainAddGenericPassword":          &secKeychainAddGenericPassword,
		"SecKeychainItemModifyAttributesAndData": &secKeychainItemModifyAttributesAndData,
		"SecKeychainItemDelete":                  &secKeychainItemDelete,
		"SecKeychainItemFreeContent":             &secKeychainItemFreeContent,
		"SecCopyErrorMessageString":              &secCopyErrorMessageString,
	} {
		purego.RegisterLibFunc(fn, security, name)
	}
	purego.RegisterLibFunc(&cfStringGetCString, foundation, "CFStringGetCString")
	purego.RegisterLibFunc(&cfRelease, foundation, "CFRelease")
	return nil
})

func statusError(status int32) error {
	if status == errSecItemNotFound {
		return ErrNotFound
	}
	var message string
	if ref := secCopyErrorMessageString(status, 0); ref != 0 {
		buffer := make([]byte, 1024)
		if cfStringGetCString(ref, &buffer[0], len(buffer), utf8Encoding) {
			message = string(buffer[:max(bytes.IndexByte(buffer, 0), 0)])
		}
		cfRelease(ref)
	}
	message = cmp.Or(message, fmt.Sprintf("error code %d", status))
	switch status {
	case -61, -25244, -25291, -25292, -25294, -25295:
		return noAccess(message)
	}
	return platformFailure(message)
}

type keychain struct{}

// Open loads the Security framework.
func Open() (Keyring, error) {
	if err := load(); err != nil {
		return nil, platformFailure(err.Error())
	}
	return keychain{}, nil
}

func (keychain) Close() {}

func defaultKeychain() (uintptr, error) {
	var ref uintptr
	if status := secKeychainCopyDomainDefault(0 /* user domain */, &ref); status != 0 {
		return 0, statusError(status)
	}
	return ref, nil
}

// find returns the item, and its password when secret is not nil.
func find(ring uintptr, service, user string, secret *[]byte) (uintptr, error) {
	var (
		length uint32
		data   unsafe.Pointer
		item   uintptr
	)
	status := secKeychainFindGenericPassword(ring, uint32(len(service)), service, uint32(len(user)), user, &length, &data, &item)
	if status != 0 {
		return 0, statusError(status)
	}
	if secret != nil {
		*secret = bytes.Clone(unsafe.Slice((*byte)(data), length))
	}
	secKeychainItemFreeContent(0, data)
	return item, nil
}

func (keychain) Get(service, user string) (string, error) {
	ring, err := defaultKeychain()
	if err != nil {
		return "", err
	}
	defer cfRelease(ring)
	var secret []byte
	item, err := find(ring, service, user, &secret)
	if err != nil {
		return "", err
	}
	cfRelease(item)
	return text(secret)
}

func (keychain) Set(service, user, secret string) error {
	ring, err := defaultKeychain()
	if err != nil {
		return err
	}
	defer cfRelease(ring)
	data := []byte(secret)
	var status int32
	// Like the Rust crate: any lookup failure falls through to adding.
	if item, err := find(ring, service, user, nil); err == nil {
		status = secKeychainItemModifyAttributesAndData(item, 0, uint32(len(data)), unsafe.SliceData(data))
		cfRelease(item)
	} else {
		status = secKeychainAddGenericPassword(ring, uint32(len(service)), service, uint32(len(user)), user, uint32(len(data)), unsafe.SliceData(data), nil)
	}
	if status != 0 {
		return statusError(status)
	}
	return nil
}

func (keychain) Delete(service, user string) error {
	ring, err := defaultKeychain()
	if err != nil {
		return err
	}
	defer cfRelease(ring)
	item, err := find(ring, service, user, nil)
	if err != nil {
		return err
	}
	defer cfRelease(item)
	if status := secKeychainItemDelete(item); status != 0 {
		return statusError(status)
	}
	return nil
}

func DebugStore() string {
	return fmt.Sprintf("Store { vendor: %q, id: %q, domain: User }",
		"macOS Keychain Store, https://crates.io/crates/apple-native-keyring-store", "Keychain Storage, "+instantiated("1.0.2"))
}

func DebugEntry(service, user string) string {
	return fmt.Sprintf("Cred { domain: User, service: %q, account: %q }", service, user)
}
