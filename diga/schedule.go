package diga

import (
	"cmp"
	"context"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"

	"github.com/syudead/home-assistant/device"
)

var _ device.Scheduler = (*Integration)(nil)

type schedules struct {
	Items []struct {
		ID       string `xml:"id,attr"`
		Title    string `xml:"title"`
		Channel  string `xml:"scheduledCDSObjectID"`
		Start    string `xml:"scheduledStartDateTime"`
		Duration string `xml:"scheduledDuration"`
		State    struct {
			Value  string `xml:",chardata"`
			Errors string `xml:"currentErrors,attr"`
		} `xml:"scheduleState"`
	} `xml:"item"`
}

func (in *Integration) Reservations(ctx context.Context, _ device.Device) ([]device.Reservation, error) {
	out := []device.Reservation{}
	for {
		var res struct {
			Result string
			Total  int `xml:"TotalMatches"`
		}
		err := in.soap(ctx, scheduledRecording, "BrowseRecordSchedules", []arg{
			{"Filter", "*:*"}, {"StartingIndex", strconv.Itoa(len(out))}, {"RequestedCount", strconv.Itoa(pageSize)}, {"SortCriteria", ""},
		}, &res)
		if err != nil {
			return nil, err
		}
		var list schedules
		if res.Result != "" {
			if err := xml.Unmarshal([]byte(res.Result), &list); err != nil {
				return nil, fmt.Errorf("DIGA の予約の一覧を解釈できません: %w", err)
			}
		}
		for _, s := range list.Items {
			r := device.Reservation{ID: s.ID, Title: s.Title, Channel: in.channelName(ctx, s.Channel), Start: startName(s.Start),
				Seconds: seconds(strings.TrimPrefix(s.Duration, "P"))}
			if strings.TrimSpace(s.State.Value) == "ERROR" {
				r.Problem = fmt.Sprintf("DIGA がエラーとしています (コード %s)", s.State.Errors)
			}
			out = append(out, r)
		}
		if len(list.Items) == 0 || len(out) >= res.Total {
			return out, nil
		}
	}
}

// channelName は、チャンネルの ID を放送局の名前に直します。調べられなければ ID のままです。
func (in *Integration) channelName(ctx context.Context, id string) string {
	if id == "" {
		return ""
	}
	if name, ok := in.channels[id]; ok {
		return name
	}
	name := id
	if _, list, err := in.metadata(ctx, id); err == nil {
		name = cmp.Or(list.Nodes[0].Channel, list.Nodes[0].Title, id)
	}
	in.channels[id] = name
	return name
}

var weekdays = map[string]string{
	"SUN": "日曜", "MON": "月曜", "TUE": "火曜", "WED": "水曜", "THU": "木曜", "FRI": "金曜", "SAT": "土曜",
}

// startName は、毎週の予約の「TUET00:55:00」を「毎週火曜 00:55」に直します。ほかの形はそのまま返します。
func startName(s string) string {
	if len(s) >= 9 && weekdays[s[:3]] != "" && s[3] == 'T' {
		return "毎週" + weekdays[s[:3]] + " " + s[4:9]
	}
	return s
}
