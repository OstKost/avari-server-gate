package app

import (
	"context"
	"net/http"
	"time"

	"avari-control-plane/internal/httpapi"
)

func (a *App) Handler() http.Handler { return a.handler }

func (a *App) routes() http.Handler {
	rt := httpapi.NewRouter(httpapi.NewOriginPolicy(a.Cfg.AllowedOrigins), a.Log)
	health := &httpapi.HealthHandlers{
		Ready: func(ctx context.Context) error {
			_, err := a.Store.CountUsers(ctx)
			return err
		},
		Now: func() time.Time { return a.Now() },
	}
	health.Register(rt)
	a.authSvc.Register(rt)
	a.cascadeSvc.Register(rt)
	a.profilesSvc.Register(rt)
	a.billingSvc.Register(rt)
	a.diagSvc.Register(rt)
	a.adminSvc.Register(rt)
	a.mcpSvc.Register(rt)
	a.botSvc.Register(rt)
	return rt.Handler()
}
