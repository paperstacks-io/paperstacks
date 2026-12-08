// Package main runs the paperstacks HTTP server binary.
package main

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/joho/godotenv/autoload"
	"github.com/paperstacks.io/paperstacks/internal/common/build"
	"github.com/paperstacks.io/paperstacks/internal/common/config"
	"github.com/paperstacks.io/paperstacks/internal/common/objectstorage"
	commonauth "github.com/paperstacks.io/paperstacks/internal/common/server/auth"
	doiApp "github.com/paperstacks.io/paperstacks/internal/doi/application"
	doiHttp "github.com/paperstacks.io/paperstacks/internal/doi/http"
	paperApp "github.com/paperstacks.io/paperstacks/internal/paper/application"
	paperHttp "github.com/paperstacks.io/paperstacks/internal/paper/http"
	paperMem "github.com/paperstacks.io/paperstacks/internal/paper/repository/memory"
	paperPostgres "github.com/paperstacks.io/paperstacks/internal/paper/repository/postgres"
	"github.com/paperstacks.io/paperstacks/internal/pdfextractor"
	stackApp "github.com/paperstacks.io/paperstacks/internal/stack/application"
	stackHttp "github.com/paperstacks.io/paperstacks/internal/stack/http"
	stackMem "github.com/paperstacks.io/paperstacks/internal/stack/repository/memory"
	stackPostgres "github.com/paperstacks.io/paperstacks/internal/stack/repository/postgres"
	userApp "github.com/paperstacks.io/paperstacks/internal/user/application"
	userHttp "github.com/paperstacks.io/paperstacks/internal/user/http"
	userMem "github.com/paperstacks.io/paperstacks/internal/user/repository/memory"
	userPostgres "github.com/paperstacks.io/paperstacks/internal/user/repository/postgres"
	"github.com/paperstacks.io/paperstacks/internal/web"
)

func run(
	ctx context.Context,
	cfg config.Config,
) error {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelDebug}))
	var objectStore objectstorage.Store
	if ok, _ := cfg.ObjectStorage.Validate(); ok {
		s3Store, err := objectstorage.NewS3Store(cfg.ObjectStorage, logger)
		if err != nil {
			logger.Error("ObjectStorage config error", "error", err)
			return err
		}

		if err := s3Store.Check(ctx); err != nil {
			logger.Error("ObjectStorage check error", "error", err)
			return err
		}

		objectStore = s3Store
	}

	var teiExtractor pdfextractor.Extractor
	if cfg.FeaturePDFExtractorEnabled && cfg.GrobidURL != "" {
		extractor := pdfextractor.NewGrobidClient(cfg.GrobidURL, nil)
		err := extractor.Check(ctx)
		if err != nil {
			logger.Info("PDF extractor is currently unreachable", "URL", cfg.GrobidURL, "error", err)
		}
		teiExtractor = extractor
	}

	hasDB := cfg.DatabaseURL != ""

	var paperService *paperApp.PaperService
	var userService *userApp.UserService
	var stackService *stackApp.StackService
	if hasDB {
		dbConfig, err := cfg.DatabasePoolConfig()
		if err != nil {
			return err
		}
		dbConfig.MaxConns = 10
		dbConfig.MinIdleConns = 2
		db, err := pgxpool.NewWithConfig(ctx, dbConfig)
		if err != nil {
			return fmt.Errorf("open database: %w", err)
		}
		defer db.Close()
		if err := db.Ping(ctx); err != nil {
			return fmt.Errorf("ping database: %w", err)
		}

		paperService = paperApp.NewPaperServiceWithExtras(paperPostgres.NewRepository(db), objectStore, teiExtractor)
		userService = userApp.NewUserService(userPostgres.NewRepository(db))
		stackService = stackApp.NewStackService(stackPostgres.NewRepository(db), paperService)
	} else {
		paperService = paperApp.NewPaperServiceWithExtras(paperMem.NewRepository(), objectStore, teiExtractor)
		userService = userApp.NewUserService(userMem.NewRepository())
		stackService = stackApp.NewStackService(stackMem.NewRepository(paperService), paperService)
	}

	userProvisioner := userApp.NewUserProvisioner(userService, stackService)
	sessionService := commonauth.NewHankoSessionService(cfg.HankoAPIURL, userProvisioner, http.DefaultClient)

	rootMux := http.NewServeMux()
	if err := web.AddRoute(rootMux, cfg, logger, paperService, stackService, userService, sessionService); err != nil {
		return err
	}

	if cfg.FeatureAPIEnabled {
		doiService := doiApp.NewDOIService(nil)
		apiMux := http.NewServeMux()
		paperHttp.AddPaperRoute(apiMux, logger, paperService, sessionService)
		doiHttp.AddDOIRoute(apiMux, logger, doiService, sessionService)
		userHttp.AddUserRoute(apiMux, logger, userService, stackService, sessionService)
		stackHttp.AddStackRoute(apiMux, logger, stackService, sessionService)
		rootMux.Handle("/api/", http.StripPrefix("/api", apiMux))
	}

	httpServer := &http.Server{
		Addr:         net.JoinHostPort(cfg.Host, cfg.Port),
		Handler:      rootMux,
		ReadTimeout:  60 * time.Second,
		WriteTimeout: 60 * time.Second,
	}

	done := make(chan bool)
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		<-quit
		slog.Info("Server is shutting down...")

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		httpServer.SetKeepAlivesEnabled(false)
		if err := httpServer.Shutdown(ctx); err != nil {
			slog.Error("Could not gracefully shutdown the server", slog.String("error", err.Error()))
		}
		close(done)
	}()

	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "\tStarting server:")
	fmt.Fprintln(tw, "\tFrontend: \thttp://"+cfg.Host+":"+cfg.Port+"/")
	if cfg.FeatureAPIEnabled {
		fmt.Fprintln(tw, "\tAPI: \thttp://"+cfg.Host+":"+cfg.Port+"/api/")
	} else {
		fmt.Fprintln(tw, "\tAPI: \tDisabled via feature flag")
	}
	fmt.Fprintln(tw)
	_ = tw.Flush()

	if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		slog.Error("Could not listen", slog.String("port", cfg.Port), slog.String("error", err.Error()))
		return err
	}

	<-done
	slog.Info("Server stopped")

	return nil
}

const bannerLogo = `
                                 _             _          _       
                                | |           | |        (_)      
 _ __   __ _ _ __   ___ _ __ ___| |_ __ _  ___| | _____   _  ___  
| '_ \ / _' | '_ \ / _ \ '__/ __| __/ _' |/ __| |/ / __| | |/ _ \ 
| |_) | (_| | |_) |  __/ |  \__ \ || (_| | (__|   <\__ \_| | (_) |
| .__/ \__,_| .__/ \___|_|  |___/\__\__,_|\___|_|\_\___(_)_|\___/ 
| |         | |                                                   
|_|         |_|                                                   
`

func banner(w io.Writer, cfg config.Config) {
	notConfigured := "Not configured or invalid configuration"

	hankoStatus := notConfigured
	if cfg.HankoAPIURL != "" {
		hankoStatus = "Configured"
	}

	storageStatus := notConfigured
	if ok, _ := cfg.ObjectStorage.Validate(); ok {
		storageStatus = cfg.ObjectStorage.Endpoint
	}

	dbStatus := notConfigured
	if cfg.DatabaseURL != "" {
		dbStatus = "Configured"
	}

	grobidStatus := cmp.Or(cfg.GrobidURL, notConfigured)
	if !cfg.FeaturePDFExtractorEnabled {
		grobidStatus += " (disabled via feature flag)"
	}

	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)

	fmt.Fprint(tw, bannerLogo)
	fmt.Fprintln(tw)
	fmt.Fprintln(tw, "  Version:\t"+build.Version)
	fmt.Fprintln(tw, "  Git hash:\t"+build.GitHash)
	fmt.Fprintln(tw)
	fmt.Fprintln(tw, "  Hanko API URL:\t"+hankoStatus)
	fmt.Fprintln(tw, "  Object Storage URL:\t"+storageStatus)
	fmt.Fprintln(tw, "  Database:\t"+dbStatus)
	fmt.Fprintln(tw, "  GROBID:\t"+grobidStatus)
	fmt.Fprintln(tw)

	_ = tw.Flush()
}

func main() {
	cfg := config.New()
	banner(os.Stdout, cfg)

	if err := run(context.Background(), cfg); err != nil {
		fmt.Fprintf(os.Stderr, "%s\n", err)
		os.Exit(1)
	}
}
