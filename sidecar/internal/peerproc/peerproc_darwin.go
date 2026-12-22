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

// find_pid returns the pid owning a TCP socket whose local port is lport and foreign port is
// fport, or -1. Only processes this user may inspect are searched.
static int find_pid(int lport, int fport) {
	int n = proc_listallpids(NULL, 0);
	if (n <= 0) return -1;
	int cap = n + 64;
	pid_t *pids = malloc(sizeof(pid_t) * cap);
	n = proc_listallpids(pids, sizeof(pid_t) * cap);
	int found = -1;
	for (int i = 0; i < n && found < 0; i++) {
		pid_t pid = pids[i];
		int sz = proc_pidinfo(pid, PROC_PIDLISTFDS, 0, NULL, 0);
		if (sz <= 0) continue;
		struct proc_fdinfo *fds = malloc(sz);
		sz = proc_pidinfo(pid, PROC_PIDLISTFDS, 0, fds, sz);
		int nf = sz / (int)PROC_PIDLISTFD_SIZE;
		for (int j = 0; j < nf; j++) {
			if (fds[j].proc_fdtype != PROX_FDTYPE_SOCKET) continue;
			struct socket_fdinfo si;
			int r = proc_pidfdinfo(pid, fds[j].proc_fd, PROC_PIDFDSOCKETINFO, &si, PROC_PIDFDSOCKETINFO_SIZE);
			if (r < (int)PROC_PIDFDSOCKETINFO_SIZE) continue;
			if (si.psi.soi_kind != SOCKINFO_TCP) continue;
			struct in_sockinfo *in = &si.psi.soi_proto.pri_tcp.tcpsi_ini;
			if (ntohs((uint16_t)in->insi_lport) == lport && ntohs((uint16_t)in->insi_fport) == fport) {
				found = pid;
				break;
			}
		}
		free(fds);
	}
	free(pids);
	return found;
}

static int pid_path(int pid, char *buf, int len) {
	return proc_pidpath(pid, buf, (uint32_t)len);
}

static void cfcopy(CFTypeRef v, char *buf, int len) {
	buf[0] = 0;
	if (v != NULL && CFGetTypeID(v) == CFStringGetTypeID()) {
		CFStringGetCString((CFStringRef)v, buf, len, kCFStringEncodingUTF8);
	}
}

// sign_info fills the signer summary, team id and identifier of pid's code; *valid is 1 if
// the signature checks out.
static OSStatus sign_info(int pid, char *signer, char *team, char *ident, int len, int *valid) {
	signer[0] = team[0] = ident[0] = 0;
	*valid = 0;
	CFNumberRef p = CFNumberCreate(NULL, kCFNumberIntType, &pid);
	const void *k[] = {kSecGuestAttributePid};
	const void *v[] = {p};
	CFDictionaryRef attrs = CFDictionaryCreate(NULL, k, v, 1, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	SecCodeRef code = NULL;
	OSStatus st = SecCodeCopyGuestWithAttributes(NULL, attrs, kSecCSDefaultFlags, &code);
	CFRelease(attrs);
	CFRelease(p);
	if (st != errSecSuccess) return st;
	*valid = SecCodeCheckValidity(code, kSecCSDefaultFlags, NULL) == errSecSuccess;
	CFDictionaryRef info = NULL;
	st = SecCodeCopySigningInformation((SecStaticCodeRef)code, kSecCSSigningInformation, &info);
	if (st == errSecSuccess && info != NULL) {
		cfcopy(CFDictionaryGetValue(info, kSecCodeInfoTeamIdentifier), team, len);
		cfcopy(CFDictionaryGetValue(info, kSecCodeInfoIdentifier), ident, len);
		CFArrayRef certs = CFDictionaryGetValue(info, kSecCodeInfoCertificates);
		if (certs != NULL && CFArrayGetCount(certs) > 0) {
			SecCertificateRef leaf = (SecCertificateRef)CFArrayGetValueAtIndex(certs, 0);
			CFStringRef s = SecCertificateCopySubjectSummary(leaf);
			if (s != NULL) {
				cfcopy(s, signer, len);
				CFRelease(s);
			}
		}
		CFRelease(info);
	}
	CFRelease(code);
	return errSecSuccess;
}
*/
import "C"

import "unsafe"

func identify(clientPort, serverPort int) (Info, error) {
	pid := int(C.find_pid(C.int(clientPort), C.int(serverPort)))
	if pid <= 0 {
		return Info{}, ErrUnknown
	}
	info := Info{PID: pid}
	buf := (*C.char)(C.malloc(4096))
	defer C.free(unsafe.Pointer(buf))
	if C.pid_path(C.int(pid), buf, 4096) > 0 {
		info.Path = C.GoString(buf)
		info.App = appBundle(info.Path)
	}
	const n = 512
	signer, team, ident := (*C.char)(C.malloc(n)), (*C.char)(C.malloc(n)), (*C.char)(C.malloc(n))
	defer C.free(unsafe.Pointer(signer))
	defer C.free(unsafe.Pointer(team))
	defer C.free(unsafe.Pointer(ident))
	var valid C.int
	if C.sign_info(C.int(pid), signer, team, ident, n, &valid) == 0 {
		info.Signer, info.TeamID, info.Identifier = C.GoString(signer), C.GoString(team), C.GoString(ident)
		// A valid signature with a certificate chain: a Developer ID or App Store team, or
		// Apple itself (platform binaries have no team id). Ad-hoc signatures have no chain.
		info.Signed = valid == 1 && info.Signer != ""
	}
	return info, nil
}
