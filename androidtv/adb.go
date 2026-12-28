package androidtv

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rsa"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"time"
)

// ADB の通信です。仕様:
// https://android.googlesource.com/platform/packages/modules/adb/+/HEAD/docs/dev/protocol.md

const (
	adbCNXN = 0x4e584e43
	adbAUTH = 0x48545541
	adbOPEN = 0x4e45504f
	adbOKAY = 0x59414b4f
	adbCLSE = 0x45534c43
	adbWRTE = 0x45545257
	adbSTLS = 0x534c5453

	authToken     = 1
	authSignature = 2
	authPublicKey = 3

	adbVersion = 0x01000000
	adbMaxData = 256 << 10
	adbMaxOut  = 40 << 20 // 画面の写しは数MBになる
)

// errADBUnauthorized は、テレビがまだこのサーバーの ADB の接続を許可していないことを表します。
var errADBUnauthorized = errors.New("テレビが ADB の接続を許可していません。登録の「ADB をつなぐ」からやり直してください")

type adbConn struct {
	c    net.Conn
	stop func() bool
}

type adbMessage struct {
	command, arg0, arg1 uint32
	data                []byte
}

// dialADB は、テレビの ADB につなぎます。ask が true なら、まだ許可されていないとき、
// テレビの画面に許可を求める表示を出して、ctx が終わるまで待ちます。
func dialADB(ctx context.Context, addr string, key *rsa.PrivateKey, ask bool) (*adbConn, error) {
	d := net.Dialer{Timeout: 2 * time.Second}
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("テレビの ADB につながりません。開発者向けオプションの USB デバッグがオンか確かめてください: %w", err)
	}
	a := &adbConn{c: c, stop: context.AfterFunc(ctx, func() { c.Close() })}
	if err := a.handshake(key, ask); err != nil {
		a.close()
		if ctx.Err() != nil {
			return nil, errors.New("テレビの ADB から応答がありません。テレビの画面に許可を求める表示が出ていないか確かめてください")
		}
		return nil, err
	}
	return a, nil
}

func (a *adbConn) close() {
	a.stop()
	a.c.Close()
}

func (a *adbConn) handshake(key *rsa.PrivateKey, ask bool) error {
	if err := a.write(adbCNXN, adbVersion, adbMaxData, []byte("host::home-assistant\x00")); err != nil {
		return err
	}
	for tokens := 0; ; {
		m, err := a.read()
		if err != nil {
			return err
		}
		switch {
		case m.command == adbCNXN:
			return nil
		case m.command == adbSTLS:
			return errors.New("このテレビの ADB は、ペアリングの要る方式です。まだ対応していません")
		case m.command != adbAUTH || m.arg0 != authToken:
			continue
		}
		tokens++
		switch {
		case tokens == 1:
			// token は、SHA-1 のハッシュ値と同じように扱う決まり。
			sig, err := rsa.SignPKCS1v15(nil, key, crypto.SHA1, m.data)
			if err != nil {
				return err
			}
			err = a.write(adbAUTH, authSignature, 0, sig)
			if err != nil {
				return err
			}
		case tokens == 2 && ask:
			if err := a.write(adbAUTH, authPublicKey, 0, adbPublicKey(&key.PublicKey)); err != nil {
				return err
			}
		default:
			return errADBUnauthorized
		}
	}
}

// exec はコマンドを1つ実行し、出力をすべて返します。
// 利用者や AI から受け取った文字列は、必ず shellQuote を通してください。
func (a *adbConn) exec(command string) ([]byte, error) {
	const local = 1
	if err := a.write(adbOPEN, local, 0, []byte("exec:"+command+"\x00")); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	for {
		m, err := a.read()
		if err != nil {
			return nil, fmt.Errorf("テレビの ADB の応答が途切れました: %w", err)
		}
		if m.arg1 != local {
			continue
		}
		switch m.command {
		case adbWRTE:
			if out.Len()+len(m.data) > adbMaxOut {
				return nil, errors.New("テレビの ADB の応答が大きすぎます")
			}
			out.Write(m.data)
			if err := a.write(adbOKAY, local, m.arg0, nil); err != nil {
				return nil, err
			}
		case adbCLSE:
			if m.arg0 == 0 {
				return nil, errors.New("テレビの ADB がコマンドを断りました")
			}
			return out.Bytes(), nil
		}
	}
}

func (a *adbConn) write(command, arg0, arg1 uint32, data []byte) error {
	b := make([]byte, 0, 24+len(data))
	for _, v := range []uint32{command, arg0, arg1, uint32(len(data)), adbSum(data), ^command} {
		b = binary.LittleEndian.AppendUint32(b, v)
	}
	_, err := a.c.Write(append(b, data...))
	return err
}

func (a *adbConn) read() (adbMessage, error) {
	var h [6]uint32
	if err := binary.Read(a.c, binary.LittleEndian, &h); err != nil {
		return adbMessage{}, err
	}
	if h[5] != ^h[0] || h[3] > adbMaxData {
		return adbMessage{}, errors.New("ADB の応答を解釈できません")
	}
	data := make([]byte, h[3])
	if _, err := io.ReadFull(a.c, data); err != nil {
		return adbMessage{}, err
	}
	return adbMessage{h[0], h[1], h[2], data}, nil
}

func adbSum(data []byte) (sum uint32) {
	for _, b := range data {
		sum += uint32(b)
	}
	return sum
}

// adbPublicKey は、Android の struct RSAPublicKey の形にします。
func adbPublicKey(key *rsa.PublicKey) []byte {
	const size = 256
	word := new(big.Int).Lsh(big.NewInt(1), 32)
	n0inv := new(big.Int).ModInverse(key.N, word)
	n0inv.Sub(word, n0inv)
	rr := new(big.Int).Lsh(big.NewInt(1), size*8*2)
	rr.Mod(rr, key.N)

	b := binary.LittleEndian.AppendUint32(nil, size/4)
	b = binary.LittleEndian.AppendUint32(b, uint32(n0inv.Uint64()))
	for _, v := range []*big.Int{key.N, rr} {
		le := v.FillBytes(make([]byte, size))
		for i := range le {
			b = append(b, le[size-1-i])
		}
	}
	b = binary.LittleEndian.AppendUint32(b, uint32(key.E))
	return []byte(base64.StdEncoding.EncodeToString(b) + " home-assistant\x00")
}
