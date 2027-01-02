package server

import (
	"context"
	"errors"
	"net"
	"net/http"

	"github.com/dv-net/dv-merchant/internal/config"
	"github.com/dv-net/dv-merchant/internal/router"
	"github.com/dv-net/dv-merchant/internal/service"
	"github.com/dv-net/dv-merchant/internal/tools"
	"github.com/dv-net/dv-merchant/internal/tools/apierror"
	"github.com/dv-net/dv-merchant/pkg/key_value"
	"github.com/dv-net/dv-merchant/pkg/logger"

	"github.com/gofiber/fiber/v3"
)

type Server struct {
	app    *fiber.App
	cfg    config.HTTPConfig
	logger logger.Logger
}

func NewServer(cfg *config.Config, services *service.Services, kv key_value.IKeyValue, log logger.Logger) *Server {
	app := fiber.New(fiber.Config{
		ReadTimeout:     cfg.HTTP.ReadTimeout,
		WriteTimeout:    cfg.HTTP.WriteTimeout,
		StructValidator: tools.DefaultStructValidator(),
		ErrorHandler:    errorHandler,
		ProxyHeader:     cfg.HTTP.ProxyHeader,
		TrustProxy:      cfg.HTTP.ProxyHeader != "",
		TrustProxyConfig: fiber.TrustProxyConfig{
			Proxies: cfg.HTTP.TrustedProxies,
		},
	})

	router.NewRouter(cfg.HTTP, cfg.MaliciousRequest, services, kv, log).Init(app)

	return &Server{
		app:    app,
		cfg:    cfg.HTTP,
		logger: log,
	}
}

func (s *Server) Run() error {
	return s.app.Listen(net.JoinHostPort(s.cfg.Host, s.cfg.Port), fiber.ListenConfig{
		DisableStartupMessage: true,
	})
}

func (s *Server) Stop() error {
	return s.app.Shutdown()
}

func (s *Server) Shutdown(ctx context.Context) error {
	return s.app.ShutdownWithContext(ctx)
}

func errorHandler(c fiber.Ctx, err error) error {
	if ae, ok := errors.AsType[*apierror.Errors](err); ok && ae.HttpCode != 0 {
		return c.Status(ae.HttpCode).JSON(ae)
	}

	if _, ok := errors.AsType[*fiber.BindError](err); ok {
		return c.Status(fiber.StatusBadRequest).JSON(
			apierror.New().AddError(errors.New("invalid request")).SetHttpCode(fiber.StatusBadRequest),
		)
	}

	code := fiber.StatusInternalServerError
	if e, ok := errors.AsType[*fiber.Error](err); ok {
		code = e.Code
	}

	msg := errors.New(http.StatusText(code))
	return c.Status(code).JSON(apierror.New().AddError(msg).SetHttpCode(code))
}
