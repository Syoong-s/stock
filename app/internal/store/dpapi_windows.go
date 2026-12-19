package store

import (
	"encoding/base64"
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// DPAPI intentionally uses user scope, never CRYPTPROTECT_LOCAL_MACHINE.
type DPAPI struct{}

// protect binds a credential to both the Windows profile and recipient.
func protect(input []byte, endpoint string, encrypt bool) ([]byte, error) {
	if len(input) == 0 || len(input) > 65536 || endpoint == "" {
		return nil, errors.New("密钥为空或格式异常")
	}
	salt := []byte("Guanwei/v1/" + endpoint)
	in := windows.DataBlob{Size: uint32(len(input)), Data: &input[0]}
	entropy := windows.DataBlob{Size: uint32(len(salt)), Data: &salt[0]}
	var out windows.DataBlob
	var err error
	if encrypt {
		err = windows.CryptProtectData(&in, nil, &entropy, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, &entropy, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil || out.Data == nil {
		return nil, errors.New("Windows 密钥保护操作失败，请重新输入密钥")
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	buf := unsafe.Slice(out.Data, int(out.Size))
	result := append([]byte(nil), buf...)
	clear(buf)
	return result, nil
}

// Seal encodes only the protected buffer for persistence.
func (DPAPI) Seal(secret, endpoint string) (string, error) {
	in := []byte(secret)
	defer clear(in)
	buf, err := protect(in, endpoint, true)
	return base64.StdEncoding.EncodeToString(buf), err
}

// Open decrypts on demand immediately before a user-approved API call.
func (DPAPI) Open(ciphertext, endpoint string) (string, error) {
	buf, err := base64.StdEncoding.DecodeString(ciphertext)
	if err != nil {
		return "", errors.New("保存的密钥格式错误，请重新输入")
	}
	plain, err := protect(buf, endpoint, false)
	defer clear(plain)
	return string(plain), err
}
