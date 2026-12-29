package androidtv

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/syudead/home-assistant/device"
)

// AQUOS(4T-C48CQ1)のテレビアプリは、放送を映している間、番組情報を受け取るたび(約1分おき)に
// 今のチャンネルをログに書きます。ほかに読む方法がないので、ADB でこのログだけを読みます。

const (
	tvApp      = "jp.co.sharp.av.android.aquostvapp"
	logCommand = `logcat -d -b main -v time -s AquosTvApp_MainActivity:D TvServiceCecFunction:D | grep -E 'CurrentChannel|LastChannelID' | tail -n 6`
	// 選局したあと、古い記録を避けて新しい記録を待つ時間。これを過ぎれば古い記録はログから消えている。
	staleLog = 3 * time.Minute
	tuneWait = 5 * time.Second
	// この番号の前に付けて、テレビの中のチャンネルの ID を表す。
	channelPrefix = "tv:"
)

var (
	logTime    = `(?m)^(\d\d-\d\d \d\d:\d\d:\d\d\.\d+).*?`
	logChannel = regexp.MustCompile(logTime + `CurrentChannel : Channel\{id=(\d+),.*?displayNumber=([^,]*), displayName=([^,]*),`)
	logProgram = regexp.MustCompile(`LastChannelID : (\d+)\s+Program : .*?title=(.*?), startTimeUtcSec=`)
)

// parseChannel は、after より新しい記録のうち、最後のものを返します。なければ nil です。
func parseChannel(out, after string) *device.Channel {
	var c *device.Channel
	for _, m := range logChannel.FindAllStringSubmatch(out, -1) {
		if m[1] > after {
			c = &device.Channel{ID: channelPrefix + m[2], Number: m[3], Name: m[4]}
		}
	}
	if c == nil {
		return nil
	}
	for _, m := range logProgram.FindAllStringSubmatch(out, -1) {
		if channelPrefix+m[1] == c.ID {
			c.Program = m[2]
		}
	}
	return c
}

// readChannel は、今のチャンネルを読んで覚えます。
func (in *Integration) readChannel(ctx context.Context) error {
	if time.Since(in.tunedAt) > staleLog {
		in.tunedLog = ""
	}
	out, err := in.shell(ctx, adbWait, logCommand)
	if err != nil {
		return err
	}
	c := parseChannel(string(out), in.tunedLog)
	if c == nil {
		return nil
	}
	in.channel = c
	if !slices.ContainsFunc(in.seen, func(o device.Option) bool { return o.ID == c.ID }) {
		in.seen = append(slices.Clone(in.seen), device.Option{ID: c.ID, Name: c.Name + "(" + c.Number + ")"})
	}
	return nil
}

// addChannel は、放送を映していれば今のチャンネル、別のアプリなら最後に見ていたチャンネルを加えます。
func (in *Integration) addChannel(ctx context.Context, d *device.Device) {
	onTV := d.App != nil && d.App.ID == tvApp
	if onTV {
		if err := in.readChannel(ctx); err != nil {
			log.Printf("%s のチャンネルを読めません: %v", in.name, err)
		}
	}
	if onTV {
		d.CurrentChannel = in.channel
	} else {
		d.LastChannel = in.channel
	}
	d.Channels = append(d.Channels, in.seen...)
}

// willTune は、今より前の記録を、これからの選局の結果と取り違えないようにします。
func (in *Integration) willTune(ctx context.Context) {
	in.channel = nil
	if !in.adb.Load() {
		return
	}
	out, err := in.shell(ctx, adbWait, "date '+%m-%d %H:%M:%S.999'")
	if err != nil {
		log.Printf("%s の時刻を読めません: %v", in.name, err)
		return
	}
	in.tunedLog, in.tunedAt = strings.TrimSpace(string(out)), time.Now()
}

// tuneByID は、テレビの中の ID でチャンネルを選びます。番号の同じ局も区別できます。
func (in *Integration) tuneByID(ctx context.Context, id string) error {
	out, err := in.shell(ctx, adbWait, "am start -a android.intent.action.VIEW -t vnd.android.cursor.item/channel -d "+
		shellQuote("content://android.media.tv/channel/"+strings.TrimPrefix(id, channelPrefix))+" -n "+tvApp+"/.MainActivity")
	if err != nil {
		return err
	}
	if text := strings.TrimSpace(string(out)); strings.Contains(text, "Error") || strings.Contains(text, "Exception") {
		return fmt.Errorf("チャンネルを選べません (%.200s)", text)
	}
	return nil
}

// checkTuned は、選んだチャンネルになったことを、分かる範囲で確かめます。
func (in *Integration) checkTuned(ctx context.Context, id string) error {
	if in.tunedLog == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, tuneWait)
	defer cancel()
	for in.channel == nil {
		if err := in.readChannel(ctx); err != nil {
			return nil // 選局はできているかもしれない。結果は次に読んだときに分かる
		}
		select {
		case <-time.After(500 * time.Millisecond):
		case <-ctx.Done():
			return nil
		}
	}
	if strings.HasPrefix(id, channelPrefix) && in.channel.ID != id {
		return errors.New("選局しましたが、テレビは " + cmp.Or(in.channel.Name, in.channel.Number) + " を映しています")
	}
	return nil
}
