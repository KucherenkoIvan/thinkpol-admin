package main

import (
	"context"
	"net/http"
	"os/exec"
	"strings"

	"github.com/KucherenkoIvan/go-kernel/httpapi"
	"github.com/gin-gonic/gin"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// reportRoute has the installed thinkpol save a report, as the desktop app does, and shows
// the file in its folder. It answers in seconds, unless the system asks about the desktop.
func reportRoute(socket string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := saveReport(c.Request.Context(), socket); err != nil {
			httpapi.Fail(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{})
	}
}

func saveReport(ctx context.Context, socket string) error {
	program, err := thinkpolProgram()
	if err != nil {
		return domain.Fail("thinkpol isn't installed on this computer", err)
	}
	out, err := exec.CommandContext(ctx, program, "report", "-save", "-socket", socket).Output() //nolint:gosec // the installed one
	if err != nil {
		return domain.Fail("this computer's thinkpol saved no report, as an older one can't", err)
	}
	path := strings.TrimSpace(string(out))
	if err := showFile(path); err != nil {
		return domain.Fail("the report is saved: "+path, err)
	}
	return nil
}
