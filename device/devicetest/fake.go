// Package devicetest は、実際の家電を動かさずに試すための模擬の機器です。
package devicetest

import (
	"context"
	"slices"
	"time"

	"github.com/syudead/home-assistant/device"
)

// Fake は、受け取った操作をそのまま状態に反映する連携部です。
type Fake struct {
	List  []device.Device
	Err   error         // nil でなければ、取得も操作もこのエラーになる
	Hang  chan struct{} // nil でなければ、閉じられるまで取得が返らない
	Gets  int
	Sends []Sent
}

type Sent struct {
	ID string
	device.Command
}

func (f *Fake) Devices(context.Context) ([]device.Device, error) {
	f.Gets++
	if f.Hang != nil {
		<-f.Hang
	}
	if f.Err != nil {
		return nil, f.Err
	}
	return slices.Clone(f.List), nil
}

func (f *Fake) Send(_ context.Context, d device.Device, cmd device.Command) (device.Device, error) {
	if f.Err != nil {
		return d, f.Err
	}
	f.Sends = append(f.Sends, Sent{d.ID, cmd})
	if cmd.Power != nil {
		d.Power = &device.Power{On: *cmd.Power}
	}
	if cmd.Brightness != nil {
		d.Brightness = &device.Brightness{Percent: *cmd.Brightness}
	}
	if cmd.Volume != nil {
		v := *d.Volume
		v.Level = *cmd.Volume
		d.Volume = &v
	}
	if ch := cmd.Climate; ch != nil {
		c := *d.Climate
		if ch.Temp != nil {
			c.Temp = ch.Temp
		}
		for _, f := range []struct {
			to   *string
			from string
		}{{&c.Mode, ch.Mode}, {&c.Fan, ch.Fan}, {&c.DirV, ch.DirV}, {&c.DirH, ch.DirH}} {
			if f.from != "" {
				*f.to = f.from
			}
		}
		d.Climate = &c
	}
	for i := range f.List {
		if f.List[i].ID == d.ID {
			f.List[i] = d
		}
	}
	return d, nil
}

func (f *Fake) Browse(_ context.Context, _ device.Device, q device.Query) (device.Page, error) {
	return device.Page{Entries: []device.Entry{{ID: "r1", Title: "録画 " + q.Text}}, Total: 1}, f.Err
}

func (f *Fake) Reservations(context.Context, device.Device) ([]device.Reservation, error) {
	return []device.Reservation{{ID: "s1", Title: "予約"}}, f.Err
}

// New は、できることの組み合わせが Nature Remo の家電とは違う機器を持つ Fake を返します。
func New() *Fake {
	temp, co2 := 21.5, 640.0
	return &Fake{List: []device.Device{
		{ID: "lamp", Name: "調光ランプ", Certainty: device.Confirmed,
			Power: &device.Power{On: true}, Brightness: &device.Brightness{Percent: 40}},
		{ID: "heater", Name: "床暖房", Certainty: device.Confirmed, // 電源を切れない温度調整
			Climate: &device.Climate{Mode: "floor", Temp: &temp, TempUnit: "℃", Modes: []device.ClimateMode{
				{Option: device.Option{ID: "floor", Name: "床"}, Temps: []float64{21, 21.5, 22}},
			}},
			Measurements: []device.Measurement{{Name: "CO2", Value: &co2, Unit: "ppm", At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}}},
		{ID: "blind", Name: "ブラインド", Certainty: device.Unknown,
			Buttons: []device.Button{{ID: "o", Name: "開ける"}, {ID: "c", Name: "閉める"}}},
	}}
}
