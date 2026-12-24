// Package web is the shell around the features: who may open the app, and
// the page itself.
package web

import (
	"crypto/rand"
	"crypto/subtle"
	"net"
	"net/http"
	"sync/atomic"

	"github.com/KucherenkoIvan/go-kernel/httpapi"
	"github.com/gin-gonic/gin"
)

// Session is the one browser session of a run. Its secrets live in memory
// and end with the process.
type Session struct {
	origin     string
	cookieName string

	token  string // in the link, works once
	opened atomic.Bool

	cookie string
	// key goes with every API request besides the cookie. A browser sends
	// the cookies of 127.0.0.1 to every port, so any other local server the
	// owner visits learns the cookie; the key stays in this origin's storage.
	key string
}

// NewSession is for the app listening on addr ("127.0.0.1:1234").
func NewSession(addr net.Addr) *Session {
	_, port, _ := net.SplitHostPort(addr.String())
	return &Session{
		origin:     "http://" + addr.String(),
		cookieName: "tpol-admin-" + port, // two running apps share one cookie jar
		token:      rand.Text(),
		cookie:     rand.Text(),
		key:        rand.Text(),
	}
}

// Link opens the app, once.
func (s *Session) Link() string { return s.origin + "/open?token=" + s.token }

// Open swaps the link's token for the session.
func (s *Session) Open(c *gin.Context) {
	if !same(c.Query("token"), s.token) || !s.opened.CompareAndSwap(false, true) {
		httpapi.Fail(c, httpapi.Unauthorized("link_not_valid"))
		return
	}
	http.SetCookie(c.Writer, &http.Cookie{
		Name: s.cookieName, Value: s.cookie, Path: "/",
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
	// ui/public/open.js stores the key and goes on to the page. A redirect would
	// not do: a link pressed on another site makes the browser hold back the
	// strict cookie all the way, and an address with the key stays in the history.
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "text/html; charset=utf-8",
		[]byte(`<!doctype html><title>tpol-admin</title><script src="/open.js" data-key="`+s.key+`"></script>`))
}

// SameOrigin refuses a foreign Origin on every method. httpapi's own check
// lets reads pass, and adds nothing here: browsers send Origin with every
// cross-origin write.
func (s *Session) SameOrigin(c *gin.Context) {
	if origin := c.GetHeader("Origin"); origin != "" && origin != s.origin {
		httpapi.Fail(c, httpapi.Forbidden("cross_origin_request"))
	}
}

func (s *Session) RequireCookie(c *gin.Context) {
	if cookie, err := c.Cookie(s.cookieName); err != nil || !same(cookie, s.cookie) {
		httpapi.Fail(c, httpapi.Unauthorized("no_session"))
	}
}

// RequireKey reads the key from the query because an EventSource can't send headers.
func (s *Session) RequireKey(c *gin.Context) {
	if !same(c.Query("key"), s.key) {
		httpapi.Fail(c, httpapi.Unauthorized("no_session"))
	}
}

func same(got, want string) bool {
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}
