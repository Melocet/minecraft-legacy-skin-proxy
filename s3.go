package main

// Minecraft 1.2.5 and older (and Beta) ask for skins at
// http://s3.amazonaws.com/MinecraftSkins/<name>.png. That host is also used by
// many other programs, so when it points to this PC everything that is not a
// Minecraft skin or cape is passed on to the real Amazon S3:
//
//   - plain HTTP (port 80) through a reverse proxy, with the Host header kept;
//   - HTTPS (port 443) as raw TCP, so TLS stays end to end and is never opened.
//
// The real address is looked up with DNS over HTTPS, since the system resolver
// would answer 127.0.0.1 from the hosts file.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"
)

const s3Host = "s3.amazonaws.com"

var (
	upstreamMu      sync.Mutex
	upstreamIPs     []string
	upstreamExpires time.Time
)

// dohServers answer DNS queries in JSON. They are reached by IP address, so no
// name lookup (and no hosts file) is involved.
var dohServers = []string{
	"https://1.1.1.1/dns-query?type=A&name=",
	"https://8.8.8.8/resolve?type=A&name=",
}

// realS3 returns one of the real IPv4 addresses of s3.amazonaws.com.
func realS3() (string, error) {
	upstreamMu.Lock()
	defer upstreamMu.Unlock()
	if len(upstreamIPs) > 0 && time.Now().Before(upstreamExpires) {
		return upstreamIPs[rand.IntN(len(upstreamIPs))], nil
	}
	var lastErr error
	for _, server := range dohServers {
		ips, err := dohLookup(server + s3Host)
		if err != nil {
			lastErr = err
			continue
		}
		upstreamIPs, upstreamExpires = ips, time.Now().Add(5*time.Minute)
		return ips[rand.IntN(len(ips))], nil
	}
	if len(upstreamIPs) > 0 { // keep using the old answer rather than failing
		return upstreamIPs[rand.IntN(len(upstreamIPs))], nil
	}
	return "", fmt.Errorf("cannot look up the real %s: %w", s3Host, lastErr)
}

func dohLookup(u string) ([]string, error) {
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/dns-json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("DNS over HTTPS: HTTP %d", resp.StatusCode)
	}
	var answer struct {
		Answer []struct {
			Type int
			Data string
		}
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&answer); err != nil {
		return nil, err
	}
	var ips []string
	for _, a := range answer.Answer {
		if ip := net.ParseIP(a.Data); a.Type == 1 && ip != nil && ip.To4() != nil && !ip.IsLoopback() {
			ips = append(ips, a.Data)
		}
	}
	if len(ips) == 0 {
		return nil, errors.New("DNS over HTTPS: no address")
	}
	return ips, nil
}

func dialRealS3(ctx context.Context, port string) (net.Conn, error) {
	ip, err := realS3()
	if err != nil {
		return nil, err
	}
	d := net.Dialer{Timeout: 10 * time.Second}
	return d.DialContext(ctx, "tcp", net.JoinHostPort(ip, port))
}

// s3Passthrough forwards plain-HTTP requests for s3.amazonaws.com that are not
// Minecraft skins to the real S3.
var s3Passthrough = &httputil.ReverseProxy{
	Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(&url.URL{Scheme: "http", Host: s3Host})
		r.Out.Host = r.In.Host
		r.SetXForwarded()
		r.Out.Header.Del("X-Forwarded-For") // S3 does not need to know it went through us
		r.Out.Header.Del("X-Forwarded-Host")
		r.Out.Header.Del("X-Forwarded-Proto")
	},
	Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialRealS3(ctx, "80")
		},
		MaxIdleConns:    20,
		IdleConnTimeout: 60 * time.Second,
	},
	ErrorLog: log.Default(),
}

func isS3Host(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.EqualFold(host, s3Host)
}

// serveTLSPassthrough accepts HTTPS connections for s3.amazonaws.com on ln and
// copies them, still encrypted, to the real S3.
func serveTLSPassthrough(ln net.Listener, stop <-chan struct{}) error {
	go func() {
		<-stop
		ln.Close()
	}()
	log.Printf("passing HTTPS for %s through on %s", s3Host, ln.Addr())
	for {
		c, err := ln.Accept()
		if err != nil {
			select {
			case <-stop:
				return nil
			default:
			}
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return err
		}
		go pipeToS3(c)
	}
}

func pipeToS3(c net.Conn) {
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	up, err := dialRealS3(ctx, "443")
	cancel()
	if err != nil {
		log.Printf("HTTPS passthrough: %v", err)
		return
	}
	defer up.Close()
	done := make(chan struct{}, 2)
	cp := func(dst, src net.Conn) {
		io.Copy(dst, src)
		if tc, ok := dst.(*net.TCPConn); ok {
			tc.CloseWrite()
		}
		done <- struct{}{}
	}
	go cp(up, c)
	go cp(c, up)
	<-done
	<-done
}
