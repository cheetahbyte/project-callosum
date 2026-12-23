//go:build darwin && cgo

package platformkeys

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <Security/Security.h>

#define DICT(keys, vals) CFDictionaryCreate(NULL, keys, vals, sizeof(keys)/sizeof((keys)[0]), \
    &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks)

static CFStringRef runtime_group(void) {
    SecTaskRef task = SecTaskCreateFromSelf(NULL);
    if (!task) return NULL;
    CFTypeRef groups = SecTaskCopyValueForEntitlement(task, CFSTR("keychain-access-groups"), NULL);
    CFRelease(task);
    if (!groups) return NULL;
    CFStringRef match = NULL;
    if (CFGetTypeID(groups) == CFArrayGetTypeID()) {
        CFStringRef suffix = CFSTR(".CallosumDesktop.soma-runtime");
        for (CFIndex i = 0; i < CFArrayGetCount(groups); i++) {
            CFStringRef group = CFArrayGetValueAtIndex(groups, i);
            if (CFGetTypeID(group) == CFStringGetTypeID() &&
                CFStringGetLength(group) > CFStringGetLength(suffix) && CFStringHasSuffix(group, suffix)) {
                match = (CFStringRef)CFRetain(group);
                break;
            }
        }
    }
    CFRelease(groups);
    return match;
}

static SecKeyRef create_key(CFStringRef group, const char *tag, CFIndex len) {
    SecAccessControlRef access = SecAccessControlCreateWithFlags(NULL,
        kSecAttrAccessibleWhenUnlockedThisDeviceOnly, kSecAccessControlPrivateKeyUsage, NULL);
    if (!access) return NULL;
    CFDictionaryRef private;
    if (tag) {
        CFDataRef data = CFDataCreate(NULL, (const UInt8 *)tag, len);
        const void *keys[] = {kSecAttrIsPermanent, kSecAttrAccessControl, kSecAttrApplicationTag, kSecAttrAccessGroup};
        const void *values[] = {kCFBooleanTrue, access, data, group};
        private = DICT(keys, values);
        CFRelease(data);
    } else {
        const void *keys[] = {kSecAttrIsPermanent, kSecAttrAccessControl};
        const void *values[] = {kCFBooleanFalse, access};
        private = DICT(keys, values);
    }
    int bits = 256;
    CFNumberRef size = CFNumberCreate(NULL, kCFNumberIntType, &bits);
    const void *keys[] = {kSecAttrKeyType, kSecAttrKeySizeInBits, kSecAttrTokenID,
        kSecUseDataProtectionKeychain, kSecPrivateKeyAttrs};
    const void *values[] = {kSecAttrKeyTypeECSECPrimeRandom, size, kSecAttrTokenIDSecureEnclave,
        kCFBooleanTrue, private};
    CFDictionaryRef attrs = DICT(keys, values);
    SecKeyRef key = SecKeyCreateRandomKey(attrs, NULL);
    CFRelease(attrs);
    CFRelease(size);
    CFRelease(private);
    CFRelease(access);
    return key;
}

static OSStatus key_item(CFStringRef group, const char *tag, CFIndex len, SecKeyRef *key) {
    CFDataRef data = CFDataCreate(NULL, (const UInt8 *)tag, len);
    const void *keys[] = {kSecClass, kSecAttrKeyType, kSecAttrKeyClass, kSecAttrAccessGroup,
        kSecUseDataProtectionKeychain, kSecAttrApplicationTag, kSecAttrTokenID};
    const void *values[] = {kSecClassKey, kSecAttrKeyTypeECSECPrimeRandom, kSecAttrKeyClassPrivate, group,
        kCFBooleanTrue, data, kSecAttrTokenIDSecureEnclave};
    CFDictionaryRef attrs = DICT(keys, values);
    OSStatus status;
    if (key) {
        CFMutableDictionaryRef query = CFDictionaryCreateMutableCopy(NULL, 0, attrs);
        CFDictionarySetValue(query, kSecReturnRef, kCFBooleanTrue);
        CFTypeRef result = NULL;
        status = SecItemCopyMatching(query, &result);
        if (status == errSecSuccess) *key = (SecKeyRef)result;
        CFRelease(query);
    } else {
        status = SecItemDelete(attrs);
    }
    CFRelease(attrs);
    CFRelease(data);
    return status;
}

static CFDataRef public_bytes(SecKeyRef key) {
    SecKeyRef pub = SecKeyCopyPublicKey(key);
    if (!pub) return NULL;
    CFDataRef bytes = SecKeyCopyExternalRepresentation(pub, NULL);
    CFRelease(pub);
    return bytes;
}

static CFDataRef sign_digest(SecKeyRef key, const UInt8 *digest, CFIndex len) {
    CFDataRef data = CFDataCreate(NULL, digest, len);
    CFDataRef sig = SecKeyCreateSignature(key, kSecKeyAlgorithmECDSASignatureDigestX962SHA256, data, NULL);
    CFRelease(data);
    return sig;
}

static void release_group(CFStringRef group) { CFRelease(group); }
static void release_key(SecKeyRef key) { CFRelease(key); }
static void release_data(CFDataRef data) { CFRelease(data); }
*/
import "C"

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"unsafe"
)

const tagPrefix = "callosum.soma-runtime."

// Keys owns access to the process's Secure Enclave runtime access group.
type Keys struct{ group C.CFStringRef }

// New checks entitlement and enclave availability without persisting a key.
func New() (*Keys, error) {
	group := C.runtime_group()
	if group == 0 {
		return nil, ErrUnavailable
	}
	probe := C.create_key(group, nil, 0)
	if probe == 0 {
		C.release_group(group)
		return nil, ErrUnavailable
	}
	C.release_key(probe)
	keys := &Keys{group: group}
	runtime.AddCleanup(keys, func(group C.CFStringRef) { C.release_group(group) }, group)
	return keys, nil
}

// Create stores a new non-exportable key.
func (k *Keys) Create(ctx context.Context) (string, error) {
	if k == nil || k.group == 0 {
		return "", ErrUnavailable
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var random [16]byte
	rand.Read(random[:])
	ref := tagPrefix + hex.EncodeToString(random[:])
	key := C.create_key(k.group, tagPointer(ref), C.CFIndex(len(ref)))
	runtime.KeepAlive(k)
	if key == 0 {
		return "", ErrUnavailable
	}
	C.release_key(key)
	return ref, nil
}

func tagPointer(ref string) *C.char { return (*C.char)(unsafe.Pointer(unsafe.StringData(ref))) }

func validRef(ref string) bool {
	tag, ok := strings.CutPrefix(ref, tagPrefix)
	if !ok || len(tag) != 32 {
		return false
	}
	_, err := hex.DecodeString(tag)
	return err == nil
}

// Signer opens a runtime key and reads its P-256 public point.
func (k *Keys) Signer(ref string) (crypto.Signer, error) {
	if k == nil || k.group == 0 {
		return nil, ErrUnavailable
	}
	if !validRef(ref) {
		return nil, errors.New("invalid Soma key reference")
	}
	var key C.SecKeyRef
	status := C.key_item(k.group, tagPointer(ref), C.CFIndex(len(ref)), &key) //nolint:gocritic // cgo generates the duplicate comparison in its pointer check.
	runtime.KeepAlive(k)
	if status != C.errSecSuccess {
		return nil, itemError(status)
	}
	data := C.public_bytes(key)
	if data == 0 {
		C.release_key(key)
		return nil, ErrUnavailable
	}
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), dataBytes(data))
	if err != nil {
		C.release_key(key)
		return nil, err
	}
	signer := &enclaveSigner{key: key, pub: pub}
	runtime.AddCleanup(signer, func(key C.SecKeyRef) { C.release_key(key) }, key)
	return signer, nil
}

// Delete removes a runtime key, if present.
func (k *Keys) Delete(ref string) error {
	if k == nil || k.group == 0 {
		return ErrUnavailable
	}
	if !validRef(ref) {
		return nil
	}
	status := C.key_item(k.group, tagPointer(ref), C.CFIndex(len(ref)), nil)
	runtime.KeepAlive(k)
	switch status {
	case C.errSecSuccess, C.errSecItemNotFound:
		return nil
	default:
		return itemError(status)
	}
}

func itemError(status C.OSStatus) error {
	switch status {
	case C.errSecMissingEntitlement, C.errSecNotAvailable, C.errSecInteractionNotAllowed, C.errSecAuthFailed, C.errSecUnimplemented:
		return ErrUnavailable
	default:
		return fmt.Errorf("keychain operation failed (OSStatus %d)", status)
	}
}

type enclaveSigner struct {
	key C.SecKeyRef
	pub *ecdsa.PublicKey
}

func (s *enclaveSigner) Public() crypto.PublicKey { return s.pub }

func (s *enclaveSigner) Sign(_ io.Reader, digest []byte, opts crypto.SignerOpts) ([]byte, error) {
	if opts == nil || opts.HashFunc() != crypto.SHA256 || len(digest) != sha256.Size {
		return nil, errors.New("the Soma runtime key signs only SHA-256 digests")
	}
	sig := C.sign_digest(s.key, (*C.UInt8)(unsafe.Pointer(unsafe.SliceData(digest))), C.CFIndex(len(digest)))
	runtime.KeepAlive(s)
	if sig == 0 {
		return nil, ErrUnavailable
	}
	return dataBytes(sig), nil
}

func dataBytes(data C.CFDataRef) []byte {
	defer C.release_data(data)
	return C.GoBytes(unsafe.Pointer(C.CFDataGetBytePtr(data)), C.int(C.CFDataGetLength(data)))
}
