package androidtv

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rsa"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/syudead/home-assistant/device"
)

// ADB で使う機能です。Web UI と MCP にはログインがないので、任意のコマンドは受け付けず、
// ここに書いたものだけを実行します。

const adbPort = "5555"

const (
	adbWait     = 5 * time.Second
	allowWait   = 60 * time.Second // 画面の許可の表示に答えるのを待つ時間
	screenWait  = 15 * time.Second
	appsTTL     = 10 * time.Minute
	screenWidth = 1280
)

var (
	_                device.Player = (*Integration)(nil)
	_                device.Screen = (*Integration)(nil)
	errADBOff                      = &device.InvalidError{Reason: "この機能には ADB が要ります。Web UI の「LAN の機器の登録」で「ADB をつなぐ」を押してください"}
	launcherActivity               = regexp.MustCompile(`(?m)^\s*([\w.]+)/([\w.$]+)\s*$`)
)

// SetADB は、ADB を使うかを決めます。オンにするときは、テレビの画面で許可されるのを待ちます。
func (in *Integration) SetADB(ctx context.Context, on bool) error {
	if on {
		ctx, cancel := context.WithTimeout(ctx, allowWait)
		defer cancel()
		a, err := in.dialADB(ctx, true)
		if err != nil {
			return err
		}
		a.close()
	}
	in.adb.Store(on)
	return nil
}

func (in *Integration) dialADB(ctx context.Context, ask bool) (*adbConn, error) {
	key, ok := in.cert.PrivateKey.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("ADB に使える鍵がありません。テレビを登録し直してください")
	}
	return dialADB(ctx, in.adbAddr, key, ask)
}

// shell は、登録済みの ADB でコマンドを実行します。
func (in *Integration) shell(ctx context.Context, wait time.Duration, command string) ([]byte, error) {
	if !in.adb.Load() {
		return nil, errADBOff
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	a, err := in.dialADB(ctx, false)
	if err != nil {
		return nil, err
	}
	defer a.close()
	return a.exec(command)
}

// shellQuote は、シェルに1つの文字列として渡します。
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

type app struct {
	device.Option
	component string
}

// listApps は、ホーム画面に出るアプリを返します。
func (in *Integration) listApps(ctx context.Context) ([]app, error) {
	if time.Since(in.appsAt) < appsTTL {
		return in.apps, nil
	}
	out, err := in.shell(ctx, adbWait, "for c in LEANBACK_LAUNCHER LAUNCHER; do cmd package query-activities --brief -a android.intent.action.MAIN -c android.intent.category.$c; done")
	if err != nil {
		return nil, err
	}
	var found []app
	for _, m := range launcherActivity.FindAllStringSubmatch(string(out), -1) {
		if !slices.Contains(hiddenApps, m[1]) && !slices.ContainsFunc(found, func(a app) bool { return a.ID == m[1] }) {
			found = append(found, app{device.Option{ID: m[1], Name: cmp.Or(appNames[m[1]], m[1])}, m[1] + "/" + m[2]})
		}
	}
	if len(found) == 0 {
		return nil, fmt.Errorf("テレビのアプリの一覧を読み取れません (%.100q)", out)
	}
	in.apps, in.appsAt = found, time.Now()
	return found, nil
}

// addADB は、ADB で使える機能を d に加えます。つながらなければ、ほかの機能だけを使えるようにします。
func (in *Integration) addADB(ctx context.Context, d *device.Device) {
	if !in.adb.Load() || !d.Power.On {
		return
	}
	apps, err := in.listApps(ctx)
	if err != nil {
		log.Printf("%s の ADB を使えません: %v", in.name, err)
		return
	}
	for _, a := range apps {
		d.Apps = append(d.Apps, a.Option)
	}
	d.HasScreen, d.HasPlayback, d.TypesText = true, true, true
	in.addChannel(ctx, d)
}

func (in *Integration) launch(ctx context.Context, s *session, id string) error {
	apps, err := in.listApps(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(apps, func(a app) bool { return a.ID == id })
	if i < 0 {
		return fmt.Errorf("アプリ %q がありません", id)
	}
	out, err := in.shell(ctx, adbWait, "am start -n "+shellQuote(apps[i].component))
	if err != nil {
		return err
	}
	if bytes.Contains(out, []byte("Error")) || bytes.Contains(out, []byte("Exception")) {
		return fmt.Errorf("アプリを起動できません (%.200s)", bytes.TrimSpace(out))
	}
	if s.currentApp() == "" {
		return nil // 今のアプリを知らせないテレビでは確かめられない
	}
	ctx, cancel := context.WithTimeout(ctx, appWait)
	defer cancel()
	if err := s.wait(ctx, func() bool { return s.app == id }); err != nil {
		return errors.New("起動は頼みましたが、アプリが画面に出たことを確かめられませんでした")
	}
	return nil
}

func (in *Integration) stopApp(ctx context.Context, id string) error {
	out, err := in.shell(ctx, adbWait, "am force-stop "+shellQuote(id))
	if err == nil && len(bytes.TrimSpace(out)) > 0 {
		err = fmt.Errorf("アプリを終了できません (%.200s)", bytes.TrimSpace(out))
	}
	return err
}

func (in *Integration) typeText(ctx context.Context, text string) error {
	for _, r := range text {
		if r < ' ' || r > '~' {
			return &device.InvalidError{Reason: "テレビに打てるのは、半角の英数字と記号だけです"}
		}
	}
	// input は空白を %s で受け取る。
	out, err := in.shell(ctx, adbWait, "input text "+shellQuote(strings.ReplaceAll(text, " ", "%s")))
	if err == nil && len(bytes.TrimSpace(out)) > 0 {
		err = fmt.Errorf("文字を打てません (%.200s)", bytes.TrimSpace(out))
	}
	return err
}

// Screen は、今の画面の写しを JPEG で返します。
func (in *Integration) Screen(ctx context.Context, _ device.Device) ([]byte, error) {
	out, err := in.shell(ctx, screenWait, "screencap -p")
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, errors.New("テレビが画面を写せませんでした。放送や、著作権保護のある動画を映しているときは写せないことがあります")
	}
	config, err := png.DecodeConfig(bytes.NewReader(out))
	if err != nil || config.Width > 4096 || config.Height > 4096 {
		return nil, fmt.Errorf("テレビの画面を写せません (%.100q)", out)
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		return nil, fmt.Errorf("テレビの画面を写せません: %w", err)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, shrink(img, screenWidth), &jpeg.Options{Quality: 80}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// shrink は、幅が width を超えないように、周りの点を平均して縮めます。
func shrink(img image.Image, width int) image.Image {
	b := img.Bounds()
	if b.Dx() <= width {
		return img
	}
	w, h := width, max(b.Dy()*width/b.Dx(), 1)
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		y0, y1 := y*b.Dy()/h, (y+1)*b.Dy()/h
		for x := range w {
			x0, x1 := x*b.Dx()/w, (x+1)*b.Dx()/w
			var sr, sg, sb, n uint32
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					r, g, bl, _ := img.At(b.Min.X+sx, b.Min.Y+sy).RGBA()
					sr, sg, sb, n = sr+r>>8, sg+g>>8, sb+bl>>8, n+1
				}
			}
			out.SetRGBA(x, y, color.RGBA{uint8(sr / n), uint8(sg / n), uint8(sb / n), 255})
		}
	}
	return out
}

func (in *Integration) Playback(ctx context.Context, _ device.Device) (device.Playback, error) {
	out, err := in.shell(ctx, adbWait, "cat /proc/uptime; dumpsys media_session")
	if err != nil {
		return device.Playback{}, err
	}
	front := ""
	if in.s != nil {
		front = in.s.currentApp()
	}
	return parseSessions(string(out), front), nil
}

var (
	sessionPackage = regexp.MustCompile(`(?m)^\s*package=(\S+)`)
	sessionState   = regexp.MustCompile(`state=PlaybackState\s*\{\s*state=(?:\w+\()?(\d+)\)?, position=(-?\d+)[^}\n]*?speed=([\d.]+), updated=(\d+)`)
	sessionTitle   = regexp.MustCompile(`(?m)metadata:.*?description=(.*)$`)
)

// parseSessions は、1行目の起動からの秒数と、dumpsys media_session の出力から、再生中のものを選びます。
// front は前面のアプリです。放送は active=false のままなので、テレビアプリが前面なら番組名を返します。
func parseSessions(out, front string) device.Playback {
	first, rest, _ := strings.Cut(out, "\n")
	uptime, _, _ := strings.Cut(first, " ")
	now, _ := strconv.ParseFloat(uptime, 64)

	names := map[string]string{"2": "paused", "3": "playing", "6": "loading", "8": "loading"}
	best := device.Playback{State: "stopped"}
	// 1つの再生ごとの内容は、package= の行から次の package= の行まで。
	at := sessionPackage.FindAllStringSubmatchIndex(rest, -1)
	for i, m := range at {
		end := len(rest)
		if i+1 < len(at) {
			end = at[i+1][0]
		}
		block := rest[m[0]:end]
		state := sessionState.FindStringSubmatch(block)
		id := rest[m[2]:m[3]]
		onAir := id == tvApp && front == tvApp
		if state == nil || names[state[1]] == "" || !onAir && !strings.Contains(block, "active=true") {
			continue
		}
		p := device.Playback{State: names[state[1]], App: cmp.Or(appNames[id], id)}
		position, _ := strconv.ParseFloat(state[2], 64)
		speed, _ := strconv.ParseFloat(state[3], 64)
		updated, _ := strconv.ParseFloat(state[4], 64)
		position /= 1000
		if p.State == "playing" && now > 0 && position >= 0 { // position は updated の時点のもの
			position += max(now-updated/1000, 0) * speed
		}
		p.Position = max(int(position), 0)
		if t := sessionTitle.FindStringSubmatch(block); t != nil {
			title := strings.TrimSpace(t[1])
			for strings.HasSuffix(title, ", null") {
				title = strings.TrimSuffix(title, ", null")
			}
			if title != "null" {
				p.Title = title
			}
		}
		if p.State == "playing" {
			return p
		}
		if best.State == "stopped" {
			best = p
		}
	}
	return best
}
