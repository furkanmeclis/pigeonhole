//go:build darwin && cgo

package keychain

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <stdlib.h>
#include <string.h>
#include <Security/Security.h>
#include <CoreFoundation/CoreFoundation.h>

static CFStringRef cfstr(const char *s) {
	return CFStringCreateWithCString(kCFAllocatorDefault, s, kCFStringEncodingUTF8);
}

static CFMutableDictionaryRef query(const char *service) {
	CFMutableDictionaryRef q = CFDictionaryCreateMutable(kCFAllocatorDefault, 0,
		&kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	CFStringRef svc = cfstr(service);
	CFDictionarySetValue(q, kSecClass, kSecClassGenericPassword);
	CFDictionarySetValue(q, kSecAttrService, svc);
	CFRelease(svc);
	return q;
}

// kc_get copies the account and secret of the first item of service into malloc'ed buffers.
static OSStatus kc_get(const char *service, char **account, char **secret, int *secretLen) {
	CFMutableDictionaryRef q = query(service);
	CFDictionarySetValue(q, kSecMatchLimit, kSecMatchLimitOne);
	CFDictionarySetValue(q, kSecReturnAttributes, kCFBooleanTrue);
	CFDictionarySetValue(q, kSecReturnData, kCFBooleanTrue);
	CFTypeRef out = NULL;
	OSStatus st = SecItemCopyMatching(q, &out);
	CFRelease(q);
	if (st != errSecSuccess) return st;
	CFDictionaryRef d = (CFDictionaryRef)out;
	CFStringRef acc = CFDictionaryGetValue(d, kSecAttrAccount);
	CFDataRef data = CFDictionaryGetValue(d, kSecValueData);
	*account = NULL;
	*secret = NULL;
	*secretLen = 0;
	if (acc != NULL) {
		CFIndex n = CFStringGetMaximumSizeForEncoding(CFStringGetLength(acc), kCFStringEncodingUTF8) + 1;
		*account = malloc(n);
		if (!CFStringGetCString(acc, *account, n, kCFStringEncodingUTF8)) (*account)[0] = 0;
	}
	if (data != NULL) {
		CFIndex n = CFDataGetLength(data);
		*secret = malloc(n > 0 ? n : 1);
		memcpy(*secret, CFDataGetBytePtr(data), n);
		*secretLen = (int)n;
	}
	CFRelease(out);
	return errSecSuccess;
}

static OSStatus kc_delete(const char *service) {
	CFMutableDictionaryRef q = query(service);
	OSStatus st = SecItemDelete(q);
	CFRelease(q);
	return st;
}

static OSStatus kc_add(const char *service, const char *account, const char *secret, int secretLen) {
	CFMutableDictionaryRef q = query(service);
	CFStringRef acc = cfstr(account);
	CFDataRef data = CFDataCreate(kCFAllocatorDefault, (const UInt8 *)secret, secretLen);
	CFStringRef label = cfstr("Pigeonhole agent connection");
	CFDictionarySetValue(q, kSecAttrAccount, acc);
	CFDictionarySetValue(q, kSecValueData, data);
	CFDictionarySetValue(q, kSecAttrLabel, label);
	CFDictionarySetValue(q, kSecAttrAccessible, kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly);
	OSStatus st = SecItemAdd(q, NULL);
	CFRelease(acc);
	CFRelease(data);
	CFRelease(label);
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

func (system) Get(service string) (string, string, error) {
	cs := C.CString(service)
	defer C.free(unsafe.Pointer(cs))
	var acc, sec *C.char
	var n C.int
	st := C.kc_get(cs, &acc, &sec, &n)
	if st == C.errSecItemNotFound {
		return "", "", ErrNotFound
	}
	if st != C.errSecSuccess {
		return "", "", status("get", st)
	}
	defer C.free(unsafe.Pointer(acc))
	defer C.free(unsafe.Pointer(sec))
	account := ""
	if acc != nil {
		account = C.GoString(acc)
	}
	secret := ""
	if sec != nil {
		secret = C.GoStringN(sec, n)
	}
	return account, secret, nil
}

func (s system) Set(service, account, secret string) error {
	if err := s.Delete(service); err != nil {
		return err
	}
	cs, ca, csec := C.CString(service), C.CString(account), C.CString(secret)
	defer C.free(unsafe.Pointer(cs))
	defer C.free(unsafe.Pointer(ca))
	defer C.free(unsafe.Pointer(csec))
	if st := C.kc_add(cs, ca, csec, C.int(len(secret))); st != C.errSecSuccess {
		return status("add", st)
	}
	return nil
}

func (system) Delete(service string) error {
	cs := C.CString(service)
	defer C.free(unsafe.Pointer(cs))
	for i := 0; i < 16; i++ { // SecItemDelete may remove one item per call on some versions
		st := C.kc_delete(cs)
		if st == C.errSecItemNotFound {
			return nil
		}
		if st != C.errSecSuccess {
			return status("delete", st)
		}
	}
	return nil
}
