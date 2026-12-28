package androidtv

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
)

const (
	pairPort   = "6467"
	clientName = "home-assistant"
)

// Pair はテレビとペアリングし、NewIntegration に渡す認証情報を返します。
// テレビの画面に6桁のコードが出たら askCode を呼びます。
func Pair(ctx context.Context, host string, askCode func() (string, error)) (string, error) {
	return pair(ctx, net.JoinHostPort(host, pairPort), askCode)
}

func pair(ctx context.Context, addr string, askCode func() (string, error)) (string, error) {
	credential, err := newCredential()
	if err != nil {
		return "", err
	}
	cert, err := parseCredential(credential)
	if err != nil {
		return "", err
	}
	conn, err := dial(ctx, addr, cert)
	if err != nil {
		return "", err
	}
	defer conn.Close()

	r := bufio.NewReader(conn)
	exchange := func(num protowire.Number, body []byte, want protowire.Number) error {
		conn.SetDeadline(time.Now().Add(10 * time.Second))
		msg := bytes.Join([][]byte{field(1, 2), field(2, statusOK), field(num, body)}, nil)
		if err := writeFrame(conn, msg); err != nil {
			return err
		}
		res, err := readFrame(r)
		if err != nil {
			return err
		}
		if status := res.ints[2]; status != statusOK {
			return fmt.Errorf("テレビがペアリングを断りました (%d)", status)
		}
		if _, ok := res.bytes[want]; !ok {
			return errors.New("テレビから想定外の応答がありました")
		}
		return nil
	}
	encoding := bytes.Join([][]byte{field(1, encodingHex), field(2, codeLength)}, nil)
	for _, step := range []struct {
		num  protowire.Number
		body []byte
		want protowire.Number
	}{
		{10, append(field(1, "atvremote"), field(2, clientName)...), 11}, // pairing_request
		{20, append(field(1, encoding), field(3, roleInput)...), 20},     // options
		{30, append(field(1, encoding), field(2, roleInput)...), 31},     // configuration
	} {
		if err := exchange(step.num, step.body, step.want); err != nil {
			return "", err
		}
	}

	code, err := askCode()
	if err != nil {
		return "", err
	}
	secret, err := pairingSecret(cert.Leaf, conn.ConnectionState().PeerCertificates[0], code)
	if err != nil {
		return "", err
	}
	if err := exchange(40, field(1, secret), 41); err != nil {
		return "", err
	}
	return credential, nil
}

const (
	statusOK    = 200
	encodingHex = 3
	roleInput   = 1
	codeLength  = 6
)

// pairingSecret は、両方の証明書と画面のコードから、コードを知っている証拠を作ります。
// コードの先頭の1バイトは検算用で、打ち間違いはテレビに送る前に分かります。
func pairingSecret(client, server *x509.Certificate, code string) ([]byte, error) {
	b, err := hex.DecodeString(strings.TrimSpace(code))
	if err != nil || len(b) != codeLength/2 {
		return nil, errors.New("コードは、画面に出た6桁の英数字(0〜9、A〜F)で入力してください")
	}
	h := sha256.New()
	for _, c := range []*x509.Certificate{client, server} {
		key, ok := c.PublicKey.(*rsa.PublicKey)
		if !ok {
			return nil, errors.New("テレビの証明書の種類に対応していません")
		}
		h.Write(key.N.Bytes())
		h.Write(big.NewInt(int64(key.E)).Bytes())
	}
	h.Write(b[1:])
	secret := h.Sum(nil)
	if secret[0] != b[0] {
		return nil, errors.New("コードが違います。もう一度ペアリングしてください")
	}
	return secret, nil
}

const dialTimeout = 4 * time.Second // 画面が一覧を待つ5秒より短くする

func dial(ctx context.Context, addr string, cert tls.Certificate) (*tls.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	d := tls.Dialer{Config: &tls.Config{
		// テレビの証明書は自己署名なので、検証する相手がない。
		InsecureSkipVerify: true,
		// Certificates に入れると、テレビが挙げる発行者に合わないとして送られないことがある。
		GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return &cert, nil },
	}}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	return conn.(*tls.Conn), nil
}
