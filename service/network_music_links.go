package service

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	xhtml "golang.org/x/net/html"
)

type MusicCard struct {
	Platform string `json:"platform"`
	URL      string `json:"url"`
	Title    string `json:"title"`
	Embed    string `json:"embed"`
	Height   int    `json:"height"`
	Cover    string `json:"cover,omitempty"`
	Group    string `json:"group,omitempty"`
}

var (
	ErrMusicLink  = errors.New("请粘贴一条支持的单曲、歌单或专辑链接")
	ErrMusicShort = errors.New("分享链接解析失败，请复制歌曲详情页的完整链接")
	musicLinks    = regexp.MustCompile(`(?i)https?://[^\s<>"'，。；【】]+`)
	musicDigits   = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)
	musicName     = regexp.MustCompile(`[《「](.{1,100}?)[》」]`)
	neteasePath   = regexp.MustCompile(`^/(?:m/)?(song|album|playlist|toplist|program|dj|voice|voiceList|outchain/player)(?:/([0-9]+))?/?$`)
	qqPath        = regexp.MustCompile(`^/(?:n/)?(?:yqq/song|ryqq/songDetail|ryqq_v2/songDetail)/([a-zA-Z0-9]+)(?:\.html)?/?$`)
	qqMid         = regexp.MustCompile(`^[a-zA-Z0-9]{6,24}$`)
	soundPath     = regexp.MustCompile(`^/[\w-]+/(?:sets/)?[\w-]+$`)
	applePath     = regexp.MustCompile(`^/[a-z]{2}(?:-[a-z]{2})?/(album|song|playlist)/(?:[^/]+/)?[\w.-]+$`)
	deezerPath    = regexp.MustCompile(`^/(?:[a-z]{2}/)?(track|album|playlist)/([0-9]+)$`)
	tidalPath     = regexp.MustCompile(`^/(?:browse/)?(track|album|playlist)/([\w-]+)$`)
	audiomackPath = regexp.MustCompile(`^/[\w-]+/(song|album|playlist)/[\w-]+$`)
	bandcampPath  = regexp.MustCompile(`^/EmbeddedPlayer/(album|track)=([0-9]+)(?:/[\w]+=[\w-]+)*$`)
	spotifyPath   = regexp.MustCompile(`^/(?:intl-[a-z]{2}/)?(track|album|playlist)/[a-zA-Z0-9]+$`)
)

func musicURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Host == "" || u.Host != u.Hostname() || (u.Scheme != "https" && u.Scheme != "http") || strings.Contains(u.Path, `..`) || strings.Contains(u.Path, `\`) {
		return nil, ErrMusicLink
	}
	u.Scheme = "https"
	u.Host = strings.ToLower(u.Host)
	return u, nil
}

// Short links never inherit cookies, proxy settings or channel app LAN exceptions.
var musicHTTP = &http.Client{
	Timeout:       4 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Transport: &http.Transport{
		MaxResponseHeaderBytes: 32768,
		IdleConnTimeout:        30 * time.Second,
		DialContext:            (&net.Dialer{Timeout: 3 * time.Second, Control: musicDialControl}).DialContext,
	},
}

func musicDialControl(_, address string, _ syscall.RawConn) error {
	target, err := netip.ParseAddrPort(address)
	if err != nil || target.Port() != 443 || !channelAppPublicAddress(target.Addr()) {
		return ErrMusicShort
	}
	return nil
}

func shortProvider(u *url.URL) string {
	switch u.Host {
	case "163cn.tv":
		return "netease"
	case "c6.y.qq.com", "c.y.qq.com", "i.y.qq.com", "y.qq.com":
		if strings.HasPrefix(u.Path, "/base/fcgi-bin/u") || strings.HasPrefix(u.Path, "/n/ryqq/songDetail/short/") {
			return "qq"
		}
	case "on.soundcloud.com":
		return "soundcloud"
	}
	return ""
}

func expandMusicLink(ctx context.Context, u *url.URL) (*url.URL, error) {
	family := shortProvider(u)
	for i := 0; i < 3; i++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, ErrMusicShort
		}
		resp, err := musicHTTP.Do(req)
		if err != nil {
			return nil, ErrMusicShort
		}
		resp.Body.Close()
		next, err := resp.Location()
		if err != nil || resp.StatusCode < 300 || resp.StatusCode >= 400 || len(next.String()) > 4096 {
			return nil, ErrMusicShort
		}
		u, err = musicURL(next.String())
		if err != nil {
			return nil, ErrMusicShort
		}
		if shortProvider(u) == family {
			continue
		}
		switch family {
		case "netease":
			if u.Host == "music.163.com" || u.Host == "y.music.163.com" || u.Host == "www.music.163.com" {
				return u, nil
			}
		case "qq":
			if u.Host == "y.qq.com" || u.Host == "i.y.qq.com" || u.Host == "c.y.qq.com" {
				return u, nil
			}
		case "soundcloud":
			if u.Host == "soundcloud.com" || u.Host == "www.soundcloud.com" || u.Host == "m.soundcloud.com" {
				return u, nil
			}
		}
		break
	}
	return nil, ErrMusicShort
}

func ResolveMusic(ctx context.Context, text string, metadata bool) (MusicCard, error) {
	var card MusicCard
	if len(text) > 4096 {
		return card, ErrMusicLink
	}
	text = strings.TrimSpace(html.UnescapeString(text))
	if strings.HasPrefix(strings.ToLower(text), "<iframe") {
		z := xhtml.NewTokenizer(strings.NewReader(text))
		if z.Next() != xhtml.StartTagToken {
			return card, ErrMusicLink
		}
		tag := z.Token()
		if tag.Data != "iframe" {
			return card, ErrMusicLink
		}
		text = ""
		for _, attr := range tag.Attr {
			if attr.Key == "src" {
				text = attr.Val
				break
			}
		}
	}
	if strings.HasPrefix(text, "//") {
		text = "https:" + text
	}
	links := musicLinks.FindAllString(text, 2)
	if len(links) != 1 {
		return card, ErrMusicLink
	}
	u, err := musicURL(strings.TrimRight(links[0], ").,;）】》"))
	if err != nil {
		return card, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if shortProvider(u) != "" {
		if !metadata {
			return card, ErrMusicLink
		}
		u, err = expandMusicLink(ctx, u)
		if err != nil {
			return card, err
		}
	}
	card, err = musicCardForURL(u)
	if err != nil {
		return card, err
	}
	if metadata {
		if name := musicName.FindStringSubmatch(text); name != nil {
			card.Title = name[1]
		}
		if card.Platform == "网易云音乐" || card.Platform == "QQ音乐" {
			musicPageMetadata(ctx, &card)
		}
	}
	return card, nil
}

func musicCardForURL(u *url.URL) (MusicCard, error) {
	var c MusicCard
	q := u.Query()
	path := strings.TrimSuffix(u.Path, "/")
	switch u.Host {
	case "music.163.com", "y.music.163.com", "www.music.163.com":
		if strings.HasPrefix(u.Fragment, "/") {
			fragment, err := url.ParseRequestURI(u.Fragment)
			if err != nil {
				return c, ErrMusicLink
			}
			path, q = fragment.Path, fragment.Query()
		}
		m := neteasePath.FindStringSubmatch(path)
		if m == nil {
			return c, ErrMusicLink
		}
		id := q.Get("id")
		if id == "" && m[1] != "voice" && m[1] != "voiceList" {
			id = m[2]
		}
		kind := map[string]string{"playlist": "0", "toplist": "0", "album": "1", "song": "2", "program": "3", "dj": "3", "voice": "3", "voiceList": "3"}[m[1]]
		if m[1] == "outchain/player" {
			kind = q.Get("type")
		}
		resource := map[string]string{"0": "playlist", "1": "album", "2": "song", "3": "program"}[kind]
		if resource == "" || !musicDigits.MatchString(id) {
			return c, ErrMusicLink
		}
		h := 66
		if kind == "0" || kind == "1" {
			h = 320
		}
		c.Platform, c.Height = "网易云音乐", h+20
		c.URL = "https://music.163.com/" + resource + "?id=" + id
		c.Embed = "https://music.163.com/outchain/player?type=" + kind + "&id=" + id + "&auto=0&height=" + strconv.Itoa(h)
		c.Title = map[string]string{"0": "歌单", "1": "专辑", "2": "单曲", "3": "节目"}[kind] + " " + id
	case "y.qq.com", "i.y.qq.com", "c.y.qq.com":
		id := q.Get("songid")
		mid := q.Get("songmid")
		if mid == "" {
			mid = q.Get("mid")
		}
		if m := qqPath.FindStringSubmatch(path); m != nil {
			mid = m[1]
		}
		if musicDigits.MatchString(id) {
			c.URL = "https://i.y.qq.com/v8/playsong.html?songid=" + id
			c.Embed = "https://i.y.qq.com/n2/m/outchain/player/index.html?songid=" + id + "&songtype=0"
		} else if qqMid.MatchString(mid) {
			id = mid
			c.URL = "https://y.qq.com/n/ryqq/songDetail/" + mid
		} else {
			return c, ErrMusicLink
		}
		c.Platform, c.Title, c.Height = "QQ音乐", "单曲 "+id, 86
	case "soundcloud.com", "www.soundcloud.com", "m.soundcloud.com":
		if !soundPath.MatchString(path) {
			return c, ErrMusicLink
		}
		c.Platform, c.Height = "SoundCloud", 166
		c.URL = "https://soundcloud.com" + path
		c.Embed = "https://w.soundcloud.com/player/?url=" + url.QueryEscape(c.URL) + "&auto_play=false&show_comments=false"
	case "mixcloud.com", "www.mixcloud.com":
		if !soundPath.MatchString(path) {
			return c, ErrMusicLink
		}
		c.Platform, c.Height = "Mixcloud", 180
		c.URL = "https://www.mixcloud.com" + path + "/"
		c.Embed = "https://www.mixcloud.com/widget/iframe/?feed=" + url.QueryEscape(path+"/")
	case "music.apple.com", "embed.music.apple.com":
		if !applePath.MatchString(path) {
			return c, ErrMusicLink
		}
		path = (&url.URL{Path: path}).EscapedPath()
		if id := q.Get("i"); musicDigits.MatchString(id) {
			path += "?i=" + id
		}
		c.Platform, c.Height = "Apple Music", 350
		c.URL, c.Embed = "https://music.apple.com"+path, "https://embed.music.apple.com"+path
	case "deezer.com", "www.deezer.com":
		m := deezerPath.FindStringSubmatch(path)
		if m == nil {
			return c, ErrMusicLink
		}
		c.Platform, c.Height = "Deezer", 300
		c.URL, c.Embed = "https://www.deezer.com"+path, "https://widget.deezer.com/widget/dark/"+m[1]+"/"+m[2]
	case "tidal.com", "listen.tidal.com":
		m := tidalPath.FindStringSubmatch(path)
		if m == nil {
			return c, ErrMusicLink
		}
		c.Platform, c.Height = "TIDAL", 320
		c.URL, c.Embed = "https://tidal.com"+path, "https://embed.tidal.com/"+m[1]+"s/"+m[2]
	case "audiomack.com", "www.audiomack.com":
		if !audiomackPath.MatchString(path) {
			return c, ErrMusicLink
		}
		c.Platform, c.Height = "Audiomack", 320
		c.URL, c.Embed = "https://audiomack.com"+path, "https://audiomack.com/embed"+path
	case "bandcamp.com":
		m := bandcampPath.FindStringSubmatch(path)
		if m == nil {
			return c, ErrMusicLink
		}
		c.Platform, c.Height = "Bandcamp", 350
		c.URL = "https://bandcamp.com/EmbeddedPlayer/" + m[1] + "=" + m[2] + "/size=large/"
		c.Embed = c.URL
	case "open.spotify.com":
		if !spotifyPath.MatchString(path) {
			return c, ErrMusicLink
		}
		c.Platform, c.URL = "Spotify", "https://open.spotify.com"+path
	default:
		return c, ErrMusicLink
	}
	if c.Title == "" {
		c.Title = strings.ReplaceAll(path[strings.LastIndex(path, "/")+1:], "-", " ")
	}
	return c, nil
}

// Only use public metadata; never fetch or relay audio streams.
func musicPageMetadata(ctx context.Context, c *MusicCard) {
	target := c.URL
	if c.Platform == "QQ音乐" {
		key := "songmid=" + target[strings.LastIndex(target, "/")+1:]
		if c.Embed != "" {
			key = target[strings.Index(target, "?")+1:]
		}
		target = "https://c.y.qq.com/v8/fcg-bin/fcg_play_single_song.fcg?format=json&" + key
	}
	req, err := http.NewRequestWithContext(ctx, "GET", target, nil)
	if err != nil {
		return
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := musicHTTP.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return
	}
	body := io.LimitReader(resp.Body, 256<<10)
	if c.Platform == "QQ音乐" {
		var result struct {
			Data []struct {
				ID     int64
				Name   string
				Album  struct{ Mid string }
				Singer []struct{ Name string }
			}
		}
		if json.NewDecoder(body).Decode(&result) == nil && len(result.Data) > 0 && result.Data[0].ID > 0 {
			song := result.Data[0]
			u, _ := url.Parse("https://i.y.qq.com/v8/playsong.html?songid=" + strconv.FormatInt(song.ID, 10))
			*c, _ = musicCardForURL(u)
			if len(song.Singer) > 0 {
				song.Name += " · " + song.Singer[0].Name
			}
			if song.Name != "" && len(song.Name) <= 400 {
				c.Title = song.Name
			}
			if qqMid.MatchString(song.Album.Mid) {
				c.Cover = "https://y.gtimg.cn/music/photo_new/T002R300x300M000" + song.Album.Mid + ".jpg"
			}
		}
		return
	}
	z := xhtml.NewTokenizer(body)
	for {
		switch z.Next() {
		case xhtml.ErrorToken:
			return
		case xhtml.StartTagToken, xhtml.SelfClosingTagToken:
			tag := z.Token()
			if tag.Data == "body" {
				return
			}
			if tag.Data != "meta" {
				continue
			}
			var key, value string
			for _, attr := range tag.Attr {
				switch attr.Key {
				case "property":
					key = attr.Val
				case "content":
					value = attr.Val
				}
			}
			if key == "og:title" && value != "" && len(value) <= 400 {
				c.Title = value
			}
			if key == "og:image" {
				c.Cover = MusicCover(value)
			}
		}
	}
}

func MusicCover(raw string) string {
	u, err := musicURL(raw)
	if err != nil || len(raw) > 512 {
		return ""
	}
	if strings.HasSuffix(u.Host, ".music.126.net") || u.Host == "y.gtimg.cn" {
		return "https://" + u.Host + u.EscapedPath()
	}
	return ""
}
