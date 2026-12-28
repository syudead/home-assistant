package diga

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/syudead/home-assistant/device"
)

func TestSend(t *testing.T) {
	reply := "00,\"\",1\r\n"
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/WAN/dvdr/dvdr_ctrl.cgi" || r.UserAgent() != "MEI-LAN-REMOTE-CALL" {
			t.Errorf("要求 = %s, User-Agent = %s", r.URL, r.UserAgent())
		}
		b, _ := io.ReadAll(r.Body)
		got = append(got, string(b))
		io.WriteString(w, reply)
	}))
	defer srv.Close()
	hub := device.NewHub()
	hub.Add("diga", "DIGA", NewIntegration("DIGA", strings.TrimPrefix(srv.URL, "http://")))

	if _, err := hub.Send(t.Context(), "diga:recorder", device.Command{Button: "POWER"}); err != nil {
		t.Fatal(err)
	}
	// 実機(DMR-2CW200)の応答。断られても再送しない。
	reply = "16,\"起動中です。しばらく待ってから再度操作してください。\"\r\n"
	_, err := hub.Send(t.Context(), "diga:recorder", device.Command{Button: "STOP"})
	if err == nil || !strings.Contains(err.Error(), "起動中です") {
		t.Errorf("err = %v", err)
	}
	want := []string{
		"cCMD_PST.x=100&cCMD_PST.y=100",
		"cCMD_RC_POWER.x=100&cCMD_RC_POWER.y=100",
		"cCMD_RC_STOP.x=100&cCMD_RC_STOP.y=100",
	}
	if !slices.Equal(got, want) {
		t.Errorf("送った要求 = %q", got)
	}
}

func TestUnreachable(t *testing.T) {
	srv := httptest.NewServer(nil)
	srv.Close()
	in := NewIntegration("DIGA", strings.TrimPrefix(srv.URL, "http://"))
	devices, err := in.Devices(t.Context())
	if err != nil || len(devices) != 1 {
		t.Errorf("devices = %+v, err = %v", devices, err)
	}
	if _, err := in.Send(t.Context(), devices[0], device.Command{Button: "STOP"}); err == nil {
		t.Error("つながらないのに送信できた")
	}
}
