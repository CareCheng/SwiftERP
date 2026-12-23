package serverconfig

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
)

func AccountKey(path string, allowCreate bool) ([]byte, error) {
	if err := regularFile(path); err != nil {
		return nil, err
	}
	if allowCreate {
		key := make([]byte, 32)
		rand.Read(key)
		if err := writeFile(path, key, false); err == nil {
			return key, nil
		} else if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("账户密钥文件须仅允许服务账号访问")
	}
	key, err := os.ReadFile(path)
	if err == nil && len(key) != 32 {
		return nil, errors.New("账户密钥文件内容无效")
	}
	return key, err
}

func PasskeyAssociations(fingerprints, appleIDs string) (origins []string, android, apple []byte, err error) {
	var certs []string
	for _, value := range strings.FieldsFunc(fingerprints, func(r rune) bool { return r == ',' || r == ' ' }) {
		raw, err := hex.DecodeString(strings.ReplaceAll(value, ":", ""))
		if err != nil || len(raw) != 32 {
			return nil, nil, nil, errors.New("Android 发布证书指纹须为 SHA-256")
		}
		origins = append(origins, "android:apk-key-hash:"+base64.RawURLEncoding.EncodeToString(raw))
		parts := make([]string, len(raw))
		for i, value := range raw {
			parts[i] = strings.ToUpper(hex.EncodeToString([]byte{value}))
		}
		certs = append(certs, strings.Join(parts, ":"))
	}
	if len(certs) != 0 {
		android, err = json.Marshal([]any{map[string]any{"relation": []string{"delegate_permission/common.get_login_creds"}, "target": map[string]any{
			"namespace": "android_app", "package_name": "com.swifterp.android", "sha256_cert_fingerprints": certs,
		}}})
		if err != nil {
			return
		}
	}
	ids := strings.FieldsFunc(appleIDs, func(r rune) bool { return r == ',' || r == ' ' })
	if len(ids) != 0 {
		valid := regexp.MustCompile("^[A-Z0-9]{10}\\.[a-zA-Z0-9.-]+$")
		for _, id := range ids {
			if !valid.MatchString(id) {
				return nil, nil, nil, errors.New("Apple 应用标识须包含 Team ID 和 Bundle ID")
			}
		}
		apple, err = json.Marshal(map[string]any{"webcredentials": map[string]any{"apps": ids}})
	}
	return
}
