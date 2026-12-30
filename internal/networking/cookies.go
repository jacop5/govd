package networking

import (
	"fmt"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"
)

// isCookieHeader identifies headers that can carry session credentials.
func isCookieHeader(key string) bool {
	return strings.EqualFold(key, "Cookie") || strings.EqualFold(key, "Cookie2")
}

func clearCookieHeaders(req *http.Request) {
	if req == nil {
		return
	}
	for key := range req.Header {
		if isCookieHeader(key) {
			delete(req.Header, key)
		}
	}
}

func hasCookieHeaders(req *http.Request) bool {
	if req == nil {
		return false
	}
	for key, values := range req.Header {
		if isCookieHeader(key) && len(values) > 0 {
			return true
		}
	}
	return len(req.Cookies()) > 0
}

// addScopedCookies adds only cookies that match the request's domain, path,
// scheme, and expiration. Cookies without a domain are discarded: their
// intended origin is unknown, so replaying them to another host is unsafe.
func addScopedCookies(req *http.Request, cookies []*http.Cookie) {
	if req == nil || req.URL == nil || len(cookies) == 0 {
		return
	}
	jar, err := cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
	if err != nil {
		return
	}
	for _, cookie := range cookies {
		origin, scoped := scopeCookie(cookie)
		if origin == nil {
			continue
		}
		jar.SetCookies(origin, []*http.Cookie{scoped})
	}
	for _, cookie := range jar.Cookies(req.URL) {
		req.AddCookie(cookie)
	}
}

// scopeCookie returns an origin and a copy of the cookie suitable for the
// standard cookie jar. A leading dot denotes a domain cookie; a plain domain
// is treated as host-only, which is the safe interpretation for Netscape
// exports whose host-only flag is not retained by http.Cookie.
func scopeCookie(cookie *http.Cookie) (*url.URL, *http.Cookie) {
	if cookie == nil || cookie.Name == "" {
		return nil, nil
	}
	rawDomain := strings.TrimSpace(cookie.Domain)
	if rawDomain == "" {
		return nil, nil
	}
	rawDomain = strings.TrimPrefix(rawDomain, "#HttpOnly_")
	domainCookie := strings.HasPrefix(rawDomain, ".")
	host := strings.TrimPrefix(rawDomain, ".")
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if host == "" {
		return nil, nil
	}
	if splitHost, _, err := net.SplitHostPort(host); err == nil {
		host = splitHost
	} else {
		host = strings.Trim(host, "[]")
	}
	if host == "" {
		return nil, nil
	}

	originHost := host
	if net.ParseIP(host) != nil && strings.Contains(host, ":") {
		originHost = "[" + host + "]"
	}
	origin := &url.URL{Scheme: "https", Host: originHost}
	if origin.Hostname() == "" {
		return nil, nil
	}

	scoped := *cookie
	if domainCookie && net.ParseIP(host) == nil {
		// The standard jar permits a domain cookie at a public suffix as a
		// host-only exception. Do not use that exception for exported
		// credentials: a suffix-wide cookie must be rejected outright.
		if publicsuffix.List.PublicSuffix(host) == host {
			return nil, nil
		}
		scoped.Domain = "." + host
	} else {
		scoped.Domain = ""
	}
	// Netscape uses zero for session cookies. Normalize only that exact
	// epoch value; older explicit expiration timestamps must remain expired.
	if scoped.Expires.Equal(time.Unix(0, 0)) {
		scoped.Expires = time.Time{}
	}
	return origin, &scoped
}

// doWithScopedCookies re-filters credentials on every redirect. The standard
// library strips cookies on cross-domain redirects, but its explicit-header
// handling can otherwise preserve host-only, path, or Secure scope too broadly.
func (client *HTTPClient) doWithScopedCookies(req *http.Request, cookies []*http.Cookie) (*http.Response, error) {
	if client == nil || client.Client == nil {
		return nil, fmt.Errorf("nil HTTP client")
	}
	httpClient, ok := client.Client.(*http.Client)
	if !ok {
		return client.Client.Do(req)
	}

	clone := *httpClient
	previousCheck := clone.CheckRedirect
	clone.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		clearCookieHeaders(req)
		addScopedCookies(req, cookies)
		if previousCheck != nil {
			return previousCheck(req, via)
		}
		if len(via) >= 10 {
			return fmt.Errorf("stopped after 10 redirects")
		}
		return nil
	}
	return clone.Do(req)
}
