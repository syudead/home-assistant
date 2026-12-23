package web

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/syudead/home-assistant/remo"
)

const appliancesJSON = `[
 {"id":"ac1","type":"AC","nickname":"エアコン","signals":[],
  "settings":{"temp":"20","temp_unit":"c","mode":"warm","vol":"auto","dir":"","dirh":"","button":""},
  "aircon":{"tempUnit":"c","range":{"modes":{"warm":{"temp":["20","21"],"vol":["1","auto"],"dir":[""],"dirh":[""]}}}}},
 {"id":"li1","type":"LIGHT","nickname":"照明","signals":[],
  "light":{"buttons":[{"name":"on"},{"name":"off"}],"state":{"power":"on","brightness":"100","last_button":"on"}}},
 {"id":"tv1","type":"TV","nickname":"テレビ","signals":[],"tv":{"buttons":[{"name":"power"}],"state":{"input":"t"}}},
 {"id":"ir1","type":"IR","nickname":"扇風機","signals":[{"id":"sig1","name":"電源"}]}]`

type fixture struct {
	t     *testing.T
	h     http.Handler
	now   time.Time
	fail  int // 0 以外なら API がこのステータスを返す
	gets  int
	posts []string
}

func setup(t *testing.T) *fixture {
	f := &fixture{t: t, now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			f.gets++
		}
		if f.fail != 0 {
			w.Header().Set("X-Rate-Limit-Reset", strconv.FormatInt(f.now.Add(2*time.Minute).Unix(), 10))
			http.Error(w, "boom", f.fail)
			return
		}
		switch {
		case r.URL.Path == "/1/appliances":
			io.WriteString(w, appliancesJSON)
		case r.URL.Path == "/1/devices":
			io.WriteString(w, `[{"id":"d1","name":"部屋","newest_events":{"te":{"val":21.5,"created_at":"2026-01-01T00:00:00Z"}}}]`)
		default:
			r.ParseForm()
			f.posts = append(f.posts, r.URL.Path+" "+r.PostForm.Encode())
			if strings.HasSuffix(r.URL.Path, "/light") {
				io.WriteString(w, `{"power":"off","brightness":"0","last_button":"off"}`)
			} else {
				io.WriteString(w, `{"temp":"21","temp_unit":"c","mode":"warm","vol":"auto","dir":"","dirh":"","button":""}`)
			}
		}
	}))
	t.Cleanup(api.Close)
	c := remo.New("tok")
	c.BaseURL = api.URL
	s := New(c, "MyPC")
	s.now = func() time.Time { return f.now }
	f.h = s.Handler()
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

func (f *fixture) state() stateResponse {
	f.t.Helper()
	code, body := f.do("GET", "/api/state", "")
	var res stateResponse
	if err := json.Unmarshal([]byte(body), &res); err != nil || code != 200 {
		f.t.Fatalf("state: %d %s", code, body)
	}
	return res
}

func TestServesPage(t *testing.T) {
	f := setup(t)
	for path, want := range map[string]string{"/": "<title>家電の操作</title>", "/app.js": "api/state", "/style.css": ":root"} {
		if code, body := f.do("GET", path, ""); code != 200 || !strings.Contains(body, want) {
			t.Errorf("%s: %d", path, code)
		}
	}
}

func TestOperations(t *testing.T) {
	for body, want := range map[string]string{
		`/api/aircon {"id":"ac1","temp":"21"}`:                      "/1/appliances/ac1/aircon_settings air_direction=&air_direction_h=&air_volume=auto&button=&operation_mode=warm&temperature=21&temperature_unit=c",
		`/api/aircon {"id":"ac1","off":true}`:                       "/1/appliances/ac1/aircon_settings air_direction=&air_direction_h=&air_volume=auto&button=power-off&operation_mode=warm&temperature=20&temperature_unit=c",
		`/api/press {"id":"li1","kind":"light","button":"off"}`:     "/1/appliances/li1/light button=off",
		`/api/press {"id":"tv1","kind":"tv","button":"power"}`:      "/1/appliances/tv1/tv button=power",
		`/api/press {"id":"ir1","kind":"signal","button":"sig1"}`:   "/1/signals/sig1/send ",
		`/api/aircon {"id":"ac1","temp":"99"}`:                      "",
		`/api/aircon {"id":"li1","off":true}`:                       "",
		`/api/aircon {"id":"none"}`:                                 "",
		`/api/press {"id":"li1","kind":"light","button":"explode"}`: "",
		`/api/press {"id":"li1","kind":"tv","button":"on"}`:         "",
		`/api/press {"id":"li1","kind":"bogus","button":"on"}`:      "",
		`/api/press not json`:                                       "",
	} {
		t.Run(body, func(t *testing.T) {
			f := setup(t)
			path, payload, _ := strings.Cut(body, " ")
			code, res := f.do("POST", path, payload)
			if got := strings.Join(f.posts, "|"); got != want {
				t.Errorf("posts = %q, want %q", got, want)
			}
			if (code == 200) != (want != "") {
				t.Errorf("%d %s", code, res)
			}
		})
	}
}

func TestStateReflectsOperationsWithoutRefetching(t *testing.T) {
	f := setup(t)
	f.state()
	f.do("POST", "/api/aircon", `{"id":"ac1","temp":"21"}`)
	f.do("POST", "/api/press", `{"id":"li1","kind":"light","button":"off"}`)
	s := f.state()
	if s.Appliances[0].Settings.Temp != "21" || s.Appliances[1].Light.State.Power != "off" {
		t.Errorf("操作が反映されていない: %+v", s.Appliances)
	}
	if f.gets != 2 {
		t.Errorf("取得回数 = %d, want 2", f.gets)
	}
	f.now = f.now.Add(cacheTTL)
	f.state()
	if f.gets != 4 {
		t.Errorf("期限切れ後の取得回数 = %d, want 4", f.gets)
	}
}

func TestRateLimitBacksOffAndKeepsLastState(t *testing.T) {
	f := setup(t)
	f.state()
	f.now, f.fail = f.now.Add(cacheTTL), 429
	for range 3 {
		if s := f.state(); s.Error == "" || len(s.Appliances) != 4 {
			t.Fatalf("前回の内容とエラーを返すはず: %+v", s)
		}
		f.now = f.now.Add(minInterval)
	}
	if f.gets != 3 {
		t.Errorf("解除前に再取得している: %d", f.gets)
	}
	if code, _ := f.do("POST", "/api/aircon", `{"id":"ac1","temp":"21"}`); code == 200 || len(f.posts) != 0 {
		t.Error("古い状態のままエアコンに送信してはいけない")
	}
	f.now, f.fail = f.now.Add(2*time.Minute), 0
	if s := f.state(); s.Error != "" {
		t.Errorf("解除後も復帰しない: %s", s.Error)
	}
}

func TestRejectsOtherSites(t *testing.T) {
	const body = `{"id":"li1","kind":"light","button":"off"}`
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
			code, _ := f.do("POST", "/api/press", body, tc.edit)
			if (code == 200) != tc.ok || (len(f.posts) == 1) != tc.ok {
				t.Errorf("code = %d, posts = %v", code, f.posts)
			}
		})
	}
}
