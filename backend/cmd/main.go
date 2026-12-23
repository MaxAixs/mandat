// Command mandat-api runs the Mandat news API server.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/maxaixs/mandat/backend/internal/config"
	"github.com/maxaixs/mandat/backend/internal/image/imgconverter"
	"github.com/maxaixs/mandat/backend/internal/image/imgdownloader"
	"github.com/maxaixs/mandat/backend/internal/models"
	newsrepo "github.com/maxaixs/mandat/backend/internal/repository/postgres"
	redisrepo "github.com/maxaixs/mandat/backend/internal/repository/redis"
	"github.com/maxaixs/mandat/backend/internal/service"
	"github.com/maxaixs/mandat/backend/internal/storage/fallback"
	"github.com/maxaixs/mandat/backend/internal/storage/r2"
	httptransport "github.com/maxaixs/mandat/backend/internal/transport/http"
	"github.com/maxaixs/mandat/backend/internal/transport/http/handler"
	"github.com/maxaixs/mandat/backend/internal/transport/http/middleware"
	"github.com/maxaixs/mandat/backend/internal/transport/http/site"
	"github.com/maxaixs/mandat/backend/migrations"
	pgdb "github.com/maxaixs/mandat/backend/pkg/database/postgres"
	"github.com/maxaixs/mandat/backend/pkg/httpclient"
	"github.com/maxaixs/mandat/backend/pkg/logger"
	redisclient "github.com/maxaixs/mandat/backend/pkg/redis"
	"github.com/maxaixs/mandat/backend/pkg/translator"
)

const configFile = "config.yaml"

// Redis key scopes of the login rate limits: per client IP and per username.
const (
	loginIPScope   = "login:ip"
	loginUserScope = "login:user"
)

// publicationInterval is how often scheduled articles are checked, so also how late they can be.
const publicationInterval = 10 * time.Second

// mediaSyncInterval is how often the photos kept by the server are offered to the cloud.
const mediaSyncInterval = time.Minute

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "fatal: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(configFile, os.Getenv)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	log := logger.New(cfg.LogLevel)
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	startupCtx, cancelStartup := context.WithTimeout(ctx, cfg.HTTP.StartupTimeout)
	defer cancelStartup()

	pool, err := pgdb.NewPool(startupCtx, cfg.DB)
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer pool.Close()
	if err := pgdb.Migrate(startupCtx, pool, migrations.FS); err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}

	redisClient, err := redisclient.NewClient(startupCtx, cfg.Redis)
	if err != nil {
		return fmt.Errorf("connect to redis: %w", err)
	}
	defer redisClient.Close()

	newsRepo := newsrepo.NewNewsRepo(pool)
	r2client, err := r2.NewClient(cfg.Storage, nil)
	if err != nil {
		return fmt.Errorf("init r2 storage: %w", err)
	}

	// Photos survive a cloud outage on the server; without a public address of the site there
	// is nowhere to show them from, and the cloud is used alone.
	var (
		mediaStorage service.MediaStorage = r2client
		mediaStore   *fallback.Store
		mediaOptions []service.MediaOption
		adOptions    []service.AdFormatOption
	)
	if cfg.Site.BaseURL != "" {
		serverMediaURL := cfg.Site.BaseURL + httptransport.Media
		mediaStore = fallback.New(r2client, newsrepo.NewMediaFileRepo(pool), log, cfg.Storage.PublicBase(), serverMediaURL)
		mediaStorage = mediaStore
		mediaOptions = append(mediaOptions, service.WithServerMedia(serverMediaURL))
		adOptions = append(adOptions, service.WithAdServerMedia(serverMediaURL))
	}

	openAI, err := translator.New(cfg.Translation.OpenAI)
	if err != nil {
		return fmt.Errorf("init openai translator: %w", err)
	}
	translationRepo := newsrepo.NewTranslationRepo(pool)
	translationService := service.NewTranslationService(translationRepo, openAI, log, cfg.Translation.Queue)

	mediaService := service.NewMediaService(
		newsrepo.NewArchiveRepo(pool),
		log,
		mediaStorage,
		cfg.Storage.PublicBase(),
		imgdownloader.NewDownloader(cfg.Download),
		imgconverter.Converter{},
		mediaOptions...,
	)
	newsService := service.NewNewsService(newsRepo, log, mediaService, translationRepo, translationService)
	authRepo := newsrepo.NewAuthRepo(pool)
	sessionStore := redisrepo.NewSessionStore(redisClient)
	rateLimitStore := redisrepo.NewRateLimitStore(redisClient)
	loginIPLimiter := service.NewScopedRateLimitService(rateLimitStore, log, cfg.LoginRateLimit, loginIPScope)
	loginUserLimiter := service.NewScopedRateLimitService(rateLimitStore, log, cfg.LoginRateLimit, loginUserScope)
	authService := service.NewAuthService(authRepo, sessionStore, loginUserLimiter, log, cfg.HTTP.SessionTTL)
	authHandler := handler.NewAuthHandler(
		authService,
		cfg.HTTP.SecureCookies,
		middleware.RequireAuth(authService),
		middleware.RateLimit(loginIPLimiter),
	)
	newsHandler := handler.NewNewsHandler(
		newsService,
		middleware.RequireAuth(authService),
		middleware.RequireRoles(models.RoleAdmin, models.RoleModerator),
	)
	mediaAdminHandler := handler.NewMediaAdminHandler(
		mediaService,
		middleware.RequireAuth(authService),
		middleware.RequireRoles(models.RoleAdmin, models.RoleModerator),
	)
	adFormatService := service.NewAdFormatService(
		newsrepo.NewAdFormatRepo(pool),
		log,
		mediaStorage,
		cfg.Storage.PublicBase(),
		adOptions...,
	)
	adFormatHandler := handler.NewAdFormatHandler(
		adFormatService,
		middleware.RequireAuth(authService),
		middleware.RequireRoles(models.RoleAdmin, models.RoleModerator),
	)
	publicAdFormatHandler := handler.NewPublicAdFormatHandler(adFormatService)
	contactService := service.NewContactService(newsrepo.NewContactRepo(pool), log)
	contactHandler := handler.NewContactHandler(
		contactService,
		middleware.RequireAuth(authService),
		middleware.RequireRoles(models.RoleAdmin, models.RoleModerator),
	)
	viewerMiddleware := middleware.EnsureViewer(cfg.HTTP.SecureCookies)
	publicNewsHandler := handler.NewPublicNewsHandler(newsService, viewerMiddleware)
	viewService := service.NewViewService(newsrepo.NewViewRepo(pool), log)
	viewHandler := handler.NewViewHandler(viewService, viewerMiddleware)
	healthHandler := handler.NewHealthHandler(service.NewHealthService(pool, log))

	sharedHTTP := httpclient.New(&http.Client{Timeout: cfg.Rates.HTTPTimeout}, log)
	exchangeStore := redisrepo.NewExchangeStore(redisClient)
	exchangeService := service.NewExchangeService(sharedHTTP, exchangeStore, log, cfg.Rates.NBUURL)
	fuelStore := redisrepo.NewFuelStore(redisClient)
	fuelService := service.NewFuelService(sharedHTTP, fuelStore, log, cfg.Rates.FuelURL)
	telegramStore := redisrepo.NewTelegramStore(redisClient)
	telegramService := service.NewTelegramService(sharedHTTP, telegramStore, log, cfg.Telegram.ChannelURL)

	// Background jobs are awaited before the deferred Redis/pool closes run,
	// so none of them touches a closed client during shutdown.
	var background sync.WaitGroup
	defer func() {
		stop()
		background.Wait()
	}()

	// The warmup runs in the background: with retries a cold NBU can take
	// over a minute, far beyond the startup timeout. Until it lands,
	// the endpoint serves 503 from the empty store.
	background.Go(func() {
		if err := exchangeService.Refresh(ctx); err != nil {
			log.ErrorContext(ctx, "exchange rates unavailable at startup, serving 503 until first refresh", "error", err)
		}

		if err := fuelService.Refresh(ctx); err != nil {
			log.ErrorContext(ctx, "fuel rates unavailable at startup, serving 503 until first refresh", "error", err)
		}
	})

	background.Go(func() { exchangeService.StartAutoRefresh(ctx, cfg.Rates.RefreshInterval) })
	background.Go(func() { fuelService.StartAutoRefresh(ctx, cfg.Rates.RefreshInterval) })
	// Telegram refreshes on its own job, so slow rate providers never delay the count.
	background.Go(func() {
		if err := telegramService.Refresh(ctx); err != nil {
			log.ErrorContext(ctx, "telegram subscribers unavailable at startup, keeping the stored value", "error", err)
		}
		telegramService.StartAutoRefresh(ctx, cfg.Telegram.RefreshInterval)
	})

	background.Go(func() { translationService.Run(ctx) })

	publicationService := service.NewPublicationService(newsRepo, log)
	background.Go(func() { publicationService.Run(ctx, publicationInterval) })

	if mediaStore != nil {
		background.Go(func() { mediaStore.Run(ctx, mediaSyncInterval) })
	}

	runningLineHandler := handler.NewRunningLineHandler(exchangeService, fuelService)

	rateLimitService := service.NewRateLimitService(rateLimitStore, log, cfg.RateLimit)

	registrars := []httptransport.Registrar{
		authHandler,
		newsHandler,
		mediaAdminHandler,
		publicNewsHandler,
		adFormatHandler,
		publicAdFormatHandler,
		contactHandler,
		viewHandler,
		healthHandler,
		runningLineHandler,
		handler.NewTelegramHandler(telegramService),
	}
	if mediaStore != nil {
		registrars = append(registrars, handler.NewMediaHandler(mediaStore))
	}
	if cfg.Site.Enabled() {
		shell, err := site.LoadShell(cfg.Site.Dir, cfg.Storage.Endpoint)
		if err != nil {
			return fmt.Errorf("load site from %s: %w", cfg.Site.Dir, err)
		}
		registrars = append(registrars, handler.NewSiteHandler(newsService, shell, cfg.Site.Dir, cfg.Site.BaseURL))
	}

	server, err := httptransport.New(
		cfg.HTTP,
		[]gin.HandlerFunc{middleware.RateLimit(rateLimitService)},
		registrars...,
	)
	if err != nil {
		return fmt.Errorf("build http server: %w", err)
	}

	return server.Serve(ctx)
}
