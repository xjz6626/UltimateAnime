// Package netutil provides owned, bounded upstream HTTP connection pools.
package netutil

import (
	"net"
	"net/http"
	"net/url"
	"time"
)

func NewTransport(proxy string) *http.Transport {
	transport := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   16,
	}
	if proxy != "" {
		// Invalid proxy configuration must fail requests rather than silently bypass it.
		transport.Proxy = func(*http.Request) (*url.URL, error) { return url.Parse(proxy) }
	}
	return transport
}
