// Package rest is the HTTP transport adapter: gin stays in here, errors go
// through httpapi.Fail.
package rest

import (
	"net/http"

	"github.com/KucherenkoIvan/go-kernel/httpapi"
	"github.com/gin-gonic/gin"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/usecases/arrange"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

type Handlers struct {
	move    *arrange.MoveMachineCommand
	drawing *arrange.DrawingQuery
	changes *Changes
}

func NewHandlers(move *arrange.MoveMachineCommand, drawing *arrange.DrawingQuery, changes *Changes) *Handlers {
	return &Handlers{move: move, drawing: drawing, changes: changes}
}

func (h *Handlers) RegisterRoutes(r gin.IRouter) {
	r.GET("/drawing", h.StreamDrawing)
	r.PUT("/machines/:id/place", h.MoveMachine)
}

// StreamDrawing sends the drawing at once and again after every change.
func (h *Handlers) StreamDrawing(c *gin.Context) {
	changed, unsubscribe := h.changes.subscribe() // before the first read, so no change falls between
	defer unsubscribe()
	for {
		drawing, err := h.drawing.Execute(c.Request.Context())
		if err != nil {
			httpapi.Fail(c, err)
			return
		}
		c.SSEvent("message", drawing)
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

// PlaceRequest has pointers so that a missing coordinate is refused and 0 is not.
type PlaceRequest struct {
	X *float64 `json:"x" binding:"required"`
	Y *float64 `json:"y" binding:"required"`
}

func (h *Handlers) MoveMachine(c *gin.Context) {
	var req PlaceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpapi.Fail(c, httpapi.BadRequest("invalid_request", err))
		return
	}
	if err := h.move.Execute(c.Request.Context(), domain.MachineID(c.Param("id")), domain.Place{X: *req.X, Y: *req.Y}); err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
