package keyring

import (
	"errors"
	"fmt"
	"slices"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Generic credentials named "<user>.<service>", with the secret as UTF-16LE,
// as the windows-native-keyring-store crate writes them.

const (
	credTypeGeneric       = 1
	credPersistEnterprise = 3
	maxBlob               = 5 * 512
)

var (
	advapi32    = windows.NewLazySystemDLL("advapi32.dll")
	credReadW   = advapi32.NewProc("CredReadW")
	credWriteW  = advapi32.NewProc("CredWriteW")
	credDeleteW = advapi32.NewProc("CredDeleteW")
	credFree    = advapi32.NewProc("CredFree")
)

type credential struct {
	Flags, Type         uint32
	TargetName, Comment *uint16
	LastWritten         windows.Filetime
	BlobSize            uint32
	Blob                *byte
	Persist             uint32
	AttributeCount      uint32
	Attributes          uintptr
	TargetAlias         *uint16
	UserName            *uint16
}

func lastError(err error) error {
	var code syscall.Errno
	errors.As(err, &code)
	name, ok := map[syscall.Errno]string{
		windows.ERROR_NO_SUCH_LOGON_SESSION: "ERROR_NO_SUCH_LOGON_SESSION",
		windows.ERROR_BAD_USERNAME:          "ERROR_BAD_USERNAME",
		windows.ERROR_INVALID_FLAGS:         "ERROR_INVALID_FLAGS",
		windows.ERROR_INVALID_PARAMETER:     "ERROR_INVALID_PARAMETER",
	}[code]
	switch {
	case code == windows.ERROR_NOT_FOUND:
		return ErrNotFound
	case code == windows.ERROR_NO_SUCH_LOGON_SESSION:
		return noAccess("Windows " + name)
	case ok:
		return platformFailure("Windows " + name)
	}
	return platformFailure(fmt.Sprintf("Windows error code %d", uint32(code)))
}

type manager struct{}

// Open checks that the Credential Manager functions are there.
func Open() (Keyring, error) {
	if err := advapi32.Load(); err != nil {
		return nil, platformFailure(err.Error())
	}
	return manager{}, nil
}

func (manager) Close() {}

// stored is what a write must keep from an existing item.
type stored struct {
	secret                   []byte
	userName, alias, comment string
}

func read(service, user string) (stored, error) {
	target, err := windows.UTF16PtrFromString(user + "." + service)
	if err != nil {
		return stored{}, platformFailure(err.Error())
	}
	var found *credential
	ok, _, err := credReadW.Call(uintptr(unsafe.Pointer(target)), credTypeGeneric, 0, uintptr(unsafe.Pointer(&found)))
	if ok == 0 {
		return stored{}, lastError(err)
	}
	defer credFree.Call(uintptr(unsafe.Pointer(found)))
	return stored{
		secret:   slices.Clone(unsafe.Slice(found.Blob, found.BlobSize)),
		userName: windows.UTF16PtrToString(found.UserName),
		alias:    windows.UTF16PtrToString(found.TargetAlias),
		comment:  windows.UTF16PtrToString(found.Comment),
	}, nil
}

func (manager) Get(service, user string) (string, error) {
	item, err := read(service, user)
	if err != nil {
		return "", err
	}
	return decodeUTF16(item.secret)
}

func decodeUTF16(blob []byte) (string, error) {
	if len(blob)%2 != 0 {
		return "", errBadEncoding
	}
	units := make([]uint16, len(blob)/2)
	for i := range units {
		units[i] = uint16(blob[2*i]) | uint16(blob[2*i+1])<<8
	}
	decoded := utf16.Decode(units)
	// Rust refuses an unpaired surrogate, where Decode substitutes U+FFFD.
	if !slices.Equal(utf16.Encode(decoded), units) {
		return "", errBadEncoding
	}
	return string(decoded), nil
}

func (manager) Set(service, user, secret string) error {
	var blob []byte
	for _, unit := range utf16.Encode([]rune(secret)) {
		blob = append(blob, byte(unit), byte(unit>>8))
	}
	if len(blob) > maxBlob {
		return &Error{false, fmt.Sprintf("Value of 'password encoded as UTF-16' is longer than the platform limit of %d chars", maxBlob)}
	}
	existing, err := read(service, user)
	if err != nil {
		existing = stored{userName: user}
	}
	var names [4]*uint16
	for i, value := range []string{user + "." + service, existing.userName, existing.alias, existing.comment} {
		if names[i], err = windows.UTF16PtrFromString(value); err != nil {
			return platformFailure(err.Error())
		}
	}
	item := credential{
		Type: credTypeGeneric, TargetName: names[0], UserName: names[1], TargetAlias: names[2], Comment: names[3],
		BlobSize: uint32(len(blob)), Blob: unsafe.SliceData(blob), Persist: credPersistEnterprise,
	}
	ok, _, err := credWriteW.Call(uintptr(unsafe.Pointer(&item)), 0)
	if ok == 0 {
		return lastError(err)
	}
	return nil
}

func (manager) Delete(service, user string) error {
	target, err := windows.UTF16PtrFromString(user + "." + service)
	if err != nil {
		return platformFailure(err.Error())
	}
	ok, _, err := credDeleteW.Call(uintptr(unsafe.Pointer(target)), credTypeGeneric, 0)
	if ok == 0 {
		return lastError(err)
	}
	return nil
}

func DebugStore() string {
	return fmt.Sprintf("Store { vendor: %q, id: %q, delimiters: [\"\", \".\", \"\"], service_no_divider: false }",
		"Windows Credential Manager, https://crates.io/crates/windows-native-keyring-store", instantiated("1.1.0"))
}

func DebugEntry(service, user string) string {
	return fmt.Sprintf("Cred { target_name: %q, specifiers: Some((%q, %q)), persistence: Enterprise }", user+"."+service, service, user)
}
