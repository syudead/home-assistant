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

// 音量の機能を宣言しないと、テレビは音量を知らせてこない。
// 使う機能の組み合わせ: ping、キー、文字入力(今のアプリを知るため)、電源、音量、アプリを開く
const features = 1<<0 | 1<<1 | 1<<2 | 1<<5 | 1<<6 | 1<<9

// つないだ直後のキーを、AQUOS は無視する。0秒では効かず、1.5秒では効くことを実機で確かめた。
// テストで縮めるため、定数にはしない。
var warmUp = 1500 * time.Millisecond

var errUnpaired = errors.New("テレビに登録されていません。もう一度ペアリングしてください")

// session はリモコンの接続です。キーを押すたびにつなぎ直すと遅いので、つないだままにします。
type session struct {
	conn    *tls.Conn
	writeMu sync.Mutex
	wroteAt time.Time // 最後に送った時刻。writeMu で守る
	readyAt time.Time // キーを受け付けるようになる時刻

	mu      sync.Mutex
	on      bool
	known   bool // on をテレビから受け取った
	volume  volume
	app     string        // 前面のアプリのパッケージ名。まだ届いていなければ空
	err     error         // 切れた理由
	changed chan struct{} // 上の項目が変わるたびに閉じて差し替える
}

// volume はテレビが知らせてきた音量です。at がゼロ値なら、まだ受け取っていません。
type volume struct {
	level, max int
	muted      bool
	at         time.Time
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
	s.readyAt = time.Now().Add(warmUp)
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
	if b, ok := msg.bytes[20]; ok { // remote_ime_key_inject
		inject, err := parse(b)
		if err != nil {
			return err
		}
		info, err := parse(inject.bytes[1])
		if err != nil {
			return err
		}
		if app := string(info.bytes[12]); app != "" {
			s.update(func() { s.app = app })
		}
	}
	if b, ok := msg.bytes[50]; ok { // remote_set_volume_level
		v, err := parse(b)
		if err != nil {
			return err
		}
		s.update(func() { s.volume = volume{int(v.ints[7]), int(v.ints[6]), v.ints[8] != 0, time.Now()} })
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

func (s *session) currentVolume() volume {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.volume
}

func (s *session) currentApp() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.app
}

func (s *session) press(key int) error {
	time.Sleep(time.Until(s.readyAt))
	const short = 3
	return s.write(field(10, append(field(1, key), field(2, short)...)))
}

func (s *session) open(link string) error {
	time.Sleep(time.Until(s.readyAt))
	return s.write(field(90, field(1, link)))
}

// 送った直後に接続を閉じると、テレビがそのキーを処理せずに捨てるおそれがある。
const settle = time.Second

func (s *session) close() error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, alive := s.state(); alive {
		time.Sleep(time.Until(s.wroteAt.Add(settle)))
	}
	return s.conn.Close()
}

func (s *session) write(msg []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.wroteAt = time.Now()
	s.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return writeFrame(s.conn, msg)
}
