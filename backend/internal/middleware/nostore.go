package middleware

import "github.com/gin-gonic/gin"

// NoStore tells browsers and intermediaries not to keep any response. Replies
// depend on who is signed in, and a stored copy can outlive that sign-in: a
// shared device could show one member another member's data.
//
// Register it first on the engine, not on a route group. The header is set
// before the rest of the chain runs, so it is also on responses written by
// an aborting auth check, by panic recovery, by CORS, and for unknown paths,
// which no group middleware sees. A new route is covered without any change.
// The one exception is gin's trailing-slash redirect: the router sends that
// 301 before any middleware runs. It has a Location header and no body.
//
// no-store alone is enough: no cache may reuse the reply, so Vary:
// Authorization adds nothing, and Pragma only matters to HTTP/1.0 caches.
// CORS preflight reuse is controlled by Access-Control-Max-Age and is not
// affected by this header.
func NoStore() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Next()
	}
}
