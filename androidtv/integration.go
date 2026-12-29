// Package androidtv は Android TV と Google TV を、スマートフォンのリモコンアプリと
// 同じ通信(Android TV Remote protocol v2)で LAN から操作します。
package androidtv

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/syudead/home-assistant/device"
)

const remotePort = "6466"

// 電源を操作したあと、テレビから新しい状態が届くのを待つ時間。
const powerWait = 5 * time.Second

// 音量を操作したあと、新しい音量が届くのを待つ時間。普段は0.05秒ほどだが、2秒を超えたことがある。
const volumeWait = 3 * time.Second

// URL を送ったあと、アプリが前面に出るのを待つ時間。
const appWait = 10 * time.Second

// テストで縮めるため、定数にはしない。どちらも実機での調整はまだ。
var (
	bootWait = 5 * time.Second // 電源を入れてから、アプリや放送を切り替えられるまで
	bandWait = 2 * time.Second // 地デジに切り替わるまで
)

// Integration は1台のテレビを共通 I/F につなぎます。
type Integration struct {
	name string
	addr string
	cert tls.Certificate
	s    *session // まだつないでいなければ nil

	adbAddr string
	adb     atomic.Bool // ADB を使うか
	apps    []app
	appsAt  time.Time

	channel  *device.Channel // 最後に読み取ったチャンネル
	seen     []device.Option // これまでに読み取ったチャンネル
	tunedLog string          // これより前のログは、選局する前のもの
	tunedAt  time.Time
}

var _ device.Integration = (*Integration)(nil)

// NewIntegration の credential には、Pair が返した値を渡します。
// adb は、テレビで ADB の接続を許可済みで、使うときに true にします。
func NewIntegration(name, host, credential string, adb bool) (*Integration, error) {
	cert, err := parseCredential(credential)
	if err != nil {
		return nil, err
	}
	in := &Integration{name: name, addr: net.JoinHostPort(host, remotePort), cert: cert, adbAddr: net.JoinHostPort(host, adbPort)}
	in.adb.Store(adb)
	return in, nil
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
	d := in.current(s)
	in.addADB(ctx, &d)
	return []device.Device{d}, nil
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
	switch {
	case cmd.Volume != nil:
		err = in.setVolume(ctx, s, *cmd.Volume)
	case cmd.Channel != "":
		err = in.tune(ctx, s, cmd.Channel)
	case cmd.URL != "":
		err = in.openURL(ctx, s, cmd.URL)
	case cmd.App != "":
		err = in.launch(ctx, s, cmd.App)
	case cmd.StopApp != "":
		err = in.stopApp(ctx, cmd.StopApp)
	case cmd.Text != "":
		err = in.typeText(ctx, cmd.Text)
	case kind == "app":
		err = in.openURL(ctx, s, apps[value])
	default:
		var key int
		if key, err = strconv.Atoi(value); err == nil {
			if slices.Contains(tuneKeys, key) {
				in.willTune(ctx)
			}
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
	next := in.current(s)
	in.addADB(ctx, &next)
	return next, nil
}

// setVolume は、1段ずつ変えて want に合わせます。値を直接指定する方法はありません。
func (in *Integration) setVolume(ctx context.Context, s *session, want int) error {
	for {
		v := s.currentVolume()
		if v == (volume{}) {
			return errors.New("テレビが今の音量を知らせてきません")
		}
		if v.level == want {
			return nil
		}
		key := keyVolumeUp
		if v.level > want {
			key = keyVolumeDown
		}
		if err := in.changeVolume(ctx, s, key); err != nil {
			return fmt.Errorf("音量 %d で止まりました: %w", s.currentVolume().level, err)
		}
	}
}

// turnOn は、電源が切れていれば入れて、操作を受け付けるまで待ちます。
func (in *Integration) turnOn(ctx context.Context, s *session) error {
	if on, _ := s.state(); on {
		return nil
	}
	if _, err := in.setPower(ctx, s, true); err != nil {
		return err
	}
	if on, _ := s.state(); !on {
		return errors.New("テレビの電源が入ったことを確かめられませんでした")
	}
	time.Sleep(bootWait)
	return nil
}

// tune は、地デジ、チャンネルの番号の順にキーを押します。
func (in *Integration) tune(ctx context.Context, s *session, id string) error {
	i := slices.IndexFunc(channels, func(c channel) bool { return c.ID == id })
	byID := strings.HasPrefix(id, channelPrefix)
	if i < 0 && !byID {
		return fmt.Errorf("チャンネル %q はありません", id)
	}
	if err := in.turnOn(ctx, s); err != nil {
		return err
	}
	in.willTune(ctx)
	if byID {
		if err := in.tuneByID(ctx, id); err != nil {
			return err
		}
		return in.checkTuned(ctx, id)
	}
	if err := s.press(keyTerrestrial); err != nil {
		return err
	}
	time.Sleep(bandWait)
	if err := s.press(channels[i].number); err != nil {
		return err
	}
	return in.checkTuned(ctx, id)
}

// openURL は、URL に対応するアプリで開き、分かる範囲で、そのアプリが前面に出たことを確かめます。
func (in *Integration) openURL(ctx context.Context, s *session, link string) error {
	if err := in.turnOn(ctx, s); err != nil {
		return err
	}
	link, app := resolve(link)
	if err := s.open(link); err != nil {
		return err
	}
	if app == "" || s.currentApp() == "" {
		return nil // 知らないアプリと、アプリを知らせないテレビでは確かめられない
	}
	ctx, cancel := context.WithTimeout(ctx, appWait)
	defer cancel()
	if err := s.wait(ctx, func() bool { return s.app == app }); err != nil {
		return errors.New("URL は送りましたが、テレビでアプリが開いたことを確かめられませんでした")
	}
	return nil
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
		d.Volume = &device.Volume{Level: v.level, Max: v.max, Muted: v.muted}
	}
	if app := s.currentApp(); on && app != "" {
		d.App = &device.Option{ID: app, Name: cmp.Or(appNames[app], app)}
	}
	return d
}

func (in *Integration) device(on bool, c device.Certainty) device.Device {
	d := device.Device{
		ID: "tv", Name: in.name, Certainty: c, Power: &device.Power{On: on}, OpensURL: true, Buttons: buttons,
	}
	for _, c := range channels {
		d.Channels = append(d.Channels, c.Option)
	}
	return d
}
