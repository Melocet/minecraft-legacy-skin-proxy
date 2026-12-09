package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"log"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

const userAgent = "legacy-skin-proxy/" + version

var (
	client    = &http.Client{Timeout: 10 * time.Second}
	validName = regexp.MustCompile(`^[A-Za-z0-9_]{1,16}$`)
	errNone   = errors.New("not found")
)

// textures is what the session server says about a player.
type textures struct {
	skinURL string
	slim    bool
	capeURL string
}

type cached struct {
	png     []byte // nil means "this player has nothing", answered with 404
	expires time.Time
}

type proxy struct {
	mu      sync.Mutex
	cache   map[string]cached // key: "skin:name" or "cape:name"
	pending map[string]*sync.WaitGroup
}

func newProxy() *proxy {
	return &proxy{cache: map[string]cached{}, pending: map[string]*sync.WaitGroup{}}
}

// ServeHTTP answers the URLs that old clients use, on skins.minecraft.net
// (1.3 to 1.7.5) and s3.amazonaws.com (1.2.5 and older):
//
//	/MinecraftSkins/<name>.png
//	/MinecraftCloaks/<name>.png
//
// Anything else for s3.amazonaws.com goes on to the real S3.
func (p *proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	kind, name, ok := parsePath(r.URL.Path)
	if !ok && isS3Host(r.Host) {
		s3Passthrough.ServeHTTP(w, r)
		return
	}
	if !ok {
		if r.URL.Path == "/" {
			fmt.Fprintf(w, "legacy-skin-proxy %s is running\n", version)
			return
		}
		http.NotFound(w, r)
		return
	}
	data := p.get(kind, name)
	if data == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Length", fmt.Sprint(len(data)))
	w.Write(data)
}

func parsePath(path string) (kind, name string, ok bool) {
	var rest string
	switch {
	case strings.HasPrefix(path, "/MinecraftSkins/"):
		kind, rest = "skin", strings.TrimPrefix(path, "/MinecraftSkins/")
	case strings.HasPrefix(path, "/MinecraftCloaks/"):
		kind, rest = "cape", strings.TrimPrefix(path, "/MinecraftCloaks/")
	default:
		return "", "", false
	}
	name = strings.TrimSuffix(rest, ".png")
	if !validName.MatchString(name) {
		return "", "", false
	}
	return kind, name, true
}

// get returns the PNG for a skin or cape, from the cache when it can.
// Concurrent requests for the same player share one lookup.
func (p *proxy) get(kind, name string) []byte {
	lname := strings.ToLower(name)
	key := kind + ":" + lname
	for {
		p.mu.Lock()
		if c, ok := p.cache[key]; ok && time.Now().Before(c.expires) {
			p.mu.Unlock()
			return c.png
		}
		if wg, ok := p.pending[lname]; ok {
			p.mu.Unlock()
			wg.Wait()
			continue
		}
		wg := &sync.WaitGroup{}
		wg.Add(1)
		p.pending[lname] = wg
		p.mu.Unlock()

		skin, cape, ttl := p.fetch(name)

		p.mu.Lock()
		exp := time.Now().Add(ttl)
		p.cache["skin:"+lname] = cached{skin, exp}
		p.cache["cape:"+lname] = cached{cape, exp}
		if len(p.cache) > 4000 {
			p.cache = map[string]cached{"skin:" + lname: {skin, exp}, "cape:" + lname: {cape, exp}}
		}
		delete(p.pending, lname)
		p.mu.Unlock()
		wg.Done()

		if kind == "cape" {
			return cape
		}
		return skin
	}
}

// fetch looks the player up and builds both legacy textures at once, since
// old clients ask for the skin and the cape one right after the other.
func (p *proxy) fetch(name string) (skin, cape []byte, ttl time.Duration) {
	start := time.Now()
	t, err := lookup(name)
	if errors.Is(err, errNone) {
		log.Printf("%s: no such premium player, default skin", name)
		return nil, nil, 30 * time.Minute
	}
	if err != nil {
		log.Printf("%s: lookup failed: %v", name, err)
		return nil, nil, time.Minute
	}

	if t.skinURL != "" {
		if img, err := download(t.skinURL); err != nil {
			log.Printf("%s: skin download failed: %v", name, err)
		} else {
			skin = encode(toLegacySkin(img, t.slim))
		}
	}
	if t.capeURL != "" {
		if img, err := download(t.capeURL); err != nil {
			log.Printf("%s: cape download failed: %v", name, err)
		} else {
			cape = encode(toLegacyCape(img))
		}
	}
	model := "classic"
	if t.slim {
		model = "slim"
	}
	log.Printf("%s: skin=%v (%s) cape=%v in %v", name, skin != nil, model, cape != nil, time.Since(start).Round(time.Millisecond))
	return skin, cape, 15 * time.Minute
}

func lookup(name string) (textures, error) {
	var t textures

	var profile struct{ ID string }
	err := getJSON("https://api.mojang.com/users/profiles/minecraft/"+name, &profile)
	if err != nil && !errors.Is(err, errNone) {
		// The old endpoint is sometimes rate limited; this one has its own limit.
		err = getJSON("https://api.minecraftservices.com/minecraft/profile/lookup/name/"+name, &profile)
	}
	if err != nil {
		return t, err
	}
	if profile.ID == "" {
		return t, errNone
	}

	var session struct {
		Properties []struct{ Name, Value string }
	}
	if err := getJSON("https://sessionserver.mojang.com/session/minecraft/profile/"+profile.ID, &session); err != nil {
		return t, err
	}
	for _, prop := range session.Properties {
		if prop.Name != "textures" {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(prop.Value)
		if err != nil {
			return t, fmt.Errorf("bad textures property: %w", err)
		}
		var tex struct {
			Textures struct {
				SKIN *struct {
					URL      string
					Metadata struct{ Model string }
				}
				CAPE *struct{ URL string }
			}
		}
		if err := json.Unmarshal(raw, &tex); err != nil {
			return t, fmt.Errorf("bad textures property: %w", err)
		}
		if s := tex.Textures.SKIN; s != nil {
			t.skinURL, t.slim = s.URL, s.Metadata.Model == "slim"
		}
		if c := tex.Textures.CAPE; c != nil {
			t.capeURL = c.URL
		}
	}
	return t, nil
}

func getJSON(url string, v any) error {
	body, err := httpGet(url)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return errNone
	}
	return json.Unmarshal(body, v)
}

func download(url string) (image.Image, error) {
	// textures.minecraft.net links are http://, the same files are served over https.
	url = strings.Replace(url, "http://", "https://", 1)
	body, err := httpGet(url)
	if err != nil {
		return nil, err
	}
	return png.Decode(bytes.NewReader(body))
}

func httpGet(url string) ([]byte, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	switch {
	case err != nil:
		return nil, err
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusNoContent:
		return nil, errNone
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	return body, nil
}

func encode(img image.Image) []byte {
	var buf bytes.Buffer
	png.Encode(&buf, img)
	return buf.Bytes()
}

// serve listens on addr until stop is closed. With tlsAddr set it also passes
// HTTPS for s3.amazonaws.com through on that address.
func serve(addr, tlsAddr string, stop <-chan struct{}) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	if tlsAddr != "" {
		tl, err := net.Listen("tcp", tlsAddr)
		if err != nil {
			ln.Close()
			return fmt.Errorf("HTTPS passthrough: %w", err)
		}
		go func() {
			if err := serveTLSPassthrough(tl, stop); err != nil {
				log.Printf("HTTPS passthrough stopped: %v", err)
			}
		}()
	}
	srv := &http.Server{
		Handler:           newProxy(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-stop
		srv.Close()
	}()
	log.Printf("legacy-skin-proxy %s listening on %s", version, addr)
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
