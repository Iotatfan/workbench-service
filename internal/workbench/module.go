package workbench

import (
	"github.com/gin-gonic/gin"
	"github.com/iotatfan/workbench-service/internal/config"
	"github.com/iotatfan/workbench-service/internal/router"
	"github.com/iotatfan/workbench-service/internal/workbench/auth"
	"github.com/iotatfan/workbench-service/internal/workbench/contributors"
	"github.com/iotatfan/workbench-service/internal/workbench/ratelimit"
	"github.com/iotatfan/workbench-service/internal/workbench/tools"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

func Register(g *gin.Engine, db *gorm.DB, client redis.UniversalClient, cfg config.WorkbenchConfig) {
	h := tools.NewHandler(tools.NewService(tools.NewRepository(db)))
	a := auth.NewHandler(auth.NewGitHubProvider(cfg.GitHub), auth.NewRedisStore(client), contributors.NewRepository(db), cfg.FrontendOrigin, cfg.GitHub.Enabled())
	router.SetWorkbenchRoutes(g, h, a, ratelimit.NewRedisLimiter(client), cfg.TrustedProxies)
}
