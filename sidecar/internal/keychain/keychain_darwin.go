//go:build darwin && cgo

package keychain

// The items live in the login (file-based) keychain as generic passwords. Their default ACL
// trusts the application that created them, so pigeonholed reads its own items without a
// prompt. The data-protection keychain is not used: it needs a keychain-access-groups
// entitlement that the unsigned development binary does not have.

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <stdlib.h>
#include <string.h>
#include <Security/Security.h>
#include <CoreFoundation/CoreFoundation.h>

static CFStringRef cfstr(const char *s) {
	return CFStringCreateWithCString(kCFAllocatorDefault, s, kCFStringEncodingUTF8);
}

static CFMutableDictionaryRef query(const char *service, const char *account) {
	CFMutableDictionaryRef q = CFDictionaryCreateMutable(kCFAllocatorDefault, 0,
		&kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	CFStringRef svc = cfstr(service);
	CFStringRef acc = cfstr(account);
	CFDictionarySetValue(q, kSecClass, kSecClassGenericPassword);
	CFDictionarySetValue(q, kSecAttrService, svc);
	CFDictionarySetValue(q, kSecAttrAccount, acc);
	CFRelease(svc);
	CFRelease(acc);
	return q;
}

// kc_get copies the secret of (service, account) into a malloc'ed buffer.
static OSStatus kc_get(const char *service, const char *account, char **secret, int *secretLen) {
	CFMutableDictionaryRef q = query(service, account);
	CFDictionarySetValue(q, kSecMatchLimit, kSecMatchLimitOne);
	CFDictionarySetValue(q, kSecReturnData, kCFBooleanTrue);
	CFTypeRef out = NULL;
	OSStatus st = SecItemCopyMatching(q, &out);
	CFRelease(q);
	if (st != errSecSuccess) return st;
	CFDataRef data = (CFDataRef)out;
	CFIndex n = CFDataGetLength(data);
	*secret = malloc(n > 0 ? n : 1);
	memcpy(*secret, CFDataGetBytePtr(data), n);
	*secretLen = (int)n;
	CFRelease(out);
	return errSecSuccess;
}

static OSStatus kc_delete(const char *service, const char *account) {
	CFMutableDictionaryRef q = query(service, account);
	OSStatus st = SecItemDelete(q);
	CFRelease(q);
	return st;
}

// kc_set updates the item in place (one atomic write); if there is none it adds it.
static OSStatus kc_set(const char *service, const char *account, const char *secret, int secretLen) {
	CFMutableDictionaryRef q = query(service, account);
	CFDataRef data = CFDataCreate(kCFAllocatorDefault, (const UInt8 *)secret, secretLen);
	CFMutableDictionaryRef upd = CFDictionaryCreateMutable(kCFAllocatorDefault, 0,
		&kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	CFDictionarySetValue(upd, kSecValueData, data);
	OSStatus st = SecItemUpdate(q, upd);
	if (st == errSecItemNotFound) {
		CFStringRef label = cfstr("Pigeonhole agent connection");
		CFDictionarySetValue(q, kSecValueData, data);
		CFDictionarySetValue(q, kSecAttrLabel, label);
		st = SecItemAdd(q, NULL);
		CFRelease(label);
	}
	CFRelease(upd);
	CFRelease(data);
	CFRelease(q);
	return st;
}
*/
import "C"

import (
	"fmt"
	"unsafe"
)

type system struct{}

// System is the macOS login Keychain (Security framework).
func System() (Store, error) { return system{}, nil }

func status(op string, st C.OSStatus) error {
	return fmt.Errorf("keychain %s: OSStatus %d", op, int(st))
}

func (system) Get(service, account string) (string, error) {
	cs, ca := C.CString(service), C.CString(account)
	defer C.free(unsafe.Pointer(cs))
	defer C.free(unsafe.Pointer(ca))
	var sec *C.char
	var n C.int
	st := C.kc_get(cs, ca, &sec, &n)
	if st == C.errSecItemNotFound {
		return "", ErrNotFound
	}
	if st != C.errSecSuccess {
		return "", status("get", st)
	}
	defer C.free(unsafe.Pointer(sec))
	return C.GoStringN(sec, n), nil
}

func (system) Set(service, account, secret string) error {
	cs, ca, csec := C.CString(service), C.CString(account), C.CString(secret)
	defer C.free(unsafe.Pointer(cs))
	defer C.free(unsafe.Pointer(ca))
	defer C.free(unsafe.Pointer(csec))
	if st := C.kc_set(cs, ca, csec, C.int(len(secret))); st != C.errSecSuccess {
		return status("set", st)
	}
	return nil
}

func (system) Delete(service, account string) error {
	cs, ca := C.CString(service), C.CString(account)
	defer C.free(unsafe.Pointer(cs))
	defer C.free(unsafe.Pointer(ca))
	st := C.kc_delete(cs, ca)
	if st != C.errSecSuccess && st != C.errSecItemNotFound {
		return status("delete", st)
	}
	return nil
}
