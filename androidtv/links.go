package androidtv

import (
	"net/url"
	"strings"
)

// サイトと、それを開くアプリのパッケージ名。
var appOf = map[string]string{
	"youtube.com":    "com.google.android.youtube.tv",
	"netflix.com":    "com.netflix.ninja",
	"primevideo.com": "com.amazon.amazonvideo.livingroom",
}

// 画面に出す名前。ないものはパッケージ名のまま出す。
var appNames = map[string]string{
	"com.google.android.youtube.tv":           "YouTube",
	"com.google.android.youtube.tvmusic":      "YouTube Music",
	"com.netflix.ninja":                       "Netflix",
	"com.amazon.amazonvideo.livingroom":       "Prime Video",
	"jp.unext.tv.player":                      "U-NEXT",
	"com.android.vending":                     "Google Play ストア",
	"com.google.android.play.games":           "Google Play ゲーム",
	"com.google.android.tvlauncher":           "ホーム",
	"com.google.android.apps.tv.launcherx":    "ホーム",
	tvApp:                                     "テレビ",
	"jp.co.sharp.av.android.epglinker":        "番組表",
	"jp.co.sharp.av.android.reclistlinker":    "録画リスト",
	"jp.co.sharp.av.android.dlna.homenetwork": "ホームネットワーク",
	"jp.co.sharp.av.android.emanual":          "電子説明書",
	"jp.co.sharp.av.android.cocorovision":     "COCORO VISION",
	"jp.co.sharp.av.android.cocoromusic":      "COCORO MUSIC",
	"jp.unext.cocorovideo":                    "COCORO VIDEO",
	"com.mediatek.wwtv.mediaplayer":           "メディアプレーヤー",
}

// 起動しても使えない、テレビの内部用のアプリ。一覧に出さない。
var hiddenApps = []string{
	"com.mediatek.tvinput", "jp.co.sharp.av.android.systemupdate",
	"jp.co.sharp.av.android.tvcore", "jp.co.sharp.av.android.tvtest",
}

// resolve は、共有や検索で得た URL を、テレビのアプリが開ける形に直します。
// app は開くはずのアプリです。分からなければ空です。
func resolve(link string) (resolved, app string) {
	u, err := url.Parse(link)
	if err != nil {
		return link, ""
	}
	host := strings.ToLower(u.Hostname())
	path := strings.Split(strings.Trim(u.Path, "/"), "/")
	video := ""
	switch {
	case host == "youtu.be":
		video = path[0]
	case under(host, "youtube.com") && len(path) == 2 && (path[0] == "shorts" || path[0] == "live" || path[0] == "embed"):
		video = path[1]
	case under(host, "youtube.com") && path[0] == "watch":
		video = u.Query().Get("v")
	case under(host, "netflix.com") && len(path) > 1:
		// 言語の部分(/jp/)は除く。source=30 がないと、最後に見た作品が開く。
		for i, p := range path[:len(path)-1] {
			if p == "title" || p == "watch" {
				return "https://www.netflix.com/" + p + "/" + path[i+1] + "?source=30", appOf["netflix.com"]
			}
		}
	}
	if video != "" {
		q := url.Values{"v": {video}}
		for _, k := range []string{"t", "list"} {
			if v := u.Query().Get(k); v != "" {
				q.Set(k, v)
			}
		}
		return "https://www.youtube.com/watch?" + q.Encode(), appOf["youtube.com"]
	}
	for site, app := range appOf {
		if under(host, site) {
			return link, app
		}
	}
	return link, ""
}

func under(host, site string) bool { return host == site || strings.HasSuffix(host, "."+site) }
