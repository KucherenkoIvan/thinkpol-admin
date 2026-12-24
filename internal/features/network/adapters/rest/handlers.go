// Package rest is the HTTP transport adapter: gin stays in here, errors go
// through httpapi.Fail.
package rest

import (
	"net/http"

	"github.com/KucherenkoIvan/go-kernel/httpapi"
	"github.com/gin-gonic/gin"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/usecases/edit"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

type Handlers struct {
	act     *edit.ActCommand
	queries *edit.Queries
	changes *Changes
}

func NewHandlers(act *edit.ActCommand, queries *edit.Queries, changes *Changes) *Handlers {
	return &Handlers{act: act, queries: queries, changes: changes}
}

func (h *Handlers) RegisterRoutes(r gin.IRouter) {
	r.GET("/view", h.StreamView)
	r.POST("/actions", h.Act)
	r.GET("/pulls/:layer/:from", h.Pulls)
	r.GET("/samples/:link", h.Samples)
}

// StreamView sends the view at once and again after every change.
func (h *Handlers) StreamView(c *gin.Context) {
	changed, unsubscribe := h.changes.subscribe() // before the first read, so no change falls between
	defer unsubscribe()
	for {
		view, err := h.queries.View(c.Request.Context())
		if err != nil {
			httpapi.Fail(c, err)
			return
		}
		c.SSEvent("message", view)
		c.Writer.Flush()
		select {
		case <-changed:
		case <-c.Request.Context().Done():
			return
		case <-h.changes.done:
			return
		}
	}
}

func (h *Handlers) Act(c *gin.Context) {
	var req ActionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpapi.Fail(c, httpapi.BadRequest("invalid_request", err))
		return
	}
	var added domain.NodeID
	action, known := req.action(&added)
	if !known {
		httpapi.Fail(c, httpapi.BadRequest("unknown_action", nil))
		return
	}
	if err := h.act.Execute(c.Request.Context(), action); err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, ActionResponse{Added: string(added)})
}

// Pulls is asked as the owner begins to pull a line.
func (h *Handlers) Pulls(c *gin.Context) {
	pulls, err := h.queries.Pulls(c.Request.Context(), domain.Layer(c.Param("layer")), domain.NodeID(c.Param("from")))
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, pulls)
}

func (h *Handlers) Samples(c *gin.Context) {
	samples, err := h.queries.Samples(c.Request.Context(), domain.ParsePair(c.Param("link")))
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, samples)
}
