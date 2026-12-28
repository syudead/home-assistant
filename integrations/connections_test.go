package integrations

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syudead/home-assistant/device"
	"github.com/syudead/home-assistant/device/devicetest"
)

type fakeOpened struct {
	*devicetest.Fake
	check error
}

func (f fakeOpened) Check(context.Context) error { return f.check }

// fakeKinds の "tv" は、コード "123456" で登録でき、認証情報 "secret" がないと開けません。
var fakeKinds = map[string]kind{
	"tv": {
		pair: func(_ context.Context, _ string, askCode func() (string, error)) (string, error) {
			code, err := askCode()
			if err == nil && code != "123456" {
				err = errors.New("コードが違います")
			}
			return "secret", err
		},
		open: func(s saved) (opened, error) {
			if s.Credential != "secret" {
				return nil, errors.New("認証情報がありません")
			}
			return fakeOpened{Fake: devicetest.New()}, nil
		},
	},
	"plain": {open: func(saved) (opened, error) { return fakeOpened{Fake: devicetest.New()}, nil }},
	"offline": {open: func(saved) (opened, error) {
		return fakeOpened{devicetest.New(), errors.New("つながりません")}, nil
	}},
}

func devices(t *testing.T, hub *device.Hub) int { return len(hub.State(t.Context(), false).Devices) }

func TestConnections(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "connections.json")
	hub := device.NewHub()
	c := openConnections(hub, path, fakeKinds)
	each := len(devicetest.New().List)

	id, err := c.Add(t.Context(), Connection{Type: "tv", Name: "テレビ", Host: "192.168.0.21"}, "")
	if err != nil || id == "" || devices(t, hub) != 0 {
		t.Fatalf("登録の開始: id = %q, err = %v", id, err)
	}
	if err := c.Finish(t.Context(), id, "000000"); err == nil || len(c.List()) != 0 {
		t.Errorf("違うコード: err = %v", err)
	}
	if err := c.Finish(t.Context(), id, "123456"); err == nil {
		t.Error("終わった登録にコードを送れた")
	}
	if id, err = c.Add(t.Context(), Connection{Type: "tv", Name: "テレビ", Host: "192.168.0.21"}, ""); err != nil {
		t.Fatal(err)
	}
	if err := c.Finish(t.Context(), id, "123456"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Add(t.Context(), Connection{Type: "plain", Name: "録画機", Host: "10.0.0.2"}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Add(t.Context(), Connection{Type: "offline", Name: "x", Host: "10.0.0.3"}, ""); err == nil {
		t.Error("つながらない機器を登録できた")
	}
	if got := devices(t, hub); got != 2*each {
		t.Errorf("機器 = %d", got)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("保存したファイル: %v %v", info, err)
	}

	// 起動し直しても残り、削除すると消える。
	hub = device.NewHub()
	c = openConnections(hub, path, fakeKinds)
	if got := devices(t, hub); c.Err() != nil || got != 2*each {
		t.Fatalf("読み込み後の機器 = %d, err = %v", got, c.Err())
	}
	if err := c.Remove(c.List()[0].ID); err != nil {
		t.Fatal(err)
	}
	if list := c.List(); len(list) != 1 || list[0].Name != "録画機" || devices(t, hub) != each {
		t.Errorf("削除後 = %+v", list)
	}
}

func TestAddRejectsHost(t *testing.T) {
	c := openConnections(device.NewHub(), filepath.Join(t.TempDir(), "c.json"), fakeKinds)
	for _, host := range []string{"", "127.0.0.1", "8.8.8.8", "169.254.169.254", "example.com", "192.168.0.2:80", "192.168.0.2/x"} {
		if _, err := c.Add(t.Context(), Connection{Type: "plain", Name: "x", Host: host}, ""); err == nil {
			t.Errorf("%q を登録できた", host)
		}
	}
}

func TestBrokenFileIsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	os.WriteFile(path, []byte("{"), 0o600)
	c := openConnections(device.NewHub(), path, fakeKinds)
	if _, err := c.Add(t.Context(), Connection{Type: "plain", Name: "x", Host: "10.0.0.2"}, ""); err == nil {
		t.Error("壊れた登録を上書きした")
	}
	if b, _ := os.ReadFile(path); strings.TrimSpace(string(b)) != "{" {
		t.Errorf("ファイル = %q", b)
	}
}
