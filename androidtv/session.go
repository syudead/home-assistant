package androidtv

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"net"
	"sync"
	"time"
)

// テレビは5秒ごとに ping を送ってくる。これだけ何も届かなければ切れたとみなす。
const idleTimeout = 16 * time.Second

// 使う機能の組み合わせ: ping、キー、電源、アプリを開く
const features = 1<<0 | 1<<1 | 1<<5 | 1<<9

var errUnpaired = errors.New("テレビに登録されていません。もう一度ペアリングしてください")

// session はリモコンの接続です。キーを押すたびにつなぎ直すと遅いので、つないだままにします。
type session struct {
	conn    *tls.Conn
	writeMu sync.Mutex

	mu      sync.Mutex
	on      bool
	known   bool          // on をテレビから受け取った
	err     error         // 切れた理由
	changed chan struct{} // 上の項目が変わるたびに閉じて差し替える
}

// connect は、テレビが操作を受け付ける状態になるまで待ちます。
func connect(ctx context.Context, addr string, cert tls.Certificate) (*session, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	conn, err := dial(ctx, addr, cert)
	if err != nil {
		return nil, explain(err)
	}
	s := &session{conn: conn, changed: make(chan struct{})}
	go s.receive()
	if err := s.wait(ctx, func() bool { return s.known }); err != nil {
		conn.Close()
		return nil, err
	}
	return s, nil
}

// explain は、証明書を断られたときのエラーを、直し方の分かるものに変えます。
func explain(err error) error {
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "remote error" {
		return errUnpaired
	}
	return err
}

func (s *session) receive() {
	r := bufio.NewReader(s.conn)
	for {
		s.conn.SetReadDeadline(time.Now().Add(idleTimeout))
		msg, err := readFrame(r)
		if err == nil {
			err = s.handle(msg)
		}
		if err != nil {
			s.conn.Close()
			s.update(func() { s.err = explain(err) })
			return
		}
	}
}

func (s *session) handle(msg message) error {
	if _, ok := msg.bytes[1]; ok { // remote_configure
		info := bytes.Join([][]byte{field(3, 1), field(4, "1"), field(5, "atvremote"), field(6, "1.0.0")}, nil)
		return s.write(field(1, append(field(1, features), field(2, info)...)))
	}
	if _, ok := msg.bytes[2]; ok { // remote_set_active
		return s.write(field(2, field(1, features)))
	}
	if b, ok := msg.bytes[8]; ok { // remote_ping_request
		ping, err := parse(b)
		if err != nil {
			return err
		}
		return s.write(field(9, field(1, int(ping.ints[1]))))
	}
	if b, ok := msg.bytes[40]; ok { // remote_start
		start, err := parse(b)
		if err != nil {
			return err
		}
		s.update(func() { s.on, s.known = start.ints[1] != 0, true })
	}
	return nil
}

func (s *session) update(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f()
	close(s.changed)
	s.changed = make(chan struct{})
}

// wait は cond が真になるまで待ちます。cond は mu を保持して呼びます。
func (s *session) wait(ctx context.Context, cond func() bool) error {
	for {
		s.mu.Lock()
		ok, err, changed := cond(), s.err, s.changed
		s.mu.Unlock()
		if ok {
			return nil
		}
		if err != nil {
			return err
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (s *session) state() (on, alive bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.on, s.err == nil
}

func (s *session) press(key int) error {
	const short = 3
	return s.write(field(10, append(field(1, key), field(2, short)...)))
}

func (s *session) open(link string) error { return s.write(field(90, field(1, link))) }

func (s *session) write(msg []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return writeFrame(s.conn, msg)
}
