package device_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/syudead/home-assistant/device"
	"github.com/syudead/home-assistant/device/devicetest"
)

type retryError struct{ at time.Time }

func (e retryError) Error() string      { return "混雑しています" }
func (e retryError) RetryAt() time.Time { return e.at }

func ptr[T any](v T) *T { return &v }

type fixture struct {
	hub  *device.Hub
	a, b *devicetest.Fake
	now  time.Time
}

func setup() *fixture {
	f := &fixture{hub: device.NewHub(), a: devicetest.New(), b: devicetest.New(), now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	f.hub.Now = func() time.Time { return f.now }
	f.hub.Add("a", "連携A", f.a)
	f.hub.Add("b", "連携B", f.b)
	return f
}

var ctx = context.Background()

func TestSendGoesToTheRightDeviceAndUpdatesState(t *testing.T) {
	f := setup()
	d, err := f.hub.Send(ctx, "b:lamp", device.Command{Brightness: ptr(70)})
	if err != nil || d.ID != "b:lamp" || d.Brightness.Percent != 70 {
		t.Fatalf("%+v, %v", d, err)
	}
	if len(f.a.Sends) != 0 || len(f.b.Sends) != 1 || f.b.Sends[0].ID != "lamp" {
		t.Errorf("送信先が違う: %v %v", f.a.Sends, f.b.Sends)
	}
	s := f.hub.State(ctx, false)
	if len(s.Devices) != 6 || s.Devices[0].Brightness.Percent != 40 || s.Devices[3].Brightness.Percent != 70 {
		t.Errorf("状態に反映されていない: %+v", s.Devices)
	}
	if f.b.Gets != 1 {
		t.Errorf("取得し直している: %d", f.b.Gets)
	}
	for _, id := range []string{"lamp", "c:lamp", "a:none", ""} {
		if _, err := f.hub.Send(ctx, id, device.Command{Power: ptr(true)}); !errors.Is(err, device.ErrNotFound) {
			t.Errorf("%q: %v", id, err)
		}
	}
}

func TestOneFailureDoesNotSpread(t *testing.T) {
	f := setup()
	f.hub.State(ctx, false)
	f.now = f.now.Add(time.Minute)
	f.a.Err = retryError{f.now.Add(2 * time.Minute)}
	for range 3 {
		s := f.hub.State(ctx, false)
		if len(s.Devices) != 6 || len(s.Errors) != 1 || s.Errors[0].Source != "連携A" {
			t.Fatalf("前回の内容と、不調な連携部を返すはず: %+v", s)
		}
		f.now = f.now.Add(10 * time.Second)
	}
	if f.a.Gets != 2 {
		t.Errorf("解除前に再取得している: %d", f.a.Gets)
	}
	if _, err := f.hub.Send(ctx, "b:heater", device.Command{Climate: &device.ClimateChange{Temp: ptr(22.0)}}); err != nil {
		t.Errorf("正常な連携部を操作できない: %v", err)
	}
	f.a.Err = nil
	if _, err := f.hub.Send(ctx, "a:heater", device.Command{Climate: &device.ClimateChange{Temp: ptr(22.0)}}); err == nil || len(f.a.Sends) != 0 {
		t.Error("古い状態のまま温度調整を送信してはいけない")
	}
	if _, err := f.hub.Send(ctx, "a:blind", device.Command{Button: "o"}); err != nil {
		t.Errorf("状態によらない操作は送れるはず: %v", err)
	}
	f.now = f.now.Add(2 * time.Minute)
	if s := f.hub.State(ctx, false); len(s.Errors) != 0 {
		t.Errorf("解除後も復帰しない: %v", s.Errors)
	}
}

func TestHangingIntegrationDoesNotBlockOthers(t *testing.T) {
	f := setup()
	f.a.Hang = make(chan struct{})
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	s := f.hub.State(short, false)
	if len(s.Devices) != 3 || len(s.Errors) != 1 || s.Errors[0].Source != "連携A" {
		t.Errorf("応答のある機器だけを返すはず: %+v", s)
	}
	if _, err := f.hub.Send(ctx, "b:lamp", device.Command{Power: ptr(false)}); err != nil {
		t.Error(err)
	}
	close(f.a.Hang)
	if s := f.hub.State(ctx, false); len(s.Devices) != 6 || len(s.Errors) != 0 || f.a.Gets != 1 {
		t.Errorf("待つのをやめた取得の結果を使うはず: %+v, %d", s, f.a.Gets)
	}
}

func TestRejectsWhatTheDeviceCannotDo(t *testing.T) {
	climate := func(c device.ClimateChange) device.Command { return device.Command{Climate: &c} }
	for _, tc := range []struct {
		name, id string
		cmd      device.Command
	}{
		{"空", "a:lamp", device.Command{}},
		{"ボタンと電源", "a:blind", device.Command{Button: "o", Power: ptr(true)}},
		{"オフと明るさ", "a:lamp", device.Command{Power: ptr(false), Brightness: ptr(1)}},
		{"ないボタン", "a:blind", device.Command{Button: "x"}},
		{"電源なし", "a:heater", device.Command{Power: ptr(false)}},
		{"明るさなし", "a:heater", device.Command{Brightness: ptr(1)}},
		{"明るさの範囲外", "a:lamp", device.Command{Brightness: ptr(101)}},
		{"温度調整なし", "a:lamp", climate(device.ClimateChange{Temp: ptr(21.0)})},
		{"空の温度調整", "a:heater", climate(device.ClimateChange{})},
		{"ない温度", "a:heater", climate(device.ClimateChange{Temp: ptr(99.0)})},
		{"ないモード", "a:heater", climate(device.ClimateChange{Mode: "cool"})},
		{"ない風量", "a:heater", climate(device.ClimateChange{Fan: "1"})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup()
			_, err := f.hub.Send(ctx, tc.id, tc.cmd)
			var invalid *device.InvalidError
			if !errors.As(err, &invalid) || len(f.a.Sends) != 0 {
				t.Errorf("err = %v, sends = %v", err, f.a.Sends)
			}
		})
	}
}
