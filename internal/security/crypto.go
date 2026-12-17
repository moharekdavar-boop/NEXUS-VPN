package security

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

func deriveKey32(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// رمزنگاری متن حساس در حالت سکون با AES-256-GCM
func EncryptAtRest(plainText, secret string) (string, error) {
	if len(secret) < 16 {
		return "", errors.New("encryption secret must be at least 16 characters")
	}
	block, err := aes.NewCipher(deriveKey32(secret))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	cipherText := gcm.Seal(nonce, nonce, []byte(plainText), nil)
	return base64.StdEncoding.EncodeToString(cipherText), nil
}

// رمزگشایی داده رمزنگاری‌شده در حالت سکون
func DecryptAtRest(encodedCipher, secret string) (string, error) {
	if len(secret) < 16 {
		return "", errors.New("encryption secret must be at least 16 characters")
	}
	raw, err := base64.StdEncoding.DecodeString(encodedCipher)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(deriveKey32(secret))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	ns := gcm.NonceSize()
	if len(raw) < ns {
		return "", errors.New("ciphertext too short")
	}
	plain, err := gcm.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// تولید توکن API قابل ابطال با پیشوند و هش SHA-256
func GenerateScopedAPIToken() (plainToken, prefix, hashHex string, err error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", "", "", err
	}
	rawStr := base64.RawURLEncoding.EncodeToString(buf)
	plainToken = "nxs_" + rawStr
	prefix = plainToken[:12]
	sum := sha256.Sum256([]byte(plainToken))
	hashHex = fmt.Sprintf("%x", sum[:])
	return plainToken, prefix, hashHex, nil
}

// ساخت TLSConfig برای ارتباط امن mTLS بین سرور مرکزی و Agent نودها
func BuildMTLSServerConfig(certFile, keyFile, caFile string) (*tls.Config, error) {
	if strings.TrimSpace(certFile) == "" || strings.TrimSpace(keyFile) == "" || strings.TrimSpace(caFile) == "" {
		return nil, nil
	}
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("load server cert/key failed: %w", err)
	}
	caPEM, err := os.ReadFile(caFile)
	if err != nil {
		return nil, fmt.Errorf("read ca cert failed: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, errors.New("failed to append ca cert")
	}
	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		ClientCAs:    pool,
		ClientAuth:   tls.RequireAndVerifyClientCert,
		MinVersion:   tls.VersionTLS13,
	}, nil
}