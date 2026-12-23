//go:build windows

package peerproc

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	iphlpapi                = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetExtendedTcpTable = iphlpapi.NewProc("GetExtendedTcpTable")

	wintrust                                 = windows.NewLazySystemDLL("wintrust.dll")
	procCryptCATAdminAcquireContext2         = wintrust.NewProc("CryptCATAdminAcquireContext2")
	procCryptCATAdminCalcHashFromFileHandle2 = wintrust.NewProc("CryptCATAdminCalcHashFromFileHandle2")
	procCryptCATAdminEnumCatalogFromHash     = wintrust.NewProc("CryptCATAdminEnumCatalogFromHash")
	procCryptCATCatalogInfoFromContext       = wintrust.NewProc("CryptCATCatalogInfoFromContext")
	procCryptCATAdminReleaseCatalogContext   = wintrust.NewProc("CryptCATAdminReleaseCatalogContext")
	procCryptCATAdminReleaseContext          = wintrust.NewProc("CryptCATAdminReleaseContext")
	procWTHelperProvDataFromStateData        = wintrust.NewProc("WTHelperProvDataFromStateData")
	procWTHelperGetProvSignerFromChain       = wintrust.NewProc("WTHelperGetProvSignerFromChain")
)

const (
	afInet               = 2
	afInet6              = 23
	tcpTableOwnerPIDAll  = 5
	tcpRowV4Size         = 24 // MIB_TCPROW_OWNER_PID
	tcpRowV6Size         = 56 // MIB_TCP6ROW_OWNER_PID
	stillActive          = 259
	errInsufficientBuf   = windows.ERROR_INSUFFICIENT_BUFFER
	maxCatalogPathLength = windows.MAX_PATH
)

// tcpTable returns the raw rows of the TCP table of one address family (GetExtendedTcpTable,
// TCP_TABLE_OWNER_PID_ALL) and the row count.
func tcpTable(family uint32) ([]byte, int, error) {
	size := uint32(64 << 10)
	for range 8 {
		buf := make([]byte, size)
		r, _, _ := procGetExtendedTcpTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0,
			uintptr(family), tcpTableOwnerPIDAll, 0)
		switch windows.Errno(r) {
		case 0:
			if len(buf) < 4 {
				return nil, 0, ErrUnknown
			}
			return buf, int(binary.LittleEndian.Uint32(buf)), nil
		case errInsufficientBuf:
			size += 16 << 10 // the table may grow between the two calls
			continue
		default:
			return nil, 0, windows.Errno(r)
		}
	}
	return nil, 0, ErrUnknown
}

// findPID returns the pid owning the TCP socket (laddr:lport -> faddr:fport), or -1 (also
// when more than one row matches). Addresses and ports in the table are in network order.
func findPID(laddr net.IP, lport int, faddr net.IP, fport int) int {
	v4 := laddr.To4() != nil
	if v4 != (faddr.To4() != nil) {
		return -1
	}
	family, rowSize := uint32(afInet), tcpRowV4Size
	if !v4 {
		family, rowSize = afInet6, tcpRowV6Size
	}
	buf, n, err := tcpTable(family)
	if err != nil {
		return -1
	}
	port := func(b []byte) int { return int(binary.BigEndian.Uint16(b)) }
	found, count := -1, 0
	for i := 0; i < n; i++ {
		off := 4 + i*rowSize
		if off+rowSize > len(buf) {
			break
		}
		row := buf[off : off+rowSize]
		var la, fa []byte
		var lp, fp, pid int
		if v4 {
			// dwState, dwLocalAddr, dwLocalPort, dwRemoteAddr, dwRemotePort, dwOwningPid
			la, lp, fa, fp = row[4:8], port(row[8:12]), row[12:16], port(row[16:20])
			pid = int(binary.LittleEndian.Uint32(row[20:24]))
			if !net.IP(la).Equal(laddr.To4()) || !net.IP(fa).Equal(faddr.To4()) {
				continue
			}
		} else {
			// ucLocalAddr[16], dwLocalScopeId, dwLocalPort, ucRemoteAddr[16], dwRemoteScopeId,
			// dwRemotePort, dwState, dwOwningPid
			la, lp, fa, fp = row[0:16], port(row[20:24]), row[24:40], port(row[44:48])
			pid = int(binary.LittleEndian.Uint32(row[52:56]))
			if !net.IP(la).Equal(laddr.To16()) || !net.IP(fa).Equal(faddr.To16()) {
				continue
			}
		}
		if lp != lport || fp != fport {
			continue
		}
		if pid != found {
			count++
		}
		found = pid
	}
	if count != 1 || found <= 4 { // 0: System Idle, 4: System
		return -1
	}
	return found
}

// identify finds the client socket's process and checks its Authenticode signature.
//
// The process handle is held for the whole check, so its pid cannot be reused meanwhile; the
// creation time is still compared before and after, and the socket's owner is looked up
// again afterwards. Windows does not say whether a socket handle was duplicated into another
// process (see the package doc), and the table names the process that created the socket.
func identify(clientIP net.IP, clientPort int, serverIP net.IP, serverPort int) (Info, error) {
	pid := findPID(clientIP, clientPort, serverIP, serverPort)
	if pid <= 0 {
		return Info{}, ErrUnknown
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return Info{}, ErrUnknown
	}
	defer windows.CloseHandle(h)
	t1, ok := createdAt(h)
	if !ok {
		return Info{}, ErrUnknown
	}
	path, err := imagePath(h)
	if err != nil {
		return Info{}, ErrUnknown
	}
	info := Info{PID: pid, Path: path}
	info.Trust, info.Signer = classifyWindows(checkSignature(path), path, systemRoot())
	info.GenericTool = genericFor(info.Path, info.Trust)
	var code uint32
	if t2, ok := createdAt(h); !ok || t2 != t1 || windows.GetExitCodeProcess(h, &code) != nil || code != stillActive {
		return Info{}, ErrUnknown // the process exited meanwhile
	}
	if findPID(clientIP, clientPort, serverIP, serverPort) != pid {
		return Info{}, ErrUnknown // the socket changed hands (or closed) meanwhile
	}
	return info, nil
}

func createdAt(h windows.Handle) (windows.Filetime, bool) {
	var c, e, k, u windows.Filetime
	if err := windows.GetProcessTimes(h, &c, &e, &k, &u); err != nil {
		return windows.Filetime{}, false
	}
	return c, true
}

func imagePath(h windows.Handle) (string, error) {
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return "", err
	}
	return windows.UTF16ToString(buf[:n]), nil
}

// systemRoot is the Windows directory (C:\Windows), from the system rather than %SystemRoot%,
// which the user's environment could change.
func systemRoot() string {
	if d, err := windows.GetSystemWindowsDirectory(); err == nil && d != "" {
		return d
	}
	return os.Getenv("SystemRoot")
}

// cryptProviderSgnr and cryptProviderCert are the leading fields of CRYPT_PROVIDER_SGNR and
// CRYPT_PROVIDER_CERT (wintrust.h).
type cryptProviderSgnr struct {
	cbStruct     uint32
	verifyAsOf   windows.Filetime
	csCertChain  uint32
	pasCertChain *cryptProviderCert
}

type cryptProviderCert struct {
	cbStruct uint32
	pCert    *windows.CertContext
}

// winTrustCatalogInfo is WINTRUST_CATALOG_INFO.
type winTrustCatalogInfo struct {
	cbStruct             uint32
	dwCatalogVersion     uint32
	pcwszCatalogFilePath *uint16
	pcwszMemberTag       *uint16
	pcwszMemberFilePath  *uint16
	hMemberFile          windows.Handle
	pbCalculatedFileHash *byte
	cbCalculatedFileHash uint32
	pcCatalogContext     uintptr
	hCatAdmin            windows.Handle
}

// catalogInfo is CATALOG_INFO.
type catalogInfo struct {
	cbStruct       uint32
	wszCatalogFile [maxCatalogPathLength]uint16
}

// verify runs WinVerifyTrust (Authenticode policy, no UI, no network: revocation is not
// checked and only cached URLs are used) and names the signer of a verified signature.
func verify(choice uint32, subject unsafe.Pointer) (signer string, err error) {
	data := &windows.WinTrustData{
		Size:                            uint32(unsafe.Sizeof(windows.WinTrustData{})),
		UIChoice:                        windows.WTD_UI_NONE,
		RevocationChecks:                windows.WTD_REVOKE_NONE,
		UnionChoice:                     choice,
		FileOrCatalogOrBlobOrSgnrOrCert: subject,
		StateAction:                     windows.WTD_STATEACTION_VERIFY,
		ProvFlags:                       windows.WTD_REVOCATION_CHECK_NONE | windows.WTD_CACHE_ONLY_URL_RETRIEVAL,
	}
	err = windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, data)
	if err == nil {
		signer = signerName(data.StateData)
	}
	data.StateAction = windows.WTD_STATEACTION_CLOSE
	_ = windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, data)
	return signer, err
}

// signerName is the simple display name (usually the CN) of the verified signature's leaf
// certificate, from WinVerifyTrust's state.
func signerName(state windows.Handle) string {
	if state == 0 {
		return ""
	}
	prov, _, _ := procWTHelperProvDataFromStateData.Call(uintptr(state))
	if prov == 0 {
		return ""
	}
	r, _, _ := procWTHelperGetProvSignerFromChain.Call(prov, 0, 0, 0)
	if r == 0 {
		return ""
	}
	sgnr := *(**cryptProviderSgnr)(unsafe.Pointer(&r))
	if sgnr.csCertChain == 0 || sgnr.pasCertChain == nil || sgnr.pasCertChain.pCert == nil {
		return ""
	}
	buf := make([]uint16, 256)
	n := windows.CertGetNameString(sgnr.pasCertChain.pCert, windows.CERT_NAME_SIMPLE_DISPLAY_TYPE, 0, nil, &buf[0], uint32(len(buf)))
	if n <= 1 {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

func isNoSignature(err error) bool {
	var e windows.Errno
	if !errors.As(err, &e) {
		return false
	}
	switch uint32(e) {
	case uint32(windows.TRUST_E_NOSIGNATURE), uint32(windows.TRUST_E_SUBJECT_FORM_UNKNOWN), uint32(windows.TRUST_E_PROVIDER_UNKNOWN):
		return true
	}
	return false
}

// checkSignature checks path's embedded Authenticode signature and, if it has none, whether
// a signed system catalog lists the file's hash (most Windows binaries are catalog-signed).
func checkSignature(path string) winSigCheck {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return winSigCheck{}
	}
	f, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return winSigCheck{}
	}
	defer windows.CloseHandle(f)
	fi := windows.WinTrustFileInfo{Size: uint32(unsafe.Sizeof(windows.WinTrustFileInfo{})), FilePath: p, File: f}
	signer, err := verify(windows.WTD_CHOICE_FILE, unsafe.Pointer(&fi))
	if err == nil {
		return winSigCheck{ok: true, signed: true, trusted: true, signer: signer}
	}
	if !isNoSignature(err) {
		return winSigCheck{ok: true, signed: true} // signed, but broken or not trusted
	}
	if c, found := checkCatalog(p, f, "SHA256"); found {
		return c
	}
	if c, found := checkCatalog(p, f, ""); found { // SHA-1 catalogs (older systems)
		return c
	}
	return winSigCheck{ok: true}
}

// checkCatalog looks up the file's hash (hashAlg, "" for the default SHA-1) in the system
// catalogs and verifies the catalog that lists it. found is false if no catalog lists it.
func checkCatalog(path *uint16, f windows.Handle, hashAlg string) (c winSigCheck, found bool) {
	var alg *uint16
	if hashAlg != "" {
		alg, _ = windows.UTF16PtrFromString(hashAlg)
	}
	var admin windows.Handle
	if r, _, _ := procCryptCATAdminAcquireContext2.Call(uintptr(unsafe.Pointer(&admin)), 0, uintptr(unsafe.Pointer(alg)), 0, 0); r == 0 {
		return winSigCheck{}, false
	}
	defer procCryptCATAdminReleaseContext.Call(uintptr(admin), 0)
	if _, err := windows.Seek(f, 0, 0); err != nil {
		return winSigCheck{}, false
	}
	var size uint32
	procCryptCATAdminCalcHashFromFileHandle2.Call(uintptr(admin), uintptr(f), uintptr(unsafe.Pointer(&size)), 0, 0)
	if size == 0 || size > 128 {
		return winSigCheck{}, false
	}
	hash := make([]byte, size)
	if r, _, _ := procCryptCATAdminCalcHashFromFileHandle2.Call(uintptr(admin), uintptr(f), uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&hash[0])), 0); r == 0 {
		return winSigCheck{}, false
	}
	cat, _, _ := procCryptCATAdminEnumCatalogFromHash.Call(uintptr(admin), uintptr(unsafe.Pointer(&hash[0])), uintptr(size), 0, 0)
	if cat == 0 {
		return winSigCheck{}, false
	}
	defer procCryptCATAdminReleaseCatalogContext.Call(uintptr(admin), cat, 0)
	ci := catalogInfo{cbStruct: uint32(unsafe.Sizeof(catalogInfo{}))}
	if r, _, _ := procCryptCATCatalogInfoFromContext.Call(cat, uintptr(unsafe.Pointer(&ci)), 0); r == 0 {
		return winSigCheck{ok: true, signed: true}, true
	}
	tag, _ := windows.UTF16PtrFromString(strings.ToUpper(hex.EncodeToString(hash)))
	wci := winTrustCatalogInfo{
		cbStruct:             uint32(unsafe.Sizeof(winTrustCatalogInfo{})),
		pcwszCatalogFilePath: &ci.wszCatalogFile[0],
		pcwszMemberTag:       tag,
		pcwszMemberFilePath:  path,
		hMemberFile:          f,
		pbCalculatedFileHash: &hash[0],
		cbCalculatedFileHash: size,
		hCatAdmin:            admin,
	}
	signer, err := verify(windows.WTD_CHOICE_CATALOG, unsafe.Pointer(&wci))
	if err != nil {
		return winSigCheck{ok: true, signed: true}, true
	}
	return winSigCheck{ok: true, signed: true, trusted: true, signer: signer}, true
}

// trustOfPath checks the signature of the executable at path (tests).
func trustOfPath(path string) (Trust, string) {
	return classifyWindows(checkSignature(path), path, systemRoot())
}
