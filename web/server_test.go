package web

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/syudead/home-assistant/device"
	"github.com/syudead/home-assistant/device/devicetest"
	"github.com/syudead/home-assistant/integrations"
)

type fixture struct {
	fake *devicetest.Fake
	h    http.Handler
}

func setup(*testing.T) *fixture {
	f := &fixture{fake: devicetest.New()}
	hub := device.NewHub()
	hub.Add("fake", "模擬", f.fake)
	f.h = New(hub, nil, "MyPC", nil).Handler()
	return f
}

func (f *fixture) do(method, path, body string, edit ...func(*http.Request)) (int, string) {
	r := httptest.NewRequest(method, "http://localhost:8123"+path, strings.NewReader(body))
	if method == http.MethodPost {
		r.Header.Set("Content-Type", "application/json")
	}
	for _, e := range edit {
		e(r)
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func TestServesPage(t *testing.T) {
	f := setup(t)
	for path, want := range map[string]string{"/": "<title>家電の操作</title>", "/app.js": "api/state", "/style.css": ":root", "/panel/": "main.js"} {
		if code, body := f.do("GET", path, ""); code != 200 || !strings.Contains(body, want) {
			t.Errorf("%s: %d", path, code)
		}
	}
}

func TestSend(t *testing.T) {
	for body, want := range map[string]int{
		`{"id":"fake:lamp","power":false}`:                200,
		`{"id":"fake:lamp","power":true,"brightness":70}`: 200,
		`{"id":"fake:heater","climate":{"temp":22}}`:      200,
		`{"id":"fake:blind","button":"o"}`:                200,
		`{"id":"fake:heater","climate":{"temp":99}}`:      400,
		`{"id":"fake:blind","button":"x"}`:                400,
		`{"id":"fake:lamp"}`:                              400,
		`{"id":"fake:lamp","power":true,"brightnes":70}`:  400, // 綴り間違いを無視して一部だけ送らない
		`{"id":"fake:none","power":true}`:                 404,
		`not json`:                                        400,
	} {
		t.Run(body, func(t *testing.T) {
			f := setup(t)
			code, res := f.do("POST", "/api/send", body)
			if code != want || (len(f.fake.Sends) == 1) != (want == 200) {
				t.Errorf("%d %s, sends = %v", code, res, f.fake.Sends)
			}
		})
	}
}

func TestState(t *testing.T) {
	f := setup(t)
	if code, body := f.do("POST", "/api/send", `{"id":"fake:lamp","brightness":70}`); code != 200 || !strings.Contains(body, `"percent":70`) {
		t.Errorf("%d %s", code, body)
	}
	code, body := f.do("GET", "/api/state", "")
	var res stateResponse
	if err := json.Unmarshal([]byte(body), &res); err != nil || code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if len(res.Devices) != 3 || res.Devices[0].Brightness.Percent != 70 || res.FetchedAt == nil || res.Errors != nil {
		t.Errorf("%s", body)
	}

	f = setup(t)
	f.fake.Err = errors.New("故障")
	if code, body := f.do("GET", "/api/state", ""); code != 200 || !strings.Contains(body, "模擬 の最新の状態を取得できません。故障") {
		t.Errorf("%d %s", code, body)
	}
	if code, _ := f.do("POST", "/api/send", `{"id":"fake:lamp","power":true}`); code != http.StatusBadGateway {
		t.Errorf("code = %d", code)
	}
}

func TestRejectsOtherSites(t *testing.T) {
	const body = `{"id":"fake:lamp","power":false}`
	host := func(h string) func(*http.Request) { return func(r *http.Request) { r.Host = h } }
	for _, tc := range []struct {
		name string
		edit func(*http.Request)
		ok   bool
	}{
		{"IPアドレス", host("192.168.1.5:8123"), true},
		{"IPv6", host("[::1]:8123"), true},
		{"このPCの名前", host("mypc:8123"), true},
		{"mDNS名", host("MyPC.local:8123"), true},
		{"Tailscaleの名前", host("mypc.tail1234.ts.net"), true},
		{"DNSリバインディング", host("evil.example:8123"), false},
		{"PC名で始まる他のドメイン", host("mypc.evil.example"), false},
		{"ts.netに似た他のドメイン", host("mypc.evilts.net"), false},
		{"フォームからの送信", func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			code, _ := f.do("POST", "/api/send", body, tc.edit)
			if (code == 200) != tc.ok || (len(f.fake.Sends) == 1) != tc.ok {
				t.Errorf("code = %d, posts = %v", code, f.fake.Sends)
			}
		})
	}
}

func TestConnections(t *testing.T) {
	t.Setenv("HOME_ASSISTANT_DATA", t.TempDir())
	t.Setenv("NATURE_REMO_TOKEN", "")
	hub, connections, err := integrations.Open()
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{h: New(hub, connections, "MyPC", nil).Handler()}
	if code, body := f.do("GET", "/api/connections", ""); code != 200 || strings.TrimSpace(body) != "[]" {
		t.Errorf("一覧: %d %s", code, body)
	}
	for path, body := range map[string]string{
		"/api/connections":      `{"type":"diga","name":"DIGA","host":"8.8.8.8"}`,
		"/api/connections/pair": `{"pairing":"none","code":"123456"}`,
	} {
		if code, res := f.do("POST", path, body); code != 400 {
			t.Errorf("%s: %d %s", path, code, res)
		}
	}
	if code, _ := f.do("POST", "/api/connections/remove", `{"id":"none"}`); code != 404 {
		t.Errorf("ない登録の削除: %d", code)
	}
}

func TestRecordings(t *testing.T) {
	if code, body := setup(t).do("GET", "/api/recordings?id=fake:blind", ""); code != 200 || !strings.Contains(body, `"id":"r1"`) {
		t.Errorf("%d %s", code, body)
	}
}

func TestVoiceProxy(t *testing.T) {
	if code, _ := setup(t).do("GET", "/api/voice", ""); code != http.StatusNotFound {
		t.Errorf("中継がないとき: %d", code)
	}
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(r.URL.Path)) }))
	defer relay.Close()
	dial := func(ctx context.Context) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "tcp", relay.Listener.Addr().String())
	}
	f := &fixture{h: New(device.NewHub(), nil, "MyPC", dial).Handler()}
	for origin, want := range map[string]int{"http://localhost:8123": 200, "https://evil.example": 403, "": 403, "null": 403} {
		code, body := f.do("GET", "/api/voice", "", func(r *http.Request) { r.Header.Set("Origin", origin) })
		if code != want || want == 200 && body != "/api/voice" {
			t.Errorf("%q: %d %s", origin, code, body)
		}
	}
	// リバースプロキシ越し。Host は NAS のアドレスに変わる
	for _, tc := range []struct {
		host, forwarded, origin string
		want                    int
	}{
		{"192.168.1.5:8123", "home.example.com", "https://home.example.com", 200},
		{"192.168.1.5:8123", "home.example.com", "https://evil.example", 403},
		{"192.168.1.5:8123", "", "https://home.example.com", 403},
		{"evil.example", "evil.example", "https://evil.example", 403},
	} {
		code, _ := f.do("GET", "/api/voice", "", func(r *http.Request) {
			r.Host = tc.host
			r.Header.Set("Origin", tc.origin)
			r.Header.Set("X-Forwarded-Host", tc.forwarded)
		})
		if code != tc.want {
			t.Errorf("%+v: %d", tc, code)
		}
	}
	relay.Close()
	if code, _ := f.do("GET", "/api/voice", "", func(r *http.Request) { r.Header.Set("Origin", "http://localhost:8123") }); code != http.StatusBadGateway {
		t.Errorf("中継が止まっているとき: %d", code)
	}
}
