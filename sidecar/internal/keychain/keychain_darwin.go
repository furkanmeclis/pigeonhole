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

// query builds a generic-password query for service and, if account is not NULL, account.
// NULL if a string is not valid UTF-8 or memory runs out.
static CFMutableDictionaryRef query(const char *service, const char *account) {
	CFStringRef svc = cfstr(service);
	CFStringRef acc = account != NULL ? cfstr(account) : NULL;
	CFMutableDictionaryRef q = CFDictionaryCreateMutable(kCFAllocatorDefault, 0,
		&kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	if (svc == NULL || (account != NULL && acc == NULL) || q == NULL) {
		if (svc != NULL) CFRelease(svc);
		if (acc != NULL) CFRelease(acc);
		if (q != NULL) CFRelease(q);
		return NULL;
	}
	CFDictionarySetValue(q, kSecClass, kSecClassGenericPassword);
	CFDictionarySetValue(q, kSecAttrService, svc);
	if (acc != NULL) CFDictionarySetValue(q, kSecAttrAccount, acc);
	CFRelease(svc);
	if (acc != NULL) CFRelease(acc);
	return q;
}

// kc_get copies the secret of (service, account) into a malloc'ed buffer.
static OSStatus kc_get(const char *service, const char *account, char **secret, int *secretLen) {
	CFMutableDictionaryRef q = query(service, account);
	if (q == NULL) return errSecParam;
	CFDictionarySetValue(q, kSecMatchLimit, kSecMatchLimitOne);
	CFDictionarySetValue(q, kSecReturnData, kCFBooleanTrue);
	CFTypeRef out = NULL;
	OSStatus st = SecItemCopyMatching(q, &out);
	CFRelease(q);
	if (st != errSecSuccess) return st;
	if (out == NULL || CFGetTypeID(out) != CFDataGetTypeID()) {
		if (out != NULL) CFRelease(out);
		return errSecDecode;
	}
	CFDataRef data = (CFDataRef)out;
	CFIndex n = CFDataGetLength(data);
	*secret = malloc(n > 0 ? n : 1);
	if (*secret == NULL) {
		CFRelease(out);
		return errSecAllocate;
	}
	memcpy(*secret, CFDataGetBytePtr(data), n);
	*secretLen = (int)n;
	CFRelease(out);
	return errSecSuccess;
}

static OSStatus kc_delete(const char *service, const char *account) {
	CFMutableDictionaryRef q = query(service, account);
	if (q == NULL) return errSecParam;
	OSStatus st = SecItemDelete(q);
	CFRelease(q);
	return st;
}

// kc_set updates the item in place (one atomic write); if there is none it adds it.
static OSStatus kc_set(const char *service, const char *account, const char *secret, int secretLen) {
	CFMutableDictionaryRef q = query(service, account);
	if (q == NULL) return errSecParam;
	CFDataRef data = CFDataCreate(kCFAllocatorDefault, (const UInt8 *)secret, secretLen);
	CFMutableDictionaryRef upd = CFDictionaryCreateMutable(kCFAllocatorDefault, 0,
		&kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	if (data == NULL || upd == NULL) {
		if (data != NULL) CFRelease(data);
		if (upd != NULL) CFRelease(upd);
		CFRelease(q);
		return errSecAllocate;
	}
	CFDictionarySetValue(upd, kSecValueData, data);
	OSStatus st = SecItemUpdate(q, upd);
	if (st == errSecItemNotFound) {
		CFStringRef label = cfstr("Pigeonhole agent connection");
		CFDictionarySetValue(q, kSecValueData, data);
		if (label != NULL) CFDictionarySetValue(q, kSecAttrLabel, label);
		st = SecItemAdd(q, NULL);
		if (label != NULL) CFRelease(label);
	}
	CFRelease(upd);
	CFRelease(data);
	CFRelease(q);
	return st;
}
// kc_accounts copies the accounts of service's items, separated by NUL bytes, into a malloc'ed
// buffer of *len bytes. errSecItemNotFound if there are none.
static OSStatus kc_accounts(const char *service, char **out, int *len) {
	CFMutableDictionaryRef q = query(service, NULL);
	if (q == NULL) return errSecParam;
	CFDictionarySetValue(q, kSecMatchLimit, kSecMatchLimitAll);
	CFDictionarySetValue(q, kSecReturnAttributes, kCFBooleanTrue);
	CFTypeRef res = NULL;
	OSStatus st = SecItemCopyMatching(q, &res);
	CFRelease(q);
	if (st != errSecSuccess) return st;
	if (res == NULL || CFGetTypeID(res) != CFArrayGetTypeID()) {
		if (res != NULL) CFRelease(res);
		return errSecDecode;
	}
	CFIndex n = CFArrayGetCount((CFArrayRef)res);
	int cap = 1, used = 0;
	char *buf = malloc(cap);
	if (buf == NULL) {
		CFRelease(res);
		return errSecAllocate;
	}
	for (CFIndex i = 0; i < n; i++) {
		CFTypeRef d = CFArrayGetValueAtIndex((CFArrayRef)res, i);
		if (d == NULL || CFGetTypeID(d) != CFDictionaryGetTypeID()) continue;
		CFTypeRef a = CFDictionaryGetValue((CFDictionaryRef)d, kSecAttrAccount);
		if (a == NULL || CFGetTypeID(a) != CFStringGetTypeID()) continue;
		CFIndex max = CFStringGetMaximumSizeForEncoding(CFStringGetLength((CFStringRef)a), kCFStringEncodingUTF8) + 1;
		char *nb = realloc(buf, used + max);
		if (nb == NULL) {
			free(buf);
			CFRelease(res);
			return errSecAllocate;
		}
		buf = nb;
		if (!CFStringGetCString((CFStringRef)a, buf + used, max, kCFStringEncodingUTF8)) continue;
		used += (int)strlen(buf + used) + 1;
	}
	CFRelease(res);
	*out = buf;
	*len = used;
	return errSecSuccess;
}
*/
import "C"

import (
	"fmt"
	"strings"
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

func (system) Accounts(service string) ([]string, error) {
	cs := C.CString(service)
	defer C.free(unsafe.Pointer(cs))
	var buf *C.char
	var n C.int
	st := C.kc_accounts(cs, &buf, &n)
	if st == C.errSecItemNotFound {
		return nil, nil
	}
	if st != C.errSecSuccess {
		return nil, status("list", st)
	}
	defer C.free(unsafe.Pointer(buf))
	var out []string
	for _, a := range strings.Split(C.GoStringN(buf, n), "\x00") {
		if a != "" {
			out = append(out, a)
		}
	}
	return out, nil
}
