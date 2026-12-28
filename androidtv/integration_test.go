package androidtv

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protowire"

	"github.com/syudead/home-assistant/device"
)

// fakeTV は、ペアリングした証明書だけを受け付け、届いた操作を記録する模擬のテレビです。
type fakeTV struct {
	t    *testing.T
	cert tls.Certificate
	addr string

	mu     sync.Mutex
	paired [][]byte // 登録した証明書
	on     bool
	volume int
	stuck  bool // 音量キーを受け取っても変えない
	got    []string
	conns  []net.Conn
	dials  int
	pongs  chan uint64
}

func newFakeTV(t *testing.T) *fakeTV {
	warmUp, bootWait, bandWait = 100*time.Millisecond, 0, 0
	credential, err := newCredential()
	if err != nil {
		t.Fatal(err)
	}
	cert, err := parseCredential(credential)
	if err != nil {
		t.Fatal(err)
	}
	return &fakeTV{t: t, cert: cert, volume: 26, pongs: make(chan uint64, 10)}
}

func (tv *fakeTV) listen(serve func(*tls.Conn)) string {
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{tv.cert}, ClientAuth: tls.RequireAnyClientCert,
		MaxVersion: tls.VersionTLS12,
	})
	if err != nil {
		tv.t.Fatal(err)
	}
	tv.t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				serve(c.(*tls.Conn))
			}()
		}
	}()
	return ln.Addr().String()
}

// servePairing は画面に出すコードを codes に送り、正しい証拠が届いたら証明書を登録します。
func (tv *fakeTV) servePairing(codes chan<- string) func(*tls.Conn) {
	return func(c *tls.Conn) {
		r := bufio.NewReader(c)
		reply := func(num int, body []byte) {
			writeFrame(c, bytes.Join([][]byte{field(1, 2), field(2, 200), field(protowire.Number(num), body)}, nil))
		}
		for {
			m, err := readFrame(r)
			if err != nil {
				return
			}
			client := c.ConnectionState().PeerCertificates[0]
			switch {
			case m.bytes[10] != nil:
				reply(11, nil)
			case m.bytes[20] != nil:
				reply(20, nil)
			case m.bytes[30] != nil:
				reply(31, nil)
				codes <- tv.code(client.PublicKey, []byte{0xAB, 0x3F})
			case m.bytes[40] != nil:
				secret, _ := parse(m.bytes[40])
				want, _ := pairingSecret(client, tv.cert.Leaf, tv.code(client.PublicKey, []byte{0xAB, 0x3F}))
				if !bytes.Equal(secret.bytes[1], want) {
					writeFrame(c, append(field(1, 2), field(2, 402)...))
					return
				}
				tv.mu.Lock()
				tv.paired = append(tv.paired, client.Raw)
				tv.mu.Unlock()
				reply(41, nil)
			}
		}
	}
}

func (tv *fakeTV) serveRemote(c *tls.Conn) {
	if c.Handshake() != nil {
		return
	}
	tv.mu.Lock()
	tv.dials++
	tv.conns = append(tv.conns, c)
	ok := slices.ContainsFunc(tv.paired, func(p []byte) bool { return bytes.Equal(p, c.ConnectionState().PeerCertificates[0].Raw) })
	on := tv.on
	tv.mu.Unlock()
	if !ok {
		return
	}
	start := func(on bool) { writeFrame(c, field(40, field(1, map[bool]int{true: 1}[on]))) }
	sendVolume := func(v int) {
		writeFrame(c, field(50, append(field(6, 100), field(7, v)...)))
	}
	sendApp := func(app string) {
		writeFrame(c, field(20, field(1, field(12, app))))
	}
	var started time.Time
	r := bufio.NewReader(c)
	writeFrame(c, field(1, field(1, 0x26f)))
	for {
		m, err := readFrame(r)
		if err != nil {
			return
		}
		switch {
		case m.bytes[1] != nil:
			writeFrame(c, field(2, []byte{}))
		case m.bytes[2] != nil:
			started = time.Now()
			start(on)
			sendVolume(tv.volume)
			sendApp("com.google.android.tvlauncher")
			writeFrame(c, field(8, field(1, 42)))
		case m.bytes[9] != nil:
			pong, _ := parse(m.bytes[9])
			tv.pongs <- pong.ints[1]
		case m.bytes[10] != nil:
			if time.Since(started) < warmUp/2 { // AQUOS と同じように、つないだ直後のキーは無視する
				continue
			}
			k, _ := parse(m.bytes[10])
			tv.record(fmt.Sprintf("key %d/%d", k.ints[1], k.ints[2]))
			tv.mu.Lock()
			switch k.ints[1] {
			case keyPower:
				tv.on = !tv.on
				start(tv.on)
			case 24:
				if !tv.stuck {
					tv.volume++
					sendVolume(tv.volume)
				}
			case 25:
				tv.volume--
				sendVolume(tv.volume)
			}
			tv.mu.Unlock()
		case m.bytes[90] != nil:
			l, _ := parse(m.bytes[90])
			tv.record("open " + string(l.bytes[1]))
			if strings.Contains(string(l.bytes[1]), "youtube") {
				sendApp("com.google.android.youtube.tv")
			}
		}
	}
}

func (tv *fakeTV) record(s string) {
	tv.mu.Lock()
	defer tv.mu.Unlock()
	tv.got = append(tv.got, s)
}

// wantGot は、操作が届くまで少し待ってから、届いた全部を比べます。
func (tv *fakeTV) wantGot(want ...string) {
	tv.t.Helper()
	var got []string
	for range 100 {
		tv.mu.Lock()
		got = slices.Clone(tv.got)
		tv.mu.Unlock()
		if len(got) >= len(want) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !slices.Equal(got, want) {
		tv.t.Errorf("テレビに届いた操作 = %q, want %q", got, want)
	}
}

// setup は、ペアリング済みのテレビを Hub につなぎます。
func setup(t *testing.T) (*fakeTV, *device.Hub) {
	tv := newFakeTV(t)
	codes := make(chan string, 1)
	credential, err := pair(t.Context(), tv.listen(tv.servePairing(codes)), func() (string, error) { return <-codes, nil })
	if err != nil {
		t.Fatal("ペアリング:", err)
	}
	tv.addr = tv.listen(tv.serveRemote)
	in, err := NewIntegration("テレビ", "", credential, false)
	if err != nil {
		t.Fatal(err)
	}
	in.addr = tv.addr
	hub := device.NewHub()
	hub.Add("androidtv", "Android TV", in)
	return tv, hub
}

func TestPairRejectsWrongCode(t *testing.T) {
	tv := newFakeTV(t)
	codes := make(chan string, 1)
	addr := tv.listen(tv.servePairing(codes))
	for _, code := range []string{"000000", "12", "GGGGGG"} {
		_, err := pair(t.Context(), addr, func() (string, error) { <-codes; return code, nil })
		if err == nil || !strings.Contains(err.Error(), "コード") {
			t.Errorf("コード %q: err = %v", code, err)
		}
	}
	if len(tv.paired) != 0 {
		t.Error("違うコードで登録された")
	}
}

func TestPowerAndButtons(t *testing.T) {
	tv, hub := setup(t)
	st := hub.State(t.Context(), false)
	if len(st.Errors) > 0 || len(st.Devices) != 1 {
		t.Fatalf("state = %+v", st)
	}
	d := st.Devices[0]
	if d.ID != "androidtv:tv" || d.Certainty != device.Confirmed || d.Power.On {
		t.Errorf("最初の状態 = %+v", d)
	}
	if got := <-tv.pongs; got != 42 {
		t.Errorf("ping への応答 = %d", got)
	}

	send := func(cmd device.Command) device.Device {
		t.Helper()
		d, err := hub.Send(t.Context(), "androidtv:tv", cmd)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	on, off := true, false
	// すでにその状態なら、切り替わってしまう電源キーは押さない。
	send(device.Command{Power: &off})
	if d := send(device.Command{Power: &on}); !d.Power.On || d.Certainty != device.Confirmed {
		t.Errorf("オンのあと = %+v", d)
	}
	send(device.Command{Power: &on})
	if v := send(device.Command{Button: "key:24"}).Volume; v == nil || v.Level != 27 {
		t.Errorf("音量を上げたあと = %+v", v)
	}
	send(device.Command{Button: "app:youtube"})
	tv.wantGot("key 26/3", "key 24/3", "open https://www.youtube.com")
	if tv.dials != 1 {
		t.Errorf("接続の回数 = %d", tv.dials)
	}
}

func TestReconnect(t *testing.T) {
	tv, hub := setup(t)
	hub.State(t.Context(), false)
	tv.mu.Lock()
	tv.conns[0].Close()
	tv.mu.Unlock()
	time.Sleep(50 * time.Millisecond)
	if _, err := hub.Send(t.Context(), "androidtv:tv", device.Command{Button: "key:3"}); err != nil {
		t.Fatal(err)
	}
	tv.wantGot("key 3/3")
}

func TestUnreachable(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	ln.Close()
	credential, _ := newCredential()
	in, err := NewIntegration("テレビ", "", credential, false)
	if err != nil {
		t.Fatal(err)
	}
	in.addr = ln.Addr().String()
	devices, err := in.Devices(t.Context())
	if err != nil || len(devices) != 1 || devices[0].Certainty != device.Unknown {
		t.Errorf("devices = %+v, err = %v", devices, err)
	}
	if _, err := in.Send(t.Context(), devices[0], device.Command{Button: "key:3"}); err == nil {
		t.Error("つながらないのに送信できた")
	}
}

func TestUnpaired(t *testing.T) {
	tv := newFakeTV(t)
	// 本物のテレビと同じように、登録のない証明書を TLS の警告で断る。
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{tv.cert}, ClientAuth: tls.RequireAndVerifyClientCert,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.(*tls.Conn).Handshake()
			c.Close()
		}
	}()
	credential, _ := newCredential()
	in, _ := NewIntegration("テレビ", "", credential, false)
	in.addr = ln.Addr().String()
	if _, err := in.Devices(context.Background()); !errors.Is(err, errUnpaired) {
		t.Errorf("err = %v", err)
	}
}

func TestButtonsAreUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, b := range buttons {
		if seen[b.ID] || seen[b.Name] {
			t.Errorf("重複したボタン: %+v", b)
		}
		seen[b.ID], seen[b.Name] = true, true
	}
}

// code は画面に出すコードを作ります。先頭は検算用の1バイト、残りが乱数です。
func (tv *fakeTV) code(client any, nonce []byte) string {
	h := sha256.New()
	for _, k := range []any{client, tv.cert.Leaf.PublicKey} {
		pub := k.(*rsa.PublicKey)
		h.Write(pub.N.Bytes())
		h.Write([]byte{1, 0, 1}) // 65537
	}
	h.Write(nonce)
	return fmt.Sprintf("%X%X", h.Sum(nil)[:1], nonce)
}

// 送った直後に閉じるとテレビがキーを捨てるので、閉じる前に待つ。
func TestCloseWaitsForKey(t *testing.T) {
	tv, hub := setup(t)
	if _, err := hub.Send(t.Context(), "androidtv:tv", device.Command{Button: "key:24"}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	hub.Close()
	if d := time.Since(start); d < settle/2 {
		t.Errorf("%v で閉じた", d)
	}
	tv.wantGot("key 24/3")
}

func TestVolumeDidNotChange(t *testing.T) {
	tv, hub := setup(t)
	tv.stuck = true
	if _, err := hub.Send(t.Context(), "androidtv:tv", device.Command{Button: "key:24"}); err == nil {
		t.Error("音量が変わらないのに成功になった")
	}
	tv.wantGot("key 24/3")
}

// 目的の番組や動画を1回で映す。電源が切れていれば、先に入れる。
func TestWatch(t *testing.T) {
	tv, hub := setup(t)
	send := func(cmd device.Command) (device.Device, error) { return hub.Send(t.Context(), "androidtv:tv", cmd) }

	if _, err := send(device.Command{URL: "https://youtu.be/abc?si=x&t=30"}); err != nil {
		t.Fatal(err)
	}
	if _, err := send(device.Command{Channel: "gr-10"}); err != nil {
		t.Fatal(err)
	}
	volume := 23
	if d, err := send(device.Command{Volume: &volume}); err != nil || d.Volume.Level != 23 {
		t.Fatalf("音量 = %+v, err = %v", d.Volume, err)
	}
	if _, err := send(device.Command{Button: "key:22", Repeat: 2}); err != nil {
		t.Fatal(err)
	}
	tv.wantGot("key 26/3", "open https://www.youtube.com/watch?t=30&v=abc", "key 236/3", "key 7/3",
		"key 25/3", "key 25/3", "key 25/3", "key 22/3", "key 22/3")

	for _, cmd := range []device.Command{
		{URL: "intent://x"}, {URL: "http://192.168.0.1/"}, {Channel: "gr-13"}, {Button: "key:22", Repeat: 21},
		{Button: "key:22", Volume: &volume}, {Channel: "gr-1", Repeat: 2},
	} {
		if _, err := send(cmd); err == nil {
			t.Errorf("%+v を送れた", cmd)
		}
	}
}

func TestResolve(t *testing.T) {
	for link, want := range map[string]string{
		"https://m.youtube.com/watch?v=abc&feature=share": "https://www.youtube.com/watch?v=abc",
		"https://www.youtube.com/shorts/abc":              "https://www.youtube.com/watch?v=abc",
		"https://www.youtube.com/playlist?list=PL1":       "https://www.youtube.com/playlist?list=PL1",
		"https://www.netflix.com/jp/title/80057281?s=i":   "https://www.netflix.com/title/80057281?source=30",
		"https://notyoutube.com/watch?v=abc":              "https://notyoutube.com/watch?v=abc",
	} {
		if got, _ := resolve(link); got != want {
			t.Errorf("resolve(%q) = %q, want %q", link, got, want)
		}
	}
}
