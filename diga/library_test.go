package diga

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/syudead/home-assistant/device"
)

const didlHead = `<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" xmlns:pxn="urn:schemas-panasonic-com:pxn">`

const srsResult = `<srs xmlns="urn:schemas-upnp-org:av:srs"><item id="s1"><title>ドラマ</title><scheduledChannelID type="DIGITAL,x">101,1</scheduledChannelID><scheduledStartDateTime>TUET00:55:00</scheduledStartDateTime><scheduledDuration>P01:00:00</scheduledDuration><scheduleState currentErrors="103">ERROR</scheduleState></item>
<item id="s2"><title>映画</title><scheduledStartDateTime>2026-12-29T01:45:00</scheduledStartDateTime><scheduledDuration>P02:10:00</scheduledDuration><scheduleState currentErrors="">OPERATIONAL</scheduleState></item></srs>`

func container(id, title string) string {
	return fmt.Sprintf(`<container id="%s" parentID="AV_ALL" restricted="1"><dc:title>%s</dc:title><upnp:class>object.container</upnp:class></container>`, id, title)
}

func item(id, title, date string) string {
	return fmt.Sprintf(`<item id="%s" parentID="x" restricted="0"><dc:title>%s</dc:title><dc:date>%s</dc:date>
<upnp:class>object.item.videoItem</upnp:class><upnp:channelName>NHK総合1・東京</upnp:channelName><upnp:genre>ドラマ</upnp:genre><upnp:genre>国内</upnp:genre>
<res protocolInfo="http-get:*:x:y" duration="0:45:03" pxn:ResumePoint="0:30:01">http://192.168.0.14/a?b=1&amp;c=2</res><res duration="0:45:03">x</res></item>`, id, title, date)
}

// newFake は、実機(DMR-2CW200)の応答の形をまねたサーバーにつなぎます。要求は requests に残します。
func newFake(t *testing.T, folders map[string][]string) (hub *device.Hub, requests *[]string) {
	requests = &[]string{}
	param := func(body, name string) string {
		m := regexp.MustCompile("<" + name + ">(.*?)</" + name + ">").FindStringSubmatch(body)
		if m == nil {
			return ""
		}
		return m[1]
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.URL.Path == "/Server0/SRS_control" {
			*requests = append(*requests, strings.Trim(r.Header.Get("SOAPAction"), `"`))
			var result bytes.Buffer
			xml.EscapeText(&result, []byte(srsResult))
			fmt.Fprintf(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:BrowseRecordSchedulesResponse xmlns:u="urn:schemas-upnp-org:service:ScheduledRecording:1"><Result>%s</Result><NumberReturned>2</NumberReturned><TotalMatches>2</TotalMatches><UpdateID>1</UpdateID></u:BrowseRecordSchedulesResponse></s:Body></s:Envelope>`, result.String())
			return
		}
		folder := param(string(b), "ObjectID")
		*requests = append(*requests, r.URL.Path+" "+strings.Trim(r.Header.Get("SOAPAction"), `"`)+" "+folder)
		nodes, ok := folders[folder]
		if !ok {
			w.WriteHeader(500)
			io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>701</errorCode><errorDescription>No such object</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>`)
			return
		}
		var from, count int
		fmt.Sscan(param(string(b), "StartingIndex"), &from)
		fmt.Sscan(param(string(b), "RequestedCount"), &count)
		var result bytes.Buffer
		part := nodes[min(from, len(nodes)):min(from+count, len(nodes))]
		xml.EscapeText(&result, []byte(didlHead+strings.Join(part, "")+"</DIDL-Lite>"))
		fmt.Fprintf(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:BrowseResponse xmlns:u="urn:schemas-upnp-org:service:ContentDirectory:2"><Result>%s</Result><NumberReturned>%d</NumberReturned><TotalMatches>%d</TotalMatches><UpdateID>1</UpdateID></u:BrowseResponse></s:Body></s:Envelope>`, result.String(), len(part), len(nodes))
	}))
	t.Cleanup(srv.Close)
	in := NewIntegration("DIGA", "192.168.0.14")
	in.http.Transport = &http.Transport{DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
		if addr != "192.168.0.14:60606" {
			t.Errorf("接続先 = %s", addr)
		}
		return new(net.Dialer).DialContext(ctx, "tcp", srv.Listener.Addr().String())
	}}
	hub = device.NewHub()
	hub.Add("diga", "DIGA", in)
	return hub, requests
}

func TestBrowse(t *testing.T) {
	groups := []string{container("g1", "ＮＨＫスペシャル"), container("g2", "ニュース")}
	for i := range 60 {
		groups = append(groups, container(fmt.Sprint("x", i), "番組"))
	}
	groups = append(groups, container("g3", "nhkスペシャル選"))
	hub, requests := newFake(t, map[string][]string{
		"AV_ALL": groups,
		"g1":     {item("i1", "第1回", "2022-01-15T23:45:01"), item("i2", "第2回", "2022-01-22T23:45:01")},
		"g3":     {item("i3", "再放送", "2022-01-20T00:00:00")},
	})
	browse := func(q device.Query) (device.Page, error) { return hub.Browse(t.Context(), "diga:recorder", q) }

	p, err := browse(device.Query{Limit: 2})
	if err != nil || p.Total != 63 || len(p.Entries) != 2 || !p.Entries[0].Folder || p.Entries[0].ID != "g1" {
		t.Fatalf("一覧 = %+v, err = %v", p, err)
	}
	if got := (*requests)[0]; got != "/Server0/CDS_control urn:schemas-upnp-org:service:ContentDirectory:2#Browse AV_ALL" {
		t.Errorf("要求 = %q", got)
	}

	p, err = browse(device.Query{Folder: "g1"})
	if err != nil || len(p.Entries) != 2 {
		t.Fatalf("フォルダ = %+v, err = %v", p, err)
	}
	e := p.Entries[0]
	if e.Folder || e.Title != "第1回" || e.Channel != "NHK総合1・東京" || e.Seconds != 2703 || e.ResumeSeconds != 1801 || len(e.Genres) != 2 {
		t.Errorf("録画 = %+v", e)
	}

	// 2ページ目にあるものと、全角と半角の違うものも見つける。
	p, err = browse(device.Query{Text: "ＮＨＫスペシャル", Limit: 2})
	if err != nil || p.Total != 3 || len(p.Entries) != 2 || p.Entries[0].ID != "i2" || p.Entries[1].ID != "i3" {
		t.Errorf("検索 = %+v, err = %v", p, err)
	}

	if _, err := browse(device.Query{Folder: "none"}); err == nil || !strings.Contains(err.Error(), "701") {
		t.Errorf("ないフォルダ: err = %v", err)
	}
	if _, err := browse(device.Query{Limit: 101}); err == nil {
		t.Error("多すぎる件数を通した")
	}
}

func TestReservations(t *testing.T) {
	hub, requests := newFake(t, nil)
	got, err := hub.Reservations(t.Context(), "diga:recorder")
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v, %v", got, err)
	}
	if r := got[0]; r.ID != "s1" || r.Title != "ドラマ" || r.Start != "毎週火曜 00:55" || r.Seconds != 3600 || !strings.Contains(r.Problem, "103") {
		t.Errorf("毎週の予約 = %+v", r)
	}
	if r := got[1]; r.Start != "2026-12-29T01:45:00" || r.Seconds != 7800 || r.Problem != "" {
		t.Errorf("1回の予約 = %+v", r)
	}
	if len(*requests) != 1 || !strings.HasSuffix((*requests)[0], "#BrowseRecordSchedules") {
		t.Errorf("要求 = %v", *requests)
	}
}
