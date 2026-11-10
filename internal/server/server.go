package server

import (
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/iotatfan/workbench-service/internal/common"
	"github.com/iotatfan/workbench-service/internal/config"
	"github.com/iotatfan/workbench-service/internal/middleware"
	"github.com/iotatfan/workbench-service/internal/workbench"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

func New(cfg *config.Config, db *gorm.DB, client redis.UniversalClient) *http.Server {
	g := gin.New()
	g.Use(middleware.RequestLogger(), middleware.SafeRecovery(), middleware.CORS(cfg.Workbench.FrontendOrigin))
	g.NoRoute(func(c *gin.Context) { common.APIErrorResponse(c, 404, "not_found", "Resource not found.", "") })
	workbench.Register(g, db, client, cfg.Workbench)
	return &http.Server{
		Addr: fmt.Sprintf(":%d", cfg.Server.Port), Handler: g,
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second,
	}
}
