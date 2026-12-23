//go:build windows

package keychain

// On Windows the items are generic credentials in the user's Credential Manager (the
// "Windows Credentials" vault). Each item's target name is service + "/" + account and its
// user name is the account. Credentials are per user and protected with the user's logon
// secret (DPAPI); other users and other machines cannot read them. Persist is LOCAL_MACHINE:
// they do not roam with a domain profile.

import (
	"errors"
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	advapi32          = windows.NewLazySystemDLL("advapi32.dll")
	procCredReadW     = advapi32.NewProc("CredReadW")
	procCredWriteW    = advapi32.NewProc("CredWriteW")
	procCredDeleteW   = advapi32.NewProc("CredDeleteW")
	procCredEnumerate = advapi32.NewProc("CredEnumerateW")
	procCredFree      = advapi32.NewProc("CredFree")
)

const (
	credTypeGeneric         = 1
	credPersistLocalMachine = 2
	// credMaxBlob is CRED_MAX_CREDENTIAL_BLOB_SIZE (5 * 512 bytes).
	credMaxBlob = 5 * 512
)

// credential is CREDENTIALW.
type credential struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        windows.Filetime
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         uintptr
	TargetAlias        *uint16
	UserName           *uint16
}

type system struct{}

// System is the user's Windows Credential Manager.
func System() (Store, error) { return system{}, nil }

func target(service, account string) string { return service + "/" + account }

func credErr(op string, err error) error {
	return fmt.Errorf("credential manager %s: %w", op, err)
}

func (system) Get(service, account string) (string, error) {
	t, err := windows.UTF16PtrFromString(target(service, account))
	if err != nil {
		return "", credErr("get", err)
	}
	var c *credential
	r, _, e := procCredReadW.Call(uintptr(unsafe.Pointer(t)), credTypeGeneric, 0, uintptr(unsafe.Pointer(&c)))
	if r == 0 {
		if errors.Is(e, windows.ERROR_NOT_FOUND) {
			return "", ErrNotFound
		}
		return "", credErr("get", e)
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(c)))
	if c.CredentialBlobSize == 0 || c.CredentialBlob == nil {
		return "", nil
	}
	return string(unsafe.Slice(c.CredentialBlob, c.CredentialBlobSize)), nil
}

func (system) Set(service, account, secret string) error {
	if len(secret) > credMaxBlob {
		return credErr("set", errors.New("secret too large"))
	}
	if strings.ContainsRune(secret, 0) {
		// Stored as bytes, but keep the same contract as the macOS store (C strings).
		return credErr("set", errors.New("NUL byte in secret"))
	}
	t, err := windows.UTF16PtrFromString(target(service, account))
	if err != nil {
		return credErr("set", err)
	}
	u, err := windows.UTF16PtrFromString(account)
	if err != nil {
		return credErr("set", err)
	}
	comment, _ := windows.UTF16PtrFromString("Pigeonhole agent connection")
	blob := []byte(secret)
	c := credential{
		Type:               credTypeGeneric,
		TargetName:         t,
		Comment:            comment,
		CredentialBlobSize: uint32(len(blob)),
		Persist:            credPersistLocalMachine,
		UserName:           u,
	}
	if len(blob) > 0 {
		c.CredentialBlob = &blob[0]
	}
	// CredWrite replaces an existing credential with the same target in one call.
	if r, _, e := procCredWriteW.Call(uintptr(unsafe.Pointer(&c)), 0); r == 0 {
		return credErr("set", e)
	}
	return nil
}

func (system) Delete(service, account string) error {
	t, err := windows.UTF16PtrFromString(target(service, account))
	if err != nil {
		return credErr("delete", err)
	}
	if r, _, e := procCredDeleteW.Call(uintptr(unsafe.Pointer(t)), credTypeGeneric, 0); r == 0 {
		if errors.Is(e, windows.ERROR_NOT_FOUND) {
			return nil
		}
		return credErr("delete", e)
	}
	return nil
}

func (system) Accounts(service string) ([]string, error) {
	prefix := service + "/"
	filter, err := windows.UTF16PtrFromString(prefix + "*")
	if err != nil {
		return nil, credErr("list", err)
	}
	var n uint32
	var list **credential
	r, _, e := procCredEnumerate.Call(uintptr(unsafe.Pointer(filter)), 0, uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&list)))
	if r == 0 {
		if errors.Is(e, windows.ERROR_NOT_FOUND) {
			return nil, nil
		}
		return nil, credErr("list", e)
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(list)))
	var out []string
	for _, c := range unsafe.Slice(list, n) {
		if c == nil || c.Type != credTypeGeneric || c.TargetName == nil {
			continue
		}
		name := windows.UTF16PtrToString(c.TargetName)
		// Target names compare case-insensitively; the filter already matched the prefix.
		if len(name) <= len(prefix) || !strings.EqualFold(name[:len(prefix)], prefix) {
			continue
		}
		out = append(out, name[len(prefix):])
	}
	return out, nil
}
