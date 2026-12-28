package diga

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/syudead/home-assistant/device"
)

var _ device.Player = (*Integration)(nil)

// 起動や番組の読み込みに時間がかかるので、再生が始まるまで待つ時間。
const (
	playWait = 20 * time.Second
	playPoll = 500 * time.Millisecond
)

var instance = arg{"InstanceID", "0"}

// play は、DIGA 自身を再生先にして録画を流し、始まったことを確かめます。
func (in *Integration) play(ctx context.Context, id string, position *int) error {
	raw, list, err := in.metadata(ctx, id)
	if err != nil {
		return err
	}
	n := list.Nodes[0]
	if len(n.Res) == 0 {
		return &device.InvalidError{Reason: fmt.Sprintf("「%s」は再生できる録画ではありません。フォルダなら、中の録画を選んでください", n.Title)}
	}
	// 最初の res が、変換していない元の録画。
	err = in.soap(ctx, avTransport, "SetAVTransportURI", []arg{
		instance, {"CurrentURI", strings.TrimSpace(n.Res[0].URL)}, {"CurrentURIMetaData", raw},
	}, nil)
	if err != nil {
		return err
	}
	if err := in.soap(ctx, avTransport, "Play", []arg{instance, {"Speed", "1"}}, nil); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, playWait)
	defer cancel()
	for {
		state, err := in.transportState(ctx)
		if err == nil && state == "PLAYING" {
			break
		}
		select {
		case <-time.After(playPoll):
		case <-ctx.Done():
			return errors.New("再生を頼みましたが、DIGA で始まったことを確かめられませんでした")
		}
	}
	if position == nil || *position == 0 {
		return nil
	}
	if err := in.seek(ctx, *position); err != nil {
		return fmt.Errorf("再生は始まりましたが、指定の位置に移れませんでした: %w", err)
	}
	return nil
}

func (in *Integration) seek(ctx context.Context, position int) error {
	target := fmt.Sprintf("%d:%02d:%02d", position/3600, position/60%60, position%60)
	return in.soap(ctx, avTransport, "Seek", []arg{instance, {"Unit", "REL_TIME"}, {"Target", target}}, nil)
}

func (in *Integration) transportState(ctx context.Context) (string, error) {
	var res struct{ CurrentTransportState string }
	err := in.soap(ctx, avTransport, "GetTransportInfo", []arg{instance}, &res)
	return res.CurrentTransportState, err
}

// Playback は、play で流したものの状態です。リモコンで選んだ録画は、DIGA が知らせないことがあります。
func (in *Integration) Playback(ctx context.Context, _ device.Device) (device.Playback, error) {
	state, err := in.transportState(ctx)
	if err != nil {
		return device.Playback{}, err
	}
	names := map[string]string{"PLAYING": "playing", "PAUSED_PLAYBACK": "paused", "TRANSITIONING": "loading"}
	p := device.Playback{State: "stopped"}
	if name, ok := names[state]; ok {
		p.State = name
	} else {
		return p, nil
	}
	var pos struct{ TrackDuration, TrackMetaData, RelTime string }
	if err := in.soap(ctx, avTransport, "GetPositionInfo", []arg{instance}, &pos); err != nil {
		return p, err
	}
	p.Position, p.Duration = seconds(pos.RelTime), seconds(pos.TrackDuration)
	var list didl
	if xml.Unmarshal([]byte(pos.TrackMetaData), &list) == nil && len(list.Nodes) > 0 {
		p.Title = list.Nodes[0].Title
	}
	return p, nil
}

// metadata は、1件の情報を、受け取った XML のままと、読み取った形で返します。Nodes は1つ以上あります。
func (in *Integration) metadata(ctx context.Context, id string) (string, didl, error) {
	var res struct{ Result string }
	var list didl
	err := in.soap(ctx, contentDirectory, "Browse", []arg{
		{"ObjectID", id}, {"BrowseFlag", "BrowseMetadata"}, {"Filter", "*"},
		{"StartingIndex", "0"}, {"RequestedCount", "1"}, {"SortCriteria", ""},
	}, &res)
	if err != nil {
		return "", list, err
	}
	if err := xml.Unmarshal([]byte(res.Result), &list); err != nil {
		return "", list, fmt.Errorf("DIGA の情報を解釈できません: %w", err)
	}
	if len(list.Nodes) == 0 {
		return "", list, fmt.Errorf("DIGA に %q がありません", id)
	}
	return res.Result, list, nil
}
