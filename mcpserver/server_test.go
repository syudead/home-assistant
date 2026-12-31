package mcpserver_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/syudead/home-assistant/device"
	"github.com/syudead/home-assistant/device/devicetest"
	"github.com/syudead/home-assistant/web"
)

// serve は、本番と同じ web のハンドラーに載せて起動する。
func serve(t *testing.T) (*devicetest.Fake, *httptest.Server) {
	fake := devicetest.New()
	hub := device.NewHub()
	hub.Add("fake", "模擬", fake)
	srv := httptest.NewServer(web.New(hub, nil, "home-assistant", nil, nil).Handler())
	t.Cleanup(srv.Close)
	return fake, srv
}

// hostTransport は、Tailscale 経由と同じく、名前宛ての要求を 127.0.0.1 に届ける。
type hostTransport struct{ host string }

func (h hostTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Host = h.host
	return http.DefaultTransport.RoundTrip(r)
}

func connect(t *testing.T, srv *httptest.Server) *mcp.ClientSession {
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	s, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:   srv.URL + "/mcp",
		HTTPClient: &http.Client{Transport: hostTransport{"home-assistant:8123"}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func call(t *testing.T, s *mcp.ClientSession, name, args string) (string, bool) {
	t.Helper()
	res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: json.RawMessage(args)})
	if err != nil {
		return err.Error(), false
	}
	return res.Content[0].(*mcp.TextContent).Text, !res.IsError
}

func TestListDoesNotOperate(t *testing.T) {
	fake, srv := serve(t)
	s := connect(t, srv)
	tools, err := s.ListTools(context.Background(), nil)
	if err != nil || len(tools.Tools) != 7 {
		t.Fatalf("%+v, %v", tools, err)
	}
	text, ok := call(t, s, "list_devices", `{}`)
	var out struct{ Devices []device.Device }
	if err := json.Unmarshal([]byte(text), &out); err != nil || !ok || len(out.Devices) != 3 || out.Devices[0].ID != "fake:lamp" {
		t.Errorf("%s", text)
	}
	if len(fake.Sends) != 0 {
		t.Errorf("一覧だけで操作している: %v", fake.Sends)
	}

	fake, srv = serve(t)
	fake.Err = errors.New("故障")
	if text, ok := call(t, connect(t, srv), "list_devices", `{}`); !ok || !strings.Contains(text, "故障") || !strings.Contains(text, `"devices":[]`) {
		t.Errorf("%s", text)
	}
}

func TestControl(t *testing.T) {
	for args, want := range map[string]string{ // 空なら成功
		`{"id":"fake:lamp","power":false}`:                "",
		`{"id":"fake:lamp","power":true,"brightness":70}`: "",
		`{"id":"fake:heater","climate":{"temp":22}}`:      "",
		`{"id":"fake:blind","button":"o"}`:                "",
		`{"id":"fake:heater","climate":{"temp":99}}`:      "21, 21.5, 22",
		`{"id":"fake:none","power":true}`:                 "機器が見つかりません",
		`{"id":"fake:lamp"}`:                              "操作の内容がありません",
		`{"id":"fake:lamp","power":true,"brightnes":70}`:  "brightnes", // 綴り間違いを無視して一部だけ送らない
	} {
		t.Run(args, func(t *testing.T) {
			fake, srv := serve(t)
			text, ok := call(t, connect(t, srv), "control_device", args)
			if ok != (want == "") || !strings.Contains(text, want) || (len(fake.Sends) == 1) != ok {
				t.Errorf("%s, sends = %v", text, fake.Sends)
			}
		})
	}
}

// 初期化の手順を省いたり、古い版を名乗ったりする簡単なクライアントからも呼べる。
func TestPlainHTTP(t *testing.T) {
	const send = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"control_device","arguments":{"id":"fake:lamp","power":false}}}`
	const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"x","version":"1"}}}`
	for _, tc := range []struct {
		name, method, body string
		header             map[string]string
		host               string
		code               int
		sends              int
	}{
		{"初期化", "POST", initialize, nil, "", 200, 0},
		{"初期化なしの操作", "POST", send, nil, "", 200, 1},
		{"版を指定した操作", "POST", send, map[string]string{"MCP-Protocol-Version": "2025-06-18"}, "", 200, 1},
		{"GET", "GET", "", nil, "", 405, 0},
		{"DNSリバインディング", "POST", send, nil, "evil.example", 403, 0},
		{"他サイトのページ", "POST", send, map[string]string{"Origin": "https://evil.example"}, "", 403, 0},
		{"フォームからの送信", "POST", send, map[string]string{"Content-Type": "text/plain"}, "", 415, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake, srv := serve(t)
			r, _ := http.NewRequest(tc.method, srv.URL+"/mcp", strings.NewReader(tc.body))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "application/json, text/event-stream")
			for k, v := range tc.header {
				r.Header.Set(k, v)
			}
			r.Host = tc.host
			res, err := http.DefaultClient.Do(r)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			body, _ := io.ReadAll(res.Body)
			if res.StatusCode != tc.code || len(fake.Sends) != tc.sends {
				t.Errorf("%d %s, sends = %v", res.StatusCode, body, fake.Sends)
			}
		})
	}
}

func TestControlAll(t *testing.T) {
	fake, srv := serve(t)
	s := connect(t, srv)
	text, ok := call(t, s, "control_devices", `{"steps":[
		{"id":"fake:lamp","brightness":10},{"id":"fake:blind","button":"o","repeat":2,"waitSeconds":0.01},{"id":"fake:lamp","power":false}]}`)
	if !ok || len(fake.Sends) != 4 || strings.Count(text, "送信しました") != 3 {
		t.Errorf("%s, sends = %v", text, fake.Sends)
	}

	// 失敗したら、残りを送らず、どこまで送ったかを返す。
	fake.Sends = nil
	text, ok = call(t, s, "control_devices", `{"steps":[
		{"id":"fake:lamp","power":true},{"id":"fake:blind","button":"none"},{"id":"fake:lamp","power":false}]}`)
	if ok || len(fake.Sends) != 1 || strings.Count(text, "送信しました") != 1 || !strings.Contains(text, "2件目で止まりました") {
		t.Errorf("%s, sends = %v", text, fake.Sends)
	}

	fake.Sends = nil
	for _, args := range []string{`{"steps":[]}`, `{"steps":[{"id":"fake:lamp","power":true,"waitSeconds":11}]}`, `{"steps":[{"id":"fake:lamp","powr":true}]}`} {
		if text, ok := call(t, s, "control_devices", args); ok || len(fake.Sends) != 0 {
			t.Errorf("%s: %s, sends = %v", args, text, fake.Sends)
		}
	}
}

func TestRecorder(t *testing.T) {
	fake, srv := serve(t)
	s := connect(t, srv)
	if text, ok := call(t, s, "list_recordings", `{"id":"fake:lamp","query":"映画"}`); !ok || !strings.Contains(text, "録画 映画") {
		t.Errorf("%s", text)
	}
	if text, ok := call(t, s, "list_reservations", `{"id":"fake:lamp"}`); !ok || !strings.Contains(text, `"title":"予約"`) {
		t.Errorf("%s", text)
	}
	if text, ok := call(t, s, "list_recordings", `{"id":"fake:lamp","limit":101}`); ok {
		t.Errorf("%s", text)
	}
	if len(fake.Sends) != 0 {
		t.Errorf("一覧だけで操作している: %v", fake.Sends)
	}
}
