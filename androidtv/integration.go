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
	on, _ := s.state()
	return []device.Device{in.device(on, device.Confirmed)}, nil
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
			err = s.press(key)
		}
	}
	if err != nil {
		return d, err
	}
	on, _ := s.state()
	return in.device(on, device.Confirmed), nil
}

// setPower は、今と違うときだけ電源キーを押します。電源キーは押すたびに切り替わるためです。
func (in *Integration) setPower(ctx context.Context, s *session, want bool) (device.Device, error) {
	if on, _ := s.state(); on == want {
		return in.device(want, device.Confirmed), nil
	}
	if err := s.press(keyPower); err != nil {
		return device.Device{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, powerWait)
	defer cancel()
	if err := s.wait(ctx, func() bool { return s.on == want }); err != nil {
		return in.device(want, device.Estimated), nil
	}
	return in.device(want, device.Confirmed), nil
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

func (in *Integration) device(on bool, c device.Certainty) device.Device {
	return device.Device{ID: "tv", Name: in.name, Certainty: c, Power: &device.Power{On: on}, Buttons: buttons}
}
