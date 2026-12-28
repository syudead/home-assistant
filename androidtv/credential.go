package androidtv

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"math/big"
	"time"
)

// 認証情報は、テレビがペアリングで覚える証明書と、その秘密鍵です。
// 環境変数に1行で書けるよう、2つの PEM をつなげて base64 にします。

func newCredential() (string, error) {
	// ペアリングの計算に公開鍵の法と指数を使うので、RSA でなければならない。
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", err
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(now.UnixNano()),
		Subject:      pkix.Name{CommonName: clientName},
		NotBefore:    now.Add(-24 * time.Hour), // テレビの時計のずれに備える
		NotAfter:     now.AddDate(30, 0, 0),
	}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	pem.Encode(&buf, &pem.Block{Type: "CERTIFICATE", Bytes: cert})
	pem.Encode(&buf, &pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	return base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

func parseCredential(s string) (tls.Certificate, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return tls.Certificate{}, errors.New("テレビの認証情報の形式が正しくありません")
	}
	return tls.X509KeyPair(b, b)
}
