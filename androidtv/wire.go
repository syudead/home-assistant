package androidtv

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"

	"google.golang.org/protobuf/encoding/protowire"
)

// 使うメッセージは数種類の短いものだけなので、.proto からの生成はせずに直接読み書きする。
// 項目の番号は https://github.com/tronikos/androidtvremote2 の polo.proto と remotemessage.proto による。

// field は protobuf の1項目です。v は int、string、[]byte(入れ子のメッセージ)のどれかです。
func field(num protowire.Number, v any) []byte {
	switch v := v.(type) {
	case int:
		return protowire.AppendVarint(protowire.AppendTag(nil, num, protowire.VarintType), uint64(v))
	case string:
		return protowire.AppendString(protowire.AppendTag(nil, num, protowire.BytesType), v)
	case []byte:
		return protowire.AppendBytes(protowire.AppendTag(nil, num, protowire.BytesType), v)
	}
	panic("androidtv: 対応していない型です")
}

// message は受け取ったメッセージの項目です。繰り返しの項目は最後の値だけを持ちます。
type message struct {
	ints  map[protowire.Number]uint64
	bytes map[protowire.Number][]byte
}

func parse(b []byte) (message, error) {
	m := message{map[protowire.Number]uint64{}, map[protowire.Number][]byte{}}
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return m, protowire.ParseError(n)
		}
		b = b[n:]
		switch typ {
		case protowire.VarintType:
			m.ints[num], n = protowire.ConsumeVarint(b)
		case protowire.BytesType:
			m.bytes[num], n = protowire.ConsumeBytes(b)
		default:
			n = protowire.ConsumeFieldValue(num, typ, b)
		}
		if n < 0 {
			return m, protowire.ParseError(n)
		}
		b = b[n:]
	}
	return m, nil
}

// どちらのポートでも、メッセージの前に長さが varint で付く。

func writeFrame(w io.Writer, msg []byte) error {
	_, err := w.Write(protowire.AppendBytes(nil, msg))
	return err
}

func readFrame(r *bufio.Reader) (message, error) {
	size, err := binary.ReadUvarint(r)
	if err != nil {
		return message{}, err
	}
	if size > 1<<20 {
		return message{}, errors.New("テレビからの応答が長すぎます")
	}
	b := make([]byte, size)
	if _, err := io.ReadFull(r, b); err != nil {
		return message{}, err
	}
	return parse(b)
}
