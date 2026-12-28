package diga

import (
	"strings"
	"testing"

	"github.com/syudead/home-assistant/device"
)

func TestPlay(t *testing.T) {
	hub, requests := newFake(t, map[string][]string{"g1": {item("i1", "第1回", "2022-01-15T23:45:01")}, "AV_ALL": {container("g1", "番組")}})
	send := func(cmd device.Command) error {
		*requests = nil
		_, err := hub.Send(t.Context(), "diga:recorder", cmd)
		return err
	}
	check := func(want ...string) {
		t.Helper()
		var got []string
		for _, r := range *requests {
			_, r, _ = strings.Cut(r, "#")
			got = append(got, strings.TrimSpace(r))
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("要求 = %q\n期待 = %q", got, want)
		}
	}
	at := 3725
	if err := send(device.Command{Recording: "i1", Position: &at}); err != nil {
		t.Error(err)
	}
	check("Browse i1", "SetAVTransportURI http://192.168.0.14/a?b=1&amp;c=2", "Play", "GetTransportInfo", "Seek REL_TIME 1:02:05")

	if err := send(device.Command{Position: &at}); err != nil {
		t.Error(err)
	}
	check("Seek REL_TIME 1:02:05")

	if err := send(device.Command{Recording: "g1"}); err == nil || !strings.Contains(err.Error(), "フォルダ") {
		t.Errorf("フォルダ: err = %v", err)
	}
	check("Browse g1")
	if err := send(device.Command{Recording: "i1", Button: "STOP"}); err == nil {
		t.Error("再生とボタンを同時に受け付けた")
	}

	p, err := hub.Playback(t.Context(), "diga:recorder")
	if err != nil || p != (device.Playback{State: "playing", Title: "第1回", Position: 65, Duration: 2703}) {
		t.Errorf("%+v, %v", p, err)
	}
}
