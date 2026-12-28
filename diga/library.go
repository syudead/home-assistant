package diga

import (
	"cmp"
	"context"
	"encoding/xml"
	"errors"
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

// 1回に頼む件数。DMR-2CW200 は、いくつ頼んでも12件までしか返さない。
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

// listing は、覚えておいた一覧です。DIGA は1件に0.2秒ほどかかるので、長い一覧は毎回読めない。
type listing struct {
	entries  []device.Entry
	updateID string
	at       time.Time
}

// loading は、読んでいる途中の一覧です。done が閉じたら、entries か err が入っています。
type loading struct {
	done    chan struct{}
	entries []device.Entry
	err     error
}

const (
	listingTTL = time.Hour
	loadWait   = 3 * time.Minute
)

// browseAll はフォルダの中をすべて返します。ctx が終わっても読み込みは続け、次に頼まれたときに使います。
func (in *Integration) browseAll(ctx context.Context, folder string) ([]device.Entry, error) {
	in.mu.Lock()
	l := in.loads[folder]
	saved, ok := in.listings[folder]
	in.mu.Unlock()
	if l == nil && ok && time.Since(saved.at) < listingTTL {
		_, total, updateID, err := in.browsePage(ctx, folder, 0, 1)
		if err != nil {
			return nil, err
		}
		if total == len(saved.entries) && updateID == saved.updateID {
			return saved.entries, nil
		}
	}

	in.mu.Lock()
	if l = in.loads[folder]; l == nil {
		l = &loading{done: make(chan struct{})}
		in.loads[folder] = l
		go in.load(context.WithoutCancel(ctx), folder, l)
	}
	in.mu.Unlock()
	select {
	case <-l.done:
		return l.entries, l.err
	case <-ctx.Done():
		return nil, errors.New("DIGA の一覧を読み込んでいます。1分ほどしてから、もう一度試してください")
	}
}

func (in *Integration) load(ctx context.Context, folder string, l *loading) {
	ctx, cancel := context.WithTimeout(ctx, loadWait)
	defer cancel()
	entries, updateID, pages := []device.Entry{}, "", 0
	for {
		part, total, id, err := in.browsePage(ctx, folder, len(entries), pageSize)
		if err != nil {
			l.err = err
			break
		}
		entries, updateID, pages = append(entries, part...), id, pages+1
		if len(part) == 0 || len(entries) >= total {
			break
		}
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	if l.err == nil {
		l.entries = entries
		// すぐに読めるものは、続きの位置が古くならないよう、覚えずに毎回読む。
		if pages > 1 {
			in.listings[folder] = listing{entries, updateID, time.Now()}
		}
	}
	delete(in.loads, folder)
	close(l.done)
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

// browse は、DIGA が少しずつしか返さなくても、limit 件までそろえます。
func (in *Integration) browse(ctx context.Context, folder string, offset, limit int) (device.Page, error) {
	page := device.Page{Entries: []device.Entry{}}
	for {
		n := len(page.Entries)
		part, total, _, err := in.browsePage(ctx, folder, offset+n, limit-n)
		if err != nil {
			return device.Page{}, err
		}
		page.Entries, page.Total = append(page.Entries, part...), total
		if len(part) == 0 || len(page.Entries) >= limit || offset+len(page.Entries) >= total {
			return page, nil
		}
	}
}

func (in *Integration) browsePage(ctx context.Context, folder string, offset, limit int) (entries []device.Entry, total int, updateID string, err error) {
	var res struct {
		Result   string
		Total    int `xml:"TotalMatches"`
		UpdateID string
	}
	err = in.soap(ctx, contentDirectory, "Browse", []arg{
		{"ObjectID", folder}, {"BrowseFlag", "BrowseDirectChildren"}, {"Filter", "dc:title,dc:date,upnp:channelName,upnp:genre,res@duration,res@pxn:ResumePoint"},
		{"StartingIndex", strconv.Itoa(offset)}, {"RequestedCount", strconv.Itoa(limit)}, {"SortCriteria", ""},
	}, &res)
	if err != nil {
		return nil, 0, "", err
	}
	var list didl
	if err := xml.Unmarshal([]byte(res.Result), &list); err != nil {
		return nil, 0, "", fmt.Errorf("DIGA の一覧を解釈できません: %w", err)
	}
	for _, n := range list.Nodes {
		e := device.Entry{ID: n.ID, Title: n.Title, Folder: n.XMLName.Local == "container", Channel: n.Channel, Start: n.Date, Genres: n.Genres}
		if len(n.Res) > 0 {
			e.Seconds, e.ResumeSeconds = seconds(n.Res[0].Duration), seconds(n.Res[0].Resume)
		}
		entries = append(entries, e)
	}
	return entries, res.Total, res.UpdateID, nil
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
