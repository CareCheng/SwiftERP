package serverconfig

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"strings"
)

func SetupPath(database string) string { return database + ".setup-key" }

// SetupKey keeps the same one-time key across restarts until the database is initialized.
func SetupKey(path string) (string, error) {
	if err := regularFile(path); err != nil {
		return "", err
	}
	var value [24]byte
	rand.Read(value[:])
	key := hex.EncodeToString(value[:])
	if err := writeFile(path, []byte(key+"\n"), false); err == nil {
		return key, nil
	} else if !errors.Is(err, os.ErrExist) {
		return "", err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return "", errors.New("首次设置密钥须为仅服务账号可访问的普通文件")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	key = strings.TrimSpace(string(data))
	if _, err := hex.DecodeString(key); err != nil || len(key) != 48 {
		return "", errors.New("首次设置密钥文件内容无效")
	}
	return key, nil
}

func RemoveSetupKey(path string) error {
	if err := os.Remove(path); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
