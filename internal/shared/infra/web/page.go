package web

import (
	"io/fs"
	"net/http"
	"net/http/httputil"
	"net/url"

	"github.com/gin-gonic/gin"

	"github.com/KucherenkoIvan/thinkpol-admin/ui"
)

// Page serves the built page, or with devUI (a Vite server's URL) passes
// requests on to that server.
func Page(devUI string) (http.Handler, error) {
	if devUI == "" {
		dist, err := fs.Sub(ui.Dist, "dist")
		return http.FileServerFS(dist), err
	}
	vite, err := url.Parse(devUI)
	return &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(vite)
		r.Out.Header.Del("Cookie")
	}}, err
}

// Headers lets the page load and talk to nothing but this server.
func Headers(devUI string) gin.HandlerFunc {
	inline := ""
	if devUI != "" {
		inline = " 'nonce-dev'" // Vite's own inline tags, see vite.config.ts
	}
	csp := "default-src 'none'; script-src 'self'" + inline + "; style-src 'self'" + inline +
		"; img-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
	return func(c *gin.Context) {
		c.Header("Content-Security-Policy", csp)
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Referrer-Policy", "no-referrer")
		c.Header("Cross-Origin-Resource-Policy", "same-origin")
	}
}
