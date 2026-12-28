package diga

import (
	"cmp"
	"context"
	"encoding/xml"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/syudead/home-assistant/device"
)

// allRecordings は「すべて」のフォルダです。中は番組ごとのフォルダで、その中に録画があります。
const allRecordings = "AV_ALL"

const pageSize = 50

// 検索で中まで見る、番組ごとのフォルダの数の上限。1つにつき1回以上の要求が要る。
const maxFolders = 20

var _ device.Library = (*Integration)(nil)

func (in *Integration) Browse(ctx context.Context, _ device.Device, q device.Query) (device.Page, error) {
	folder := cmp.Or(q.Folder, allRecordings)
	if q.Text == "" {
		return in.browse(ctx, folder, q.Offset, q.Limit)
	}
	// DIGA は検索に対応していないので、一覧を読んで探す。
	all, err := in.browseAll(ctx, folder)
	if err != nil {
		return device.Page{}, err
	}
	want := fold(q.Text)
	var found []device.Entry
	folders := 0
	for _, e := range all {
		if !strings.Contains(fold(e.Title), want) {
			continue
		}
		if !e.Folder || folders == maxFolders {
			found = append(found, e)
			continue
		}
		folders++
		items, err := in.browseAll(ctx, e.ID)
		if err != nil {
			return device.Page{}, err
		}
		found = append(found, items...)
	}
	slices.SortStableFunc(found, func(a, b device.Entry) int { return strings.Compare(b.Start, a.Start) }) // 新しい順
	page := device.Page{Total: len(found), Entries: []device.Entry{}}
	if q.Offset < len(found) {
		page.Entries = found[q.Offset:min(q.Offset+q.Limit, len(found))]
	}
	return page, nil
}

// fold は、全角と半角、大文字と小文字の違いを無視して比べられるようにします。
func fold(s string) string { return strings.ToLower(norm.NFKC.String(s)) }

func (in *Integration) browseAll(ctx context.Context, folder string) ([]device.Entry, error) {
	var out []device.Entry
	for {
		p, err := in.browse(ctx, folder, len(out), pageSize)
		if err != nil {
			return nil, err
		}
		out = append(out, p.Entries...)
		if len(p.Entries) == 0 || len(out) >= p.Total {
			return out, nil
		}
	}
}

type didl struct {
	Nodes []struct {
		XMLName xml.Name
		ID      string   `xml:"id,attr"`
		Title   string   `xml:"title"`
		Date    string   `xml:"date"`
		Channel string   `xml:"channelName"`
		Genres  []string `xml:"genre"`
		Res     []struct {
			URL      string `xml:",chardata"`
			Duration string `xml:"duration,attr"`
			Resume   string `xml:"ResumePoint,attr"`
		} `xml:"res"`
	} `xml:",any"`
}

func (in *Integration) browse(ctx context.Context, folder string, offset, limit int) (device.Page, error) {
	var res struct {
		Result string
		Total  int `xml:"TotalMatches"`
	}
	err := in.soap(ctx, contentDirectory, "Browse", []arg{
		{"ObjectID", folder}, {"BrowseFlag", "BrowseDirectChildren"}, {"Filter", "*"},
		{"StartingIndex", strconv.Itoa(offset)}, {"RequestedCount", strconv.Itoa(limit)}, {"SortCriteria", ""},
	}, &res)
	if err != nil {
		return device.Page{}, err
	}
	var list didl
	if err := xml.Unmarshal([]byte(res.Result), &list); err != nil {
		return device.Page{}, fmt.Errorf("DIGA の一覧を解釈できません: %w", err)
	}
	page := device.Page{Entries: []device.Entry{}, Total: res.Total}
	for _, n := range list.Nodes {
		e := device.Entry{ID: n.ID, Title: n.Title, Folder: n.XMLName.Local == "container", Channel: n.Channel, Start: n.Date, Genres: n.Genres}
		if len(n.Res) > 0 {
			e.Seconds, e.ResumeSeconds = seconds(n.Res[0].Duration), seconds(n.Res[0].Resume)
		}
		page.Entries = append(page.Entries, e)
	}
	return page, nil
}

// seconds は「1:02:03」や「1:02:03.000」を秒に直します。分からなければ 0 です。
func seconds(s string) int {
	h, rest, _ := strings.Cut(s, ":")
	m, sec, ok := strings.Cut(rest, ":")
	if !ok {
		return 0
	}
	d, err := time.ParseDuration(h + "h" + m + "m" + sec + "s")
	if err != nil {
		return 0
	}
	return int(d.Seconds())
}
