package hostdriver

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	wintrust            = windows.NewLazySystemDLL("wintrust.dll")
	procAcquireContext  = wintrust.NewProc("CryptCATAdminAcquireContext2")
	procReleaseContext  = wintrust.NewProc("CryptCATAdminReleaseContext")
	procCalcHash        = wintrust.NewProc("CryptCATAdminCalcHashFromFileHandle2")
	procEnumCatalog     = wintrust.NewProc("CryptCATAdminEnumCatalogFromHash")
	procReleaseCatalog  = wintrust.NewProc("CryptCATAdminReleaseCatalogContext")
	procCatalogInfo     = wintrust.NewProc("CryptCATCatalogInfoFromContext")
	procProviderData    = wintrust.NewProc("WTHelperProvDataFromStateData")
	procSignerFromChain = wintrust.NewProc("WTHelperGetProvSignerFromChain")
	procCertFromChain   = wintrust.NewProc("WTHelperGetProvCertFromChain")
	driverActionVerify  = windows.GUID{Data1: 0xF750E6C3, Data2: 0x38EE, Data3: 0x11D1, Data4: [8]byte{0x85, 0xE5, 0x00, 0xC0, 0x4F, 0xC2, 0x95, 0xEE}}
	errNotInAnyCatalog  = errors.New("in no catalog of this computer")
	catalogHashes       = []string{"SHA256", "SHA1"} // older drivers are listed by SHA-1 only
)

// catalogInfo is CATALOG_INFO.
type catalogInfo struct {
	size uint32
	file [windows.MAX_PATH]uint16
}

// catalogTrust is WINTRUST_CATALOG_INFO.
type catalogTrust struct {
	size        uint32
	version     uint32
	catalogPath *uint16
	memberTag   *uint16
	memberPath  *uint16
	memberFile  windows.Handle
	hash        *byte
	hashSize    uint32
	context     uintptr
	admin       uintptr
}

// providerCert is the start of CRYPT_PROVIDER_CERT.
type providerCert struct {
	_    uint32 // its size
	cert *windows.CertContext
}

// openUnchanging opens the file so that nobody can write, replace or remove it until it is closed.
func openUnchanging(path string) (*os.File, *uint16, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, nil, fmt.Errorf("open %s: %w", path, err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("open %s: %w", path, err)
	}
	return os.NewFile(uintptr(h), path), name, nil
}

// File hashes the file at path and asks Windows about its signature. The file cannot change from the first byte read
// to the last answer, so the hash and the signature are of the same content. The network is not asked.
func (System) File(path string) (File, error) {
	f, name, err := openUnchanging(path)
	if err != nil {
		return File{}, err
	}
	defer func() { _ = f.Close() }()
	out, err := hashFile(f, path, Signature{})
	if err != nil {
		return File{}, err
	}
	table, extra := uncovered(f, out.Size)
	out.Signature = signatureOf(name, windows.Handle(f.Fd()))
	if s := &out.Signature; s.Status == Valid {
		s.Uncovered = extra || (table && s.By == "catalog")
	}
	runtime.KeepAlive(f)
	return out, nil
}

// signatureOf looks inside the file first; only a file that carries no signature is looked up in the catalogs.
func signatureOf(name *uint16, h windows.Handle) Signature {
	info := &windows.WinTrustFileInfo{FilePath: name, File: h}
	info.Size = uint32(unsafe.Sizeof(*info))
	s := verify(windows.WTD_CHOICE_FILE, unsafe.Pointer(info), "file", name)
	if s.Status != None {
		return s
	}
	for _, alg := range catalogHashes {
		c, err := catalogSignature(name, h, alg)
		if err == nil {
			if alg == "SHA1" && c.Detail == "" {
				c.Detail = "the catalog lists the file by SHA-1"
			}
			return c
		}
		if !errors.Is(err, errNotInAnyCatalog) {
			return Signature{Status: Unknown, Detail: err.Error()}
		}
	}
	return s
}

// verify asks WinVerifyTrust and reads the signer's name from its answer. Between the two calls Windows keeps pointers to
// data and to the subject: they and what they point to (held) stay where they are until the second one is back.
func verify(choice uint32, subject unsafe.Pointer, by string, held ...any) Signature {
	data := &windows.WinTrustData{
		UIChoice: windows.WTD_UI_NONE, RevocationChecks: windows.WTD_REVOKE_NONE, UnionChoice: choice,
		FileOrCatalogOrBlobOrSgnrOrCert: subject, StateAction: windows.WTD_STATEACTION_VERIFY,
		ProvFlags: windows.WTD_CACHE_ONLY_URL_RETRIEVAL,
	}
	data.Size = uint32(unsafe.Sizeof(*data))
	var pin runtime.Pinner
	defer pin.Unpin()
	pin.Pin(data)
	pin.Pin(subject)
	for _, p := range held {
		pin.Pin(p)
	}
	err := windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, data)
	s := judge(err)
	if s.Status != None && s.Status != Unknown {
		s.By, s.Signer = by, signerOf(data.StateData)
	}
	data.StateAction = windows.WTD_STATEACTION_CLOSE
	_ = windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, data)
	return s
}

// judge turns the answer of WinVerifyTrust into a status. An answer it does not know is Unknown.
func judge(err error) Signature {
	if err == nil {
		return Signature{Status: Valid}
	}
	var code windows.Errno
	if !errors.As(err, &code) {
		return Signature{Status: Unknown, Detail: err.Error()}
	}
	s := Signature{Status: Unknown, Detail: strings.TrimSpace(err.Error())}
	switch windows.Handle(code) {
	case windows.TRUST_E_NOSIGNATURE, windows.TRUST_E_SUBJECT_FORM_UNKNOWN, windows.TRUST_E_PROVIDER_UNKNOWN:
		return Signature{Status: None}
	case windows.CERT_E_UNTRUSTEDROOT, windows.CERT_E_UNTRUSTEDTESTROOT, windows.CERT_E_CHAINING, windows.CERT_E_UNTRUSTEDCA, windows.TRUST_E_SUBJECT_NOT_TRUSTED:
		s.Status = Untrusted
	case windows.TRUST_E_BAD_DIGEST, windows.TRUST_E_MALFORMED_SIGNATURE, windows.TRUST_E_CERT_SIGNATURE, windows.TRUST_E_COUNTER_SIGNER,
		windows.TRUST_E_TIME_STAMP, windows.TRUST_E_NO_SIGNER_CERT, windows.TRUST_E_BASIC_CONSTRAINTS, windows.TRUST_E_EXPLICIT_DISTRUST,
		windows.CERT_E_EXPIRED, windows.CERT_E_REVOKED, windows.CERT_E_WRONG_USAGE, windows.CERT_E_PURPOSE, windows.CERT_E_MALFORMED,
		windows.CERT_E_CRITICAL, windows.CERT_E_ROLE, windows.CERT_E_VALIDITYPERIODNESTING, windows.CERT_E_PATHLENCONST, windows.CERT_E_ISSUERCHAINING:
		s.Status = Invalid
	}
	return s
}

// signerOf is the name in the signer's certificate, "" when Windows does not say.
func signerOf(state windows.Handle) string {
	p, _, _ := procProviderData.Call(uintptr(state))
	if p == 0 {
		return ""
	}
	signer, _, _ := procSignerFromChain.Call(p, 0, 0, 0)
	if signer == 0 {
		return ""
	}
	r, _, _ := procCertFromChain.Call(signer, 0)
	if r == 0 {
		return ""
	}
	pc := *(**providerCert)(unsafe.Pointer(&r)) // memory of Windows, valid until the state is closed
	if pc.cert == nil {
		return ""
	}
	buf := make([]uint16, 512)
	windows.CertGetNameString(pc.cert, windows.CERT_NAME_SIMPLE_DISPLAY_TYPE, 0, nil, &buf[0], uint32(len(buf)))
	return windows.UTF16ToString(buf)
}

// catalogSignature finds the catalog that lists the content of the file and verifies the file against it.
func catalogSignature(name *uint16, h windows.Handle, alg string) (Signature, error) {
	algName, err := windows.UTF16PtrFromString(alg)
	if err != nil {
		return Signature{}, err
	}
	var admin uintptr
	if r, _, e := procAcquireContext.Call(uintptr(unsafe.Pointer(&admin)), uintptr(unsafe.Pointer(&driverActionVerify)), uintptr(unsafe.Pointer(algName)), 0, 0); r == 0 {
		return Signature{}, fmt.Errorf("catalogs of Windows: %w", e)
	}
	defer func() { _, _, _ = procReleaseContext.Call(admin, 0) }()
	hash := make([]byte, 64)
	size := uint32(len(hash))
	if r, _, e := procCalcHash.Call(admin, uintptr(h), uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&hash[0])), 0); r == 0 {
		return Signature{}, fmt.Errorf("catalog hash: %w", e)
	}
	hash = hash[:size]
	cat, _, e := procEnumCatalog.Call(admin, uintptr(unsafe.Pointer(&hash[0])), uintptr(size), 0, 0)
	if cat == 0 {
		if errors.Is(e, windows.ERROR_NOT_FOUND) {
			return Signature{}, errNotInAnyCatalog
		}
		return Signature{}, fmt.Errorf("search the catalogs: %w", e)
	}
	defer func() { _, _, _ = procReleaseCatalog.Call(admin, cat, 0) }()
	ci := catalogInfo{}
	ci.size = uint32(unsafe.Sizeof(ci))
	if r, _, e := procCatalogInfo.Call(cat, uintptr(unsafe.Pointer(&ci)), 0); r == 0 {
		return Signature{}, fmt.Errorf("catalog: %w", e)
	}
	tag, err := windows.UTF16PtrFromString(strings.ToUpper(hex.EncodeToString(hash)))
	if err != nil {
		return Signature{}, err
	}
	t := &catalogTrust{catalogPath: &ci.file[0], memberTag: tag, memberPath: name, memberFile: h, hash: &hash[0], hashSize: size, admin: admin}
	t.size = uint32(unsafe.Sizeof(*t))
	return verify(windows.WTD_CHOICE_CATALOG, unsafe.Pointer(t), "catalog", name, tag, &hash[0], &ci), nil
}
