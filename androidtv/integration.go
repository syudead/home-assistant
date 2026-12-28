// Package androidtv は Android TV と Google TV を、スマートフォンのリモコンアプリと
// 同じ通信(Android TV Remote protocol v2)で LAN から操作します。
package androidtv

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/syudead/home-assistant/device"
)

const remotePort = "6466"

// 電源を操作したあと、テレビから新しい状態が届くのを待つ時間。
const powerWait = 5 * time.Second

// 音量を操作したあと、新しい音量が届くのを待つ時間。普段は0.05秒ほどだが、2秒を超えたことがある。
const volumeWait = 3 * time.Second

// Integration は1台のテレビを共通 I/F につなぎます。
type Integration struct {
	name string
	addr string
	cert tls.Certificate
	s    *session // まだつないでいなければ nil
}

var _ device.Integration = (*Integration)(nil)

// NewIntegration の credential には、Pair が返した値を渡します。
func NewIntegration(name, host, credential string) (*Integration, error) {
	cert, err := parseCredential(credential)
	if err != nil {
		return nil, err
	}
	return &Integration{name: name, addr: net.JoinHostPort(host, remotePort), cert: cert}, nil
}

func (in *Integration) Devices(ctx context.Context) ([]device.Device, error) {
	s, err := in.session(ctx)
	if errors.Is(err, errUnpaired) {
		return nil, err
	}
	if err != nil {
		// 電源を切ると通信も止まるテレビがある。故障とは区別できないので、状態不明として出す。
		log.Printf("%s につながりません: %v", in.name, err)
		return []device.Device{in.device(false, device.Unknown)}, nil
	}
	// 音量は、つないだすぐあとに届く。知らせないテレビもあるので、長くは待たない。
	if on, _ := s.state(); on && s.currentVolume() == (volume{}) {
		ctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
		defer cancel()
		s.wait(ctx, func() bool { return s.volume != volume{} })
	}
	return []device.Device{in.current(s)}, nil
}

func (in *Integration) Send(ctx context.Context, d device.Device, cmd device.Command) (device.Device, error) {
	s, err := in.session(ctx)
	if errors.Is(err, errUnpaired) {
		return d, err
	}
	if err != nil {
		return d, fmt.Errorf("テレビにつながりません。主電源が入っているか、LAN につながっているかを確かめてください: %w", err)
	}
	if cmd.Power != nil {
		return in.setPower(ctx, s, *cmd.Power)
	}
	kind, value, _ := strings.Cut(cmd.Button, ":")
	if kind == "app" {
		err = s.open(apps[value])
	} else {
		var key int
		if key, err = strconv.Atoi(value); err == nil {
			if key == keyVolumeUp || key == keyVolumeDown {
				err = in.changeVolume(ctx, s, key)
			} else {
				err = s.press(key)
			}
		}
	}
	if err != nil {
		return d, err
	}
	return in.current(s), nil
}

// changeVolume は、テレビが知らせる音量で、効いたことを確かめます。
func (in *Integration) changeVolume(ctx context.Context, s *session, key int) error {
	before := s.currentVolume()
	if err := s.press(key); err != nil {
		return err
	}
	atLimit := key == keyVolumeUp && before.level >= before.max || key == keyVolumeDown && before.level == 0
	if before == (volume{}) || atLimit {
		return nil // 音量を知らせないテレビと、もう変わらないときは確かめられない
	}
	ctx, cancel := context.WithTimeout(ctx, volumeWait)
	defer cancel()
	if err := s.wait(ctx, func() bool { return s.volume != before }); err != nil {
		return errors.New("キーは送りましたが、テレビの音量が変わったことを確かめられませんでした")
	}
	return nil
}

// setPower は、今と違うときだけ電源キーを押します。電源キーは押すたびに切り替わるためです。
func (in *Integration) setPower(ctx context.Context, s *session, want bool) (device.Device, error) {
	if on, _ := s.state(); on == want {
		return in.current(s), nil
	}
	if err := s.press(keyPower); err != nil {
		return device.Device{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, powerWait)
	defer cancel()
	if err := s.wait(ctx, func() bool { return s.on == want }); err != nil {
		return in.device(want, device.Estimated), nil
	}
	return in.current(s), nil
}

func (in *Integration) session(ctx context.Context) (*session, error) {
	if in.s != nil {
		if _, alive := in.s.state(); alive {
			return in.s, nil
		}
		in.s = nil
	}
	s, err := connect(ctx, in.addr, in.cert)
	if err != nil {
		return nil, err
	}
	in.s = s
	return s, nil
}

// Check は、テレビにつながり、登録が有効なことを確かめます。
func (in *Integration) Check(ctx context.Context) error {
	_, err := in.session(ctx)
	if err != nil && !errors.Is(err, errUnpaired) {
		return fmt.Errorf("テレビにつながりません: %w", err)
	}
	return err
}

// Close は、送ったキーをテレビが処理するのを待ってから接続を閉じます。
func (in *Integration) Close() error {
	if in.s == nil {
		return nil
	}
	s := in.s
	in.s = nil
	return s.close()
}

// current は、テレビが知らせてきた今の状態です。
func (in *Integration) current(s *session) device.Device {
	on, _ := s.state()
	d := in.device(on, device.Confirmed)
	if v := s.currentVolume(); on && v != (volume{}) {
		level, name := float64(v.level), "音量"
		if v.muted {
			name = "音量(消音中)"
		}
		d.Measurements = []device.Measurement{{Name: name, Value: &level, At: v.at}}
	}
	return d
}

func (in *Integration) device(on bool, c device.Certainty) device.Device {
	return device.Device{ID: "tv", Name: in.name, Certainty: c, Power: &device.Power{On: on}, Buttons: buttons}
}
