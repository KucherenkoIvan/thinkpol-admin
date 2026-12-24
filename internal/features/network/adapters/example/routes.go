package example

import (
	"net/http"

	"github.com/KucherenkoIvan/go-kernel/httpapi"
	"github.com/gin-gonic/gin"
)

// RegisterRoutes adds what only the example has. The page shows its row of
// scenes when they answer.
func (m *Machines) RegisterRoutes(r gin.IRouter) {
	r.GET("/example", func(c *gin.Context) {
		scenes, err := m.Scenes(c.Request.Context())
		if err != nil {
			httpapi.Fail(c, err)
			return
		}
		c.JSON(http.StatusOK, scenes)
	})
	r.POST("/example/:scene", func(c *gin.Context) {
		if err := m.Play(c.Request.Context(), c.Param("scene")); err != nil {
			httpapi.Fail(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	})
}
