// Package rest is the HTTP transport adapter: gin stays in here, errors go
// through httpapi.Fail.
package rest

import (
	"context"
	"net/http"
	"time"

	"github.com/KucherenkoIvan/go-kernel/httpapi"
	"github.com/gin-gonic/gin"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/usecases/backup"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/usecases/begin"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/usecases/edit"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/usecases/setup"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

type Handlers struct {
	begin    *begin.Commands
	act      *edit.Commands
	queries  *edit.Queries
	setups   *setup.Commands
	machines *setup.Queries
	backups  *backup.Queries
	changes  *Changes
}

func NewHandlers(begin *begin.Commands, act *edit.Commands, queries *edit.Queries, setups *setup.Commands, machines *setup.Queries, backups *backup.Queries, changes *Changes) *Handlers {
	return &Handlers{begin: begin, act: act, queries: queries, setups: setups, machines: machines, backups: backups, changes: changes}
}

// View is what the page draws.
type View struct {
	edit.View
	Machines []setup.MachineView `json:"machines"`
	Backup   backup.BackupView   `json:"backup"`
}

func (h *Handlers) RegisterRoutes(r gin.IRouter) {
	r.GET("/view", h.StreamView)
	r.POST("/actions", h.Act)
	r.GET("/pulls/:layer/:from", h.Pulls)
	r.GET("/samples/:link", h.Samples)
	r.GET("/addresses", h.Addresses)
	r.GET("/recovery-key", h.RecoveryKey)
}

// StreamView sends the view at once and again after every change. With look the admin is
// at a Health tab.
func (h *Handlers) StreamView(c *gin.Context) {
	changed, unsubscribe := h.changes.subscribe() // before the first read, so no change falls between
	defer unsubscribe()
	defer h.queries.Watch(c.Query("look") != "")()
	for {
		view, err := h.view(c.Request.Context())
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

func (h *Handlers) view(ctx context.Context) (View, error) {
	view, err := h.queries.View(ctx)
	if err != nil {
		return View{}, err
	}
	machines, err := h.machines.Machines(ctx)
	if err != nil {
		return View{}, err
	}
	backups, err := h.backups.View(ctx)
	return View{view, machines, backups}, err
}

func (h *Handlers) Act(c *gin.Context) {
	var req ActionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpapi.Fail(c, httpapi.BadRequest("invalid_request", err))
		return
	}
	var answer ActionResponse
	var err error
	if req.Do == "check-backup" {
		var of time.Time
		of, err = h.backups.Check(c.Request.Context(), req.RecoveryKey)
		answer.Of = of.UnixMilli()
	} else {
		var added domain.NodeID
		added, err = h.do(c.Request.Context(), req)
		answer.Added = string(added)
	}
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, answer)
}

// Pulls is asked as the admin begins to pull a line.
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

// RecoveryKey is asked by the window that shows it. No cache may keep the answer.
func (h *Handlers) RecoveryKey(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	key, err := h.begin.RecoveryKey()
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, RecoveryKeyResponse{Space: key.Space, File: key.File, Text: string(key.Text)})
}

// Addresses are the names of machines that the admin's own ssh knows.
func (h *Handlers) Addresses(c *gin.Context) { c.JSON(http.StatusOK, h.machines.Addresses()) }
