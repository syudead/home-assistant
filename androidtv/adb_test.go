package androidtv

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rsa"
	"encoding/base64"
	"encoding/binary"
	"image"
	"image/jpeg"
	"image/png"
	"math/big"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/syudead/home-assistant/device"
)

// fakeADB は、ADB の接続を受けるテレビをまねます。公開鍵を受け取ると、画面で許可されたとみなします。
type fakeADB struct {
	t        *testing.T
	addr     string
	deny     bool
	reply    func(command string) []byte
	mu       sync.Mutex
	allowed  *rsa.PublicKey
	asked    int
	commands []string
}

func newFakeADB(t *testing.T) *fakeADB {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	f := &fakeADB{t: t, addr: ln.Addr().String()}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(&adbConn{c: c})
		}
	}()
	return f
}

func (f *fakeADB) serve(a *adbConn) {
	defer a.c.Close()
	token := bytes.Repeat([]byte{7}, 20)
	for {
		m, err := a.read()
		if err != nil {
			return
		}
		f.mu.Lock()
		switch {
		case m.command == adbCNXN:
			a.write(adbAUTH, authToken, 0, token)
		case m.command == adbAUTH && m.arg0 == authSignature:
			if f.allowed != nil && rsa.VerifyPKCS1v15(f.allowed, crypto.SHA1, token, m.data) == nil {
				a.write(adbCNXN, adbVersion, 4096, []byte("device::"))
			} else {
				a.write(adbAUTH, authToken, 0, token)
			}
		case m.command == adbAUTH && m.arg0 == authPublicKey:
			f.asked++
			if !f.deny {
				f.allowed = decodeADBKey(f.t, m.data)
				a.write(adbCNXN, adbVersion, 4096, []byte("device::"))
			}
		case m.command == adbOPEN:
			command := strings.TrimSuffix(string(m.data), "\x00")
			f.commands = append(f.commands, command)
			a.write(adbOKAY, 9, m.arg0, nil)
			var out []byte
			if f.reply != nil {
				out = f.reply(command)
			}
			for len(out) > 0 { // 分けて送り、1つずつ受け取りの返事を待つ
				n := min(len(out), 4096)
				a.write(adbWRTE, 9, m.arg0, out[:n])
				out = out[n:]
				if ok, err := a.read(); err != nil || ok.command != adbOKAY || ok.arg1 != 9 {
					f.t.Errorf("受け取りの返事 = %+v, %v", ok, err)
				}
			}
			a.write(adbCLSE, 9, m.arg0, nil)
		}
		f.mu.Unlock()
	}
}

func decodeADBKey(t *testing.T, data []byte) *rsa.PublicKey {
	text, _, _ := strings.Cut(string(data), " ")
	b, err := base64.StdEncoding.DecodeString(text)
	if err != nil || len(b) != 524 || binary.LittleEndian.Uint32(b) != 64 {
		t.Errorf("公開鍵の形が違う: %d, %v", len(b), err)
		return nil
	}
	be := make([]byte, 256)
	for i := range be {
		be[i] = b[8+255-i]
	}
	return &rsa.PublicKey{N: new(big.Int).SetBytes(be), E: int(binary.LittleEndian.Uint32(b[520:]))}
}

const appsReply = `2 activities found:
  Activity #0:
    priority=0 preferredOrder=0 match=0x108000 specificIndex=-1 isDefault=false
    com.netflix.ninja/.MainActivity
  Activity #1:
    com.example.app/com.example.app.Main$Home
1 activities found:
    com.netflix.ninja/.Other
`

const sessionsReply = `1000.50 3000.00
MEDIA SESSION SERVICE (dumpsys media_session)
  Sessions Stack - have 3 sessions:
    Old com.example.app/Old (userId=0)
      package=com.example.app
      active=true
      state=PlaybackState {state=2, position=5000, buffered position=0, speed=0.0, updated=100, actions=1, custom actions=[], active item id=-1, error=null}
      metadata: size=3, description=古い番組, null, null
    YouTube com.google.android.youtube.tv/YouTube (userId=0)
      package=com.google.android.youtube.tv
      active=true
      state=PlaybackState {state=PLAYING(3), position=60000, buffered position=0, speed=1.0, updated=990500, actions=1, custom actions=[], active item id=-1, error=null}
      metadata: size=5, description=猫の動画, 猫チャンネル, null
`

func TestADB(t *testing.T) {
	_, hub := setup(t)
	in := hub.Source("androidtv").(*Integration)
	adb := newFakeADB(t)
	in.adbAddr = adb.addr
	var picture bytes.Buffer
	png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 1920, 1080)))
	adb.reply = func(c string) []byte {
		switch {
		case strings.Contains(c, "query-activities"):
			return []byte(appsReply)
		case strings.Contains(c, "media_session"):
			return []byte(sessionsReply)
		case strings.Contains(c, "screencap"):
			return picture.Bytes()
		}
		return nil
	}
	send := func(cmd device.Command) (device.Device, error) { return hub.Send(t.Context(), "androidtv:tv", cmd) }

	// つなぐまでは使わない。
	hub.State(t.Context(), false)
	if _, err := hub.Screen(t.Context(), "androidtv:tv"); err == nil || len(adb.commands) != 0 || adb.asked != 0 {
		t.Errorf("err = %v, 実行 = %q, 許可の表示 = %d", err, adb.commands, adb.asked)
	}
	// 許可されていないとき、普段の操作では画面に表示を出さない。
	in.adb.Store(true)
	if _, err := hub.Screen(t.Context(), "androidtv:tv"); err == nil || !strings.Contains(err.Error(), "許可していません") || adb.asked != 0 {
		t.Errorf("err = %v, 許可の表示 = %d", err, adb.asked)
	}

	if err := in.SetADB(t.Context(), true); err != nil || adb.asked != 1 {
		t.Fatalf("%v, 許可の表示 = %d", err, adb.asked)
	}
	on := true
	d, err := send(device.Command{Power: &on})
	if err != nil {
		t.Fatal(err)
	}
	if d, err = send(device.Command{Volume: &d.Volume.Level}); err != nil || len(d.Apps) != 2 || d.Apps[0].Name != "Netflix" || !d.HasScreen {
		t.Fatalf("%+v, %v", d, err)
	}

	b, err := hub.Screen(t.Context(), "androidtv:tv")
	if err != nil {
		t.Fatal(err)
	}
	if img, err := jpeg.Decode(bytes.NewReader(b)); err != nil || img.Bounds().Dx() != 1280 || img.Bounds().Dy() != 720 {
		t.Errorf("%v, %v", img.Bounds(), err)
	}
	p, err := hub.Playback(t.Context(), "androidtv:tv")
	if err != nil || p != (device.Playback{State: "playing", App: "YouTube", Title: "猫の動画, 猫チャンネル", Position: 70}) {
		t.Errorf("%+v, %v", p, err)
	}

	adb.commands = nil
	if _, err := send(device.Command{StopApp: "com.example.app"}); err != nil {
		t.Error(err)
	}
	if _, err := send(device.Command{Text: `it's $(reboot) ok`}); err != nil {
		t.Error(err)
	}
	want := []string{`exec:am force-stop 'com.example.app'`, `exec:input text 'it'\''s%s$(reboot)%sok'`}
	if strings.Join(adb.commands, "\n") != strings.Join(want, "\n") {
		t.Errorf("実行 = %q", adb.commands)
	}
	adb.commands = nil
	for _, cmd := range []device.Command{{Text: "日本語"}, {Text: "a\nb"}, {App: "com.unknown"}, {StopApp: "a; reboot"}} {
		if _, err := send(cmd); err == nil {
			t.Errorf("%+v を受け付けた", cmd)
		}
	}
	if len(adb.commands) != 0 {
		t.Errorf("実行 = %q", adb.commands)
	}
}

func TestADBNotAllowed(t *testing.T) {
	_, hub := setup(t)
	in := hub.Source("androidtv").(*Integration)
	adb := newFakeADB(t)
	adb.deny = true
	in.adbAddr = adb.addr
	ctx, cancel := context.WithTimeout(t.Context(), volumeWait/10)
	defer cancel()
	if err := in.SetADB(ctx, true); err == nil || in.adb.Load() {
		t.Errorf("err = %v, 使う = %v", err, in.adb.Load())
	}
}

const channelLog = `12-29 18:30:46.000 D/AquosTvApp_MainActivity( 1): isTvActive : CurrentChannel : Channel{id=81, packageName=x, displayNumber=081, displayName=フジテレビ, description=null}
12-29 18:31:46.082 D/AquosTvApp_MainActivity( 1): isTvActive : CurrentChannel : Channel{id=80, packageName=x, displayNumber=051, displayName=テレビ朝日, description=null}
12-29 18:31:46.102 D/TvServiceCecFunction( 1): LastChannelID : 80  Program : Program[1]{channelId=80, title=特番, 第1部, startTimeUtcSec=Tue}
`

func TestParseChannel(t *testing.T) {
	want := device.Channel{ID: "tv:80", Number: "051", Name: "テレビ朝日", Program: "特番, 第1部"}
	if c := parseChannel(channelLog, ""); c == nil || *c != want {
		t.Errorf("%+v", c)
	}
	if c := parseChannel(channelLog, "12-29 18:31:47.999"); c != nil { // 選局する前の記録は使わない
		t.Errorf("%+v", c)
	}
}

// 今のチャンネルを読み、YouTube に移ったあと、元のチャンネルに戻す。
func TestReturnToChannel(t *testing.T) {
	_, hub := setup(t)
	in := hub.Source("androidtv").(*Integration)
	adb := newFakeADB(t)
	in.adbAddr = adb.addr
	tuned := false
	adb.reply = func(c string) []byte {
		switch {
		case strings.Contains(c, "query-activities"):
			return []byte(appsReply)
		case strings.Contains(c, "logcat"):
			if tuned {
				return []byte(strings.ReplaceAll(channelLog, "18:", "19:"))
			}
			return []byte(channelLog)
		case strings.Contains(c, "date"):
			return []byte("12-29 18:40:00.999\n")
		case strings.Contains(c, "am start"):
			tuned = true
		}
		return nil
	}
	if err := in.SetADB(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	power := true
	if _, err := hub.Send(t.Context(), "androidtv:tv", device.Command{Power: &power}); err != nil {
		t.Fatal(err)
	}
	in.s.update(func() { in.s.app = tvApp })
	on := in.current(in.s)
	in.addADB(t.Context(), &on)
	if !on.Power.On || on.CurrentChannel == nil || on.CurrentChannel.Name != "テレビ朝日" || on.LastChannel != nil {
		t.Fatalf("放送中 = %+v", on.CurrentChannel)
	}
	in.s.update(func() { in.s.app = "com.google.android.youtube.tv" })
	away := in.current(in.s)
	in.addADB(t.Context(), &away)
	if away.CurrentChannel != nil || away.LastChannel == nil || away.LastChannel.ID != "tv:80" {
		t.Fatalf("別のアプリ = %+v", away.LastChannel)
	}
	if err := away.Check(device.Command{Channel: "tv:80"}); err != nil {
		t.Error(err)
	}
	adb.commands = nil
	if err := in.tune(t.Context(), in.s, "tv:80"); err != nil || in.channel == nil || in.channel.ID != "tv:80" {
		t.Errorf("戻す: %v, %+v", err, in.channel)
	}
	if !slices.ContainsFunc(adb.commands, func(c string) bool {
		return strings.Contains(c, "'content://android.media.tv/channel/80'")
	}) {
		t.Errorf("実行 = %q", adb.commands)
	}
}

func TestOnAirPlayback(t *testing.T) {
	const out = `10.0 1.0
      package=jp.co.sharp.av.android.aquostvapp
      active=false
      state=PlaybackState {state=3, position=-1, buffered position=0, speed=1.0, updated=5, actions=0}
      metadata: size=1, description=番組, null, null
`
	if p := parseSessions(out, tvApp); p != (device.Playback{State: "playing", App: "テレビ", Title: "番組"}) {
		t.Errorf("放送 = %+v", p)
	}
	if p := parseSessions(out, "other"); p.State != "stopped" {
		t.Errorf("別のアプリ = %+v", p)
	}
}
