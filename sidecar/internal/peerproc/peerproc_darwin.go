//go:build darwin && cgo

package peerproc

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <stdlib.h>
#include <string.h>
#include <libproc.h>
#include <sys/proc_info.h>
#include <arpa/inet.h>
#include <Security/Security.h>
#include <CoreFoundation/CoreFoundation.h>

// addr_eq compares a socket address with a 16-byte IPv6 or IPv4-mapped address.
static int addr_eq(const struct in_sockinfo *in, int foreign, const unsigned char *want, int v4) {
	if (v4) {
		if (!(in->insi_vflag & INI_IPV4)) return 0;
		const struct in_addr *a = foreign ? &in->insi_faddr.ina_46.i46a_addr4 : &in->insi_laddr.ina_46.i46a_addr4;
		return memcmp(&a->s_addr, want + 12, 4) == 0;
	}
	if (!(in->insi_vflag & INI_IPV6)) return 0;
	const struct in6_addr *a = foreign ? &in->insi_faddr.ina_6 : &in->insi_laddr.ina_6;
	return memcmp(a, want, 16) == 0;
}

// find_pid returns the pid owning the TCP socket (laddr:lport -> faddr:fport), or -1 (also
// when more than one process holds it, e.g. after fork). Only processes this user may
// inspect are searched.
static int find_pid(const unsigned char *laddr, int lport, const unsigned char *faddr, int fport, int v4) {
	int n = proc_listallpids(NULL, 0);
	if (n <= 0) return -1;
	int cap = n + 64;
	pid_t *pids = malloc(sizeof(pid_t) * cap);
	if (pids == NULL) return -1;
	n = proc_listallpids(pids, sizeof(pid_t) * cap);
	if (n > cap) n = cap;
	int found = -1, count = 0;
	for (int i = 0; i < n; i++) {
		pid_t pid = pids[i];
		int sz = proc_pidinfo(pid, PROC_PIDLISTFDS, 0, NULL, 0);
		if (sz <= 0) continue;
		struct proc_fdinfo *fds = malloc(sz);
		if (fds == NULL) continue;
		sz = proc_pidinfo(pid, PROC_PIDLISTFDS, 0, fds, sz);
		if (sz <= 0) {
			free(fds);
			continue;
		}
		int nf = sz / (int)PROC_PIDLISTFD_SIZE;
		for (int j = 0; j < nf; j++) {
			if (fds[j].proc_fdtype != PROX_FDTYPE_SOCKET) continue;
			struct socket_fdinfo si;
			int r = proc_pidfdinfo(pid, fds[j].proc_fd, PROC_PIDFDSOCKETINFO, &si, PROC_PIDFDSOCKETINFO_SIZE);
			if (r < (int)PROC_PIDFDSOCKETINFO_SIZE) continue;
			if (si.psi.soi_kind != SOCKINFO_TCP) continue;
			struct in_sockinfo *in = &si.psi.soi_proto.pri_tcp.tcpsi_ini;
			if (ntohs((uint16_t)in->insi_lport) == lport && ntohs((uint16_t)in->insi_fport) == fport &&
				addr_eq(in, 0, laddr, v4) && addr_eq(in, 1, faddr, v4)) {
				if (found != pid) count++;
				found = pid;
				break;
			}
		}
		free(fds);
	}
	free(pids);
	return count == 1 ? found : -1;
}

static int pid_path(int pid, char *buf, int len) {
	return proc_pidpath(pid, buf, (uint32_t)len);
}

// start_time identifies one incarnation of pid (pids are reused): seconds and microseconds.
static int start_time(int pid, unsigned long long *sec, unsigned long long *usec) {
	struct proc_bsdinfo bi;
	if (proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &bi, PROC_PIDTBSDINFO_SIZE) != PROC_PIDTBSDINFO_SIZE) return -1;
	*sec = bi.pbi_start_tvsec;
	*usec = bi.pbi_start_tvusec;
	return 0;
}

static void cfcopy(CFTypeRef v, char *buf, int len) {
	buf[0] = 0;
	if (v != NULL && CFGetTypeID(v) == CFStringGetTypeID()) {
		if (!CFStringGetCString((CFStringRef)v, buf, len, kCFStringEncodingUTF8)) buf[0] = 0;
	}
}

// satisfies checks code's signature (integrity and anchor) against a requirement string.
static int satisfies(SecCodeRef code, const char *req) {
	CFStringRef s = CFStringCreateWithCString(NULL, req, kCFStringEncodingUTF8);
	if (s == NULL) return 0;
	SecRequirementRef r = NULL;
	OSStatus st = SecRequirementCreateWithString(s, kSecCSDefaultFlags, &r);
	CFRelease(s);
	if (st != errSecSuccess || r == NULL) return 0;
	st = SecCodeCheckValidity(code, kSecCSDefaultFlags, r);
	CFRelease(r);
	return st == errSecSuccess;
}

// Developer ID (leaf 6.1.13 under intermediate 6.2.6) or Mac App Store (leaf 6.1.9).
static const char *DEVELOPER_ID =
	"anchor apple generic and (certificate leaf[field.1.2.840.113635.100.6.1.9] or "
	"(certificate 1[field.1.2.840.113635.100.6.2.6] and certificate leaf[field.1.2.840.113635.100.6.1.13]))";

// sign_info fills the raw checks for pid's code. Returns 0 if the code object was found.
static int sign_info(int pid, int *signedp, int *apple, int *devid, char *signer, char *team, int len) {
	signer[0] = team[0] = 0;
	*signedp = *apple = *devid = 0;
	CFNumberRef p = CFNumberCreate(NULL, kCFNumberIntType, &pid);
	if (p == NULL) return -1;
	const void *k[] = {kSecGuestAttributePid};
	const void *v[] = {p};
	CFDictionaryRef attrs = CFDictionaryCreate(NULL, k, v, 1, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	CFRelease(p);
	if (attrs == NULL) return -1;
	SecCodeRef code = NULL;
	OSStatus st = SecCodeCopyGuestWithAttributes(NULL, attrs, kSecCSDefaultFlags, &code);
	CFRelease(attrs);
	if (st != errSecSuccess || code == NULL) return -1;
	st = SecCodeCheckValidity(code, kSecCSDefaultFlags, NULL);
	*signedp = st != errSecCSUnsigned;
	if (*signedp) {
		*apple = satisfies(code, "anchor apple");
		*devid = !*apple && satisfies(code, DEVELOPER_ID);
	}
	if (*devid) {
		CFDictionaryRef info = NULL;
		if (SecCodeCopySigningInformation((SecStaticCodeRef)code, kSecCSSigningInformation, &info) == errSecSuccess && info != NULL) {
			cfcopy(CFDictionaryGetValue(info, kSecCodeInfoTeamIdentifier), team, len);
			CFArrayRef certs = CFDictionaryGetValue(info, kSecCodeInfoCertificates);
			if (certs != NULL && CFGetTypeID(certs) == CFArrayGetTypeID() && CFArrayGetCount(certs) > 0) {
				CFStringRef s = SecCertificateCopySubjectSummary((SecCertificateRef)CFArrayGetValueAtIndex(certs, 0));
				if (s != NULL) {
					cfcopy(s, signer, len);
					CFRelease(s);
				}
			}
			CFRelease(info);
		}
	}
	CFRelease(code);
	return 0;
}
*/
import "C"

import (
	"net"
	"unsafe"
)

func ip16(ip net.IP) (*C.uchar, bool) {
	b := ip.To16()
	return (*C.uchar)(C.CBytes(b)), ip.To4() != nil
}

// identify finds the client socket's process and checks its signature.
//
// The signature is looked up by pid, not audit token: macOS has no public API that gives
// another process's audit token without its task port. To narrow the pid-reuse race the
// process start time is read before and after the checks, and the socket's owner is looked
// up again afterwards; a change of either gives ErrUnknown. (See the package doc for
// descriptors handed from one process to another.)
func identify(clientIP net.IP, clientPort int, serverIP net.IP, serverPort int) (Info, error) {
	la, v4 := ip16(clientIP)
	fa, v4b := ip16(serverIP)
	defer C.free(unsafe.Pointer(la))
	defer C.free(unsafe.Pointer(fa))
	if v4 != v4b {
		return Info{}, ErrUnknown
	}
	cv4 := C.int(0)
	if v4 {
		cv4 = 1
	}
	pid := int(C.find_pid(la, C.int(clientPort), fa, C.int(serverPort), cv4))
	if pid <= 0 {
		return Info{}, ErrUnknown
	}
	var s1, u1, s2, u2 C.ulonglong
	if C.start_time(C.int(pid), &s1, &u1) != 0 {
		return Info{}, ErrUnknown
	}
	info := Info{PID: pid}
	buf := (*C.char)(C.malloc(4096))
	if buf == nil {
		return Info{}, ErrUnknown
	}
	defer C.free(unsafe.Pointer(buf))
	if C.pid_path(C.int(pid), buf, 4096) <= 0 {
		return Info{}, ErrUnknown
	}
	info.Path = C.GoString(buf)
	info.App = appBundle(info.Path)
	const n = 512
	signer, team := (*C.char)(C.malloc(n)), (*C.char)(C.malloc(n))
	if signer == nil || team == nil {
		C.free(unsafe.Pointer(signer))
		C.free(unsafe.Pointer(team))
		return Info{}, ErrUnknown
	}
	defer C.free(unsafe.Pointer(signer))
	defer C.free(unsafe.Pointer(team))
	var signed, apple, devid C.int
	c := sigCheck{ok: C.sign_info(C.int(pid), &signed, &apple, &devid, signer, team, n) == 0}
	if c.ok {
		c.signed, c.appleAnchor, c.developerID = signed == 1, apple == 1, devid == 1
		c.signer, c.teamID = C.GoString(signer), C.GoString(team)
	}
	info.Trust, info.Signer, info.TeamID = classify(c)
	info.GenericTool = genericFor(info.Path, info.Trust)
	if C.start_time(C.int(pid), &s2, &u2) != 0 || s1 != s2 || u1 != u2 {
		return Info{}, ErrUnknown // the pid now names another process
	}
	if int(C.find_pid(la, C.int(clientPort), fa, C.int(serverPort), cv4)) != pid {
		return Info{}, ErrUnknown // the socket changed hands (or is now shared) meanwhile
	}
	return info, nil
}

// trustOfPID checks the signature of pid (tests).
func trustOfPID(pid int) Trust {
	const n = 512
	signer, team := (*C.char)(C.malloc(n)), (*C.char)(C.malloc(n))
	defer C.free(unsafe.Pointer(signer))
	defer C.free(unsafe.Pointer(team))
	var signed, apple, devid C.int
	c := sigCheck{ok: C.sign_info(C.int(pid), &signed, &apple, &devid, signer, team, n) == 0}
	if c.ok {
		c.signed, c.appleAnchor, c.developerID = signed == 1, apple == 1, devid == 1
		c.teamID = C.GoString(team)
	}
	t, _, _ := classify(c)
	return t
}
